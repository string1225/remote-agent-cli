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
	go respond(secondSocket, nil, protocol.RecentSessionsOverview{HasUnread: true, Sessions: []protocol.RecentSession{
		{ClientID: other.ID, ProjectID: "project-a", SessionID: "freshest", ReplyAt: 30, UnreadCompletionAt: 40},
		{ProjectID: "nonexistent", SessionID: "unregistered", ReplyAt: 999},
	}})
	response := f.request(owner, "GET", path, nil, 200)
	<-done
	<-done
	var out struct {
		Sessions      []protocol.RecentSession `json:"sessions"`
		Synced        []string                 `json:"synced"`
		Missing       []string                 `json:"missing"`
		UnreadClients []string                 `json:"unreadClients"`
	}
	if json.Unmarshal(response, &out) != nil || len(out.Sessions) != 3 || len(out.Synced) != 2 || !reflect.DeepEqual(out.Missing, []string{offline.ID}) || !slices.Equal(out.UnreadClients, []string{second.ID}) || out.Sessions[0].UnreadCompletionAt != 40 {
		t.Fatalf("unexpected sync result: %s", response)
	}
	for index, want := range []struct{ client, session string }{{second.ID, "freshest"}, {first.ID, "another-project"}, {first.ID, "first"}} {
		if row := out.Sessions[index]; row.SessionID != want.session || row.ClientID != want.client {
			t.Fatalf("wrong session order or client: %+v", out.Sessions)
		}
	}
}
