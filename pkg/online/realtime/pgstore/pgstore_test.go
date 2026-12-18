//go:build !js && !wasip1

package pgstore_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime"
	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime/pgstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime/storetest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/wsclient"
)

// dsnEnv names the environment variable holding a Postgres URL the tests may
// create and drop schemas in. Without it the Postgres integration tests skip.
const dsnEnv = "REALTIME_POSTGRES_DSN"

func openSchema(t *testing.T) realtime.Store {
	t.Helper()
	dsn := os.Getenv(dsnEnv)
	if dsn == "" {
		t.Skipf("set %s to a Postgres URL to run the Postgres store tests", dsnEnv)
	}
	ctx := context.Background()
	admin, err := pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })

	var b [6]byte
	_, _ = rand.Read(b[:])
	schema := "realtime_test_" + hex.EncodeToString(b[:])
	if _, err := admin.DB().ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.DB().ExecContext(context.Background(), `DROP SCHEMA `+schema+` CASCADE`) })

	u, err := url.Parse(dsn)
	if err != nil || !strings.HasPrefix(u.Scheme, "postgres") {
		t.Fatalf("%s must be a postgres:// URL", dsnEnv)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()

	s, err := pgstore.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestPostgresContract(t *testing.T) {
	if os.Getenv(dsnEnv) == "" {
		t.Skipf("set %s to a Postgres URL to run the Postgres store tests", dsnEnv)
	}
	storetest.Run(t, openSchema)
}

func TestOpenHidesBadDSN(t *testing.T) {
	_, err := pgstore.Open(context.Background(), "postgres://user:supersecret@[bad")
	if err == nil || strings.Contains(err.Error(), "supersecret") {
		t.Fatalf("Open with bad DSN = %v", err)
	}
	_, err = pgstore.OpenBus(context.Background(), "postgres://user:supersecret@[bad", "")
	if err == nil || strings.Contains(err.Error(), "supersecret") {
		t.Fatalf("OpenBus with bad DSN = %v", err)
	}
}

func TestValidateChannel(t *testing.T) {
	for _, valid := range []string{"nsgo_realtime_events", "rt_1", "_chan"} {
		if err := pgstore.ValidateChannel(valid); err != nil {
			t.Errorf("ValidateChannel(%q) = %v, want nil", valid, err)
		}
	}
	for _, invalid := range []string{"", "1bad", "bad-chan", "bad; DROP TABLE x", strings.Repeat("a", 64)} {
		if err := pgstore.ValidateChannel(invalid); err == nil {
			t.Errorf("ValidateChannel(%q) succeeded, want error", invalid)
		}
	}
}

func TestPostgresTwoReplicasCrossDelivery(t *testing.T) {
	dsn := os.Getenv(dsnEnv)
	if dsn == "" {
		t.Skipf("set %s to a Postgres URL to run the Postgres bus tests", dsnEnv)
	}
	ctx := context.Background()
	store := openSchema(t)

	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	channel := "rt_bus_" + hex.EncodeToString(rnd[:])

	busA, err := pgstore.OpenBus(ctx, dsn, channel)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = busA.Close() })

	busB, err := pgstore.OpenBus(ctx, dsn, channel)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = busB.Close() })

	verify := func(_ context.Context, tok string) (string, error) {
		return tok, nil
	}
	svcA, err := realtime.NewService(realtime.Config{Verify: verify, Store: store, Bus: busA})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svcA.Close() })

	svcB, err := realtime.NewService(realtime.Config{Verify: verify, Store: store, Bus: busB})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svcB.Close() })

	srvB := httptest.NewServer(svcB.Handler())
	t.Cleanup(srvB.Close)

	wsURL := "ws" + strings.TrimPrefix(srvB.URL, "http") + "/v1/socket?device=dev-1"
	ws, err := wsclient.Dial(ctx, wsURL, wsclient.Options{
		Header:    http.Header{"Authorization": []string{"Bearer alice"}},
		Protocols: []string{realtime.Subprotocol},
	})
	if err != nil {
		t.Fatalf("dial replica B: %v", err)
	}
	t.Cleanup(func() { _ = ws.Close(wsclient.CloseNormal, "") })

	// Read welcome frame.
	waitEnvelope := func(wantType string) realtime.Envelope {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if msg, ok := ws.Recv(); ok {
				env, err := realtime.DecodeEnvelope(msg.Data)
				if err != nil {
					t.Fatalf("decode envelope: %v", err)
				}
				if env.Type == wantType {
					return env
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q frame", wantType)
		return realtime.Envelope{}
	}
	waitEnvelope(realtime.TypeWelcome)

	// Notify on replica A -> must reach Alice connected to replica B over Postgres LISTEN/NOTIFY.
	sent, err := svcA.Notify(ctx, realtime.Notification{
		To:         "alice",
		Code:       realtime.CodeFriendRequest,
		Subject:    "Cross-replica hello",
		Sender:     "bob",
		Content:    json.RawMessage(`{"replica":"A"}`),
		Persistent: true,
	})
	if err != nil {
		t.Fatalf("Notify on replica A: %v", err)
	}

	env := waitEnvelope(realtime.TypeNotification)
	var got realtime.Notification
	if err := realtime.DecodeBody(env.Body, &got); err != nil {
		t.Fatalf("decode notification body: %v", err)
	}
	if got.ID != sent.ID || got.Code != realtime.CodeFriendRequest || got.Subject != "Cross-replica hello" {
		t.Fatalf("got notification = %+v, want %+v", got, sent)
	}
}
