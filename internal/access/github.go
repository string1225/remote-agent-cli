package access

import (
	"bytes"
	"context"
	"errors"
	"github.com/string1225/remote-agent-cli/internal/gitauth"
	"github.com/string1225/remote-agent-cli/internal/store"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type GitHubState struct {
	Provider  string   `json:"provider,omitempty"`
	ID        string   `json:"id,omitempty"`
	Status    string   `json:"status"`
	URL       string   `json:"url,omitempty"`
	Code      string   `json:"code,omitempty"`
	ExpiresAt int64    `json:"expiresAt,omitempty"`
	Message   string   `json:"message,omitempty"`
	Accounts  []string `json:"accounts,omitempty"`
}

var deviceCode = regexp.MustCompile(`\b[A-Z0-9]{4}-[A-Z0-9]{4}\b`)

type codeWriter struct {
	m        *Manager
	id       string
	raw      string
	ready    chan struct{}
	notified bool
}

func (w *codeWriter) Write(p []byte) (int, error) {
	w.m.mu.Lock()
	defer w.m.mu.Unlock()
	if len(w.raw)+len(p) > 64<<10 {
		return 0, errors.New("authorization output limit exceeded")
	}
	w.raw += string(p)
	if code := deviceCode.FindString(w.raw); code != "" && w.m.github.ID == w.id && w.m.github.Code == "" {
		w.m.github.Code = code
		w.m.github.Status = "waiting"
		w.m.github.ExpiresAt = time.Now().Add(15 * time.Minute).UnixMilli()
		w.m.github.Message = "请在 GitHub 页面输入设备码并确认授权"
		_ = w.m.saveGitHub()
		if !w.notified {
			close(w.ready)
			w.notified = true
		}
	}
	return len(p), nil
}
func (m *Manager) saveGitHub() error {
	return writeJSON(filepath.Join(m.root, "github.json"), m.github)
}
func (m *Manager) startGitHub(r Request) (GitHubState, error) {
	request := gitauth.Request{Action: "login", Username: r.Username, Force: r.Force}
	if err := request.Validate(); err != nil {
		return GitHubState{}, err
	}
	m.mu.Lock()
	if m.cancel != nil {
		state := m.github
		m.mu.Unlock()
		return state, nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancel = cancel
	m.github = GitHubState{ID: store.Token(), Status: "starting", URL: "https://github.com/login/device", ExpiresAt: time.Now().Add(15 * time.Minute).UnixMilli(), Message: "正在申请 GitHub 设备码"}
	if r.Install {
		m.github.Status = "installing"
		m.github.Message = "正在下载、校验并安装 GitHub CLI"
	}
	m.github.Provider = "gh"
	if err := m.saveGitHub(); err != nil {
		cancel()
		m.cancel = nil
		m.mu.Unlock()
		return GitHubState{}, err
	}
	id := m.github.ID
	ready := make(chan struct{})
	finished := make(chan struct{})
	m.mu.Unlock()
	go func() {
		defer close(finished)
		defer cancel()
		writer := &codeWriter{m: m, id: id, ready: ready}
		var err error
		if r.Install {
			err = m.installGH(ctx)
			if err == nil && ctx.Err() == nil {
				m.mu.Lock()
				m.github.Status = "starting"
				m.github.Message = "GitHub CLI 已就绪，正在申请设备码"
				_ = m.saveGitHub()
				m.mu.Unlock()
			}
		}
		authCtx, authCancel := context.WithTimeout(ctx, 15*time.Minute)
		defer authCancel()
		installFailed := err != nil
		if err == nil {
			err = m.runGit(authCtx, request, writer)
		}
		var accounts []string
		if err == nil {
			accounts, err = m.accounts(authCtx)
			if err == nil && len(accounts) == 0 {
				err = errors.New("authorization not saved")
			}
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.github.ID != id {
			return
		}
		m.cancel = nil
		hadCode := m.github.Code != ""
		m.github.Code = ""
		m.github.ExpiresAt = 0
		if err == nil {
			m.github.Status = "authorized"
			m.github.Message = "GitHub 授权已保存，可用于客户端后台任务"
			m.github.Accounts = accounts
		} else if errors.Is(authCtx.Err(), context.DeadlineExceeded) && hadCode {
			m.github.Status = "expired"
			m.github.Message = "设备码已过期，请重新发起授权"
		} else if ctx.Err() != nil {
			m.github.Status = "cancelled"
			m.github.Message = "授权已取消，原有账号保留"
		} else {
			m.github.Status = "failed"
			switch {
			case errors.Is(err, gitauth.ErrGHMissing):
				m.github.Message = gitauth.ErrGHMissing.Error()
			case errors.Is(err, gitauth.ErrGHUnsupported):
				m.github.Message = gitauth.ErrGHUnsupported.Error()
			case installFailed:
				m.github.Message = gitauth.ErrGHInstall.Error()
			case !hadCode:
				m.github.Message = "GitHub CLI 未能获取设备码，请检查客户端访问 GitHub 的网络或代理后重试"
			default:
				m.github.Message = "GitHub 授权没有完成或无法验证，请检查客户端网络和凭据存储后重试"
			}
		}
		_ = m.saveGitHub()
	}()
	select {
	case <-ready:
	case <-finished:
	case <-time.After(5 * time.Second):
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.github, nil
}
func (m *Manager) accounts(ctx context.Context) ([]string, error) {
	var out boundedBuffer
	if err := m.runGit(ctx, gitauth.Request{Action: "status"}, &out); err != nil {
		if errors.Is(err, gitauth.ErrGHMissing) {
			return []string{}, nil
		}
		return nil, errors.New("无法查询 GitHub CLI 账号，请检查网络和客户端凭据存储")
	}
	accounts := []string{}
	for _, line := range strings.Split(out.String(), "\n") {
		name := strings.TrimSpace(line)
		if (gitauth.Request{Action: "logout", Username: name}).Validate() == nil {
			accounts = append(accounts, name)
		}
	}
	return accounts, nil
}

type boundedBuffer struct{ bytes.Buffer }

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 64<<10 {
		return 0, io.ErrShortBuffer
	}
	return b.Buffer.Write(p)
}
