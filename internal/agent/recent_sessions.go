package agent

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/string1225/remote-agent-cli/internal/protocol"
	bolt "go.etcd.io/bbolt"
)

func recentText(text string, limit int) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit-1]) + "…"
}

func (h historyStore) recentSessions(ctx context.Context, projects map[string]bool) (protocol.RecentSessionsOverview, error) {
	rows := make([]protocol.RecentSession, 0, protocol.RecentSessionLimit)
	unreadProjects := make(map[string]bool)
	err := h.transact(false, func(tx *bolt.Tx) error {
		entries := tx.Bucket([]byte("entries"))
		return tx.Bucket([]byte("sessions")).ForEach(func(id, raw []byte) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			var session protocol.Conversation
			if err := json.Unmarshal(raw, &session); err != nil {
				return err
			}
			if !projects[session.ServiceID] || session.ArchivedAt != 0 || session.DeletedAt != 0 {
				return nil
			}
			var unreadAt int64
			if session.LastCompletionAt > session.ReadCompletionAt {
				unreadAt = session.LastCompletionAt
				unreadProjects[session.ServiceID] = true
			}
			bucket := entries.Bucket(id)
			if bucket == nil {
				return nil
			}
			cursor := bucket.Cursor()
			for key, data := cursor.Last(); key != nil; key, data = cursor.Prev() {
				if err := ctx.Err(); err != nil {
					return err
				}
				var entry protocol.ChatEntry
				if err := json.Unmarshal(data, &entry); err != nil {
					return err
				}
				if entry.Role != "assistant" || entry.CreatedAt <= 0 || strings.TrimSpace(entry.Text) == "" {
					continue
				}
				row := protocol.RecentSession{ProjectID: session.ServiceID, SessionID: session.ID, Title: recentText(session.Title, 80), ReplyAt: entry.CreatedAt, Preview: recentText(entry.Text, 120), UnreadCompletionAt: unreadAt}
				index := sort.Search(len(rows), func(index int) bool { return row.NewerThan(rows[index]) })
				if index < protocol.RecentSessionLimit {
					if len(rows) < protocol.RecentSessionLimit {
						rows = append(rows, protocol.RecentSession{})
					}
					copy(rows[index+1:], rows[index:])
					rows[index] = row
				}
				break
			}
			return nil
		})
	})
	projectIDs := make([]string, 0, len(unreadProjects))
	for id := range unreadProjects {
		projectIDs = append(projectIDs, id)
	}
	sort.Strings(projectIDs)
	return protocol.RecentSessionsOverview{Sessions: rows, HasUnread: len(projectIDs) > 0, UnreadProjects: projectIDs}, err
}
