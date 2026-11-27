package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/string1225/remote-agent-cli/internal/protocol"
)

func TestTodoCallbackHelper(t *testing.T) {
	if os.Args[len(os.Args)-1] != "todo-helper" {
		return
	}
	if _, err := io.Copy(os.Stdout, os.Stdin); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestTodoCallbackRegistrationAndJSONInput(t *testing.T) {
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "registration.json")
	registration := todoCallback{Dir: dir, Argv: []string{program, "-test.run=^TestTodoCallbackHelper$", "--", "todo-helper"}, Publish: protocol.TodoCommand{Operation: "callback.create", RequestID: "test"}}
	if err := writeTodoCallback(path, registration); err != nil {
		t.Fatal(err)
	}
	if err := writeTodoCallback(path, registration); err == nil {
		t.Fatal("registration was overwritten")
	}
	registration, err = readTodoCallback(path)
	if err != nil {
		t.Fatal(err)
	}
	row := protocol.Todo{ID: "t1", Resolution: &protocol.TodoResolution{Option: "批准", Feedback: "& echo text; $(echo literal)\n人工反馈"}}
	var output bytes.Buffer
	if err := executeTodoCallback(context.Background(), registration, path+".started", row, &output); err != nil {
		t.Fatal(err)
	}
	var payload struct {
		TodoID string `json:"todoId"`
		protocol.TodoResolution
	}
	if err := json.Unmarshal(output.Bytes(), &payload); err != nil || payload.TodoID != row.ID || payload.TodoResolution != *row.Resolution {
		t.Fatalf("callback input changed: %q (%v)", output.Bytes(), err)
	}
	if err := executeTodoCallback(context.Background(), registration, path+".started", row, &output); err == nil {
		t.Fatal("duplicate callback was not rejected")
	}
}
