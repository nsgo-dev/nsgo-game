package sizecheck

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
)

func TestMeasureWasmAndBudgetEvaluation(t *testing.T) {
	payload := bytes.Repeat([]byte("wasm-section-payload-0123456789abcdef"), 512)
	m, err := MeasureWasm(payload)
	if err != nil {
		t.Fatalf("MeasureWasm: %v", err)
	}
	if m.RawBytes != int64(len(payload)) {
		t.Fatalf("RawBytes = %d, want %d", m.RawBytes, len(payload))
	}
	if m.GzipBytes <= 0 || m.GzipBytes >= m.RawBytes {
		t.Fatalf("GzipBytes = %d, expected compressed size between 1 and %d", m.GzipBytes, m.RawBytes)
	}

	okBudget := BudgetFile{
		Target:       "./internal/sizeprobe",
		MaxRawBytes:  m.RawBytes + 1024,
		MaxGzipBytes: m.GzipBytes + 256,
	}
	if rep := EvaluateBudget(okBudget, m); !rep.Passed() {
		t.Fatalf("expected pass within budget, got:\n%s", FormatBudgetReport(rep))
	}

	// Exceed raw budget.
	tightRaw := okBudget
	tightRaw.MaxRawBytes = m.RawBytes - 1
	rep := EvaluateBudget(tightRaw, m)
	if rep.Passed() || !strings.Contains(FormatBudgetReport(rep), "raw wasm size") {
		t.Fatalf("expected raw size violation, got:\n%s", FormatBudgetReport(rep))
	}

	// Exceed gzip budget.
	tightGzip := okBudget
	tightGzip.MaxGzipBytes = m.GzipBytes - 1
	rep = EvaluateBudget(tightGzip, m)
	if rep.Passed() || !strings.Contains(FormatBudgetReport(rep), "gzipped wasm size") {
		t.Fatalf("expected gzip size violation, got:\n%s", FormatBudgetReport(rep))
	}
}

func TestLoadBudget(t *testing.T) {
	for _, name := range []string{"web-budget.json", "web3d-budget.json", "caverun-web-budget.json", "tap2d-web-budget.json"} {
		p := filepath.Join("..", "..", "..", "tools", "benchmarks", name)
		b, err := LoadBudget(p)
		if err != nil {
			t.Fatalf("LoadBudget(%s): %v", p, err)
		}
		if b.Target == "" || b.MaxRawBytes <= 0 || b.MaxGzipBytes <= 0 || b.Note == "" {
			t.Fatalf("%s: unexpected budget file contents: %+v", name, b)
		}
	}
	// Verify LoadBudget returns an error cleanly for missing files.
	if _, err := LoadBudget(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("expected error for missing budget file")
	}
}

func TestWasmDeltaAndLoadWasmBaseline(t *testing.T) {
	budget := BudgetFile{
		Target:       "./internal/sizeprobe",
		MaxRawBytes:  1024 * 1024,
		MaxGzipBytes: 512 * 1024,
	}
	base := Measurement{RawBytes: 100 * 1024, GzipBytes: 40 * 1024}
	cur := Measurement{RawBytes: 104 * 1024, GzipBytes: 38 * 1024}

	withoutDelta := EvaluateBudget(budget, cur)
	if strings.Contains(FormatWasmMarkdownReport(withoutDelta), "| Delta |") {
		t.Fatalf("markdown report without baseline should not include Delta column:\n%s", FormatWasmMarkdownReport(withoutDelta))
	}

	withDelta := CompareWasm(withoutDelta, base)
	if withDelta.Delta == nil || withDelta.Delta.RawBytes != 4096 || withDelta.Delta.GzipBytes != -2048 {
		t.Fatalf("unexpected delta: %+v", withDelta.Delta)
	}
	text := FormatBudgetReport(withDelta)
	if !strings.Contains(text, "[delta: +4.00 KiB (+4.00%)]") || !strings.Contains(text, "[delta: -2.00 KiB (-5.00%)]") {
		t.Fatalf("unexpected text report with delta:\n%s", text)
	}
	md := FormatWasmMarkdownReport(withDelta)
	if !strings.Contains(md, "| Metric | Measured | Delta | Budget | Usage |") ||
		!strings.Contains(md, "+4.00 KiB (+4.00%)") ||
		!strings.Contains(md, "-2.00 KiB (-5.00%)") {
		t.Fatalf("unexpected markdown report with delta:\n%s", md)
	}

	same := CompareWasm(EvaluateBudget(budget, base), base)
	if !strings.Contains(FormatWasmMarkdownReport(same), "0 B (0.00%)") {
		t.Fatalf("expected zero delta formatting, got:\n%s", FormatWasmMarkdownReport(same))
	}

	dir := t.TempDir()
	valid := filepath.Join(dir, "base-wasm.json")
	if err := os.WriteFile(valid, []byte(`{"kind":"wasm","measured":{"raw_bytes":102400,"gzip_bytes":40960},"passed":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadWasmBaseline(valid)
	if err != nil {
		t.Fatalf("LoadWasmBaseline: %v", err)
	}
	if loaded != base {
		t.Fatalf("loaded = %+v, want %+v", loaded, base)
	}

	wrongKind := filepath.Join(dir, "wrong-kind.json")
	if err := os.WriteFile(wrongKind, []byte(`{"kind":"aab","measured":{"raw_bytes":102400,"gzip_bytes":40960}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadWasmBaseline(wrongKind); err == nil {
		t.Fatal("expected error for non-wasm baseline kind")
	}

	emptyMeasured := filepath.Join(dir, "empty.json")
	if err := os.WriteFile(emptyMeasured, []byte(`{"kind":"wasm"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadWasmBaseline(emptyMeasured); err == nil {
		t.Fatal("expected error when measured raw_bytes is missing")
	}

	missing := filepath.Join(dir, "missing.json")
	_, err = LoadWasmBaseline(missing)
	loaderrtest.Expect(t, err, missing, 0)
}
