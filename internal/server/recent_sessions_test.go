package server_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/string1225/remote-agent-cli/internal/protocol"
)

func TestRecentSessionsAcrossClientsAndAccounts(t *testing.T) {
	f := setupAt(t, "/agents")
	owner, stranger := f.user("owner"), f.user("stranger")
	first, _, firstSocket, _ := f.connectedDevice(owner)
	second, _, secondSocket, _ := f.connectedDevice(owner)
	offline, token := f.enroll(owner, "linux")
	f.request(&http.Client{}, "POST", "/api/enroll", map[string]string{"token": token, "os": "linux", "arch": "amd64"}, 200)
	other, _, _, _ := f.connectedDevice(stranger)
	for _, id := range []string{first.ID, second.ID, other.ID} {
		if err := f.db.Heartbeat(id, protocol.Signal{Services: []protocol.Service{{ID: "project-a"}, {ID: "project-b"}, {ID: "archive"}}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.db.SetProjectArchived(first.UserID, first.ID, "archive", true); err != nil {
		t.Fatal(err)
	}
	path := "/api/recent-sessions"
	f.request(&http.Client{}, "GET", path, nil, 401)
	done := make(chan struct{}, 2)
	respond := func(socket *websocket.Conn, excluded []string, payload any) {
		defer func() { done <- struct{}{} }()
		socket.SetReadDeadline(time.Now().Add(5 * time.Second))
		var open, request protocol.Signal
		if err := socket.ReadJSON(&open); err != nil || open.Type != "open" || !open.AccountTools {
			t.Errorf("expected account relay: %+v, %v", open, err)
			return
		}
		if err := socket.WriteJSON(protocol.Signal{Type: "ready", PeerID: open.PeerID, Transport: protocol.RelayTransport}); err != nil {
			t.Error(err)
			return
		}
		if err := socket.ReadJSON(&request); err != nil || request.Request == nil || request.Request.Type != "sessions.recent" || !request.Request.IncludeUnread {
			t.Errorf("expected recent sessions request: %+v, %v", request, err)
			return
		}
		var actual []string
		if json.Unmarshal(request.Request.Body, &actual) != nil || !slices.Equal(actual, excluded) {
			t.Errorf("wrong excluded projects: %v, want %v", actual, excluded)
		}
		if err := socket.WriteJSON(protocol.Signal{Type: "event", PeerID: open.PeerID, Event: &protocol.Event{ID: request.Request.ID, Type: "result", Data: payload}}); err != nil {
			t.Error(err)
		}
	}
	go respond(firstSocket, []string{"archive"}, []protocol.RecentSession{
		{ProjectID: "project-a", SessionID: "first", ReplyAt: 10},
		{ProjectID: "project-b", SessionID: "another-project", ReplyAt: 20},
		{ProjectID: "archive", SessionID: "archived", ReplyAt: 999},
	})
	go respond(secondSocket, nil, protocol.RecentSessionsOverview{HasUnread: true, UnreadProjects: []string{"project-b", "project-a", "nonexistent", "project-a"}, Sessions: []protocol.RecentSession{
		{ClientID: other.ID, ProjectID: "project-a", SessionID: "freshest", ReplyAt: 30, UnreadCompletionAt: 40},
		{ProjectID: "nonexistent", SessionID: "unregistered", ReplyAt: 999},
	}})
	response := f.request(owner, "GET", path, nil, 200)
	<-done
	<-done
	var out struct {
		Sessions       []protocol.RecentSession `json:"sessions"`
		Synced         []string                 `json:"synced"`
		Missing        []string                 `json:"missing"`
		UnreadClients  []string                 `json:"unreadClients"`
		UnreadProjects map[string][]string      `json:"unreadProjects"`
	}
	if json.Unmarshal(response, &out) != nil || len(out.Sessions) != 3 || len(out.Synced) != 2 || !reflect.DeepEqual(out.Missing, []string{offline.ID}) || !slices.Equal(out.UnreadClients, []string{second.ID}) || out.Sessions[0].UnreadCompletionAt != 40 {
		t.Fatalf("unexpected sync result: %s", response)
	}
	if !reflect.DeepEqual(out.UnreadProjects, map[string][]string{first.ID: {}, second.ID: {"project-a", "project-b"}}) {
		t.Fatalf("unexpected unread project scope: %s", response)
	}
	for index, want := range []struct{ client, session string }{{second.ID, "freshest"}, {first.ID, "another-project"}, {first.ID, "first"}} {
		if row := out.Sessions[index]; row.SessionID != want.session || row.ClientID != want.client {
			t.Fatalf("wrong session order or client: %+v", out.Sessions)
		}
	}
}

func TestRecentSessionsFallsBackToLegacyClientHistory(t *testing.T) {
	f := setupAt(t, "/agents")
	owner := f.user("owner")
	client, _, socket, _ := f.connectedDevice(owner)
	if err := f.db.Heartbeat(client.ID, protocol.Signal{Services: []protocol.Service{{ID: "project"}, {ID: "archived"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.SetProjectArchived(client.UserID, client.ID, "archived", true); err != nil {
		t.Fatal(err)
	}
	answered := protocol.Conversation{ID: "answered", ServiceID: "project", Title: "Answered", UpdatedAt: 20, LastCompletionAt: 25}
	pending := protocol.Conversation{ID: "pending", ServiceID: "project", UpdatedAt: 30}
	type relayStep struct {
		kind, project, session string
		cursor                 uint64
		data                   any
	}
	steps := []relayStep{
		{kind: "sessions.recent"},
		{kind: "sessions.list", project: "project", data: protocol.ConversationPage{Sessions: []protocol.Conversation{answered, pending}}},
		{kind: "sessions.get", project: "project", session: "pending", data: protocol.HistoryPage{Session: pending, Entries: []protocol.ChatEntry{{Seq: 1, Role: "user", Text: "No reply yet", CreatedAt: 30}}}},
		{kind: "sessions.get", project: "project", session: "answered", data: protocol.HistoryPage{Session: answered, Entries: []protocol.ChatEntry{{Seq: 1, Role: "assistant", Text: "Older reply", CreatedAt: 10}}, NextCursor: 1, HistoryEnd: 3}},
		{kind: "sessions.get", project: "project", session: "answered", cursor: 1, data: protocol.HistoryPage{Session: answered, Entries: []protocol.ChatEntry{{Seq: 2, Role: "assistant", Text: "Latest   reply", CreatedAt: 20}}}},
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = socket.SetReadDeadline(time.Now().Add(5 * time.Second))
		for _, step := range steps {
			var open, message protocol.Signal
			for {
				if err := socket.ReadJSON(&open); err != nil {
					t.Error(err)
					return
				}
				if open.Type != "close" {
					break
				}
			}
			if open.Type != "open" || open.AccountTools != (step.kind == "sessions.recent") {
				t.Errorf("unexpected peer: %+v", open)
				return
			}
			if err := socket.WriteJSON(protocol.Signal{Type: "ready", PeerID: open.PeerID, Transport: protocol.RelayTransport}); err != nil {
				t.Error(err)
				return
			}
			if err := socket.ReadJSON(&message); err != nil || message.Request == nil {
				t.Errorf("expected request: %+v, %v", message, err)
				return
			}
			req := message.Request
			if req.Type != step.kind || req.ServiceID != step.project || req.SessionID != step.session || req.Cursor != step.cursor || (step.cursor > 0 && req.Before != 3) {
				t.Errorf("unexpected request: %+v", req)
				return
			}
			event := protocol.Event{ID: req.ID, Type: "result", Data: step.data}
			if step.data == nil {
				event.Type, event.Error = "error", "unknown request type"
			}
			if err := socket.WriteJSON(protocol.Signal{Type: "event", PeerID: open.PeerID, Event: &event}); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	response := f.request(owner, "GET", "/api/recent-sessions", nil, 200)
	<-done
	var result struct {
		Sessions       []protocol.RecentSession `json:"sessions"`
		Synced         []string                 `json:"synced"`
		Missing        []string                 `json:"missing"`
		UnreadProjects map[string][]string      `json:"unreadProjects"`
	}
	want := protocol.RecentSession{ClientID: client.ID, ProjectID: "project", SessionID: "answered", Title: "Answered", ReplyAt: 20, Preview: "Latest reply", UnreadCompletionAt: 25}
	if json.Unmarshal(response, &result) != nil || !slices.Equal(result.Sessions, []protocol.RecentSession{want}) || !slices.Equal(result.Synced, []string{client.ID}) || len(result.Missing) != 0 || !slices.Equal(result.UnreadProjects[client.ID], []string{"project"}) {
		t.Fatalf("unexpected legacy recent sessions: %s", response)
	}
}
