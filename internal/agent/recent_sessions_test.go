package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/string1225/remote-agent-cli/internal/protocol"
	bolt "go.etcd.io/bbolt"
)

func TestRecentSessionsByAssistantReply(t *testing.T) {
	history := historyStore{filepath.Join(t.TempDir(), "history.db")}
	create := func(project, title string, archived, deleted int64, entries ...protocol.ChatEntry) string {
		t.Helper()
		session, err := history.create(protocol.Service{ID: project}, title)
		if err != nil {
			t.Fatal(err)
		}
		if err := history.transact(true, func(tx *bolt.Tx) error {
			bucket := tx.Bucket([]byte("entries")).Bucket([]byte(session.ID))
			for index, entry := range entries {
				encoded, err := json.Marshal(entry)
				if err != nil {
					return err
				}
				if err := bucket.Put([]byte{byte(index + 1)}, encoded); err != nil {
					return err
				}
			}
			session.UpdatedAt = 10000
			session.ArchivedAt, session.DeletedAt = archived, deleted
			return saveSession(tx, session)
		}); err != nil {
			t.Fatal(err)
		}
		return session.ID
	}
	assistant := func(at int64, text string) protocol.ChatEntry {
		return protocol.ChatEntry{CreatedAt: at, Role: "assistant", Text: text}
	}
	user := protocol.ChatEntry{CreatedAt: 900, Role: "user", Text: "new prompt"}
	older := create("project-a", "Renamed today", 0, 0, assistant(100, "previous reply"), user)
	newer := create("project-b", "Newest", 0, 0, assistant(150, "old chunk"), assistant(200, "paragraph\n  "+strings.Repeat("字", 150)), assistant(210, "\n"), protocol.ChatEntry{CreatedAt: 220, Role: "system", Text: "tool"})
	create("project-a", "User only", 0, 0, user)
	create("project-a", "Archived", 1, 0, assistant(950, "must not show"))
	create("project-a", "Deleted", 0, 1, assistant(950, "must not show"))
	create("excluded-project", "Hidden", 0, 0, assistant(950, "must not show"))
	projects := map[string]bool{"project-a": true, "project-b": true}
	overview, err := history.recentSessions(context.Background(), projects)
	rows := overview.Sessions
	if err != nil || len(rows) != 2 || rows[0].SessionID != newer || rows[0].ReplyAt != 200 || rows[1].SessionID != older || rows[1].ReplyAt != 100 {
		t.Fatalf("unexpected recent sessions: %+v, %v", rows, err)
	}
	if len([]rune(rows[0].Preview)) != 120 || !strings.HasPrefix(rows[0].Preview, "paragraph 字") || !strings.HasSuffix(rows[0].Preview, "…") {
		t.Fatal("unexpected reply preview", rows[0].Preview)
	}
	for index := range protocol.RecentSessionLimit + 3 {
		create("project-a", "More", 0, 0, assistant(int64(1000+index), "reply"))
	}
	if err := history.transact(true, func(tx *bolt.Tx) error {
		session, err := sessionFrom(tx, older)
		if err != nil {
			return err
		}
		session.LastCompletionAt = 900
		return saveSession(tx, session)
	}); err != nil {
		t.Fatal(err)
	}
	overview, err = history.recentSessions(context.Background(), projects)
	rows = overview.Sessions
	if err != nil || len(rows) != protocol.RecentSessionLimit || rows[0].ReplyAt != 1032 || rows[len(rows)-1].ReplyAt != 1003 {
		t.Fatalf("unexpected bounded results: %+v, %v", rows, err)
	}
	if !overview.HasUnread || !slices.Equal(overview.UnreadProjects, []string{"project-a"}) {
		t.Fatalf("unread project outside the recent results was not reported: %+v", overview.UnreadProjects)
	}
	if _, err := history.markCompletionRead("project-a", older, 900); err != nil {
		t.Fatal(err)
	}
	overview, err = history.recentSessions(context.Background(), projects)
	if err != nil || overview.HasUnread || overview.UnreadProjects == nil || len(overview.UnreadProjects) != 0 {
		t.Fatalf("expected an explicit empty unread snapshot: %+v, %v", overview.UnreadProjects, err)
	}
}
