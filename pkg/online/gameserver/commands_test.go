//go:build !js

package gameserver_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

type cmdAuditLog struct {
	mu   sync.Mutex
	recs []audit.Record
}

func (l *cmdAuditLog) Log(r audit.Record) {
	l.mu.Lock()
	l.recs = append(l.recs, r)
	l.mu.Unlock()
}

func (l *cmdAuditLog) snapshot() []audit.Record {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.recs)
}

type testItemRow struct {
	ID    string `table:"id,key"`
	Power int    `table:"power"`
}

func TestRegisterAdminCommandsEndToEndAgainstRunningServer(t *testing.T) {
	// Start a live WebSocketServer + Rooms + datatable.Set.
	ws, err := netplay.ListenWebSocket("127.0.0.1:0", 1, netplay.Auth{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.Close() }()

	cli, err := netplay.DialWebSocket("ws://"+ws.Addr().String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cli.Close() }()

	// Wait for PeerJoined on the server transport.
	var peerID netplay.PeerID
	deadline := time.Now().Add(2 * time.Second)
	for peerID == 0 {
		if ev, ok := ws.NextEvent(); ok && ev.Kind == netplay.PeerJoined {
			peerID = ev.Peer
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("client never joined websocket server")
		}
		time.Sleep(5 * time.Millisecond)
	}

	rooms := gameserver.NewRooms()
	room, err := rooms.CreateWith(peerID, gameserver.RoomOptions{Capacity: 4, Name: "arena"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rooms.Join(room.ID(), peerID); err != nil {
		t.Fatal(err)
	}
	room.Start()

	// Set up a reloadable datatable.Set.
	dir := t.TempDir()
	tablePath := filepath.Join(dir, "items.yaml")
	writeTable := func(power int) {
		body := "version: 1\nrows:\n  - id: sword\n    power: " + strconv.Itoa(power) + "\n"
		if err := os.WriteFile(tablePath, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeTable(10)
	set := datatable.NewSet(nil)
	if err := datatable.RegisterTable[testItemRow](set, "items", tablePath); err != nil {
		t.Fatal(err)
	}
	if err := set.Reload(); err != nil {
		t.Fatal(err)
	}

	var drained atomic.Bool
	var broadcasts []string
	var bcastMu sync.Mutex

	reg := admin.NewRegistry()
	if err := gameserver.RegisterAdminCommands(reg, gameserver.AdminCommands{
		Rooms:      rooms,
		Transports: []gameserver.PeerKicker{ws},
		Broadcast: func(_ context.Context, text string) error {
			bcastMu.Lock()
			broadcasts = append(broadcasts, text)
			bcastMu.Unlock()
			for _, p := range ws.Peers() {
				if err := ws.Send(p, netplay.ChannelReliableOrdered, []byte(text)); err != nil && !errors.Is(err, netplay.ErrUnknownPeer) {
					return err
				}
			}
			return nil
		},
		Drain: func(context.Context) error {
			drained.Store(true)
			return nil
		},
		Data:    set,
		Version: "arena-server 1.4.0",
	}); err != nil {
		t.Fatal(err)
	}

	// Build an admin.Server with viewer, moderator, and operator principals.
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize))
	signer, err := authtoken.NewSigner(key, "https://accounts.example.com", "my-game", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := authtoken.NewVerifierFor(signer.KeySet(), authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	auditLog := &cmdAuditLog{}
	srv, err := admin.New(admin.Options{
		Service: "server",
		Operators: &admin.Operators{
			Version: admin.OperatorsVersion,
			Operators: []admin.Operator{
				{ID: "vic", Role: admin.RoleViewer},
				{ID: "mod", Role: admin.RoleModerator},
				{ID: "ops", Role: admin.RoleOperator},
			},
		},
		Tokens:   tokens,
		Audit:    auditLog,
		Commands: reg,
	})
	if err != nil {
		t.Fatal(err)
	}

	runCmd := func(op, cmd string, args ...string) (int, map[string]any) {
		payload := map[string]any{"command": cmd}
		if len(args) > 0 {
			payload["args"] = args
		}
		raw, _ := json.Marshal(payload)
		r := httptest.NewRequest(http.MethodPost, admin.RunPath, bytes.NewReader(raw))
		if op != "" {
			tok, _, err := signer.IssueFor("op:"+op, authtoken.AdminAudience)
			if err != nil {
				t.Fatal(err)
			}
			r.Header.Set("Authorization", "Bearer "+tok)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	// Unauthenticated refused (401).
	if code, _ := runCmd("", "rooms"); code != http.StatusUnauthorized {
		t.Fatalf("anonymous rooms = %d, want 401", code)
	}

	// Viewer can run rooms and version, but not kick/broadcast/drain/tables.
	code, resp := runCmd("vic", "rooms")
	if code != http.StatusOK || !strings.Contains(resp["output"].(string), `state=running members=1/4`) || !strings.Contains(resp["output"].(string), `name="arena"`) {
		t.Fatalf("viewer rooms = (%d, %v)", code, resp)
	}
	code, resp = runCmd("vic", "version")
	if code != http.StatusOK || resp["output"] != "arena-server 1.4.0" {
		t.Fatalf("viewer version = (%d, %v)", code, resp)
	}
	for _, cmd := range []string{"kick", "broadcast", "drain", "tables"} {
		if code, _ := runCmd("vic", cmd); code != http.StatusForbidden {
			t.Errorf("viewer %s = %d, want 403", cmd, code)
		}
	}

	// Unknown command -> 404.
	if code, _ := runCmd("ops", "nope"); code != http.StatusNotFound {
		t.Fatalf("unknown command = %d, want 404", code)
	}

	// Operator broadcasts a message and the live WebSocket client receives it.
	code, resp = runCmd("ops", "broadcast", "server", "restarting", "soon")
	if code != http.StatusOK || resp["output"] != "broadcast sent" {
		t.Fatalf("operator broadcast = (%d, %v)", code, resp)
	}
	bcastDeadline := time.Now().Add(2 * time.Second)
	var received string
	for received == "" {
		if pkt, ok := cli.Recv(); ok {
			received = string(pkt.Payload)
			break
		}
		if time.Now().After(bcastDeadline) {
			t.Fatal("client never received broadcast message")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if received != "server restarting soon" {
		t.Fatalf("client received %q, want %q", received, "server restarting soon")
	}

	// Operator reloads data tables after updating items.yaml on disk.
	writeTable(25)
	code, resp = runCmd("ops", "tables", "reload")
	if code != http.StatusOK || resp["output"] != "reloaded tables (version 2)" {
		t.Fatalf("operator tables reload = (%d, %v)", code, resp)
	}
	if row, ok := datatable.Lookup[testItemRow](set.Current(), "items", "sword"); !ok || row.Power != 25 {
		t.Fatalf("reloaded sword = (%+v, %v), want power 25", row, ok)
	}

	// Moderator kicks the connected peer with a reason; the client observes KickError.
	code, resp = runCmd("mod", "kick", strconv.FormatUint(uint64(peerID), 10), "speed", "hacking")
	if code != http.StatusOK || resp["output"] != "kicked peer "+strconv.FormatUint(uint64(peerID), 10)+" (speed hacking)" {
		t.Fatalf("mod kick = (%d, %v)", code, resp)
	}
	kickDeadline := time.Now().Add(2 * time.Second)
	for cli.State() != netplay.ConnDisconnected && time.Now().Before(kickDeadline) {
		time.Sleep(5 * time.Millisecond)
	}
	var kickErr *netplay.KickError
	if err := cli.Err(); !errors.As(err, &kickErr) || kickErr.Reason != "speed hacking" {
		t.Fatalf("client Err = %v (state=%s), want KickError(speed hacking)", err, cli.State())
	}

	// Kicking an unknown peer fails cleanly with 400 command_failed.
	if code, resp := runCmd("mod", "kick", "99999"); code != http.StatusBadRequest || resp["error"] != "command_failed" {
		t.Fatalf("kick unknown peer = (%d, %v)", code, resp)
	}

	// Operator triggers drain.
	if code, resp := runCmd("ops", "drain"); code != http.StatusOK || resp["output"] != "drain started" || !drained.Load() {
		t.Fatalf("operator drain = (%d, %v), drained=%v", code, resp, drained.Load())
	}

	// Every run and denial was written to the audit log.
	recs := auditLog.snapshot()
	var sawRun, sawDenied bool
	for _, r := range recs {
		if r.Action == admin.ActionCommandRun && r.Subject == "command:kick" && r.Actor == "op:mod" {
			sawRun = true
		}
		if r.Action == admin.ActionDenied && r.Actor == "op:vic" && r.Data["permission"] == admin.PermServerKick {
			sawDenied = true
		}
	}
	if !sawRun || !sawDenied {
		t.Fatalf("audit records missing expected run/denied entries: %+v", recs)
	}
}

func TestRegisterAdminCommandsArgumentValidationAndMinimalConfig(t *testing.T) {
	if err := gameserver.RegisterAdminCommands(nil, gameserver.AdminCommands{}); err == nil {
		t.Fatal("RegisterAdminCommands(nil) succeeded")
	}

	// Minimal config registers only "version" with default build info.
	reg := admin.NewRegistry()
	if err := gameserver.RegisterAdminCommands(reg, gameserver.AdminCommands{}); err != nil {
		t.Fatal(err)
	}
	cmds := reg.Commands()
	if len(cmds) != 1 || cmds[0].Name != "version" {
		t.Fatalf("minimal Commands() = %+v, want [version]", cmds)
	}
	out, err := reg.Run(context.Background(), "version", nil)
	if err != nil || !strings.Contains(out, "go") {
		t.Fatalf("default version = (%q, %v)", out, err)
	}
	if _, err := reg.Run(context.Background(), "version", []string{"extra"}); err == nil {
		t.Fatal("version with extra arg succeeded")
	}

	// Empty rooms + argument validation across every built-in.
	full := admin.NewRegistry()
	if err := gameserver.RegisterAdminCommands(full, gameserver.AdminCommands{
		Rooms:     gameserver.NewRooms(),
		Kick:      func(context.Context, netplay.PeerID, string) error { return nil },
		Broadcast: func(context.Context, string) error { return nil },
		Drain:     func(context.Context) error { return nil },
		Data:      datatable.NewSet(nil),
		Version:   "test",
	}); err != nil {
		t.Fatal(err)
	}
	if out, err := full.Run(context.Background(), "rooms", nil); err != nil || out != "no rooms" {
		t.Fatalf("empty rooms = (%q, %v), want no rooms", out, err)
	}
	for name, args := range map[string][]string{
		"rooms":     {"extra"},
		"kick":      {"notanumber"},
		"broadcast": {"   "},
		"drain":     {"now"},
		"tables":    {"status"},
	} {
		if _, err := full.Run(context.Background(), name, args); err == nil {
			t.Errorf("%s %v succeeded, want usage/validation error", name, args)
		}
	}
	if _, err := full.Run(context.Background(), "kick", []string{"0"}); err == nil {
		t.Error("kick 0 succeeded, want error")
	}
}
