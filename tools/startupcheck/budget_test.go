package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sampleBudget() Budget {
	return Budget{
		Version:  FormatVersion,
		Target:   "examples/starburst",
		Platform: "web",
		NetworkProfile: &NetworkProfile{
			Name:        "slow-4g",
			DownloadBPS: 200000,
			UploadBPS:   93750,
			LatencyMs:   150,
		},
		MaxFirstFrameMs:    30000,
		MaxFirstPlayableMs: 32000,
		Note:               "test budget",
	}
}

func TestBudgetEncodeDecodeRoundTrip(t *testing.T) {
	want := sampleBudget()
	raw, err := EncodeBudget(want)
	if err != nil {
		t.Fatalf("EncodeBudget: %v", err)
	}
	got, err := DecodeBudget(raw)
	if err != nil {
		t.Fatalf("DecodeBudget: %v", err)
	}
	reencoded, err := EncodeBudget(got)
	if err != nil {
		t.Fatalf("re-EncodeBudget: %v", err)
	}
	if !bytes.Equal(raw, reencoded) {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", reencoded, raw)
	}
}

func TestDecodeBudgetRejectsInvalidAndUnknownFields(t *testing.T) {
	cases := []struct {
		name string
		json string
	}{
		{
			name: "unknown_field",
			json: `{"version":1,"target":"examples/starburst","platform":"web","max_first_frame_ms":1000,"max_first_playable_ms":1200,"extra":true}`,
		},
		{
			name: "wrong_version",
			json: `{"version":2,"target":"examples/starburst","platform":"web","max_first_frame_ms":1000,"max_first_playable_ms":1200}`,
		},
		{
			name: "missing_target",
			json: `{"version":1,"target":"","platform":"web","max_first_frame_ms":1000,"max_first_playable_ms":1200}`,
		},
		{
			name: "bad_platform",
			json: `{"version":1,"target":"examples/starburst","platform":"ios","max_first_frame_ms":1000,"max_first_playable_ms":1200}`,
		},
		{
			name: "playable_before_frame_limit",
			json: `{"version":1,"target":"examples/starburst","platform":"web","max_first_frame_ms":2000,"max_first_playable_ms":1500}`,
		},
		{
			name: "non_positive_limit",
			json: `{"version":1,"target":"examples/starburst","platform":"web","max_first_frame_ms":0,"max_first_playable_ms":1500}`,
		},
		{
			name: "bad_network_profile",
			json: `{"version":1,"target":"examples/starburst","platform":"web","network_profile":{"name":"slow-4g","download_bps":0,"upload_bps":100,"latency_ms":150},"max_first_frame_ms":1000,"max_first_playable_ms":1200}`,
		},
		{
			name: "trailing_tokens",
			json: `{"version":1,"target":"examples/starburst","platform":"web","max_first_frame_ms":1000,"max_first_playable_ms":1200} {}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := DecodeBudget([]byte(tc.json)); err == nil {
				t.Fatalf("DecodeBudget(%s) succeeded, want error", tc.name)
			}
		})
	}
}

func TestEvaluateBudgetAndMarkOrdering(t *testing.T) {
	budget := sampleBudget()

	t.Run("pass", func(t *testing.T) {
		rep := Evaluate(budget, Measurement{
			WasmResponseEndMs: 22100,
			WasmTransferBytes: 4600000,
			WasmEncoding:      "br",
			FirstFrameMs:      23400,
			FirstPlayableMs:   23500,
		})
		if !rep.Passed || len(rep.Violations) != 0 {
			t.Fatalf("Evaluate = %+v, want pass", rep)
		}
		md := FormatMarkdown(rep)
		for _, want := range []string{
			"### Startup Time Budget — PASS",
			"`examples/starburst` (`web`)",
			"`slow-4g`",
			"| Time to first frame | 23400.0 ms | 30000.0 ms |",
			"| Time to first playable | 23500.0 ms | 32000.0 ms |",
			"4.39 MiB (br)",
		} {
			if !strings.Contains(md, want) {
				t.Fatalf("FormatMarkdown missing %q:\n%s", want, md)
			}
		}
		txt := FormatText(rep)
		if !strings.Contains(txt, "Startup budget [PASS]") {
			t.Fatalf("FormatText = %q, want PASS", txt)
		}
	})

	t.Run("exceeded", func(t *testing.T) {
		rep := Evaluate(budget, Measurement{
			FirstFrameMs:    31000,
			FirstPlayableMs: 33500,
		})
		if rep.Passed || len(rep.Violations) != 2 {
			t.Fatalf("Evaluate = %+v, want 2 violations", rep)
		}
		md := FormatMarkdown(rep)
		if !strings.Contains(md, "### Startup Time Budget — FAIL") || !strings.Contains(md, "**Violations:**") {
			t.Fatalf("FormatMarkdown missing failure details:\n%s", md)
		}
	})

	t.Run("inverted_marks", func(t *testing.T) {
		rep := Evaluate(budget, Measurement{
			FirstFrameMs:    12000,
			FirstPlayableMs: 11000,
		})
		if rep.Passed || len(rep.Violations) != 1 || !strings.Contains(rep.Violations[0], "precedes") {
			t.Fatalf("Evaluate inverted marks = %+v, want ordering violation", rep)
		}
	})
}

func TestDecodeMeasurementRejectsUnknownAndInvalid(t *testing.T) {
	if _, err := DecodeMeasurement([]byte(`{"first_frame_ms":100,"first_playable_ms":120,"bogus":1}`)); err == nil {
		t.Fatal("DecodeMeasurement accepted unknown field")
	}
	if _, err := DecodeMeasurement([]byte(`{"first_frame_ms":200,"first_playable_ms":150}`)); err == nil {
		t.Fatal("DecodeMeasurement accepted inverted mark order")
	}
	if _, err := DecodeMeasurement([]byte(`{"first_frame_ms":0,"first_playable_ms":150}`)); err == nil {
		t.Fatal("DecodeMeasurement accepted zero first_frame_ms")
	}
}

func TestRepositoryStartupBudgetFileIsValid(t *testing.T) {
	for _, tc := range []struct {
		file   string
		target string
	}{
		{"startup-budget.json", "examples/starburst"},
		{"tap2d-startup-budget.json", "template/tap2d/template"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			budgetPath := filepath.Join("..", "..", "benchmarks", tc.file)
			b, err := LoadBudget(budgetPath)
			if err != nil {
				t.Fatalf("LoadBudget(%s): %v", budgetPath, err)
			}
			if b.Target != tc.target || b.Platform != "web" || b.NetworkProfile == nil {
				t.Fatalf("unexpected repo startup budget: %+v", b)
			}
		})
	}
}

func TestRunCLIExitCodes(t *testing.T) {
	dir := t.TempDir()
	budgetFile := filepath.Join(dir, "budget.json")
	raw, err := EncodeBudget(sampleBudget())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(budgetFile, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"-budget", budgetFile, "-json"}, strings.NewReader(`{"first_frame_ms":1000,"first_playable_ms":1100}`), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("passing run exited %d (stderr=%q)", code, stderr.String())
	}
	var rep Report
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil || !rep.Passed {
		t.Fatalf("json output = %q (err=%v)", stdout.String(), err)
	}

	stdout.Reset()
	stderr.Reset()
	code = run([]string{"-budget", budgetFile, "-markdown"}, strings.NewReader(`{"first_frame_ms":35000,"first_playable_ms":36000}`), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("failing run exited %d, want 1", code)
	}
	if !strings.Contains(stdout.String(), "### Startup Time Budget — FAIL") {
		t.Fatalf("markdown output missing FAIL heading: %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = run([]string{"-json", "-markdown"}, strings.NewReader(`{}`), &stdout, &stderr)
	if code != 2 {
		t.Fatalf("conflicting flags exited %d, want 2", code)
	}
}

func TestBundleHandlerContentEncodingNegotiation(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app.wasm"), []byte("raw-wasm"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app.wasm.br"), []byte("br-wasm"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app.wasm.gz"), []byte("gz-wasm"), 0o644); err != nil {
		t.Fatal(err)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	h := newBundleHandler(root)
	for _, tc := range []struct {
		accept   string
		wantEnc  string
		wantBody string
	}{
		{"gzip, deflate, br", "br", "br-wasm"},
		{"gzip, deflate", "gzip", "gz-wasm"},
		{"identity", "", "raw-wasm"},
	} {
		req := httptest.NewRequest(http.MethodGet, "/app.wasm", nil)
		req.Header.Set("Accept-Encoding", tc.accept)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("accept=%q status=%d", tc.accept, rec.Code)
		}
		if got := rec.Header().Get("Content-Type"); got != "application/wasm" {
			t.Fatalf("accept=%q Content-Type=%q, want application/wasm", tc.accept, got)
		}
		if got := rec.Header().Get("Content-Encoding"); got != tc.wantEnc {
			t.Fatalf("accept=%q Content-Encoding=%q, want %q", tc.accept, got, tc.wantEnc)
		}
		if got := rec.Body.String(); got != tc.wantBody {
			t.Fatalf("accept=%q body=%q, want %q", tc.accept, got, tc.wantBody)
		}
	}
}

func TestBundleHandlerStaysInsideRoot(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "bundle")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "secret.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(parent, "secret.txt"), filepath.Join(dir, "link.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	h := newBundleHandler(root)
	for _, target := range []string{"/link.txt", "/../secret.txt"} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.URL.Path = target
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s status=%d body=%q, want 404", target, rec.Code, rec.Body.String())
		}
	}
}
