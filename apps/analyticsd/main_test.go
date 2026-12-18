//go:build !js && !wasip1

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/analytics"
)

func TestInitCreatesConfigAndCatalog(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "analytics.yaml")
	catPath := filepath.Join(dir, "catalog.yaml")
	var out, errBuf bytes.Buffer
	if err := run(context.Background(), []string{"init", "-config", cfgPath, "-catalog", catPath}, &out, &errBuf); err != nil {
		t.Fatalf("init: %v (%s)", err, errBuf.String())
	}
	cfgRaw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := analytics.ParseConfig(cfgRaw); err != nil {
		t.Fatalf("ParseConfig(init): %v", err)
	}
	catRaw, err := os.ReadFile(catPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := analytics.ParseCatalog(catRaw); err != nil {
		t.Fatalf("ParseCatalog(init): %v", err)
	}
	// Running init again refuses to overwrite.
	if err := run(context.Background(), []string{"init", "-config", cfgPath}, &out, &errBuf); err == nil {
		t.Fatal("expected init to refuse overwriting existing config")
	}
}

func TestServeFileSinkEndToEnd(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "analytics.yaml")
	catPath := filepath.Join(dir, "catalog.yaml")
	ksPath := filepath.Join(dir, "keys.yaml")
	dataDir := filepath.Join(dir, "events")

	var out, errBuf bytes.Buffer
	if err := run(context.Background(), []string{"init", "-config", cfgPath, "-catalog", catPath}, &out, &errBuf); err != nil {
		t.Fatalf("init: %v", err)
	}

	priv, err := authtoken.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := authtoken.NewSigner(priv, "https://accounts.example.com", "gameserver", 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	ksRaw, err := signer.KeySet().Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ksPath, ksRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	tok, _, err := signer.IssueFor("acct-99", analytics.DefaultAudience)
	if err != nil {
		t.Fatal(err)
	}

	// Pick an unused loopback port.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		var serveOut, serveErr bytes.Buffer
		done <- run(ctx, []string{
			"serve",
			"-config", cfgPath,
			"-catalog", catPath,
			"-keyset", ksPath,
			"-data", dataDir,
			"-addr", addr,
		}, &serveOut, &serveErr)
	}()

	endpoint := "http://" + addr + "/v1/events"
	httpSink, err := analytics.NewHTTPSink(analytics.HTTPSinkOptions{
		Endpoint: endpoint,
		Token:    func() string { return tok },
	})
	if err != nil {
		t.Fatal(err)
	}
	evTime := time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC)
	line, _ := json.Marshal(analytics.Event{
		Name:       "level_complete",
		Properties: map[string]any{"level": 7, "won": true},
		Time:       evTime,
		Install:    "inst-d",
		Session:    "sess-d",
		Seq:        1,
	})
	batch := append(line, '\n')

	// Poll briefly until listener is accepting connections.
	var postErr error
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		postErr = httpSink(batch)
		if postErr == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if postErr != nil {
		cancel()
		t.Fatalf("post to analyticsd failed: %v", postErr)
	}
	// Retry duplicate is accepted idempotently.
	if err := httpSink(batch); err != nil {
		cancel()
		t.Fatalf("duplicate retry failed: %v", err)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve exited with error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("analyticsd did not shut down cleanly")
	}

	recs, err := analytics.ReadDay(dataDir, "2026-12-01")
	if err != nil {
		t.Fatalf("ReadDay: %v", err)
	}
	if len(recs) != 1 || recs[0].Account != "acct-99" || recs[0].Name != "level_complete" {
		t.Fatalf("stored records = %+v", recs)
	}
}
