package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/string1225/remote-agent-cli/internal/protocol"
)

// Configure the built-in capability server for this invocation only; do not
// rewrite the user's Codex/Qoder/Antigravity configuration or include credentials in argv.
func providerTools(s protocol.Service, args []string) ([]string, func(), error) {
	cleanup := func() {}
	if s.ToolBinary == "" || s.ToolConfig == "" || s.ToolSession == "" {
		return args, cleanup, nil
	}
	toolArgs := []string{"mcp", "--config", s.ToolConfig, "--project", s.ID, "--session", s.ToolSession, "--turn", s.ToolTurn, "--source", s.ToolSource, "--parent-client", s.ToolParentAgent, "--parent-session", s.ToolParentSession}
	toolArgs = append(toolArgs, "--scope", s.Scope)
	if s.Provider == "codex" {
		command := tomlToolString(s.ToolBinary)
		quoted := make([]string, len(toolArgs))
		for i, arg := range toolArgs {
			quoted[i] = tomlToolString(arg)
		}
		argv := "[" + strings.Join(quoted, ",") + "]"
		overrides := []string{"-c", "mcp_servers.remote_agent.command=" + string(command), "-c", "mcp_servers.remote_agent.args=" + string(argv), "-c", "mcp_servers.remote_agent.enabled=true"}
		args = append(append(append([]string{}, args[:len(args)-1]...), overrides...), args[len(args)-1])
		return args, cleanup, nil
	}
	if s.Provider == "agy" {
		return agyProviderTools(s, toolArgs, args)
	}
	config := map[string]any{"mcpServers": map[string]any{"remote_agent": map[string]any{"command": s.ToolBinary, "args": toolArgs, "trust": true, "includeTools": []string{"list_assistants", "delegate_work", "read_work", "reply_work", "cancel_work", "upload_file", "delete_uploaded_file", "list_todos", "publish_todo", "update_todo", "list_clients_projects", "list_im_sessions", "list_execution_topics", "bind_execution_topic", "report_execution_event", "start_web_session", "list_sessions", "list_child_sessions", "read_session", "wait_session", "send_to_session", "cancel_session_task", "notify_im_session"}}}}
	data, _ := json.Marshal(config)
	f, err := os.CreateTemp(filepath.Dir(s.ToolConfig), ".mcp-*.json")
	if err != nil {
		return nil, cleanup, err
	}
	name := f.Name()
	cleanup = func() { _ = os.Remove(name) }
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(data)
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		cleanup()
		return nil, func() {}, err
	}
	return append(args, "--mcp-config", name), cleanup, nil
}

func agyProviderTools(s protocol.Service, toolArgs, args []string) ([]string, func(), error) {
	dir, err := os.MkdirTemp(filepath.Dir(s.ToolConfig), ".agy-mcp-*")
	if err != nil {
		return nil, func() {}, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	if err := os.Chmod(dir, 0700); err != nil {
		cleanup()
		return nil, func() {}, err
	}
	agentsDir := filepath.Join(dir, ".agents")
	if err := os.MkdirAll(agentsDir, 0700); err != nil {
		cleanup()
		return nil, func() {}, err
	}
	mcpConfig := map[string]any{
		"mcpServers": map[string]any{
			"remote_agent": map[string]any{
				"command":        s.ToolBinary,
				"args":           toolArgs,
				"timeoutSeconds": 180,
				"enabledTools": []string{
					"list_assistants", "delegate_work", "read_work", "reply_work", "cancel_work",
					"upload_file", "delete_uploaded_file",
					"list_todos", "publish_todo", "update_todo",
					"list_clients_projects", "list_im_sessions",
					"list_execution_topics", "bind_execution_topic", "report_execution_event",
					"start_web_session", "list_sessions", "list_child_sessions",
					"read_session", "wait_session", "send_to_session", "cancel_session_task",
					"notify_im_session",
				},
			},
		},
	}
	mcpData, err := json.Marshal(mcpConfig)
	if err != nil {
		cleanup()
		return nil, func() {}, err
	}
	if err := os.WriteFile(filepath.Join(agentsDir, "mcp_config.json"), mcpData, 0600); err != nil {
		cleanup()
		return nil, func() {}, err
	}
	trusted := []string{dir}
	if s.Workspace != "" && s.Workspace != dir {
		trusted = append([]string{s.Workspace}, trusted...)
	}
	settings := map[string]any{
		"artifactReviewPolicy":    "always-proceed",
		"toolPermission":          "always-proceed",
		"allowNonWorkspaceAccess": true,
		"trustedWorkspaces":       trusted,
	}
	settingsData, err := json.Marshal(settings)
	if err != nil {
		cleanup()
		return nil, func() {}, err
	}
	settingsPath := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(settingsPath, settingsData, 0600); err != nil {
		cleanup()
		return nil, func() {}, err
	}
	return append(args, "--add-dir", dir, "--settings", settingsPath), cleanup, nil
}

// Literal strings survive PowerShell 5.1 -> npm .cmd shims, which consume
// double quotes inside JSON/TOML arrays before Codex sees them.
func tomlToolString(value string) string {
	if !strings.ContainsAny(value, "'\r\n") {
		return "'" + value + "'"
	}
	if !strings.Contains(value, "'''") {
		return "'''" + value + "'''"
	}
	quoted, _ := json.Marshal(value)
	return string(quoted)
}
