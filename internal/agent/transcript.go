package agent

import (
	"encoding/json"
	"strings"
	"sync"

	"github.com/string1225/remote-agent-cli/internal/protocol"
)

// Decode provider JSONL without storing credentials or protocol boilerplate.
// The output remains plain text so the web UI never executes model-produced HTML.
type transcript struct {
	activity   func(protocol.RunActivity) error
	activities map[string]protocol.RunActivity
	mu         sync.Mutex
	pending    map[string]string
	dropping   map[string]bool
	seen       map[string]string
	text       func(string, string) error
	native     func(string) error
	structured bool
	final      func(string) error
	jsonOutput bool
}

func (t *transcript) write(stream, text string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pending == nil {
		t.pending = map[string]string{}
		t.seen = map[string]string{}
		t.dropping = map[string]bool{}
	}
	if t.dropping[stream] {
		at := strings.IndexByte(text, '\n')
		if at < 0 {
			return nil
		}
		text = text[at+1:]
		delete(t.dropping, stream)
	}
	t.pending[stream] += text
	for {
		at := strings.IndexByte(t.pending[stream], '\n')
		if at < 0 {
			break
		}
		line := t.pending[stream][:at]
		t.pending[stream] = t.pending[stream][at+1:]
		if err := t.line(stream, line); err != nil {
			return err
		}
	}
	// Non-JSON output can be forwarded immediately; JSONL may span chunks.
	if p := t.pending[stream]; len(p) > 128*1024 && strings.HasPrefix(strings.TrimSpace(p), "{") {
		t.pending[stream] = ""
		t.dropping[stream] = true
		return nil
	}
	if p := t.pending[stream]; p != "" && !strings.HasPrefix(strings.TrimSpace(p), "{") {
		t.pending[stream] = ""
		return t.text(stream, p)
	}
	return nil
}
func (t *transcript) flush() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	for stream, line := range t.pending {
		if line != "" {
			if err := t.line(stream, line); err != nil {
				return err
			}
		}
		t.pending[stream] = ""
	}
	return nil
}
func (t *transcript) line(stream, line string) error {
	if strings.TrimSpace(line) == "" {
		return nil
	}
	var e struct {
		Type           string          `json:"type"`
		Event          json.RawMessage `json:"event"`
		ConversationID string          `json:"conversation_id"`
		StepUpdate     json.RawMessage `json:"step_update"`
		ThreadID       string          `json:"thread_id"`
		SessionID      string          `json:"session_id"`
		Result         json.RawMessage `json:"result"`
		Message        json.RawMessage `json:"message"`
		Item           struct {
			ID      string `json:"id"`
			Type    string `json:"type"`
			Text    string `json:"text"`
			Phase   string `json:"phase"`
			Command string `json:"command"`
			Output  string `json:"aggregated_output"`
			Server  string `json:"server"`
			Tool    string `json:"tool"`
			Name    string `json:"name"`
			Status  string `json:"status"`
		} `json:"item"`
	}
	if json.Unmarshal([]byte(line), &e) != nil {
		return t.text(stream, line+"\n")
	}
	var agyEvent string
	if len(e.Event) > 0 && json.Unmarshal(e.Event, &agyEvent) == nil && agyEvent != "" {
		return t.agyLine(agyEvent, e.ConversationID, e.StepUpdate, e.Result)
	}
	if e.Type != "" && !t.jsonOutput && t.final != nil {
		t.jsonOutput = true
		if err := t.final(""); err != nil {
			return err
		}
	}
	if e.ThreadID != "" {
		if err := t.native(e.ThreadID); err != nil {
			return err
		}
	}
	if e.SessionID != "" {
		if err := t.native(e.SessionID); err != nil {
			return err
		}
	}
	if e.Item.Type == "reasoning" {
		return nil
	}
	if handled, err := t.recordActivity([]byte(line)); err != nil || handled {
		return err
	}
	if e.Item.Command != "" && e.Type == "item.completed" {
		// Record the invocation, never the returned file/skill contents.
		command := strings.SplitN(e.Item.Command, "\n", 2)[0]
		if len([]rune(command)) > 1200 {
			command = string([]rune(command)[:1200]) + "…"
		}
		return t.text("tool", "$ "+command+"\n")
	}
	if e.Item.Type == "mcp_tool_call" && e.Type == "item.completed" {
		return t.text("tool", "工具调用："+e.Item.Server+"/"+e.Item.Tool+" "+e.Item.Status+"\n")
	}
	if e.Item.Type != "" && e.Item.Type != "agent_message" && e.Item.Text != "" {
		if e.Type == "item.completed" {
			return t.text("tool", "工具调用："+e.Item.Type+" "+e.Item.Status+"\n")
		}
		return nil
	}
	if e.Item.Text != "" {
		if e.Type == "item.completed" && e.Item.Type == "agent_message" && e.Item.Phase != "commentary" && t.final != nil {
			if err := t.final(e.Item.Text); err != nil {
				return err
			}
		}
		if t.structured && e.Item.Type == "agent_message" {
			return t.text("result", e.Item.Text+"\n")
		}
		if t.structured && e.Item.Type != "agent_message" {
			return t.text("tool", e.Item.Text+"\n")
		}
		if e.Item.ID != "" {
			old := t.seen[e.Item.ID]
			t.seen[e.Item.ID] = e.Item.Text
			if strings.HasPrefix(e.Item.Text, old) {
				e.Item.Text = strings.TrimPrefix(e.Item.Text, old)
			}
		}
		if e.Item.Text != "" {
			return t.text("stdout", e.Item.Text+"\n")
		}
		return nil
	}
	if len(e.Event) > 0 {
		var qoderEvent struct {
			Type  string `json:"type"`
			Delta struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
		}
		if json.Unmarshal(e.Event, &qoderEvent) == nil && qoderEvent.Delta.Text != "" && (qoderEvent.Delta.Type == "" || qoderEvent.Delta.Type == "text_delta") {
			t.seen["qoder-delta"] = "yes"
			t.seen["qoder-message"] = "yes"
			return t.text("stdout", qoderEvent.Delta.Text)
		}
	}
	if e.Type == "assistant" {
		// Keep the completed message even when deltas already populated the UI.
		if t.final != nil {
			var msg struct {
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			}
			if json.Unmarshal(e.Message, &msg) == nil {
				var text strings.Builder
				for _, c := range msg.Content {
					if c.Type == "" || c.Type == "text" {
						text.WriteString(c.Text)
					}
				}
				if text.Len() > 0 {
					if err := t.final(text.String()); err != nil {
						return err
					}
				}
			}
		}
		if t.seen["qoder-delta"] != "" {
			delete(t.seen, "qoder-delta")
			return nil
		}
		var msg struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(e.Message, &msg) == nil {
			for _, c := range msg.Content {
				if c.Text != "" && (c.Type == "" || c.Type == "text") {
					t.seen["qoder-message"] = "yes"
					if err := t.text("stdout", c.Text+"\n"); err != nil {
						return err
					}
				}
			}
		}
	}
	if e.Type == "result" && len(e.Result) > 0 {
		var resultText string
		if json.Unmarshal(e.Result, &resultText) == nil && resultText != "" {
			if t.final != nil {
				if err := t.final(resultText); err != nil {
					return err
				}
			}
			if t.seen["qoder-message"] == "" {
				return t.text("stdout", resultText+"\n")
			}
		}
	}
	if e.Type == "error" || e.Type == "turn.failed" {
		return t.text("stderr", line+"\n")
	}
	if e.Type == "" {
		return t.text(stream, line+"\n")
	}
	return nil
}

type agyStepUpdate struct {
	ConversationID string `json:"conversation_id"`
	StepIndex      int    `json:"step_index"`
	State          string `json:"state"`
	StepType       string `json:"step_type"`
	ToolName       string `json:"tool_name"`
	TextDelta      string `json:"text_delta"`
	ToolInfo       *struct {
		Name       string          `json:"name"`
		Parameters json.RawMessage `json:"parameters"`
		Error      *struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	} `json:"tool_info"`
}

func (t *transcript) agyLine(eventName, conversationID string, stepRaw, resultRaw json.RawMessage) error {
	if !t.jsonOutput && t.final != nil {
		t.jsonOutput = true
		if err := t.final(""); err != nil {
			return err
		}
	}
	if conversationID != "" {
		if err := t.native(conversationID); err != nil {
			return err
		}
	}
	switch eventName {
	case "init":
		return nil
	case "step_update":
		var step agyStepUpdate
		if len(stepRaw) == 0 || json.Unmarshal(stepRaw, &step) != nil {
			return nil
		}
		if step.ConversationID != "" {
			if err := t.native(step.ConversationID); err != nil {
				return err
			}
		}
		if step.StepType == "agent_response" {
			if step.TextDelta != "" {
				t.seen["agy-delta"] = "yes"
				if !t.structured {
					return t.text("stdout", step.TextDelta)
				}
			}
			return nil
		}
		if step.StepType == "tool" || step.ToolName != "" || step.ToolInfo != nil {
			if t.activity != nil {
				return t.recordAgyActivity(step)
			}
			if strings.EqualFold(step.State, "DONE") {
				kind, name := agyToolMetadata(step)
				if kind == "command_execution" && name != "" {
					return t.text("tool", "$ "+name+"\n")
				}
				if name != "" {
					return t.text("tool", "工具调用："+name+"\n")
				}
			}
		}
		return nil
	case "result":
		var res struct {
			ConversationID   string          `json:"conversation_id"`
			Status           string          `json:"status"`
			Response         string          `json:"response"`
			Error            string          `json:"error"`
			StructuredOutput json.RawMessage `json:"structured_output"`
		}
		if len(resultRaw) == 0 || json.Unmarshal(resultRaw, &res) != nil {
			return nil
		}
		if res.ConversationID != "" {
			if err := t.native(res.ConversationID); err != nil {
				return err
			}
		}
		if res.Status != "" && !strings.EqualFold(res.Status, "SUCCESS") {
			msg := strings.TrimSpace(res.Error)
			if msg == "" {
				msg = "Antigravity 执行未完成（状态：" + res.Status + "）"
			}
			if err := t.text("stderr", msg+"\n"); err != nil {
				return err
			}
		}
		response := res.Response
		if response == "" && len(res.StructuredOutput) > 0 && string(res.StructuredOutput) != "null" {
			response = string(res.StructuredOutput)
		}
		sawDelta := t.seen["agy-delta"] != ""
		delete(t.seen, "agy-delta")
		if response != "" {
			if t.final != nil {
				if err := t.final(response); err != nil {
					return err
				}
			}
			if t.structured {
				return t.text("result", response+"\n")
			}
			if !sawDelta {
				if !strings.HasSuffix(response, "\n") {
					response += "\n"
				}
				return t.text("stdout", response)
			}
		}
		return nil
	default:
		return nil
	}
}
