package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/string1225/remote-agent-cli/internal/agent"
	"github.com/string1225/remote-agent-cli/internal/protocol"
	"github.com/string1225/remote-agent-cli/internal/store"
)

type todoCallback struct {
	ClientID string               `json:"clientId"`
	Server   string               `json:"server"`
	Dir      string               `json:"dir"`
	Argv     []string             `json:"argv"`
	Publish  protocol.TodoCommand `json:"publish"`
}

func runTodo(ctx context.Context, args []string, out io.Writer) error {
	const usage = "remote-agent todo publish | list | get | watch"
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(out, usage)
		return nil
	}
	action := args[0]
	flags := newCLIFlagSet("todo " + action)
	config := flags.String("config", agent.DefaultPath(), "enrolled client configuration")
	var command protocol.TodoCommand
	var options, callbackFile string
	var wait bool
	switch action {
	case "publish":
		command.Operation = "create"
		flags.StringVar(&command.Title, "title", "", "todo title")
		flags.StringVar(&command.Body, "body", "", "todo description")
		flags.StringVar(&command.RequestID, "request-id", "", "stable publication ID for retries (generated if omitted)")
		flags.StringVar(&options, "options-json", "", "JSON array of {label,description} choices")
		flags.StringVar(&callbackFile, "callback-file", "", "new private registration file; pass -- ABSOLUTE_PROGRAM [ARG ...]")
		flags.BoolVar(&wait, "watch", false, "start watching the registered callback after publishing")
	case "list":
		command.Operation = "list"
		flags.StringVar(&command.Status, "status", "", "open, completed or cancelled (default: all)")
		flags.StringVar(&command.Search, "search", "", "search title and description")
		flags.StringVar(&command.Cursor, "cursor", "", "nextCursor from the preceding page")
	case "get":
		command.Operation = "get"
		flags.StringVar(&command.ID, "id", "", "todo ID")
	case "watch":
		flags.StringVar(&callbackFile, "callback-file", "", "existing private registration file created by publish")
	default:
		return errors.New(usage)
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	argv := flags.Args()
	if (action != "publish" || callbackFile == "") && len(argv) != 0 {
		return errors.New("unexpected positional arguments")
	}
	cfg, err := agent.Load(*config)
	if err != nil {
		return err
	}
	switch action {
	case "watch":
		if callbackFile == "" {
			return errors.New("watch requires --callback-file")
		}
		registration, err := readTodoCallback(callbackFile)
		if err != nil {
			return err
		}
		return watchTodoCallback(ctx, cfg, registration, callbackFile, out)
	case "get":
		if command.ID == "" {
			return errors.New("get requires --id")
		}
	case "list":
		if !slices.Contains([]string{"", "open", "completed", "cancelled"}, command.Status) {
			return errors.New("invalid --status")
		}
	case "publish":
		if callbackFile == "" && (options != "" || wait) {
			return errors.New("--options-json and --watch require --callback-file")
		}
		if callbackFile != "" && command.RequestID != "" {
			return errors.New("callback publication generates its own request ID; use watch to resume the same registration")
		}
		if strings.TrimSpace(command.Title) == "" || len(command.Title) > 480 || len(command.Body) > 8000 || len(command.RequestID) > 80 {
			return errors.New("publish requires --title (up to 480 bytes); body up to 8000 bytes and request ID up to 80 bytes")
		}
		if options != "" {
			if err := json.Unmarshal([]byte(options), &command.Options); err != nil {
				return fmt.Errorf("invalid --options-json: %w", err)
			}
		}
		if command.RequestID == "" {
			command.RequestID = store.Token()
		}
		if callbackFile != "" {
			if len(argv) == 0 || !filepath.IsAbs(argv[0]) {
				return errors.New("callback requires an absolute executable path after --")
			}
			dir, err := os.Getwd()
			if err != nil {
				return err
			}
			command.Operation = "callback.create"
			registration := todoCallback{ClientID: cfg.ID, Server: cfg.Server, Dir: dir, Argv: argv, Publish: command}
			if err := writeTodoCallback(callbackFile, registration); err != nil {
				return err
			}
		}
	}
	raw, err := callTodo(ctx, cfg, command)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(raw))
	if err == nil && wait {
		registration, err := readTodoCallback(callbackFile)
		if err != nil {
			return err
		}
		return watchTodoCallback(ctx, cfg, registration, callbackFile, out)
	}
	return err
}

func callTodo(ctx context.Context, cfg agent.Config, command protocol.TodoCommand) (json.RawMessage, error) {
	return agent.ClientAPI(ctx, cfg, "POST", "/api/agent/todos", command)
}

func writeTodoCallback(path string, registration todoCallback) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	return errors.Join(json.NewEncoder(file).Encode(registration), file.Sync(), file.Close())
}

func readTodoCallback(path string) (todoCallback, error) {
	var registration todoCallback
	file, err := os.Open(path)
	if err != nil {
		return registration, err
	}
	defer file.Close()
	const limit = 64 * 1024
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return registration, err
	}
	if len(data) > limit || json.Unmarshal(data, &registration) != nil || registration.Publish.Operation != "callback.create" || registration.Publish.RequestID == "" || len(registration.Argv) == 0 || !filepath.IsAbs(registration.Argv[0]) || !filepath.IsAbs(registration.Dir) {
		return registration, errors.New("invalid local callback registration")
	}
	return registration, nil
}

func watchTodoCallback(ctx context.Context, cfg agent.Config, registration todoCallback, path string, out io.Writer) error {
	if cfg.ID != registration.ClientID || cfg.Server != registration.Server {
		return errors.New("callback registration belongs to a different enrolled client")
	}
	started := path + ".started"
	if _, err := os.Lstat(started); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return err
		}
		return errors.New("callback already claimed; check its outcome before any manual retry")
	}
	command := registration.Publish
	for {
		raw, err := callTodo(ctx, cfg, command)
		if err != nil {
			return err
		}
		var row protocol.Todo
		if err := json.Unmarshal(raw, &row); err != nil || row.ID == "" || !row.Callback || row.ClientID != cfg.ID || (command.ID != "" && row.ID != command.ID) {
			return errors.New("invalid callback todo or source client mismatch")
		}
		if row.Resolution != nil {
			return executeTodoCallback(ctx, registration, started, row, out)
		}
		if row.Status == "cancelled" {
			return nil
		}
		if row.Status != "open" {
			return errors.New("callback todo has no resolution")
		}
		command = protocol.TodoCommand{Operation: "get", ID: row.ID}
		timer := time.NewTimer(time.Minute)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func executeTodoCallback(ctx context.Context, registration todoCallback, started string, row protocol.Todo, out io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var input bytes.Buffer
	if err := json.NewEncoder(&input).Encode(struct {
		TodoID string `json:"todoId"`
		*protocol.TodoResolution
	}{row.ID, row.Resolution}); err != nil {
		return err
	}
	claim, err := os.OpenFile(started, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fmt.Errorf("callback not started: %w", err)
	}
	if err = errors.Join(claim.Sync(), claim.Close()); err != nil {
		return err
	}
	child := exec.CommandContext(ctx, registration.Argv[0], registration.Argv[1:]...)
	child.Dir, child.Stdin, child.Stdout, child.Stderr = registration.Dir, &input, out, os.Stderr
	return child.Run()
}
