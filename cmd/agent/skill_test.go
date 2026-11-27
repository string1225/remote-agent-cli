package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/string1225/remote-agent-cli/internal/codexsetup"
)

func TestSkillShowPrintsEmbeddedGuidelineWithoutProfile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	t.Setenv("HOME", missing)
	t.Setenv("USERPROFILE", missing)
	t.Setenv("CODEX_HOME", missing)
	var output bytes.Buffer
	if err := runSkill([]string{"show"}, &output); err != nil {
		t.Fatal(err)
	}
	if output.String() != codexsetup.RemoteAgentGuideline() || !strings.Contains(output.String(), "remote-agent todo watch") {
		t.Fatal("skill show did not return the bundled integration guide")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("reading the guide modified the profile")
	}
	if err := runSkill([]string{"show", "unexpected"}, &output); err == nil {
		t.Fatal("skill show accepted an unexpected argument")
	}
}

func TestSkillCLIWorksWithoutBindingAndOnlyUsesExplicitHome(t *testing.T) {
	root := t.TempDir()
	unrelated := t.TempDir()
	t.Setenv("CODEX_HOME", unrelated)
	var output bytes.Buffer
	if err := runSkill([]string{"install", "--home", root}, &output); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, ".agents", "skills", "remote-agent", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(unrelated); len(entries) != 0 {
		t.Fatal("explicit home modified unrelated CODEX_HOME")
	}
	output.Reset()
	if err := runSkill([]string{"status", "--home", root}, &output); err != nil {
		t.Fatal(err)
	}
	var status codexsetup.UserSkillStatus
	if json.Unmarshal(output.Bytes(), &status) != nil || !status.Current {
		t.Fatal("CLI does not report current skill", output.String())
	}
	if _, err := os.Stat(filepath.Join(root, ".remote-agent", "config.json")); !os.IsNotExist(err) {
		t.Fatal("skill installation created a device binding")
	}
}
