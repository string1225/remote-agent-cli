package server_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/string1225/remote-agent-cli/internal/agent"
	"github.com/string1225/remote-agent-cli/internal/protocol"
)

func TestTodoCallbackResolvesForSourceAndSurvivesMigration(t *testing.T) {
	f := setupAt(t, "")
	owner := f.user("callback")
	host, _, _, _ := todoTestDevice(t, f, owner)
	source, cfg, _, _ := todoTestDevice(t, f, owner)
	f.request(owner, "PUT", "/api/default-host", map[string]string{"agentId": host.ID}, 200)
	command := protocol.TodoCommand{Operation: "callback.create", RequestID: "registration", Title: "是否批准？", ClientID: host.ID, Options: []protocol.TodoOption{{Label: "批准"}}}
	f.request(owner, "POST", "/api/todos", command, 400)
	call := func(command protocol.TodoCommand) protocol.Todo {
		t.Helper()
		data, err := agent.ClientAPI(context.Background(), cfg, "POST", "/api/agent/todos", command)
		var row protocol.Todo
		if err != nil || json.Unmarshal(data, &row) != nil {
			t.Fatalf("device call: %v %s", err, data)
		}
		return row
	}
	row := call(command)
	if !row.Callback || row.ClientID != source.ID || row.SessionID != "" || len(row.Options) != 1 || row.Resolution != nil || call(command).ID != row.ID {
		t.Fatalf("incorrect registration: %+v", row)
	}
	complete := protocol.TodoCommand{Operation: "complete", ID: row.ID, Version: row.Version, Resolution: &protocol.TodoResolution{Option: "不存在"}}
	f.request(owner, "POST", "/api/todos", complete, 409)
	complete.Resolution = &protocol.TodoResolution{Option: "批准", Feedback: "请通知应用，而非原会话"}
	f.request(owner, "POST", "/api/todos", complete, 200)
	f.request(owner, "POST", "/api/todos", complete, 409)
	target, _, _, _ := todoTestDevice(t, f, owner)
	f.request(owner, "PUT", "/api/default-host", map[string]string{"agentId": target.ID}, 200)
	resolved := call(protocol.TodoCommand{Operation: "get", ID: row.ID})
	if resolved.Status != "completed" || resolved.Reply != nil || resolved.Resolution == nil || *resolved.Resolution != *complete.Resolution || resolved.ClientID != source.ID {
		t.Fatalf("lost callback result: %+v", resolved)
	}
	f.request(owner, "POST", "/api/todos", protocol.TodoCommand{Operation: "reopen", ID: resolved.ID, Version: resolved.Version}, 409)
}
