package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/string1225/remote-agent-cli/internal/gitauth"
)

func TestWindowsInitializationReminderIncludesAuthorizationAndConfig(t *testing.T) {
	t.Setenv("REMOTE_AGENT_LANGUAGE", "en")
	for _, noStart := range []bool{false, true} {
		var output bytes.Buffer
		gitAuthReminder(&output, "windows", `C:\Users\O'Brien\custom config.json`, noStart)
		for _, want := range []string{gitauth.DeviceLoginCommand, "gh auth status --hostname github.com", "desktop Git credentials"} {
			if !strings.Contains(output.String(), want) {
				t.Fatal("missing reminder", want, output.String())
			}
		}
		if noStart && !strings.Contains(output.String(), "remote-agent start") {
			t.Fatal("stopped service guidance missing")
		}
	}
	var output bytes.Buffer
	gitAuthReminder(&output, "linux", "/fixture/config.json", false)
	if output.Len() != 0 {
		t.Fatal("Windows reminder shown on Linux")
	}
	t.Setenv("REMOTE_AGENT_LANGUAGE", "zh")
	gitAuthReminder(&output, "windows", `C:\fixture\config.json`, false)
	if !strings.Contains(output.String(), "授权") {
		t.Fatal("Chinese authorization reminder missing", output.String())
	}
}
