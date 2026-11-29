package gitauth

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var (
	ErrGHMissing     = errors.New("客户端没有可用的 GitHub CLI，请先安装")
	ErrGHInstall     = errors.New("GitHub CLI 安装失败，请检查客户端访问 GitHub 的网络和工具目录后重试")
	ErrGHUnsupported = errors.New("此客户端架构不支持自动安装，请手动安装 GitHub CLI")
)

type GH struct {
	Root string
	Env  []string
}

func (g GH) Config() string { return filepath.Join(g.Root, "gh-config") }

func (g GH) Executable() string {
	name := "gh"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(g.Root, "gh-cli", name)
}

func (g GH) environment() []string {
	base := g.Env
	if base == nil {
		base = os.Environ()
	}
	var env []string
	for _, entry := range base {
		key, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(key) {
		case "GH_CONFIG_DIR", "GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN", "GH_HOST", "GH_DEBUG", "DEBUG", "GH_PROMPT_DISABLED", "GH_TELEMETRY_DISABLED", "GH_FORCE_TTY", "CLICOLOR_FORCE", "NO_COLOR":
			continue
		}
		env = append(env, entry)
	}
	return append(env, "GH_CONFIG_DIR="+g.Config(), "GH_PROMPT_DISABLED=1", "GH_TELEMETRY_DISABLED=1", "NO_COLOR=1")
}

func (g GH) usable(ctx context.Context, path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := newCommand(ctx, path, "auth", "status", "--help")
	cmd.Env = g.environment()
	out, err := cmd.Output()
	return err == nil && strings.Contains(string(out), "--json")
}

func (g GH) Find(ctx context.Context) (string, error) {
	if g.usable(ctx, g.Executable()) {
		return g.Executable(), nil
	}
	if path, err := exec.LookPath("gh"); err == nil && g.usable(ctx, path) {
		return path, nil
	}
	return "", ErrGHMissing
}

func (g GH) Run(ctx context.Context, r Request, output io.Writer) error {
	if err := r.Validate(); err != nil {
		return err
	}
	var args []string
	switch r.Action {
	case "login":
		args = []string{"login", "--hostname", "github.com", "--git-protocol", "https", "--web"}
	case "status":
		args = []string{"status", "--hostname", "github.com", "--json", "hosts", "--jq", `.hosts["github.com"][]? | select(.state == "success") | .login`}
	case "logout":
		args = []string{"logout", "--hostname", "github.com", "--user", r.Username}
	default:
		return errors.New("unsupported GitHub CLI operation")
	}
	path, err := g.Find(ctx)
	if err != nil {
		return err
	}
	cmd := newCommand(ctx, path, append([]string{"auth"}, args...)...)
	cmd.Env, cmd.Dir, cmd.Stdout = g.environment(), g.Root, output
	if r.Action == "login" {
		cmd.Stderr = output
	}
	return cmd.Run()
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func (g GH) HelperParameter() string {
	path := shellQuote(filepath.ToSlash(g.Executable()))
	config := shellQuote(filepath.ToSlash(g.Config()))
	helper := `!f() { unset GH_TOKEN GITHUB_TOKEN GH_ENTERPRISE_TOKEN GITHUB_ENTERPRISE_TOKEN GH_DEBUG DEBUG; export GH_CONFIG_DIR=` + config + `; if [ -x ` + path + ` ]; then ` + path + ` auth git-credential "$@"; elif command -v gh >/dev/null 2>&1; then gh auth git-credential "$@"; fi; }; f`
	return " " + shellQuote("credential.https://github.com.helper="+helper)
}
