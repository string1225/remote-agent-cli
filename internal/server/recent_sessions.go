package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/string1225/remote-agent-cli/internal/protocol"
	"github.com/string1225/remote-agent-cli/internal/store"
)

var errRecentSessionsUnsupported = errors.New("client does not support sessions.recent")

type recentSessionsResult struct {
	Sessions       []protocol.RecentSession `json:"sessions"`
	Synced         []string                 `json:"synced"`
	Missing        []string                 `json:"missing"`
	UnreadClients  []string                 `json:"unreadClients"`
	UnreadProjects map[string][]string      `json:"unreadProjects"`
}

func (s *Server) recentSessions(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.require(w, r)
	if !ok {
		return
	}
	clients, err := s.Store.Agents(owner.UserID)
	if err != nil {
		fail(w, 500, "cannot list agents")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	results := make([]protocol.RecentSessionsOverview, len(clients))
	var workers sync.WaitGroup
	jobs := make(chan int, len(clients))
	for index, client := range clients {
		if client.Enrolled && s.hub.online(client.ID) {
			jobs <- index
		}
	}
	close(jobs)
	for range min(8, len(jobs)) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := range jobs {
				if ctx.Err() != nil {
					return
				}
				results[index] = s.clientRecentSessions(ctx, owner.UserID, clients[index])
			}
		}()
	}
	workers.Wait()
	result := recentSessionsResult{Sessions: []protocol.RecentSession{}, Synced: []string{}, Missing: []string{}, UnreadClients: []string{}, UnreadProjects: map[string][]string{}}
	for index, client := range clients {
		if results[index].Sessions != nil {
			result.Synced = append(result.Synced, client.ID)
			result.Sessions = append(result.Sessions, results[index].Sessions...)
			if results[index].HasUnread {
				result.UnreadClients = append(result.UnreadClients, client.ID)
			}
			result.UnreadProjects[client.ID] = results[index].UnreadProjects
		} else if client.Enrolled {
			result.Missing = append(result.Missing, client.ID)
		}
	}
	sort.Slice(result.Sessions, func(left, right int) bool { return result.Sessions[left].NewerThan(result.Sessions[right]) })
	result.Sessions = result.Sessions[:min(len(result.Sessions), protocol.RecentSessionLimit)]
	w.Header().Set("Cache-Control", "no-store")
	reply(w, 200, result)
}

func (s *Server) clientRecentSessions(ctx context.Context, userID string, client store.Agent) (result protocol.RecentSessionsOverview) {
	excluded := []string{}
	for _, project := range client.Services {
		if project.ArchivedAt != 0 {
			excluded = append(excluded, project.ID)
		}
	}
	body, _ := json.Marshal(excluded)
	readClient := func() (store.Agent, bool) {
		current, err := s.Store.Agent(client.ID)
		return current, err == nil && current.UserID == userID && current.Enrolled && !current.Revoked
	}
	raw, err := s.accountRelay(ctx, client.ID, userID, protocol.Request{Type: "sessions.recent", Body: body, IncludeUnread: true}, func() bool {
		_, ok := readClient()
		return ok
	})
	if errors.Is(err, errRecentSessionsUnsupported) {
		result = s.legacyRecentSessions(ctx, client, readClient)
	} else if err != nil {
		return result
	} else if json.Unmarshal(raw, &result) != nil {
		result = protocol.RecentSessionsOverview{}
		_ = json.Unmarshal(raw, &result.Sessions)
	}
	rows := result.Sessions
	if rows == nil || len(rows) > protocol.RecentSessionLimit {
		return protocol.RecentSessionsOverview{}
	}
	current, ok := readClient()
	if !ok {
		return protocol.RecentSessionsOverview{}
	}
	projects := make(map[string]bool)
	for _, project := range current.Services {
		projects[project.ID] = project.ArchivedAt == 0
	}
	filtered := rows[:0]
	seen := make(map[string]bool)
	unread := make(map[string]bool)
	for _, id := range result.UnreadProjects {
		if projects[id] {
			unread[id] = true
		}
	}
	for _, row := range rows {
		if projects[row.ProjectID] && row.ReplyAt > 0 && row.SessionID != "" && !seen[row.SessionID] {
			seen[row.SessionID] = true
			row.ClientID = client.ID
			filtered = append(filtered, row)
			if result.UnreadProjects == nil && row.UnreadCompletionAt > 0 {
				unread[row.ProjectID] = true
			}
		}
	}
	result.Sessions = filtered
	result.HasUnread = len(unread) > 0 || (result.UnreadProjects == nil && result.HasUnread)
	result.UnreadProjects = make([]string, 0, len(unread))
	for id := range unread {
		result.UnreadProjects = append(result.UnreadProjects, id)
	}
	sort.Strings(result.UnreadProjects)
	return result
}

func (s *Server) legacyRecentSessions(ctx context.Context, client store.Agent, readClient func() (store.Agent, bool)) protocol.RecentSessionsOverview {
	result := protocol.RecentSessionsOverview{UnreadProjects: []string{}}
	var candidates []protocol.Conversation
	remaining := 2 * protocol.RecentSessionLimit
	read := func(req protocol.Request, dst any) bool {
		if remaining == 0 || ctx.Err() != nil {
			return false
		}
		remaining--
		check := func() bool {
			current, ok := readClient()
			if ok {
				for _, project := range current.Services {
					if project.ID == req.ServiceID && project.ArchivedAt == 0 {
						return true
					}
				}
			}
			return false
		}
		raw, err := s.relayRequest(ctx, client.ID, client.UserID, req, check, false)
		return err == nil && json.Unmarshal(raw, dst) == nil
	}
	for _, project := range client.Services {
		if remaining <= protocol.RecentSessionLimit || ctx.Err() != nil {
			break
		}
		if project.ArchivedAt != 0 {
			continue
		}
		var page protocol.ConversationPage
		if !read(protocol.Request{Type: "sessions.list", ServiceID: project.ID}, &page) || page.Sessions == nil {
			continue
		}
		if result.Sessions == nil {
			result.Sessions = []protocol.RecentSession{}
		}
		projectUnread := false
		for _, session := range page.Sessions {
			if session.ID == "" || session.ServiceID != project.ID || session.ArchivedAt != 0 || session.DeletedAt != 0 {
				continue
			}
			projectUnread = projectUnread || session.LastCompletionAt > session.ReadCompletionAt
			candidates = append(candidates, session)
		}
		if projectUnread {
			result.UnreadProjects = append(result.UnreadProjects, project.ID)
		}
	}
	sort.SliceStable(candidates, func(left, right int) bool {
		return candidates[left].UpdatedAt > candidates[right].UpdatedAt
	})
	historyRead := len(candidates) == 0
	for _, session := range candidates[:min(len(candidates), protocol.RecentSessionLimit)] {
		if remaining == 0 || ctx.Err() != nil {
			break
		}
		req := protocol.Request{Type: "sessions.get", ServiceID: session.ServiceID, SessionID: session.ID, Turns: 2}
		var latest protocol.ChatEntry
		for range 3 {
			var page protocol.HistoryPage
			if !read(req, &page) || page.Session.ID != session.ID || page.Session.ServiceID != session.ServiceID || page.Session.ArchivedAt != 0 || page.Session.DeletedAt != 0 {
				latest = protocol.ChatEntry{}
				break
			}
			historyRead = true
			for _, entry := range page.Entries {
				if entry.Role == "assistant" && entry.CreatedAt > 0 && strings.TrimSpace(entry.Text) != "" && entry.Seq >= latest.Seq {
					latest = entry
				}
			}
			if page.NextCursor <= req.Cursor {
				break
			}
			req.Cursor, req.Before = page.NextCursor, page.HistoryEnd
		}
		if latest.CreatedAt == 0 {
			continue
		}
		row := protocol.RecentSession{ProjectID: session.ServiceID, SessionID: session.ID, Title: legacyRecentText(session.Title, 80), ReplyAt: latest.CreatedAt, Preview: legacyRecentText(latest.Text, 120)}
		if session.LastCompletionAt > session.ReadCompletionAt {
			row.UnreadCompletionAt = session.LastCompletionAt
		}
		result.Sessions = append(result.Sessions, row)
	}
	if !historyRead {
		return protocol.RecentSessionsOverview{}
	}
	return result
}

func legacyRecentText(text string, limit int) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return string(runes)
}
