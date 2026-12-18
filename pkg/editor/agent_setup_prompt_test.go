package editor_test

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
)

// Acceptance: the setup prompt exists per host, an unknown host is refused
// naming the allowed hosts, and the Connect dialog's Copy setup prompt button
// copies the host-neutral prompt.
func TestAgentSetupPromptHosts(t *testing.T) {
	for _, tc := range []struct {
		host    string
		mention string
	}{
		{host: "claude", mention: "/plugin install nsgo-game@nsgo-dev"},
		{host: "codex", mention: "plugin marketplace"},
		{host: "other", mention: "bunx skills add nsgo-dev/nsgo-game"},
	} {
		prompt, err := editor.AgentSetupPrompt(tc.host)
		if err != nil {
			t.Fatalf("AgentSetupPrompt(%q): %v", tc.host, err)
		}
		if !strings.Contains(prompt, tc.mention) {
			t.Errorf("AgentSetupPrompt(%q) does not mention %q: %q", tc.host, tc.mention, prompt)
		}
		if !strings.Contains(prompt, "selection_get") {
			t.Errorf("AgentSetupPrompt(%q) does not prove the connection with selection_get", tc.host)
		}
	}
	// An empty host means the host-neutral prompt.
	neutral, err := editor.AgentSetupPrompt("")
	if err != nil {
		t.Fatalf("AgentSetupPrompt(\"\" ): %v", err)
	}
	other, err := editor.AgentSetupPrompt("other")
	if err != nil {
		t.Fatalf("AgentSetupPrompt(other): %v", err)
	}
	if neutral != other {
		t.Error("an empty host is not the host-neutral prompt")
	}
	// An unknown host is refused naming the allowed hosts.
	if _, err := editor.AgentSetupPrompt("vscode"); err == nil || !strings.Contains(err.Error(), "claude, codex, other") {
		t.Errorf("AgentSetupPrompt(vscode) = %v, want a refusal naming the hosts", err)
	}
}

func TestCopyConnectSetupPrompt(t *testing.T) {
	ed, _ := openTestProject(t)
	var copied string
	ed.WriteClipboard = func(text string) { copied = text }

	ed.CopyConnectSetupPrompt()
	want, err := editor.AgentSetupPrompt("other")
	if err != nil {
		t.Fatal(err)
	}
	if copied != want {
		t.Fatalf("clipboard = %q, want the host-neutral setup prompt", copied)
	}
	if !ed.ConnectDialogCopied() {
		t.Error("the dialog does not report the setup prompt as copied")
	}
	if !strings.Contains(ed.Status, "Copied agent setup prompt") {
		t.Errorf("Status = %q, want the copied setup prompt note", ed.Status)
	}
}
