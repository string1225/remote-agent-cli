package server

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/string1225/remote-agent-cli/internal/protocol"
	"github.com/string1225/remote-agent-cli/internal/store"
)

type recentSessionsResult struct {
	Sessions      []protocol.RecentSession `json:"sessions"`
	Synced        []string                 `json:"synced"`
	Missing       []string                 `json:"missing"`
	UnreadClients []string                 `json:"unreadClients"`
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
	result := recentSessionsResult{Sessions: []protocol.RecentSession{}, Synced: []string{}, Missing: []string{}, UnreadClients: []string{}}
	for index, client := range clients {
		if results[index].Sessions != nil {
			result.Synced = append(result.Synced, client.ID)
			result.Sessions = append(result.Sessions, results[index].Sessions...)
			if results[index].HasUnread {
				result.UnreadClients = append(result.UnreadClients, client.ID)
			}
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
	if err != nil {
		return result
	}
	if json.Unmarshal(raw, &result) != nil {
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
	for _, row := range rows {
		if projects[row.ProjectID] && row.ReplyAt > 0 && row.SessionID != "" && !seen[row.SessionID] {
			seen[row.SessionID] = true
			row.ClientID = client.ID
			filtered = append(filtered, row)
		}
	}
	result.Sessions = filtered
	return result
}
