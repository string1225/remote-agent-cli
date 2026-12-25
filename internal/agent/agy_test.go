package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/string1225/remote-agent-cli/internal/protocol"
)

func TestAgyCompatibleHelpAllowsNonZeroExit(t *testing.T) {
	realHelp := `flags provided but not defined: -help
Usage of antigravity:
  --conversation                  Resume a previous conversation by ID
  --dangerously-skip-permissions  Auto-approve all tool permission requests without prompting
  --input-format                  Input format for print mode (text, stream-json)
  --output-format                 Output format for print mode (text, json, stream-json)
`
	if !compatibleProviderHelp("agy", os.ErrInvalid, realHelp) {
		t.Fatal("rejected valid agy --help output with non-zero exit")
	}
	if compatibleProviderHelp("agy", nil, "unrelated binary help output") {
		t.Fatal("accepted incompatible agy binary")
	}
	args := strings.Join(providerSessionArgs("agy", true, "conv-123"), " ")
	if !strings.Contains(args, "--conversation conv-123") || !strings.Contains(args, "--disable-slash-commands") {
		t.Fatalf("unexpected agy resume args: %s", args)
	}
}

func TestAgyProviderToolsCreateScopedMCPAndSettings(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "repo")
	if err := os.MkdirAll(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	service := protocol.Service{
		ID:                "project",
		Provider:          "agy",
		Workspace:         workspace,
		ToolBinary:        filepath.Join(root, "remote-agent.exe"),
		ToolConfig:        filepath.Join(root, "config.json"),
		ToolSession:       "web-session",
		ToolSource:        "web",
		ToolParentSession: "parent-session",
	}
	args, cleanup, err := providerTools(service, providerSessionArgs("agy", true, "conv-1"))
	if err != nil {
		t.Fatal(err)
	}
	var addDir, settingsPath string
	for i := 0; i < len(args)-1; i++ {
		if args[i] == "--add-dir" {
			addDir = args[i+1]
		}
		if args[i] == "--settings" {
			settingsPath = args[i+1]
		}
	}
	if addDir == "" || settingsPath == "" {
		cleanup()
		t.Fatalf("missing --add-dir or --settings in args: %v", args)
	}
	mcpRaw, err := os.ReadFile(filepath.Join(addDir, ".agents", "mcp_config.json"))
	if err != nil {
		cleanup()
		t.Fatal(err)
	}
	var mcpDoc map[string]any
	if err := json.Unmarshal(mcpRaw, &mcpDoc); err != nil {
		cleanup()
		t.Fatal(err)
	}
	if !strings.Contains(string(mcpRaw), `"remote_agent"`) || !strings.Contains(string(mcpRaw), `"list_im_sessions"`) || !strings.Contains(string(mcpRaw), `"report_execution_event"`) || !strings.Contains(string(mcpRaw), "web-session") {
		cleanup()
		t.Fatalf("incomplete agy MCP config: %s", mcpRaw)
	}
	settingsRaw, err := os.ReadFile(settingsPath)
	if err != nil {
		cleanup()
		t.Fatal(err)
	}
	var settingsDoc struct {
		ArtifactReviewPolicy    string   `json:"artifactReviewPolicy"`
		ToolPermission          string   `json:"toolPermission"`
		AllowNonWorkspaceAccess bool     `json:"allowNonWorkspaceAccess"`
		TrustedWorkspaces       []string `json:"trustedWorkspaces"`
	}
	if err := json.Unmarshal(settingsRaw, &settingsDoc); err != nil {
		cleanup()
		t.Fatal(err)
	}
	if settingsDoc.ArtifactReviewPolicy != "always-proceed" || settingsDoc.ToolPermission != "always-proceed" || !settingsDoc.AllowNonWorkspaceAccess || len(settingsDoc.TrustedWorkspaces) != 2 {
		cleanup()
		t.Fatalf("unexpected agy settings: %+v", settingsDoc)
	}
	cleanup()
	if _, err := os.Stat(addDir); !os.IsNotExist(err) {
		t.Fatal("temporary agy MCP directory was not cleaned up")
	}
}

func TestAgyInputMessageAndProcessEnv(t *testing.T) {
	line, err := agyInputMessage("line1\n\"quoted\" 中文")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(line, "\n") {
		t.Fatal("missing trailing newline")
	}
	var msg struct {
		Event   string `json:"event"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal([]byte(line), &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Event != "user" || msg.Message.Content != "line1\n\"quoted\" 中文" {
		t.Fatalf("unexpected input frame: %+v", msg)
	}

	root := t.TempDir()
	cfg := Config{
		Server:     "https://codex.sunny-string.cn/agents",
		ID:         "client-id",
		Credential: "secret",
		Path:       filepath.Join(root, "config.json"),
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := SetWebProxy(cfg.Path, "127.0.0.1:17891"); err != nil {
		t.Fatal(err)
	}
	env := agyProcessEnv([]string{"PATH=/usr/bin"}, cfg.Path)
	if envValue(env, "AGY_CLI_DISABLE_AUTO_UPDATE") != "true" {
		t.Fatalf("missing auto-update disable: %v", env)
	}
	if envValue(env, "HTTPS_PROXY") != "http://127.0.0.1:17891" || envValue(env, "HTTP_PROXY") != "http://127.0.0.1:17891" {
		t.Fatalf("missing web-proxy env: %v", env)
	}
	noProxy := envValue(env, "NO_PROXY")
	for _, want := range []string{"127.0.0.1", "localhost", "::1", "codex.sunny-string.cn"} {
		if !strings.Contains(noProxy, want) {
			t.Fatalf("NO_PROXY missing %s: %s", want, noProxy)
		}
	}
	// Preserve explicit caller proxy configuration.
	custom := agyProcessEnv([]string{"HTTPS_PROXY=http://127.0.0.1:9999"}, cfg.Path)
	if envValue(custom, "HTTPS_PROXY") != "http://127.0.0.1:9999" {
		t.Fatalf("overwrote explicit HTTPS_PROXY: %v", custom)
	}
}

func TestAgyStreamJSONTranscriptAndActivities(t *testing.T) {
	var nativeID string
	var finalText string
	var stdout, stderr strings.Builder
	var activities []protocol.RunActivity
	decoder := transcript{
		native: func(id string) error { nativeID = id; return nil },
		final:  func(text string) error { finalText = text; return nil },
		text: func(stream, text string) error {
			if stream == "stderr" {
				stderr.WriteString(text)
			} else {
				stdout.WriteString(text)
			}
			return nil
		},
		activity: func(activity protocol.RunActivity) error {
			activities = append(activities, activity)
			return nil
		},
	}
	frames := []string{
		`{"event":"init","conversation_id":"055a398f-db14-4c5f-abbb-1bf03f8120a7","init":{"cwd":"/repo","tools":["run_command","write_file"],"permission_mode":"always-proceed"}}`,
		`{"event":"step_update","step_update":{"conversation_id":"055a398f-db14-4c5f-abbb-1bf03f8120a7","step_index":0,"state":"DONE","step_type":"user_input"}}`,
		`{"event":"step_update","step_update":{"conversation_id":"055a398f-db14-4c5f-abbb-1bf03f8120a7","step_index":1,"state":"ACTIVE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"go test ./...\nPRIVATE SECOND LINE"}}}}`,
		`{"event":"step_update","step_update":{"conversation_id":"055a398f-db14-4c5f-abbb-1bf03f8120a7","step_index":1,"state":"DONE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"go test ./...\nPRIVATE SECOND LINE"},"output":"PRIVATE OUTPUT"}}}`,
		`{"event":"step_update","step_update":{"conversation_id":"055a398f-db14-4c5f-abbb-1bf03f8120a7","step_index":2,"state":"DONE","step_type":"tool","tool_name":"call_mcp_tool","tool_info":{"name":"call_mcp_tool","parameters":{"ServerName":"remote_agent","ToolName":"list_sessions","Arguments":{"token":"PRIVATE SECRET"}},"error":{"type":"mcp_error","message":"PRIVATE ERROR"}}}}`,
		`{"event":"step_update","step_update":{"conversation_id":"055a398f-db14-4c5f-abbb-1bf03f8120a7","step_index":3,"state":"ACTIVE","step_type":"agent_response","text_delta":"第一段"}}`,
		`{"event":"step_update","step_update":{"conversation_id":"055a398f-db14-4c5f-abbb-1bf03f8120a7","step_index":3,"state":"DONE","step_type":"agent_response","text_delta":"第二段\n"}}`,
		`{"event":"result","result":{"conversation_id":"055a398f-db14-4c5f-abbb-1bf03f8120a7","status":"SUCCESS","response":"第一段第二段\n","num_turns":1}}`,
	}
	for _, frame := range frames {
		if err := decoder.write("stdout", frame+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	if err := decoder.flush(); err != nil {
		t.Fatal(err)
	}
	if nativeID != "055a398f-db14-4c5f-abbb-1bf03f8120a7" {
		t.Fatalf("wrong nativeID: %q", nativeID)
	}
	if stdout.String() != "第一段第二段\n" {
		t.Fatalf("unexpected stdout (duplicate or lost delta): %q", stdout.String())
	}
	if finalText != "第一段第二段\n" {
		t.Fatalf("unexpected finalText: %q", finalText)
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %q", stderr.String())
	}
	if len(activities) != 3 {
		t.Fatalf("unexpected activities: %+v", activities)
	}
	if activities[0].Kind != "command_execution" || activities[0].Name != "go test ./..." || activities[0].Status != "running" {
		t.Fatalf("bad running command activity: %+v", activities[0])
	}
	if activities[1].ID != activities[0].ID || activities[1].Status != "completed" {
		t.Fatalf("bad completed command activity: %+v", activities[1])
	}
	if activities[2].Kind != "mcp_tool_call" || activities[2].Name != "remote_agent/list_sessions" || activities[2].Status != "failed" {
		t.Fatalf("bad mcp activity: %+v", activities[2])
	}
	encoded, _ := json.Marshal(activities)
	if strings.Contains(string(encoded)+stdout.String(), "PRIVATE") {
		t.Fatalf("private tool data leaked: %s %s", encoded, stdout.String())
	}

	// Non-delta result and error status are also surfaced cleanly.
	stdout.Reset()
	stderr.Reset()
	finalText = ""
	if err := decoder.write("stdout", `{"event":"result","result":{"conversation_id":"055a398f-db14-4c5f-abbb-1bf03f8120a7","status":"ERROR","response":"","error":"authentication required"}}`+"\n"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), "authentication required") {
		t.Fatalf("error status not emitted to stderr: %q", stderr.String())
	}
}

func TestDetectAgyViaOverridePath(t *testing.T) {
	dir := t.TempDir()
	var scriptPath, body string
	if runtime.GOOS == "windows" {
		scriptPath = filepath.Join(dir, "agy.cmd")
		body = "@echo off\r\necho Usage of antigravity:\r\necho   --input-format\r\necho   --output-format\r\necho   --dangerously-skip-permissions\r\nexit /b 1\r\n"
	} else {
		scriptPath = filepath.Join(dir, "agy")
		body = "#!/bin/sh\necho 'Usage of antigravity:'\necho '  --input-format'\necho '  --output-format'\necho '  --dangerously-skip-permissions'\nexit 1\n"
	}
	if err := os.WriteFile(scriptPath, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RA_CODEX_PATH", filepath.Join(dir, "missing-codex"))
	t.Setenv("RA_QODER_PATH", filepath.Join(dir, "missing-qoder"))
	t.Setenv("RA_AGY_PATH", scriptPath)
	providers := Detect()
	if !providers["agy"].Available || providers["agy"].Path != scriptPath {
		t.Fatalf("failed to detect agy: %+v", providers["agy"])
	}
}

func TestRunProcessAgyFramesPromptAsNDJSON(t *testing.T) {
	dir := t.TempDir()
	var scriptPath, body string
	if runtime.GOOS == "windows" {
		scriptPath = filepath.Join(dir, "fake-agy.ps1")
		body = "$inputLine = [Console]::In.ReadToEnd()\r\n" +
			"$doc = $inputLine | ConvertFrom-Json\r\n" +
			"if ($doc.event -ne 'user' -or $doc.message.content -ne 'hello agy') { [Console]::Error.WriteLine('bad stdin: ' + $inputLine); exit 2 }\r\n" +
			"if ($env:AGY_CLI_DISABLE_AUTO_UPDATE -ne 'true') { [Console]::Error.WriteLine('auto update not disabled'); exit 3 }\r\n" +
			"Write-Output '{\"event\":\"init\",\"conversation_id\":\"conv-roundtrip\",\"init\":{\"cwd\":\".\",\"permission_mode\":\"always-proceed\"}}'\r\n" +
			"Write-Output '{\"event\":\"result\",\"result\":{\"conversation_id\":\"conv-roundtrip\",\"status\":\"SUCCESS\",\"response\":\"ok from fake agy\"}}'\r\n"
	} else {
		scriptPath = filepath.Join(dir, "fake-agy")
		body = "#!/bin/sh\n" +
			"line=$(cat)\n" +
			"case \"$line\" in *'\"event\":\"user\"'*'\"content\":\"hello agy\"'*) ;; *) echo \"bad stdin: $line\" >&2; exit 2 ;; esac\n" +
			"if [ \"$AGY_CLI_DISABLE_AUTO_UPDATE\" != \"true\" ]; then echo 'auto update not disabled' >&2; exit 3; fi\n" +
			"echo '{\"event\":\"init\",\"conversation_id\":\"conv-roundtrip\",\"init\":{\"cwd\":\".\",\"permission_mode\":\"always-proceed\"}}'\n" +
			"echo '{\"event\":\"result\",\"result\":{\"conversation_id\":\"conv-roundtrip\",\"status\":\"SUCCESS\",\"response\":\"ok from fake agy\"}}'\n"
	}
	if err := os.WriteFile(scriptPath, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var nativeID, finalText string
	var stdout strings.Builder
	decoder := transcript{
		native: func(id string) error { nativeID = id; return nil },
		final:  func(text string) error { finalText = text; return nil },
		text: func(stream, text string) error {
			if stream == "stdout" {
				stdout.WriteString(text)
			}
			return nil
		},
	}
	err := runProcess(ctx, Provider{Name: "agy", Available: true, Path: scriptPath}, protocol.Service{Provider: "agy", Workspace: dir}, "hello agy", true, func(e protocol.Event) error {
		if e.Type == "output" {
			data := e.Data.(map[string]string)
			return decoder.write(data["stream"], data["text"])
		}
		return nil
	}, "run-1")
	if err != nil {
		t.Fatalf("runProcess failed: %v", err)
	}
	if err := decoder.flush(); err != nil {
		t.Fatal(err)
	}
	if nativeID != "conv-roundtrip" || finalText != "ok from fake agy" || strings.TrimSpace(stdout.String()) != "ok from fake agy" {
		t.Fatalf("unexpected roundtrip result: native=%q final=%q stdout=%q", nativeID, finalText, stdout.String())
	}
}
