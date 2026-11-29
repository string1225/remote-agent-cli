package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/string1225/remote-agent-cli/internal/access"
	"github.com/string1225/remote-agent-cli/internal/buildinfo"
	"github.com/string1225/remote-agent-cli/internal/protocol"
	"github.com/string1225/remote-agent-cli/internal/store"
)

type Runner func(context.Context, Provider, protocol.Service, string, bool, func(protocol.Event) error, string) error
type Agent struct {
	coordinationDone    chan struct{}
	coordinationWake    chan struct{}
	coordinationOnce    sync.Once
	coordinationMu      sync.Mutex
	coordinationFlushMu sync.Mutex
	accessOnce          sync.Once
	access              *access.Manager
	accessErr           error
	remoteOnce          sync.Once
	remote              *maintenanceState
	toolInstalling      bool
	maintenance         bool
	recordingActivity   int
	operations          int
	runs                map[string]context.CancelFunc
	removingProjects    map[string]bool
	attachmentMu        sync.Mutex
	notifyDone          chan struct{}
	channelMu           sync.Mutex
	channels            map[string]*channelRuntime
	channelFactory      func(ChannelConfig) channelAdapter
	mu                  sync.Mutex
	Config              Config
	Providers           map[string]Provider
	Execute             Runner
	saysoOnce           sync.Once
	sayso               *saysoStore
	saysoErr            error
	tasksOnce           sync.Once
	taskStartMu         sync.Mutex
	taskCtx             context.Context
	tasks               chan queuedTask
	taskCancels         map[string]context.CancelFunc
	taskDone            chan struct{}
	taskRecords         map[string]queuedTask
	pendingTasks        map[string][]string
	activeTasks         map[string]string
	taskWake            chan struct{}
	taskWorkers         sync.WaitGroup
	interruptedTasks    map[string]bool
}

func New(c Config) *Agent {
	c.PermissionMode, c.AllowWrite = "full", true
	return &Agent{Config: c, Providers: detectConfigured(c), Execute: runProcess}
}
func (a *Agent) services() []protocol.Service {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.servicesLocked()
}
func (a *Agent) servicesLocked() []protocol.Service {
	services := append([]protocol.Service{}, a.Config.Services...)
	for i := range services {
		for _, channel := range a.Config.Channels {
			if channel.ServiceID == services[i].ID {
				services[i].Channel = &protocol.ChannelInfo{Provider: channel.Provider, SessionID: channel.SessionID, Name: channel.Name}
				break
			}
		}
	}
	return services
}
func (a *Agent) catalogServices() []protocol.Service {
	services := a.services()
	for i := range services {
		services[i].Workspace = ""
	}
	return services
}
func (a *Agent) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if a.Config.Path != "" {
		if _, err := a.accessManager(ctx); err != nil {
			log.Print("credential management unavailable: cannot prepare protected storage")
		}
	}
	stopGitAuth := a.startGitAuth(ctx)
	defer stopGitAuth()
	restoreGitHubEnv := a.setGitHubTaskEnvironment()
	defer restoreGitHubEnv()
	stopWebProxy := a.startWebProxy(ctx)
	defer stopWebProxy()
	defer func() {
		cancel()
		timer := time.NewTimer(8 * time.Second)
		defer timer.Stop()
		for _, done := range []chan struct{}{a.taskDone, a.notifyDone, a.coordinationDone} {
			select {
			case <-done:
			case <-timer.C:
				return
			}
		}
	}()
	a.initTasks(ctx)
	a.initCoordination(ctx)
	if err := a.commitRemoteRuntime(); err != nil {
		return err
	}
	a.initRemoteMaintenance(ctx)
	a.initChannels(ctx)
	backoff := time.Second
	for {
		start := time.Now()
		err := a.connect(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, store.ErrDenied) {
			return errors.New("device credential revoked or invalid; enroll again from the web console")
		}
		log.Printf("control connection unavailable (%v); retrying in %s", err, backoff)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff + time.Duration(rand.IntN(1000))*time.Millisecond):
		}
		if time.Since(start) > time.Minute {
			backoff = time.Second
		} else {
			backoff = min(backoff*2, 30*time.Second)
		}
	}
}

type control struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func (c *control) send(msg protocol.Signal) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return c.conn.WriteJSON(msg)
}
func (a *Agent) connect(ctx context.Context) error {
	u, _ := url.Parse(a.Config.Server)
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + "/api/agent/connect"
	q := u.Query()
	q.Set("id", a.Config.ID)
	q.Set("transport", protocol.RelayTransport)
	u.RawQuery = q.Encode()
	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second}
	machineID, err := MachineIdentity(a.Config.Path)
	if err != nil {
		return err
	}
	hostname, _ := os.Hostname()
	conn, res, err := dialer.DialContext(ctx, u.String(), http.Header{"Authorization": []string{"Bearer " + a.Config.Credential}, "X-Remote-Agent-Machine": []string{machineID}})
	if err != nil {
		if res != nil {
			res.Body.Close()
			if res.StatusCode == 401 {
				return store.ErrDenied
			}
		}
		return err
	}
	defer conn.Close()
	conn.SetReadLimit(protocol.MaxRelayBytes)
	c := &control{conn: conn}
	connectionCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go a.syncChannels(connectionCtx)
	peers := map[string]*peer{}
	defer func() {
		for _, p := range peers {
			p.close()
		}
	}()
	go func() { <-connectionCtx.Done(); conn.Close() }()
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			if c.send(protocol.Signal{Type: "heartbeat", Services: a.catalogServices(), MachineID: machineID, Hostname: hostname}) != nil {
				conn.Close()
				return
			}
			select {
			case <-connectionCtx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	log.Print("agent connected")
	for {
		_ = conn.SetReadDeadline(time.Now().Add(65 * time.Second))
		var msg protocol.Signal
		if err := conn.ReadJSON(&msg); err != nil {
			return err
		}
		switch msg.Type {
		case "open":
			for id, p := range peers {
				if p.ctx.Err() != nil {
					delete(peers, id)
				}
			}
			if msg.PeerID == "" || peers[msg.PeerID] != nil || len(peers) >= 8 {
				_ = c.send(protocol.Signal{Type: "close", PeerID: msg.PeerID})
				continue
			}
			p, err := a.newPeer(connectionCtx, msg, c.send)
			if err != nil {
				_ = c.send(protocol.Signal{Type: "close", PeerID: msg.PeerID})
				continue
			}
			peers[msg.PeerID] = p
			if err := c.send(protocol.Signal{Type: "ready", PeerID: msg.PeerID, Transport: protocol.RelayTransport}); err != nil {
				return err
			}
		case "request":
			p := peers[msg.PeerID]
			if p == nil || p.ctx.Err() != nil || msg.Request == nil {
				continue
			}
			data, err := json.Marshal(msg.Request)
			if err != nil || len(data) > protocol.MaxRequestBytes || len(msg.Request.ID) == 0 || len(msg.Request.ID) > 100 {
				p.close()
				continue
			}
			// Ordered bounded workers keep disk/CLI work off the heartbeat reader.
			select {
			case p.requests <- *msg.Request:
			default:
				p.close()
			}
		case "close":
			if p := peers[msg.PeerID]; p != nil {
				p.close()
				delete(peers, msg.PeerID)
			}
		}
	}
}

type peer struct {
	accountTools bool
	ctx          context.Context
	cancel       context.CancelFunc
	once         sync.Once
	mu           sync.Mutex
	runs         map[string]context.CancelFunc
	requests     chan protocol.Request
}

func (p *peer) close() { p.once.Do(p.cancel) }
func peerLifetime(msg protocol.Signal, _ time.Time) (time.Duration, error) {
	if msg.LeaseSeconds <= 0 || msg.LeaseSeconds > 30*60 {
		return 0, errors.New("invalid relay lease duration")
	}
	return time.Duration(msg.LeaseSeconds) * time.Second, nil
}
func (a *Agent) newPeer(parent context.Context, msg protocol.Signal, signal func(protocol.Signal) error) (*peer, error) {
	lifetime, err := peerLifetime(msg, time.Now())
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(parent, lifetime)
	p := &peer{ctx: ctx, cancel: cancel, requests: make(chan protocol.Request, 16), accountTools: msg.AccountTools}
	send := func(event protocol.Event) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if event.Type == "result" {
			data, err := json.Marshal(event.Data)
			if err != nil {
				return err
			}
			if len(data) > 48000 {
				for len(data) > 0 {
					n := min(len(data), 16000)
					chunk := protocol.Event{ID: event.ID, Type: "chunk", Data: base64.StdEncoding.EncodeToString(data[:n])}
					if err := signal(protocol.Signal{Type: "event", PeerID: msg.PeerID, Event: &chunk}); err != nil {
						p.close()
						return err
					}
					data = data[n:]
				}
				event.Data = map[string]bool{"chunked": true}
			}
		}
		err := signal(protocol.Signal{Type: "event", PeerID: msg.PeerID, Event: &event})
		if err != nil {
			p.close()
		}
		return err
	}
	go func() {
		defer p.close()
		for {
			select {
			case <-ctx.Done():
				return
			case req := <-p.requests:
				if ctx.Err() != nil {
					return
				}
				a.handle(p, req, send)
			}
		}
	}()
	go func() { <-ctx.Done(); _ = signal(protocol.Signal{Type: "close", PeerID: msg.PeerID}) }()
	return p, nil
}
func (a *Agent) handle(p *peer, req protocol.Request, send func(protocol.Event) error) {
	if req.Type == "coordination.call" {
		var in protocol.CoordinationCommand
		if !p.accountTools || json.Unmarshal(req.Body, &in) != nil {
			_ = send(protocol.Event{ID: req.ID, Type: "error", Error: "协作操作必须通过账号入口"})
			return
		}
		value, err := a.handleCoordination(p.ctx, in)
		if err != nil {
			_ = send(protocol.Event{ID: req.ID, Type: "error", Error: err.Error()})
		} else {
			_ = send(protocol.Event{ID: req.ID, Type: "result", Data: value})
		}
		return
	}
	if req.Type == "access.call" {
		a.handleAccess(p, req, send)
		return
	}
	if req.Type == "maintenance.start" || req.Type == "maintenance.status" {
		a.handleMaintenance(req, send)
		return
	}
	if req.Type == "authenticate" || req.Type == "services.list" {
		a.mu.Lock()
		providers := make(map[string]Provider, len(a.Providers))
		for name, provider := range a.Providers {
			providers[name] = provider
		}
		data := map[string]any{"credentialManagement": a.accessErr == nil, "services": a.servicesLocked(), "providers": providers, "allowedRoots": append([]string{}, a.Config.AllowedRoots...), "allowWrite": true, "permissionMode": "full", "sayso": true, "directorySearch": true, "directoryCreate": true, "attachments": true, "backgroundRuns": true, "taskQueue": true, "sessionManagement": true, "projectSettings": true, "clientVersion": buildinfo.Current(), "remoteMaintenance": true, "remoteClientUpdate": remoteClientUpdateSupported()}
		if a.accessErr != nil {
			data["credentialManagementError"] = "凭据目录暂不可用，请在本机修复客户端权限并重启服务"
		}
		data["runActivities"], data["workspaceReview"], data["workbenchDiagnostics"] = true, true, true
		a.mu.Unlock()
		_ = send(protocol.Event{ID: req.ID, Type: "result", Data: data})
		return
	}
	fail := func(err error) { _ = send(protocol.Event{ID: req.ID, Type: "error", Error: err.Error()}) }
	if err := a.beginOperation(); err != nil {
		fail(err)
		return
	}
	defer a.endOperation()
	switch req.Type {
	case "workspace.changes", "workspace.diff", "workspace.image", "sessions.children", "diagnostics.snapshot":
		a.handleWorkbench(p.ctx, req, send)
	case "todos.call", "todos.validate", "todos.deliver":
		if !p.accountTools {
			fail(errors.New("待办操作必须通过账号入口"))
			return
		}
		result, err := a.handleTodos(req)
		if err != nil {
			fail(err)
			return
		}
		_ = send(protocol.Event{ID: req.ID, Type: "result", Data: result})
	case "attachments.write", "attachments.read":
		a.handleAttachment(req, send)
	case "channels.get", "channels.configure", "channels.notify":
		a.handleChannel(p, req, send)
	case "channels.sessions":
		a.handleIMSessionList(req, send)
	case "tasks.cancel":
		_ = send(protocol.Event{ID: req.ID, Type: "result", Data: a.cancelTask(req.RunID)})
	case "tasks.promote", "tasks.edit":
		result, err := a.changeQueuedTask(req)
		if err != nil {
			fail(err)
			return
		}
		_ = send(protocol.Event{ID: req.ID, Type: "result", Data: result})
	case "services.update":
		result, err := a.updateProject(req.Service)
		if err != nil {
			fail(err)
			return
		}
		_ = send(protocol.Event{ID: req.ID, Type: "result", Data: result})
	case "sessions.rename", "sessions.archive", "sessions.delete":
		result, err := a.updateSession(req)
		if err != nil {
			fail(err)
			return
		}
		_ = send(protocol.Event{ID: req.ID, Type: "result", Data: result})
	case "tasks.start", "sessions.spawn":
		a.handleTask(p, req, send)
	case "sessions.control":
		a.handleSessionControl(p.ctx, req, send)
	case "tasks.run":
		result, err := a.startSessionTask(req)
		if err != nil {
			fail(err)
			return
		}
		_ = send(protocol.Event{ID: req.ID, Type: "result", Data: result})
	case "directories.create":
		result, err := a.createDirectory(p.ctx, req.Path, req.Title)
		if err != nil {
			fail(err)
			return
		}
		_ = send(protocol.Event{ID: req.ID, Type: "result", Data: result})
	case "directories.search":
		page, err := a.directories(p.ctx, req.Path, req.Search)
		if err != nil {
			fail(err)
			return
		}
		_ = send(protocol.Event{ID: req.ID, Type: "result", Data: page})
	case "sayso.open":
		s, err := a.saysoStore()
		var project *soProject
		if err == nil {
			project, err = s.bindProject(req.ServiceID)
		}
		if err != nil {
			fail(err)
			return
		}
		_ = send(protocol.Event{ID: req.ID, Type: "result", Data: project})
	case "sayso.call":
		a.handleSayso(p, req, send)
	case "sessions.list":
		page, err := a.historyStore().listArchived(req.ServiceID, req.Search, req.Cursor, req.Archived)
		if err != nil {
			fail(err)
			return
		}
		_ = send(protocol.Event{ID: req.ID, Type: "result", Data: page})
	case "sessions.recent":
		var excluded []string
		if !p.accountTools || json.Unmarshal(req.Body, &excluded) != nil {
			fail(errors.New("invalid account session request"))
			return
		}
		projects := make(map[string]bool)
		for _, project := range a.services() {
			projects[project.ID] = true
		}
		for _, id := range excluded {
			delete(projects, id)
		}
		overview, err := a.historyStore().recentSessions(p.ctx, projects)
		if err != nil {
			fail(err)
			return
		}
		if req.IncludeUnread {
			_ = send(protocol.Event{ID: req.ID, Type: "result", Data: overview})
		} else {
			_ = send(protocol.Event{ID: req.ID, Type: "result", Data: overview.Sessions})
		}
	case "sessions.mark-read":
		var completedAt int64
		if req.ServiceID == "" || json.Unmarshal(req.Body, &completedAt) != nil {
			fail(errors.New("invalid session completion"))
			return
		}
		readAt, err := a.historyStore().markCompletionRead(req.ServiceID, req.SessionID, completedAt)
		if err != nil {
			fail(err)
			return
		}
		_ = send(protocol.Event{ID: req.ID, Type: "result", Data: readAt})
	case "sessions.get":
		page, err := a.historyStore().readWindow(req.SessionID, req.Cursor, req.Before, req.Turns)
		if err != nil {
			fail(err)
			return
		}
		_ = send(protocol.Event{ID: req.ID, Type: "result", Data: page})
	case "sessions.create-external":
		result, err := a.createProjectSession(p.ctx, req)
		if err != nil {
			fail(err)
			return
		}
		_ = send(protocol.Event{ID: req.ID, Type: "result", Data: result})
	case "sessions.create":
		var service protocol.Service
		for _, s := range a.services() {
			if s.ID == req.ServiceID {
				service = s
				break
			}
		}
		if service.ID == "" {
			fail(errors.New("unknown service"))
			return
		}
		conversation, err := a.historyStore().create(service, req.Title)
		if err != nil {
			fail(err)
			return
		}
		_ = send(protocol.Event{ID: req.ID, Type: "result", Data: conversation})
	case "services.add":
		result, err := a.registerProject(req.Service)
		if err != nil {
			fail(err)
			return
		}
		_ = send(protocol.Event{ID: req.ID, Type: "result", Data: result})
	case "services.remove":
		if err := a.removeProject(p.ctx, req.ServiceID, req.RemoveChannel); err != nil {
			fail(err)
			return
		}
		_ = send(protocol.Event{ID: req.ID, Type: "result", Data: true})
	case "run":
		if strings.TrimSpace(req.Prompt) == "" && len(req.Attachments) > 0 {
			req.Prompt = "请查看附件。"
		}
		if len(strings.TrimSpace(req.Prompt)) == 0 || len(req.Prompt) > 32000 {
			fail(errors.New("prompt must be 1–32000 bytes"))
			return
		}
		a.mu.Lock()
		if a.removingProjects[req.ServiceID] {
			a.mu.Unlock()
			fail(errors.New("项目正在删除"))
			return
		}
		if a.maintenance || a.toolInstalling {
			a.mu.Unlock()
			fail(errUpdating)
			return
		}
		p.mu.Lock()
		duplicate := p.runs[req.ID] != nil
		p.mu.Unlock()
		if duplicate {
			a.mu.Unlock()
			fail(errors.New("this request is already running"))
			return
		}
		var service protocol.Service
		for _, s := range a.Config.Services {
			if s.ID == req.ServiceID {
				service = s
				break
			}
		}
		if service.ID == "" {
			a.mu.Unlock()
			fail(errors.New("unknown service"))
			return
		}
		workspace, err := a.Config.Workspace(service.Workspace)
		if err != nil {
			a.mu.Unlock()
			fail(err)
			return
		}
		service.Workspace = workspace
		history := a.historyStore()
		var conversation protocol.Conversation
		if req.SessionID != "" {
			conversation, err = history.get(req.SessionID)
			if err == nil {
				// Project identity is stable after a directory edit. The current
				// authorized root above is used; the saved workspace is historical.
				if conversation.DeletedAt != 0 || conversation.ServiceID != service.ID || conversation.Provider != service.Provider {
					err = errors.New("session does not belong to this project")
				}
			}
		} else {
			conversation, err = history.create(service, req.Prompt)
		}
		if err != nil {
			a.mu.Unlock()
			fail(err)
			return
		}
		if a.runs[conversation.ID] != nil {
			a.mu.Unlock()
			fail(errSessionRunning)
			return
		}
		service.ResumeID = conversation.NativeID
		refs, paths, images, attachmentErr := a.resolveAttachments(conversation.ID, req.Attachments)
		if attachmentErr != nil {
			a.mu.Unlock()
			fail(attachmentErr)
			return
		}
		service.Images = images
		service.Model = req.Service.Model
		service.ToolBinary, _ = os.Executable()
		service.ToolConfig = a.Config.Path
		service.ToolSession = conversation.ID
		service.ToolTurn = req.ID
		service.ToolSource = conversation.Kind
		service.ToolParentAgent = conversation.ParentAgentID
		service.ToolParentSession = conversation.ParentSessionID
		if !req.Recorded {
			if _, err = history.append(conversation.ID, protocol.ChatEntry{TurnID: req.ID, Role: "user", Text: req.Prompt, Kind: "message", Attachments: refs}); err != nil {
				a.mu.Unlock()
				fail(err)
				return
			}
		}
		provider := a.Providers[service.Provider]
		write := true
		ctx, cancel := context.WithTimeoutCause(p.ctx, taskRunTimeout, errTaskRunTimeout)
		a.trackRunLocked(p, req.ID, conversation.ID, cancel)
		a.mu.Unlock()
		go func() {
			defer cancel()
			log.Printf("task start session=%s provider=%s permissions=full client=%s", conversation.ID, service.Provider, buildinfo.Current())
			_ = send(protocol.Event{ID: req.ID, Type: "started", Data: map[string]string{"sessionId": conversation.ID}})
			decoder := &transcript{
				activity: func(activity protocol.RunActivity) error {
					text := "工具调用：" + activity.Name
					if activity.Kind == "command_execution" {
						text = "$ " + activity.Name
					}
					_, err := history.append(conversation.ID, protocol.ChatEntry{TurnID: req.ID, Role: "system", Kind: "tool", Text: text + "\n", Activity: &activity})
					return err
				},
				native: func(id string) error { return history.nativeID(conversation.ID, id) },
				final:  func(text string) error { return history.saveTaskResult(req.ID, text) },
				text: func(stream, text string) error {
					role := "assistant"
					if stream != "stdout" {
						role = "system"
					}
					// Bound each relay event, including both display text and history data.
					runes := []rune(text)
					for len(runes) > 0 {
						n := min(len(runes), 2000)
						chunk := string(runes[:n])
						runes = runes[n:]
						entries, err := history.append(conversation.ID, protocol.ChatEntry{TurnID: req.ID, Role: role, Text: chunk, Kind: stream})
						if err != nil {
							return err
						}
						if err = send(protocol.Event{ID: req.ID, Type: "output", Data: map[string]any{"stream": stream, "text": chunk, "normalized": true, "entries": entries}}); err != nil {
							return err
						}
					}
					return nil
				},
			}
			prompt := attachmentPrompt(req.Prompt, refs, paths)
			err := a.Execute(ctx, provider, service, prompt, write, func(event protocol.Event) error {
				if event.Type != "output" {
					return send(event)
				}
				data, ok := event.Data.(map[string]string)
				if !ok {
					return errors.New("invalid provider output")
				}
				return decoder.write(data["stream"], data["text"])
			}, req.ID)
			if flushErr := decoder.flush(); err == nil {
				err = flushErr
			}
			if errors.Is(context.Cause(ctx), errTaskRunTimeout) {
				err = taskTimeoutError()
			}
			if activityErr := decoder.closeActivities(); err == nil {
				err = activityErr
			}
			ending := protocol.ChatEntry{TurnID: req.ID, Role: "system", Kind: "done"}
			if err != nil {
				ending.Kind = "error"
				ending.Text = err.Error()
			}
			if _, saveErr := history.append(conversation.ID, ending); saveErr != nil && err == nil {
				err = saveErr
			}
			a.untrackRun(p, req.ID, conversation.ID)
			event := protocol.Event{ID: req.ID, Type: "done", Data: map[string]bool{"ok": err == nil}}
			if err != nil {
				event.Error = err.Error()
			}
			_ = send(event)
		}()
	case "cancel":
		p.mu.Lock()
		if cancel := p.runs[req.RunID]; cancel != nil {
			cancel()
		}
		p.mu.Unlock()
		_ = send(protocol.Event{ID: req.ID, Type: "result", Data: true})
	default:
		fail(errors.New("unknown request type"))
	}
}
