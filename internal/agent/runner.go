package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/string1225/remote-agent-cli/internal/protocol"
)

type Provider struct {
	Name      string `json:"name"`
	Available bool   `json:"available"`
	Path      string `json:"path,omitempty"`
	Error     string `json:"error,omitempty"`
}

func providerCandidates(name string) []string {
	if path := os.Getenv("RA_" + strings.ToUpper(name) + "_PATH"); path != "" {
		return []string{path}
	}
	home, _ := os.UserHomeDir()
	switch name {
	case "codex":
		executable := "codex"
		if runtime.GOOS == "windows" {
			executable += ".exe"
		}
		return []string{filepath.Join(home, ".remote-agent", "bin", executable), name}
	case "qoder":
		return []string{"qodercli", "qoder"}
	case "agy":
		if runtime.GOOS == "windows" {
			localAppData := os.Getenv("LOCALAPPDATA")
			if localAppData == "" && home != "" {
				localAppData = filepath.Join(home, "AppData", "Local")
			}
			if localAppData != "" {
				return []string{filepath.Join(localAppData, "agy", "bin", "agy.exe"), "agy"}
			}
		} else if home != "" {
			return []string{filepath.Join(home, ".local", "bin", "agy"), "agy"}
		}
		return []string{"agy"}
	default:
		return []string{name}
	}
}

func compatibleProviderHelp(name string, runErr error, help string) bool {
	switch name {
	case "codex":
		return runErr == nil && strings.Contains(help, "exec")
	case "qoder":
		return runErr == nil && strings.Contains(help, "--print")
	case "agy":
		// Antigravity CLI prints its full flag reference on --help and exits
		// non-zero (Go flag error for -help), so verify the headless JSON flags.
		return strings.Contains(help, "--output-format") && strings.Contains(help, "--input-format") && strings.Contains(help, "--dangerously-skip-permissions")
	default:
		return false
	}
}

func incompatibleProviderError(name string) string {
	switch name {
	case "qoder":
		return "command found, but it is not a compatible CLI (the Qoder editor launcher is not Qoder CLI)"
	case "agy":
		return "command found, but it is not a compatible Antigravity CLI (agy)"
	default:
		return "command found, but it is not a compatible CLI"
	}
}

func Detect() map[string]Provider {
	providers := map[string]Provider{}
	for _, name := range []string{"codex", "qoder", "agy"} {
		p := Provider{Name: name}
		for _, candidate := range providerCandidates(name) {
			path, err := exec.LookPath(candidate)
			if err != nil {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			cmd := command(ctx, path, []string{"--help"})
			if name == "agy" {
				cmd.Env = appendEnvDefault(os.Environ(), "AGY_CLI_DISABLE_AUTO_UPDATE", "true")
			}
			var output boundedBuffer
			cmd.Stdout = &output
			cmd.Stderr = &output
			err = cmd.Run()
			timedOut := ctx.Err() != nil
			cancel()
			help := output.String()
			if !timedOut && compatibleProviderHelp(name, err, help) {
				p.Available = true
				p.Path = path
				break
			}
			p.Error = incompatibleProviderError(name)
		}
		if !p.Available && p.Error == "" {
			p.Error = providerSetupError(name).Error()
		} else if !p.Available {
			p.Error += "; " + providerSetupError(name).Error()
		}
		providers[name] = p
	}
	return providers
}

func providerSetupError(name string) error {
	if name == "codex" {
		return errors.New("Codex CLI 未安装或不可用。请在目标客户端所属用户的终端运行 remote-agent codex setup，自动安装并配置 Codex；仅安装可运行 remote-agent codex install（无需 --server）。完成后重启客户端服务并重新连接网页；Windows 重启服务需要管理员权限。已有项目和会话不会被删除。")
	}
	if name == "qoder" {
		return errors.New("Qoder CLI 未安装或不可用。请在目标客户端电脑上安装并登录 Qoder CLI（不是 Qoder 编辑器启动器），重启客户端服务后重新连接网页。")
	}
	if name == "agy" {
		return errors.New("Antigravity CLI (agy) 未安装或不可用。请在目标客户端所属用户的终端安装并登录 agy（Windows PowerShell: irm https://antigravity.google/cli/install.ps1 | iex；macOS/Linux: curl -fsSL https://antigravity.google/cli/install.sh | bash；随后运行 agy login），重启客户端服务后重新连接网页。")
	}
	return fmt.Errorf("unknown provider %q; select Codex, Qoder, or Antigravity (agy) CLI", name)
}

type boundedBuffer struct {
	mu   sync.Mutex
	data []byte
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := min(len(p), 128*1024-len(b.data))
	b.data = append(b.data, p[:n]...)
	return len(p), nil
}
func (b *boundedBuffer) String() string { b.mu.Lock(); defer b.mu.Unlock(); return string(b.data) }
func providerArgs(name string, write bool) []string {
	return providerSessionArgs(name, write, "")
}
func providerSessionArgs(name string, write bool, resumeID string) []string {
	if name == "codex" {
		sandbox := "danger-full-access"
		if resumeID != "" {
			return []string{"exec", "resume", "--json", "--skip-git-repo-check", "-c", "sandbox_mode=\"" + sandbox + "\"", "-c", "approval_policy=\"never\"", resumeID, "-"}
		}
		return []string{"exec", "--json", "--color", "never", "--sandbox", sandbox, "-c", "approval_policy=\"never\"", "--skip-git-repo-check", "-"}
	}
	if name == "agy" {
		args := []string{"--no-server", "--input-format", "stream-json", "--output-format", "stream-json", "--dangerously-skip-permissions", "--disable-slash-commands"}
		if resumeID != "" {
			args = append(args, "--conversation", resumeID)
		}
		return args
	}
	// Full authorization is explicit across Web, IM and SaySo sessions.
	mode := "bypass_permissions"
	args := []string{"--print", "--output-format", "stream-json", "--permission-mode", mode, "--max-turns", "30"}
	if resumeID != "" {
		args = append(args, "--resume", resumeID)
	}
	return args
}

func agyInputMessage(prompt string) (string, error) {
	data, err := json.Marshal(map[string]any{
		"event":   "user",
		"message": map[string]string{"content": prompt},
	})
	if err != nil {
		return "", err
	}
	return string(data) + "\n", nil
}

func hasEnvKey(env []string, key string) bool {
	for _, entry := range env {
		name, _, ok := strings.Cut(entry, "=")
		if ok && strings.EqualFold(name, key) {
			return true
		}
	}
	return false
}

func appendEnvDefault(env []string, key, value string) []string {
	if hasEnvKey(env, key) {
		return env
	}
	return append(env, key+"="+value)
}

func setEnvValue(env []string, key, value string) []string {
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		name, _, ok := strings.Cut(entry, "=")
		if ok && strings.EqualFold(name, key) {
			continue
		}
		out = append(out, entry)
	}
	return append(out, key+"="+value)
}

func envValue(env []string, key string) string {
	for _, entry := range env {
		name, value, ok := strings.Cut(entry, "=")
		if ok && strings.EqualFold(name, key) {
			return value
		}
	}
	return ""
}

func mergeNoProxy(existing string, extras ...string) string {
	var items []string
	seen := map[string]bool{}
	for _, part := range strings.Split(existing, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		low := strings.ToLower(part)
		if !seen[low] {
			seen[low] = true
			items = append(items, part)
		}
	}
	for _, extra := range extras {
		extra = strings.TrimSpace(extra)
		if extra == "" {
			continue
		}
		low := strings.ToLower(extra)
		if !seen[low] {
			seen[low] = true
			items = append(items, extra)
		}
	}
	return strings.Join(items, ",")
}

func agyProcessEnv(base []string, configPath string) []string {
	env := append([]string{}, base...)
	env = appendEnvDefault(env, "AGY_CLI_DISABLE_AUTO_UPDATE", "true")
	if configPath == "" {
		return env
	}
	listen, err := WebProxyAddress(configPath)
	if err != nil || listen == "" {
		return env
	}
	if hasEnvKey(env, "HTTPS_PROXY") || hasEnvKey(env, "HTTP_PROXY") || hasEnvKey(env, "ALL_PROXY") {
		return env
	}
	proxyURL := "http://" + listen
	env = append(env, "HTTP_PROXY="+proxyURL, "HTTPS_PROXY="+proxyURL)
	if runtime.GOOS != "windows" {
		env = append(env, "http_proxy="+proxyURL, "https_proxy="+proxyURL)
	}
	extras := []string{"127.0.0.1", "localhost", "::1"}
	if cfg, err := Load(configPath); err == nil {
		if u, err := protocol.ParseServerURL(cfg.Server); err == nil && u.Hostname() != "" {
			extras = append(extras, u.Hostname())
		}
	}
	noProxy := mergeNoProxy(envValue(env, "NO_PROXY"), extras...)
	env = setEnvValue(env, "NO_PROXY", noProxy)
	if runtime.GOOS != "windows" {
		env = append(env, "no_proxy="+noProxy)
	}
	return env
}

type outputWriter struct {
	mu         sync.Mutex
	pending    []byte
	total      int
	send       func(protocol.Event) error
	id, stream string
	cancel     context.CancelFunc
}

func (w *outputWriter) Write(p []byte) (written int, err error) {
	defer func() {
		if err != nil && w.cancel != nil {
			w.cancel()
		}
	}()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.total+len(p) > 16*1024*1024 {
		return 0, errors.New("output exceeds 16 MiB limit")
	}
	w.total += len(p)
	w.pending = append(w.pending, p...)
	for len(w.pending) > 0 {
		n := 0
		for n < len(w.pending) && n < 8192 {
			if !utf8.FullRune(w.pending[n:]) {
				break
			}
			_, size := utf8.DecodeRune(w.pending[n:])
			n += size
		}
		if n == 0 {
			return len(p), nil
		}
		chunk := strings.ToValidUTF8(string(w.pending[:n]), "�")
		if err := w.send(protocol.Event{ID: w.id, Type: "output", Data: map[string]string{"stream": w.stream, "text": chunk}}); err != nil {
			return 0, err
		}
		w.pending = w.pending[n:]
	}
	return len(p), nil
}
func runProcess(ctx context.Context, p Provider, s protocol.Service, prompt string, write bool, send func(protocol.Event) error, id string) error {
	if !p.Available {
		return providerSetupError(s.Provider)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	args := providerSessionArgs(s.Provider, write, s.ResumeID)
	if s.Provider == "codex" && len(s.Images) > 0 {
		args = args[:len(args)-1]
		for _, path := range s.Images {
			args = append(args, "--image", path)
		}
		args = append(args, "-")
	}
	if s.Provider == "codex" && s.ResumeID == "" {
		args = args[:len(args)-1]
		model := s.Model
		if model == "" || model == "default" {
			model = "gpt-6.2-sol"
		}
		args = append(args, "--model", model)
		if s.OutputSchema != "" {
			args = append(args, "--ephemeral", "--output-schema", s.OutputSchema)
		}
		args = append(args, "-")
	}
	if s.Provider == "agy" {
		if s.Model != "" && s.Model != "default" {
			args = append(args, "--model", s.Model)
		}
		if s.OutputSchema != "" {
			args = append(args, "--json-schema", s.OutputSchema)
		}
	}
	args, cleanup, err := providerTools(s, args)
	if err != nil {
		return err
	}
	defer cleanup()
	stdinText := prompt
	if s.Provider == "agy" {
		stdinText, err = agyInputMessage(prompt)
		if err != nil {
			return err
		}
	}
	cmd := command(ctx, p.Path, args)
	cmd.Dir = s.Workspace
	if s.Provider == "agy" {
		cmd.Env = agyProcessEnv(os.Environ(), s.ToolConfig)
	}
	cmd.Stdin = strings.NewReader(stdinText)
	cmd.Stdout = &outputWriter{send: send, id: id, stream: "stdout", cancel: cancel}
	cmd.Stderr = &outputWriter{send: send, id: id, stream: "stderr", cancel: cancel}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("task stopped: %w", ctx.Err())
		}
		return err
	}
	return nil
}
