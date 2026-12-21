package agentdir

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// TestMain lets the test binary stand in for an agent: run with AGENTDIR_FAKE_AGENT=1, it prints a version for --version and exits.
func TestMain(m *testing.M) {
	if os.Getenv("AGENTDIR_FAKE_AGENT") == "1" {
		if len(os.Args) > 1 && os.Args[1] == "--version" {
			fmt.Println("9.9.9 (fake agent)")
			os.Exit(0)
		}
		os.Exit(2)
	}
	os.Exit(m.Run())
}

func TestCacheRoundTripAndModelValidation(t *testing.T) {
	c := Cache{Version: 1, Agents: []Info{{Name: "codex", Path: "/bin/codex", SignIn: Unknown, Checked: time.Unix(1, 0)}}}
	b, e := EncodeCache(c)
	if e != nil {
		t.Fatal(e)
	}
	got, e := DecodeCache(b)
	if e != nil || len(got.Agents) != 1 {
		t.Fatalf("%+v %v", got, e)
	}
	if ValidateModelID("bad model") == nil {
		t.Fatal("accepted unsafe id")
	}
}

func TestEncodeCacheSortsAgentsAndRefusesUnsafeModels(t *testing.T) {
	checked := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	a := Info{Name: "codex", Path: "/bin/codex", SignIn: Unknown, Checked: checked}
	b := Info{Name: "claude", Path: "/bin/claude", SignIn: SignedIn, Checked: checked}
	first, err := EncodeCache(Cache{Agents: []Info{a, b}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := EncodeCache(Cache{Agents: []Info{b, a}})
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) || strings.Index(string(first), "claude") > strings.Index(string(first), "codex") {
		t.Fatalf("agent order changes the encoding or is not sorted:\n%s\n%s", first, second)
	}
	bad := Info{Name: "codex", Path: "/bin/codex", SignIn: Unknown, Models: []Model{{ID: "gpt-5", Effort: []string{"high; touch pwned"}}}}
	if _, err := EncodeCache(Cache{Agents: []Info{bad}}); err == nil {
		t.Fatal("encoded an effort level with shell metacharacters")
	}
}

func TestProbeVersion(t *testing.T) {
	i, e := Probe(context.Background(), "sh", "/bin/false")
	if e == nil || i.SignIn != Unknown {
		t.Fatal("expected --version failure")
	}
}

func TestProbeReportsVersionButNotSignIn(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTDIR_FAKE_AGENT", "1")
	info, err := Probe(context.Background(), "fake", exe)
	if err != nil {
		t.Fatal(err)
	}
	if info.Version != "9.9.9 (fake agent)" {
		t.Errorf("Version = %q", info.Version)
	}
	if info.SignIn != Unknown {
		t.Errorf("SignIn = %q after only a --version call, want unknown", info.SignIn)
	}
	if info.Checked.Location() != time.UTC || info.Checked.Nanosecond() != 0 {
		t.Errorf("Checked = %v, want UTC whole seconds", info.Checked)
	}
}

func TestProbeEnvRunsTheBinaryInTheGivenEnvironment(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	info, err := ProbeEnv(context.Background(), "fake", exe, append(os.Environ(), "AGENTDIR_FAKE_AGENT=1"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Version != "9.9.9 (fake agent)" {
		t.Errorf("Version = %q", info.Version)
	}
	t.Setenv("AGENTDIR_FAKE_AGENT", "1")
	if _, err := ProbeEnv(context.Background(), "fake", exe, []string{"AGENTDIR_FAKE_AGENT=0"}); err == nil {
		t.Fatal("ProbeEnv ran the binary in the caller's environment instead of env")
	}
}

func TestValidateModelIDRefusesFlagShapedValues(t *testing.T) {
	for _, v := range []string{"gpt-5", "claude-opus-4", "vendor/model@2025+beta", "o3:high", "a", strings.Repeat("x", 128), "x-"} {
		if err := ValidateModelID(v); err != nil {
			t.Errorf("ValidateModelID(%q) = %v, want nil", v, err)
		}
	}
	for _, v := range []string{"", "-x", "--flag", "--dangerously-skip-permissions", "-", "bad model", "gpt;rm", "a\"b", "a=b", strings.Repeat("x", 129)} {
		if err := ValidateModelID(v); err == nil {
			t.Errorf("ValidateModelID(%q) = nil, want an error", v)
		}
	}
}
