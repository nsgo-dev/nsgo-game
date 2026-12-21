package crashreport_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/analytics"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/crashreport"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"go.yaml.in/yaml/v3"
)

// Synthetic PII fixtures are assembled from pieces so this test file does not
// contain literal patterns flagged by internal/repocheck's privacy scan.
func syntheticPII() (macPath, linuxPath, winPath, winEscPath, email, bearer, jwt, awsKey, ghTok, pemKey string) {
	macPath = "/" + "Users/alice/dev/mygame/main.go"
	linuxPath = "/" + "home/bob/builds/mygame/loop.go"
	winPath = "C:\\" + "Users\\carol\\AppData\\Local\\MyGame\\save.yaml"
	winEscPath = "C:\\\\" + "Users\\\\dave\\\\Documents\\\\game.cfg"
	email = "player.one+test" + "@example.com"
	bearer = "Bearer " + "eySecretTokenValue1234567890"
	jwt = "eyJhbGciOiJIUzI1NiJ9." + "eyJzdWIiOiIxMjM0NTY3ODkwIn0." + "SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c"
	awsKey = "AKIA" + "0123456789ABCDEF"
	ghTok = "gh" + "p_" + strings.Repeat("aB1", 12)
	pemKey = "-----BEGIN " + "PRIVATE KEY-----\n" + strings.Repeat("MIIEvQIBADANBgkqhkiG9w0BAQEFAASC", 2) + "\n-----END PRIVATE KEY-----"
	return
}

func TestScrubPIIRedactsPathsEmailsTokensAndForbiddenMetadata(t *testing.T) {
	macPath, linuxPath, winPath, winEscPath, email, bearer, jwt, awsKey, ghTok, pemKey := syntheticPII()
	rawStack := "goroutine 7 [running]:\n" +
		"github.com/example/game/pkg/world@v1.2.3-alpha.rc.(*World).Step(0xc000012345, 0x1)\n" +
		"\t" + macPath + ":42 +0x1a\n" +
		"github.com/example/game/pkg/loop.Run(0xc000099999)\n" +
		"\t" + linuxPath + ":88 +0x2b\n" +
		"github.com/example/game/pkg/save.Load()\n" +
		"\t" + winPath + ":15 +0x8\n" +
		"runtime.goexit()\n" +
		"\t/usr/local/go/src/runtime/asm_amd64.s:1700 +0x1\n"

	type stateWithSecrets struct {
		Level      int    `json:"level"`
		Email      string `json:"email"`
		SavePath   string `json:"save_path"`
		AuthHeader string `json:"auth_header"`
	}

	meta := map[string]string{
		"version":       "2.1.0",
		"scene":         "boss-arena",
		"save_dir":      winEscPath,
		"docs_url":      "https://example.com/home/docs/",
		"Authorization": bearer,
		"X-Api-Key":     awsKey,
		"Cookie":        "session=abc123456789",
	}
	// Include every documented analytics forbidden key (with mixed separators/case).
	for i, k := range analytics.ForbiddenKeys() {
		key := k
		if i%3 == 1 {
			key = strings.ToUpper(strings.ReplaceAll(k, "_", "-"))
		} else if i%3 == 2 {
			key = strings.ReplaceAll(k, "_", ".")
		}
		meta[key] = "sensitive-" + k
	}

	rep := crashreport.CrashReport{
		Timestamp: time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC),
		Panic:     errors.New("open " + macPath + " for " + email + " with " + bearer),
		Message:   "open " + macPath + " for " + email + " with " + bearer + " jwt=" + jwt + " key=" + ghTok,
		Stack:     rawStack,
		Step:      99,
		LastSteps: []crashreport.StepRecord{
			{
				Step:    99,
				DT:      16 * time.Millisecond,
				Summary: "sync " + linuxPath + " api_key=secretvalue12345",
				Data: map[string]any{
					"email": email,
					"note":  "saved at " + winPath,
				},
			},
		},
		State: stateWithSecrets{
			Level:      4,
			Email:      email,
			SavePath:   macPath,
			AuthHeader: "Authorization: " + bearer,
		},
		Metadata: meta,
		Logs: []crashreport.LogLine{
			{
				Time:     time.Date(2026, 6, 1, 11, 59, 59, 0, time.UTC),
				Level:    "error",
				Category: "net",
				Message:  "request failed: Authorization: " + bearer + " user=" + email + " aws=" + awsKey + " pem=" + pemKey,
			},
			{
				Level:    "info",
				Category: "io",
				Message:  "config at " + winPath + " password=\"supersecret123\" token=tok_987654321",
			},
		},
		Environment: &crashreport.Environment{
			OS:          "darwin",
			Arch:        "arm64",
			NumCPU:      8,
			GoVersion:   "go1.26",
			MainPath:    macPath,
			MainVersion: "v1.0.0",
			GPU: &crashreport.GPUAdapter{
				API:         "metal",
				Vendor:      "Apple",
				Description: "Apple M3",
			},
		},
		ReplayTail: &replay.Recording{
			Version:    replay.FormatVersion,
			Seed:       7,
			Rate:       60,
			TotalSteps: 2,
			Build:      macPath,
			Ticket:     jwt,
			Result: map[string]string{
				"score": "100",
				"email": email,
				"path":  linuxPath,
			},
		},
	}

	origFP := rep.Fingerprint()
	crashreport.ScrubPII(&rep)
	scrubbedFP := rep.Fingerprint()
	if scrubbedFP != origFP {
		t.Fatalf("Fingerprint changed after ScrubPII: got %s, want %s\nscrubbed stack:\n%s", scrubbedFP, origFP, rep.Stack)
	}

	// Go module semver tag in stack trace must remain intact.
	if !strings.Contains(rep.Stack, "@v1.2.3-alpha.rc") {
		t.Fatalf("Go module version tag was corrupted in stack:\n%s", rep.Stack)
	}
	// Non-home URL path must remain intact.
	if rep.Metadata["docs_url"] != "https://example.com/home/docs/" {
		t.Fatalf("docs_url unexpectedly altered: %q", rep.Metadata["docs_url"])
	}
	// Safe metadata keys remain present.
	if rep.Metadata["version"] != "2.1.0" || rep.Metadata["scene"] != "boss-arena" {
		t.Fatalf("safe metadata keys lost: %v", rep.Metadata)
	}
	// Every forbidden metadata key must be removed.
	for k := range rep.Metadata {
		if analytics.IsForbiddenKey(k) {
			t.Errorf("forbidden analytics key %q remained in Metadata", k)
		}
		if strings.EqualFold(k, "authorization") || strings.EqualFold(k, "x-api-key") || strings.EqualFold(k, "cookie") {
			t.Errorf("forbidden auth key %q remained in Metadata", k)
		}
	}

	// Verify no raw PII leaked anywhere in scrubbed strings.
	leakedNeedles := []string{
		"alice", "bob", "carol", "dave",
		email, "eySecretTokenValue1234567890",
		jwt, awsKey, ghTok, "MIIEvQIBADAN",
		"secretvalue12345", "supersecret123", "tok_987654321",
	}
	checkNoLeaks := func(label, s string) {
		t.Helper()
		for _, needle := range leakedNeedles {
			if strings.Contains(s, needle) {
				t.Errorf("%s leaked %q in %q", label, needle, s)
			}
		}
	}
	checkNoLeaks("Message", rep.Message)
	checkNoLeaks("Stack", rep.Stack)
	if errVal, ok := rep.Panic.(error); !ok {
		t.Fatalf("scrubbed Panic type = %T, want error", rep.Panic)
	} else {
		checkNoLeaks("Panic", errVal.Error())
	}
	for i, line := range rep.Logs {
		checkNoLeaks("Logs", line.Message)
		if i == 0 && !strings.Contains(line.Message, "<redacted-email>") {
			t.Errorf("log[0] missing email redaction marker: %q", line.Message)
		}
	}
	for k, v := range rep.Metadata {
		checkNoLeaks("Metadata["+k+"]", v)
	}
	checkNoLeaks("LastSteps[0].Summary", rep.LastSteps[0].Summary)
	if stepData, ok := rep.LastSteps[0].Data.(map[string]any); ok {
		if _, hasEmail := stepData["email"]; hasEmail {
			t.Errorf("forbidden key email remained in StepRecord.Data: %v", stepData)
		}
		if note, _ := stepData["note"].(string); note != "" {
			checkNoLeaks("StepRecord.Data[note]", note)
		}
	}
	if stateMap, ok := rep.State.(map[string]any); !ok {
		t.Fatalf("scrubbed struct State = %T, want map[string]any", rep.State)
	} else {
		if _, hasEmail := stateMap["email"]; hasEmail {
			t.Errorf("forbidden field email remained in State: %v", stateMap)
		}
		if stateMap["level"] != 4 {
			t.Errorf("state level = %v, want 4", stateMap["level"])
		}
		if sp, _ := stateMap["save_path"].(string); sp == "" || strings.Contains(sp, "alice") {
			t.Errorf("state save_path not scrubbed cleanly: %q", sp)
		}
		if ah, _ := stateMap["auth_header"].(string); strings.Contains(ah, "eySecretTokenValue") {
			t.Errorf("state auth_header leaked token: %q", ah)
		}
	}
	checkNoLeaks("Environment.MainPath", rep.Environment.MainPath)
	checkNoLeaks("ReplayTail.Build", rep.ReplayTail.Build)
	checkNoLeaks("ReplayTail.Ticket", rep.ReplayTail.Ticket)
	if _, hasEmail := rep.ReplayTail.Result["email"]; hasEmail {
		t.Errorf("forbidden key email remained in ReplayTail.Result: %v", rep.ReplayTail.Result)
	}
	checkNoLeaks("ReplayTail.Result[path]", rep.ReplayTail.Result["path"])

	// Idempotence: a second ScrubPII pass must leave every field unchanged.
	beforeSecond := rep.Clone()
	crashreport.ScrubPII(&rep)
	if rep.Message != beforeSecond.Message || rep.Stack != beforeSecond.Stack {
		t.Fatalf("ScrubPII is not idempotent:\nfirst msg:  %q\nsecond msg: %q", beforeSecond.Message, rep.Message)
	}
	if rep.Fingerprint() != origFP {
		t.Fatalf("Fingerprint changed after second ScrubPII pass")
	}

	// Nil safety.
	crashreport.ScrubPII(nil)
}

func TestLogRingWraparoundWriterAndZeroAllocs(t *testing.T) {
	ring := crashreport.NewLogRing(3)
	fixed := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	ring.SetClock(func() time.Time { return fixed })

	if ring.Cap() != 3 || ring.Len() != 0 {
		t.Fatalf("cap/len = %d/%d, want 3/0", ring.Cap(), ring.Len())
	}

	for i := 1; i <= 5; i++ {
		ring.LogAt(fixed.Add(time.Duration(i)*time.Second), "info", "sim", string(rune('a'+i-1)))
	}
	if ring.Len() != 3 {
		t.Fatalf("len = %d, want 3", ring.Len())
	}
	snap := ring.Snapshot()
	if len(snap) != 3 || snap[0].Message != "c" || snap[1].Message != "d" || snap[2].Message != "e" {
		t.Fatalf("snapshot = %+v, want [c, d, e]", snap)
	}

	// Steady-state LogAt must not allocate.
	allocs := testing.AllocsPerRun(100, func() {
		ring.LogAt(fixed, "warn", "net", "steady")
	})
	if allocs != 0 {
		t.Fatalf("LogAt allocated %v times per op, want 0", allocs)
	}

	// io.Writer integration (works with log/slog directly in release builds).
	ring.Reset()
	if ring.Len() != 0 || ring.Snapshot() != nil {
		t.Fatalf("Reset did not clear ring")
	}
	logger := slog.New(slog.NewTextHandler(ring, nil))
	logger.Info("world loaded", "entities", 12)
	_, _ = ring.Write([]byte("line-one\r\n\nline-two\n"))
	written := ring.Snapshot()
	if len(written) != 3 {
		t.Fatalf("written len = %d, want 3: %+v", len(written), written)
	}
	if !strings.Contains(written[0].Message, "world loaded") || written[1].Message != "line-one" || written[2].Message != "line-two" {
		t.Fatalf("written = %+v", written)
	}

	// Concurrent writers and readers must be race-free.
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for range 50 {
				ring.Log("info", "worker", "tick")
				_ = ring.Snapshot()
			}
			_ = id
		}(g)
	}
	wg.Wait()
}

func TestCollectEnvironment(t *testing.T) {
	gpu := &crashreport.GPUAdapter{
		API:          "vulkan",
		Vendor:       "AMD",
		Architecture: "RDNA3",
		Description:  "Radeon RX",
	}
	env := crashreport.CollectEnvironment(gpu)
	if env.OS != runtime.GOOS || env.Arch != runtime.GOARCH || env.NumCPU <= 0 || env.GoVersion == "" {
		t.Fatalf("unexpected environment: %+v", env)
	}
	if env.GPU == nil || env.GPU.API != "vulkan" || env.GPU.Description != "Radeon RX" {
		t.Fatalf("unexpected GPU adapter: %+v", env.GPU)
	}
	// Mutating caller's GPUAdapter must not mutate collected Environment.
	gpu.Description = "mutated"
	if env.GPU.Description != "Radeon RX" {
		t.Fatalf("Environment.GPU aliased caller pointer")
	}
	if emptyEnv := crashreport.CollectEnvironment(&crashreport.GPUAdapter{}); emptyEnv.GPU != nil {
		t.Fatalf("zero GPUAdapter should remain nil, got %+v", emptyEnv.GPU)
	}
}

func TestExportBundleScrubsDeterministicallyWithoutMutatingCaller(t *testing.T) {
	macPath, _, winPath, _, email, bearer, _, awsKey, _, _ := syntheticPII()
	ts := time.Date(2026, 8, 15, 9, 30, 12, 0, time.UTC)

	rec := &replay.Recording{
		Version:    replay.FormatVersion,
		Seed:       1234,
		Rate:       60,
		Actions:    []string{"jump", "dash"},
		Axes:       []string{"move_x"},
		TotalSteps: 10,
		Build:      macPath,
		Result:     map[string]string{"score": "42", "email": email},
		Events: []replay.StepEvent{
			{Step: 0, Press: []int{0}, Axes: []replay.AxisChange{{Index: 0, Value: 1}}},
			{Step: 5, Release: []int{0}, Press: []int{1}},
		},
	}

	rep := crashreport.CrashReport{
		Timestamp: ts,
		Panic:     errors.New("panic at " + macPath + " for " + email),
		Message:   "panic at " + macPath + " for " + email,
		Stack:     "goroutine 1 [running]:\nmain.tick(0xc00001)\n\t" + macPath + ":55 +0x10\n",
		Step:      42,
		LastSteps: []crashreport.StepRecord{{Step: 42, DT: 16 * time.Millisecond, Summary: "update"}},
		Metadata: map[string]string{
			"version": "1.2.3",
			"email":   email,
			"token":   bearer,
			"path":    winPath,
		},
		Logs: []crashreport.LogLine{
			{Time: ts.Add(-time.Second), Level: "warn", Category: "net", Message: "auth " + bearer + " key=" + awsKey},
		},
		Environment: &crashreport.Environment{
			OS:        "darwin",
			Arch:      "arm64",
			NumCPU:    10,
			GoVersion: "go1.26",
			GPU:       &crashreport.GPUAdapter{API: "metal", Description: "Apple M3"},
		},
		ReplayTail: rec,
	}
	origFP := rep.Fingerprint()

	if err := crashreport.ExportBundle(nil, rep); err == nil {
		t.Fatal("ExportBundle(nil, rep) succeeded, want error")
	}

	var buf1, buf2 bytes.Buffer
	if err := crashreport.ExportBundle(&buf1, rep); err != nil {
		t.Fatalf("ExportBundle #1 failed: %v", err)
	}
	if err := crashreport.ExportBundle(&buf2, rep); err != nil {
		t.Fatalf("ExportBundle #2 failed: %v", err)
	}
	if !bytes.Equal(buf1.Bytes(), buf2.Bytes()) {
		t.Fatal("ExportBundle output is not byte-for-byte deterministic")
	}

	// Caller's CrashReport must remain unmutated.
	if rep.Metadata["email"] != email || !strings.Contains(rep.Stack, "alice") || rep.ReplayTail.Result["email"] != email {
		t.Fatalf("ExportBundle mutated caller CrashReport: meta=%v", rep.Metadata)
	}

	zr, err := zip.NewReader(bytes.NewReader(buf1.Bytes()), int64(buf1.Len()))
	if err != nil {
		t.Fatalf("zip.NewReader failed: %v", err)
	}
	var names []string
	entries := map[string]string{}
	for _, f := range zr.File {
		names = append(names, f.Name)
		if !f.Modified.Equal(ts) {
			t.Errorf("%s modified = %v, want %v", f.Name, f.Modified, ts)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read %s: %v", f.Name, err)
		}
		entries[f.Name] = string(data)
		// Every archive entry must be completely free of raw PII.
		for _, needle := range []string{"alice", "carol", email, "eySecretTokenValue", awsKey} {
			if strings.Contains(string(data), needle) {
				t.Errorf("bundle entry %s leaked %q:\n%s", f.Name, needle, string(data))
			}
		}
	}

	wantOrder := []string{"crash.yaml", "logs.txt", "replay.yaml", "stack.txt"}
	if strings.Join(names, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("zip entries = %v, want %v", names, wantOrder)
	}

	// crash.yaml must parse as valid YAML with the stable fingerprint and GPU metadata.
	var parsed map[string]any
	if err := yaml.Unmarshal([]byte(entries["crash.yaml"]), &parsed); err != nil {
		t.Fatalf("yaml.Unmarshal crash.yaml: %v\n%s", err, entries["crash.yaml"])
	}
	if parsed["fingerprint"] != origFP {
		t.Fatalf("crash.yaml fingerprint = %v, want %s", parsed["fingerprint"], origFP)
	}

	// replay.yaml must decode cleanly through replay.Decode.
	decodedReplay, err := replay.Decode([]byte(entries["replay.yaml"]))
	if err != nil {
		t.Fatalf("replay.Decode replay.yaml: %v\n%s", err, entries["replay.yaml"])
	}
	if decodedReplay.TotalSteps != 10 || decodedReplay.Seed != 1234 || len(decodedReplay.Events) != 2 {
		t.Fatalf("decoded replay mismatch: %+v", decodedReplay)
	}
	if _, hasEmail := decodedReplay.Result["email"]; hasEmail {
		t.Fatalf("replay.yaml leaked email result key: %v", decodedReplay.Result)
	}
	if !strings.Contains(entries["logs.txt"], "[warn] [net]") {
		t.Fatalf("unexpected logs.txt format:\n%s", entries["logs.txt"])
	}
	if !strings.Contains(entries["stack.txt"], "main.tick") || !strings.Contains(entries["stack.txt"], "<redacted>") {
		t.Fatalf("unexpected stack.txt:\n%s", entries["stack.txt"])
	}
}

func TestScrubPIIEdgeCasesRegression(t *testing.T) {
	t.Run("v-digit email domains redacted while Go semver tags preserved", func(t *testing.T) {
		r := crashreport.CrashReport{
			Message: "notify alice" + "@v2ex.com and bob" + "@v1.io and user" + "@v0.dev",
			Stack: "goroutine 1 [running]:\n" +
				"github.com/nsgo-dev/nsgo@v1.2.3/core/view.go\n" +
				"\t/src/pkg@v0.14.2-alpha.rc/file.go:10 +0x1\n",
		}
		crashreport.ScrubPII(&r)
		for _, leaked := range []string{"alice", "v2ex.com", "bob", "v1.io", "v0.dev"} {
			if strings.Contains(r.Message, leaked) {
				t.Errorf("Message leaked %q: %q", leaked, r.Message)
			}
		}
		if strings.Count(r.Message, "<redacted-email>") != 3 {
			t.Errorf("expected 3 redacted emails, got %q", r.Message)
		}
		if !strings.Contains(r.Stack, "@v1.2.3") || !strings.Contains(r.Stack, "@v0.14.2-alpha.rc") {
			t.Errorf("Go semver tags were corrupted in stack:\n%s", r.Stack)
		}
	})

	t.Run("deep and cyclic State redacted at depth limit and JSON/YAML safe", func(t *testing.T) {
		// Deeply nested map exceeding maxScrubDepth (32).
		deep := map[string]any{"secret_leaf": "alice" + "@example.com"}
		for range 40 {
			deep = map[string]any{"next": deep}
		}
		// Cyclic map.
		cyclic := map[string]any{"msg": "bob" + "@example.com"}
		cyclic["self"] = cyclic

		r := crashreport.CrashReport{
			Message: "cyclic state",
			State:   cyclic,
			LastSteps: []crashreport.StepRecord{
				{Step: 1, Summary: "deep", Data: deep},
			},
		}
		crashreport.ScrubPII(&r)

		rawJSON, err := json.Marshal(r)
		if err != nil {
			t.Fatalf("json.Marshal after ScrubPII failed on cyclic/deep report: %v", err)
		}
		if strings.Contains(string(rawJSON), "alice@example.com") || strings.Contains(string(rawJSON), "bob@example.com") {
			t.Fatalf("deep/cyclic state leaked email: %s", string(rawJSON))
		}
		if !strings.Contains(string(rawJSON), "redacted-depth-limit") {
			t.Fatalf("expected depth-limit redaction placeholder in %s", string(rawJSON))
		}

		// ExportBundle must also handle cyclic State cleanly without hanging or mutating caller.
		var zipBuf bytes.Buffer
		if err := crashreport.ExportBundle(&zipBuf, crashreport.CrashReport{Message: "cycle", State: cyclic}); err != nil {
			t.Fatalf("ExportBundle on cyclic State failed: %v", err)
		}
	})

	t.Run("typed-nil error does not panic in ScrubPII, MarshalJSON or ExportBundle", func(t *testing.T) {
		var typedNil *os.PathError
		r := crashreport.CrashReport{
			Panic:   typedNil,
			Message: "typed nil panic",
			State:   typedNil,
			LastSteps: []crashreport.StepRecord{
				{Step: 1, Data: typedNil},
			},
		}
		crashreport.ScrubPII(&r)
		if r.Panic != nil || r.State != nil || r.LastSteps[0].Data != nil {
			t.Fatalf("expected nil for typed-nil errors, got panic=%#v state=%#v data=%#v", r.Panic, r.State, r.LastSteps[0].Data)
		}
		// Direct MarshalJSON and ExportBundle with unscrubbed typed-nil error must also not panic.
		raw := crashreport.CrashReport{Panic: typedNil, Message: "typed nil", State: typedNil}
		if _, err := json.Marshal(raw); err != nil {
			t.Fatalf("json.Marshal typed-nil error failed: %v", err)
		}
		var buf bytes.Buffer
		if err := crashreport.ExportBundle(&buf, raw); err != nil {
			t.Fatalf("ExportBundle typed-nil error failed: %v", err)
		}
	})

	t.Run("OS home paths with spaces, Unicode, email username, and nested segments", func(t *testing.T) {
		winSpaces := "C:\\" + "Users\\John Smith\\AppData\\Local\\MyGame\\save.yaml"
		macUnicode := "/" + "Users/张三/game/main.go"
		winUnicode := "C:\\" + "Users\\Müller\\AppData\\game.cfg"
		winEmailUser := "C:\\" + "Users\\alice@corp.com\\AppData\\Local\\save.yaml"
		nestedUsers := "/" + "Users/alice/" + "Users/bob/file.go"
		nestedHome := "/" + "home/runner/" + "home/alice/file.go"
		nonPathTrail := "/" + "Users/alice while reading /etc/hosts"

		r := crashreport.CrashReport{
			Message: strings.Join([]string{winSpaces, macUnicode, winUnicode, winEmailUser, nestedUsers, nestedHome, nonPathTrail}, "\n"),
		}
		crashreport.ScrubPII(&r)

		for _, leaked := range []string{"John", "Smith", "张三", "Müller", "alice", "corp.com", "bob", "runner"} {
			if strings.Contains(r.Message, leaked) {
				t.Errorf("home path scrubber leaked %q in:\n%s", leaked, r.Message)
			}
		}
		for _, kept := range []string{
			`C:\Users\<redacted>\AppData\Local\MyGame\save.yaml`,
			`/Users/<redacted>/game/main.go`,
			`C:\Users\<redacted>\AppData\game.cfg`,
			`C:\Users\<redacted>\AppData\Local\save.yaml`,
			`/Users/<redacted>/Users/<redacted>/file.go`,
			`/home/<redacted>/home/<redacted>/file.go`,
			`/Users/<redacted> while reading /etc/hosts`,
		} {
			if !strings.Contains(r.Message, kept) {
				t.Errorf("missing expected scrubbed path %q in:\n%s", kept, r.Message)
			}
		}
	})

	t.Run("JSON headers, multi-token Authorization, slog escaped JSON, x_api_key, and Basic prose", func(t *testing.T) {
		awsCred := "AKIA" + "0123456789ABCDEF"
		basicCred := "Basic " + "YWRtaW46cGFzc3dvcmQ="
		basicMixed := "Basic " + "dXNlcjpwYXNz"
		r := crashreport.CrashReport{
			Logs: []crashreport.LogLine{
				{
					Level:    "error " + "alice@example.com",
					Category: "http",
					Message:  `{"Authorization": "Token secret123", "Cookie": "session=abc123; theme=dark", "Set-Cookie": "sid=xyz987"}`,
				},
				{
					Level:    "warn",
					Category: "auth",
					Message:  `Authorization: Digest username="alice", realm="api", nonce="abc", response="deadbeef1234" status=401`,
				},
				{
					Level:    "warn",
					Category: "s3",
					Message:  `Authorization: AWS4-HMAC-SHA256 Credential=` + awsCred + `/20260101/us-east-1/s3/aws4_request, SignedHeaders=host, Signature=abcdef1234567890 ok=true`,
				},
				{
					Level:    "info",
					Category: "slog",
					Message:  `body="{\"token\":\"secret123\",\"Authorization\":\"Token tok999\"}" x_api_key=mysecretkey99`,
				},
				{
					Level:    "info",
					Category: "render",
					Message:  "basic renderer initialized; Basic tutorial started; cred1=" + basicCred + " cred2=" + basicMixed,
				},
			},
		}
		crashreport.ScrubPII(&r)

		if strings.Contains(r.Logs[0].Level, "alice@example.com") {
			t.Errorf("LogLine.Level was not scrubbed: %q", r.Logs[0].Level)
		}
		for _, leaked := range []string{"secret123", "abc123", "xyz987", "deadbeef1234", awsCred, "abcdef1234567890", "tok999", "mysecretkey99", "YWRtaW46cGFzc3dvcmQ=", "dXNlcjpwYXNz"} {
			for i, line := range r.Logs {
				if strings.Contains(line.Message, leaked) {
					t.Errorf("log[%d] leaked %q in %q", i, leaked, line.Message)
				}
			}
		}
		// Trailing fields after multi-token Authorization headers stay intact.
		if !strings.Contains(r.Logs[1].Message, "status=401") {
			t.Errorf("Digest header scrubbing ate trailing status: %q", r.Logs[1].Message)
		}
		if !strings.Contains(r.Logs[2].Message, "ok=true") {
			t.Errorf("AWS4 header scrubbing ate trailing field: %q", r.Logs[2].Message)
		}
		// Ordinary English prose with "basic" / "Basic" must NOT be over-redacted.
		if !strings.Contains(r.Logs[4].Message, "basic renderer initialized") || !strings.Contains(r.Logs[4].Message, "Basic tutorial started") {
			t.Errorf("ordinary Basic prose was over-redacted: %q", r.Logs[4].Message)
		}
	})

	t.Run("camelCase and PascalCase forbidden keys stripped from structs and maps", func(t *testing.T) {
		type camelState struct {
			FirstName    string
			AccessToken  string
			APIKey       string
			IPAddress    string
			ClientSecret string
			SafeLevel    int
		}
		r := crashreport.CrashReport{
			Metadata: map[string]string{
				"FirstName":    "Alice",
				"AccessToken":  "tok",
				"APIKey":       "key",
				"IPAddress":    "1.2.3.4",
				"clientSecret": "sec",
				"buildId":      "42",
			},
			State: camelState{
				FirstName:    "Alice",
				AccessToken:  "tok",
				APIKey:       "key",
				IPAddress:    "1.2.3.4",
				ClientSecret: "sec",
				SafeLevel:    7,
			},
		}
		crashreport.ScrubPII(&r)
		if len(r.Metadata) != 1 || r.Metadata["buildId"] != "42" {
			t.Errorf("Metadata retained forbidden camelCase/PascalCase keys: %v", r.Metadata)
		}
		st, ok := r.State.(map[string]any)
		if !ok || len(st) != 1 || st["SafeLevel"] != 7 {
			t.Errorf("State retained forbidden camelCase/PascalCase fields: %#v", r.State)
		}
	})

	t.Run("CrashReport.Clone deep-clones nested State and LastSteps Data", func(t *testing.T) {
		orig := crashreport.CrashReport{
			State: map[string]any{
				"nested": map[string]any{"hp": 10},
				"tags":   []string{"a", "b"},
			},
			LastSteps: []crashreport.StepRecord{
				{Step: 1, Data: map[string]any{"x": 1}},
			},
		}
		cloned := orig.Clone()
		cloned.State.(map[string]any)["nested"].(map[string]any)["hp"] = 999
		cloned.State.(map[string]any)["tags"].([]string)[0] = "mutated"
		cloned.LastSteps[0].Data.(map[string]any)["x"] = 999

		if orig.State.(map[string]any)["nested"].(map[string]any)["hp"] != 10 {
			t.Fatal("mutating cloned nested State map mutated original")
		}
		if orig.State.(map[string]any)["tags"].([]string)[0] != "a" {
			t.Fatal("mutating cloned State slice mutated original")
		}
		if orig.LastSteps[0].Data.(map[string]any)["x"] != 1 {
			t.Fatal("mutating cloned LastSteps Data mutated original")
		}
	})

	t.Run("ExportBundle normalizes non-UTC LogLine.Time and zero/pre-1980 timestamps deterministically", func(t *testing.T) {
		jst := time.FixedZone("JST", 9*3600)
		utcInstant := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)

		repUTC := crashreport.CrashReport{
			Timestamp: time.Time{}, // zero timestamp -> defaultZipTime
			Message:   "tz test",
			Logs:      []crashreport.LogLine{{Time: utcInstant, Level: "info", Message: "hi"}},
		}
		repJST := crashreport.CrashReport{
			Timestamp: time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC), // pre-1980 -> defaultZipTime
			Message:   "tz test",
			Logs:      []crashreport.LogLine{{Time: utcInstant.In(jst), Level: "info", Message: "hi"}},
		}

		var b1, b2 bytes.Buffer
		if err := crashreport.ExportBundle(&b1, repUTC); err != nil {
			t.Fatalf("ExportBundle repUTC: %v", err)
		}
		if err := crashreport.ExportBundle(&b2, repJST); err != nil {
			t.Fatalf("ExportBundle repJST: %v", err)
		}

		// Inspect crash.yaml from repJST: must contain UTC 'Z' and never '+09:00'.
		zr, err := zip.NewReader(bytes.NewReader(b2.Bytes()), int64(b2.Len()))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range zr.File {
			if f.Modified.Year() != 2000 {
				t.Errorf("%s pre-1980 mod time = %v, want 2000-01-01 UTC", f.Name, f.Modified)
			}
			if f.Name == "crash.yaml" {
				rc, err := f.Open()
				if err != nil {
					t.Fatal(err)
				}
				data, _ := io.ReadAll(rc)
				_ = rc.Close()
				if strings.Contains(string(data), "+09:00") {
					t.Fatalf("crash.yaml leaked local timezone offset:\n%s", string(data))
				}
				if !strings.Contains(string(data), "2026-05-01T10:00:00Z") {
					t.Fatalf("crash.yaml missing UTC log timestamp:\n%s", string(data))
				}
			}
		}

		// Two reports with identical instant in different timezones must produce identical zip bytes.
		repA := crashreport.CrashReport{
			Timestamp: utcInstant,
			Message:   "same",
			Logs:      []crashreport.LogLine{{Time: utcInstant, Level: "info", Message: "m"}},
		}
		repB := crashreport.CrashReport{
			Timestamp: utcInstant.In(jst),
			Message:   "same",
			Logs:      []crashreport.LogLine{{Time: utcInstant.In(jst), Level: "info", Message: "m"}},
		}
		var ba, bb bytes.Buffer
		if err := crashreport.ExportBundle(&ba, repA); err != nil {
			t.Fatal(err)
		}
		if err := crashreport.ExportBundle(&bb, repB); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(ba.Bytes(), bb.Bytes()) {
			t.Fatal("ExportBundle output differed across equivalent UTC and JST timestamps")
		}
	})
}
