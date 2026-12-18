package leaderboard_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// buildLeaderboardProgram builds a program whose main body is body and returns the output of go tool nm on it.
func buildLeaderboardProgram(t *testing.T, body string) string {
	t.Helper()
	src := `package main

import (
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard"
	"github.com/nsgo-dev/nsgo/core"
)

func main() {
	var cx *core.Scope
	c, err := leaderboard.Parse([]byte("version: 1\nleaderboards: []\n"))
	if err != nil {
		panic(err)
	}
` + body + `
	s.SignIn(nil)
	s.Submit("best", 1, nil)
	s.Scores("best", leaderboard.Query{}, func([]leaderboard.Entry, error) {})
	_ = s.Available()
}
`
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "main.go")
	if err := os.WriteFile(mainPath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(dir, "leaderboard-linkage")
	if runtime.GOOS == "windows" {
		binPath += ".exe"
	}
	build := exec.Command("go", "build", "-o", binPath, mainPath)
	env := make([]string, 0, len(os.Environ()))
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GOFLAGS=") {
			env = append(env, kv)
		}
	}
	build.Env = env
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}
	out, err := exec.Command("go", "tool", "nm", binPath).CombinedOutput()
	if err != nil {
		t.Fatalf("go tool nm failed: %v\n%s", err, out)
	}
	return string(out)
}

// TestNewgroundsClientLinkedOnlyWithOption guards the web startup budget: a game that uses leaderboards without WithNewgrounds or WithSelfHost must not link the Newgrounds.io or self-hosted HTTP clients, which pull in net/http and crypto/tls.
func TestNewgroundsClientLinkedOnlyWithOption(t *testing.T) {
	if testing.Short() {
		t.Skip("builds programs")
	}
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" || runtime.GOOS == "android" || runtime.GOOS == "ios" {
		t.Skip("requires a desktop host Go toolchain")
	}
	const ngClient = "github.com/nsgo-dev/nsgo-game/pkg/online/internal/ngio.(*Client).PostScore"
	const selfHostDo = "github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/client.(*Client).doJSON"
	const httpDo = "net/http.(*Client).do"

	without := buildLeaderboardProgram(t, `	s, err := leaderboard.New(cx, c)
	if err != nil {
		panic(err)
	}`)
	for _, sym := range []string{ngClient, selfHostDo, httpDo} {
		if strings.Contains(without, sym) {
			t.Errorf("program without WithNewgrounds/WithSelfHost linked %s", sym)
		}
	}

	with := buildLeaderboardProgram(t, `	s, err := leaderboard.New(cx, c, leaderboard.WithNewgrounds(leaderboard.NewgroundsConfig{AppID: "1:a"}))
	if err != nil {
		panic(err)
	}`)
	if !strings.Contains(with, ngClient) {
		t.Errorf("program with WithNewgrounds did not link %s; the check above no longer proves anything", ngClient)
	}
}
