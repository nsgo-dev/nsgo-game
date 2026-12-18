//go:build !js

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/client"
)

// TestServerConfigsAreCanonical checks that both server configurations parse and are in the form their packages write, so an edit that changes nothing keeps the file byte for byte, and that the account service issues tokens for the leaderboard's audience.
func TestServerConfigsAreCanonical(t *testing.T) {
	acc, err := accounts.ParseConfig(accountsYAML)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := acc.Marshal(); err != nil || !bytes.Equal(out, accountsYAML) {
		t.Errorf("server/accounts.yaml is not canonical (%v); want:\n%s", err, out)
	}
	lb, err := selfhost.ParseConfig(leaderboardYAML)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := lb.Marshal(); err != nil || !bytes.Equal(out, leaderboardYAML) {
		t.Errorf("server/leaderboard.yaml is not canonical (%v); want:\n%s", err, out)
	}
	if lb.TokenAudience() != client.DefaultAudience {
		t.Errorf("leaderboard audience = %q, want the client's default %q", lb.TokenAudience(), client.DefaultAudience)
	}
	found := false
	for _, a := range acc.Audiences {
		found = found || a == lb.TokenAudience()
	}
	if !found || acc.DisableGuests {
		t.Errorf("accounts.yaml audiences %q, disableGuests %v: want guests and tokens for %q", acc.Audiences, acc.DisableGuests, lb.TokenAudience())
	}
	var names []string
	for _, b := range lb.Boards {
		names = append(names, b.Name)
	}
	if len(names) != len(boards) || names[0] != globalBoard || names[1] != weeklyBoard || lb.Boards[0].Reset != selfhost.AllTime || lb.Boards[1].Reset != selfhost.Weekly {
		t.Errorf("boards = %q, want an all-time %s and a weekly %s", names, globalBoard, weeklyBoard)
	}
}

func TestServerKeepsItsKeyInTheDataDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	srv, err := openServer(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, keyFile)
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("key file mode = %v, want 0600", info.Mode().Perm())
	}
	first, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	srv, err = openServer(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = srv.Close()
	if again, _ := os.ReadFile(keyPath); !bytes.Equal(first, again) {
		t.Error("a restart replaced the signing key")
	}

	if err := os.WriteFile(keyPath, []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if srv, err := openServer(context.Background(), dir); err == nil {
		_ = srv.Close()
		t.Error("openServer accepted a damaged key file")
	}
}
