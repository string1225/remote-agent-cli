package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/string1225/remote-agent-cli/internal/protocol"
	bolt "go.etcd.io/bbolt"
)

func TestTaskAcceptanceRollsBackIdentityPromptReceiptAndQueueTogether(t *testing.T) {
	a, project := concurrencyFixture(t)
	h := a.historyStore()
	previous, err := h.create(project, "original")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.rememberTask("duplicate", protocol.TaskStarted{Session: previous, TaskID: "previous"}); err != nil {
		t.Fatal(err)
	}
	task := queuedTask{newSession: true, requestKey: "duplicate", recorded: true, start: protocol.TaskStart{ServiceID: project.ID, Prompt: "new prompt", Source: "web"}, result: protocol.TaskStarted{TaskID: "new-task", Session: protocol.Conversation{ID: "new-session", ServiceID: project.ID, Provider: project.Provider, Title: "New", TaskID: "new-task", TaskStatus: "queued"}}}
	if err := a.persistQueuedTask(task); err == nil {
		t.Fatal("duplicate receipt accepted")
	}
	if _, err := h.get("new-session"); err == nil {
		t.Fatal("failed acceptance left a session")
	}
	if _, found, err := h.queueRecord("new-task"); err != nil || found {
		t.Fatal(found, err)
	}
	task.requestKey = "unique"
	if err := a.persistQueuedTask(task); err != nil {
		t.Fatal(err)
	}
	accepted, found, err := h.acceptedTask("unique")
	if err != nil || !found || accepted.TaskID != "new-task" {
		t.Fatal(accepted, found, err)
	}
	page, err := h.read("new-session", 0)
	if err != nil || len(page.Entries) != 1 || page.Entries[0].Text != "new prompt" {
		t.Fatal(page, err)
	}
	if err := h.markTaskRunning(task); err != nil {
		t.Fatal(err)
	}
	running, _ := h.get("new-session")
	if running.TaskStartedAt == 0 || running.TaskAcceptedAt == 0 || running.TaskCompletedAt != 0 {
		t.Fatal(running)
	}
	if err := h.finishQueuedTask(task, "failed", errors.New("simulated failure")); err != nil {
		t.Fatal(err)
	}
	err = h.transact(false, func(tx *bolt.Tx) error {
		session, err := sessionFrom(tx, "new-session")
		if err != nil {
			return err
		}
		row, found, err := queueRecordFrom(tx, "new-task")
		if err != nil {
			return err
		}
		if !found || row.Status != "failed" || session.TaskStatus != "failed" || session.TaskError != "simulated failure" || session.TaskCompletedAt < session.TaskStartedAt {
			t.Fatal(row, session)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestFullQueueRejectsBeforeCreatingDurableTask(t *testing.T) {
	a, project := concurrencyFixture(t)
	if _, err := a.historyStore().create(project, "existing"); err != nil {
		t.Fatal(err)
	}
	a.tasks = make(chan queuedTask, 1)
	a.tasks <- queuedTask{}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	task := queuedTask{ctx: ctx, cancel: cancel, newSession: true, requestKey: "full", start: protocol.TaskStart{ServiceID: project.ID, Prompt: "retain"}, result: protocol.TaskStarted{TaskID: "full-task", Session: protocol.Conversation{ID: "full-session", ServiceID: project.ID}}}
	if a.enqueueTask(task) {
		t.Fatal("full queue accepted task")
	}
	if _, err := a.historyStore().get("full-session"); err == nil {
		t.Fatal("rejected task left a session")
	}
	if _, found, err := a.historyStore().acceptedTask("full"); err != nil || found {
		t.Fatal(found, err)
	}
}

func TestCompletionReadWatermark(t *testing.T) {
	a, project := concurrencyFixture(t)
	history := a.historyStore()
	task := queuedTask{newSession: true, start: protocol.TaskStart{ServiceID: project.ID, Prompt: "prompt"}, result: protocol.TaskStarted{TaskID: "task-first", Session: protocol.Conversation{ID: "session", ServiceID: project.ID}}}
	finish := func(status string) protocol.Conversation {
		t.Helper()
		if err := a.persistQueuedTask(task); err != nil {
			t.Fatal(err)
		}
		if err := history.markTaskRunning(task); err != nil {
			t.Fatal(err)
		}
		if err := history.finishQueuedTask(task, status, nil); err != nil {
			t.Fatal(err)
		}
		session, err := history.get(task.result.Session.ID)
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	first := finish("done")
	if first.LastCompletionAt <= 0 || first.ReadCompletionAt != 0 {
		t.Fatal(first)
	}
	projects := map[string]bool{project.ID: true}
	overview, err := history.recentSessions(context.Background(), projects)
	if err != nil || !overview.HasUnread || len(overview.Sessions) != 0 {
		t.Fatal("a completion without reply still badges the device", overview, err)
	}
	if _, err := history.append(first.ID, protocol.ChatEntry{Role: "assistant", Text: "reply"}); err != nil {
		t.Fatal(err)
	}
	task.newSession, task.result.TaskID = false, "task-second"
	second := finish("failed")
	if second.LastCompletionAt <= first.LastCompletionAt {
		t.Fatal("subsequent completion was not versioned", second)
	}
	if _, err := history.markCompletionRead("wrong-project", second.ID, second.LastCompletionAt); err == nil {
		t.Fatal("wrong project accepted")
	}
	if _, err := history.markCompletionRead(project.ID, second.ID, second.LastCompletionAt+1); err == nil {
		t.Fatal("unseen future completion accepted")
	}
	if at, err := history.markCompletionRead(project.ID, first.ID, first.LastCompletionAt); err != nil || at != first.LastCompletionAt {
		t.Fatal(at, err)
	}
	overview, err = history.recentSessions(context.Background(), projects)
	if err != nil || !overview.HasUnread || len(overview.Sessions) != 1 || overview.Sessions[0].UnreadCompletionAt != second.LastCompletionAt {
		t.Fatal("reading an old completion cleared the new one", overview, err)
	}
	if _, err := history.markCompletionRead(project.ID, second.ID, second.LastCompletionAt); err != nil {
		t.Fatal(err)
	}
	task.result.TaskID = "task-cancelled"
	cancelled := finish("cancelled")
	if cancelled.LastCompletionAt != second.LastCompletionAt || cancelled.ReadCompletionAt != second.LastCompletionAt {
		t.Fatal("cancellation resurrected a previously read completion", cancelled)
	}
	overview, err = history.recentSessions(context.Background(), projects)
	if err != nil || overview.HasUnread || overview.Sessions[0].UnreadCompletionAt != 0 {
		t.Fatal("completion still unread after reopening history", overview, err)
	}
}
