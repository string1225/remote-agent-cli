package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/string1225/remote-agent-cli/internal/access"
	"github.com/string1225/remote-agent-cli/internal/gitauth"
	"github.com/string1225/remote-agent-cli/internal/protocol"
)

// Credential operations are never converted to tasks or model prompts.
func (a *Agent) accessManager(ctx context.Context) (*access.Manager, error) {
	if a.Config.Path == "" {
		return nil, errors.New("客户端配置路径未设置")
	}
	a.accessOnce.Do(func() {
		root := filepath.Join(filepath.Dir(a.Config.Path), "access")
		a.access, a.accessErr = access.New(ctx, root)
		if a.accessErr == nil {
			a.access.SetGitEnvironment(func(ctx context.Context) ([]string, error) {
				env := os.Environ()
				address, err := WebProxyAddress(a.Config.Path)
				if err != nil {
					return nil, err
				}
				if address != "" {
					if err = CheckWebProxy(ctx, a.Config, address); err != nil {
						return nil, err
					}
					env = append(env, "HTTP_PROXY=http://"+address, "HTTPS_PROXY=http://"+address)
				}
				return env, nil
			})
		}
	})
	return a.access, a.accessErr
}

func (a *Agent) setGitHubTaskEnvironment() func() {
	if a.access == nil {
		return func() {}
	}
	gh := gitauth.GH{Root: filepath.Join(filepath.Dir(a.Config.Path), "access")}
	parameters := os.Getenv("GIT_CONFIG_PARAMETERS")
	if runtime.GOOS == "windows" && os.Getenv("GCM_CREDENTIAL_STORE") == "dpapi" {
		parameters += " 'credential.https://github.com.helper='" + gh.HelperParameter() + " 'credential.https://github.com.helper=manager'"
	} else {
		parameters += gh.HelperParameter()
	}
	restore := []func(){}
	for key, value := range map[string]string{"GH_CONFIG_DIR": gh.Config(), "REMOTE_AGENT_GH_PATH": gh.Executable(), "GIT_CONFIG_PARAMETERS": strings.TrimSpace(parameters)} {
		old, exists := os.LookupEnv(key)
		if os.Setenv(key, value) == nil {
			restore = append(restore, func() {
				if exists {
					_ = os.Setenv(key, old)
				} else {
					_ = os.Unsetenv(key)
				}
			})
		}
	}
	return func() {
		for _, undo := range restore {
			undo()
		}
	}
}
func (a *Agent) handleAccess(p *peer, req protocol.Request, send func(protocol.Event) error) {
	if p.accountTools {
		_ = send(protocol.Event{ID: req.ID, Type: "error", Error: "凭据管理仅供客户端属主操作"})
		return
	}
	result, err := a.credentialManage(p.ctx, req.Body)
	if err != nil {
		_ = send(protocol.Event{ID: req.ID, Type: "error", Error: err.Error()})
		return
	}
	_ = send(protocol.Event{ID: req.ID, Type: "result", Data: result})
}
func (a *Agent) credentialManage(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := a.beginOperation(); err != nil {
		return nil, err
	}
	defer a.endOperation()
	manager, err := a.accessManager(context.Background())
	if err != nil {
		return nil, err
	}
	return manager.Call(ctx, raw)
}
func CredentialCall(ctx context.Context, config string, r access.Request) (json.RawMessage, error) {
	raw, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	var output bytes.Buffer
	err = GitAuthorization(ctx, config, gitauth.Request{Version: gitauth.Version, Action: "manage", Body: raw}, &output)
	if err != nil {
		return nil, err
	}
	if !json.Valid(output.Bytes()) {
		return nil, errors.New("客户端返回了无效的凭据管理结果")
	}
	return output.Bytes(), nil
}
