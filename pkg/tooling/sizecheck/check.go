// Package sizecheck is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package sizecheck measures a built package (a WebAssembly binary, an Android AAB or APK, or an iOS IPA) and checks it against a size budget, the checks behind `game size`. It also finds and measures the packages `nsgo build` writes under an output directory, which the editor's Build and Release screen reports.
package sizecheck

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// BudgetFile is the JSON schema stored in benchmarks/web-budget.json.
type BudgetFile struct {
	Target       string `json:"target"`
	LDFlags      string `json:"ldflags"`
	MaxRawBytes  int64  `json:"max_raw_bytes"`
	MaxGzipBytes int64  `json:"max_gzip_bytes"`
	Note         string `json:"note,omitempty"`
}

// Measurement stores measured raw and gzip-compressed WebAssembly sizes.
type Measurement struct {
	RawBytes  int64 `json:"raw_bytes"`
	GzipBytes int64 `json:"gzip_bytes"`
}

// WasmDelta stores byte differences between a current WebAssembly Measurement
// and a baseline Measurement.
type WasmDelta struct {
	Baseline  Measurement `json:"baseline"`
	RawBytes  int64       `json:"raw_bytes"`
	GzipBytes int64       `json:"gzip_bytes"`
}

// BudgetReport holds the result of comparing a Measurement against a BudgetFile.
type BudgetReport struct {
	Budget     BudgetFile  `json:"budget"`
	Measured   Measurement `json:"measured"`
	Delta      *WasmDelta  `json:"delta,omitempty"`
	Violations []string    `json:"violations,omitempty"`
}

// CompareWasm attaches a byte delta against baseline to rep.
func CompareWasm(rep BudgetReport, baseline Measurement) BudgetReport {
	rep.Delta = &WasmDelta{
		Baseline:  baseline,
		RawBytes:  rep.Measured.RawBytes - baseline.RawBytes,
		GzipBytes: rep.Measured.GzipBytes - baseline.GzipBytes,
	}
	return rep
}

// Passed reports whether both raw and gzipped sizes are within budget.
func (r BudgetReport) Passed() bool {
	return len(r.Violations) == 0
}

// MeasureWasm returns the raw and gzipped (BestCompression) byte sizes of wasm.
func MeasureWasm(wasm []byte) (Measurement, error) {
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return Measurement{}, err
	}
	if _, err := gz.Write(wasm); err != nil {
		_ = gz.Close()
		return Measurement{}, err
	}
	if err := gz.Close(); err != nil {
		return Measurement{}, err
	}
	return Measurement{
		RawBytes:  int64(len(wasm)),
		GzipBytes: int64(buf.Len()),
	}, nil
}

// EvaluateBudget checks got against budget and returns a BudgetReport.
func EvaluateBudget(budget BudgetFile, got Measurement) BudgetReport {
	rep := BudgetReport{
		Budget:   budget,
		Measured: got,
	}
	if budget.MaxRawBytes > 0 && got.RawBytes > budget.MaxRawBytes {
		rep.Violations = append(rep.Violations, fmt.Sprintf("raw wasm size %s exceeds budget %s (+%s)",
			formatBytes(got.RawBytes), formatBytes(budget.MaxRawBytes), formatBytes(got.RawBytes-budget.MaxRawBytes)))
	}
	if budget.MaxGzipBytes > 0 && got.GzipBytes > budget.MaxGzipBytes {
		rep.Violations = append(rep.Violations, fmt.Sprintf("gzipped wasm size %s exceeds budget %s (+%s)",
			formatBytes(got.GzipBytes), formatBytes(budget.MaxGzipBytes), formatBytes(got.GzipBytes-budget.MaxGzipBytes)))
	}
	return rep
}

// FormatBudgetReport renders a human-readable summary of rep.
func FormatBudgetReport(rep BudgetReport) string {
	var b strings.Builder
	status := "PASS"
	if !rep.Passed() {
		status = "FAIL"
	}
	fmt.Fprintf(&b, "WebAssembly size budget [%s] (target: %s)\n", status, rep.Budget.Target)
	rawLine := fmt.Sprintf("  raw:  %s / %s (%.1f%%)",
		formatBytes(rep.Measured.RawBytes),
		formatBytes(rep.Budget.MaxRawBytes),
		pctOf(rep.Measured.RawBytes, rep.Budget.MaxRawBytes))
	gzipLine := fmt.Sprintf("  gzip: %s / %s (%.1f%%)",
		formatBytes(rep.Measured.GzipBytes),
		formatBytes(rep.Budget.MaxGzipBytes),
		pctOf(rep.Measured.GzipBytes, rep.Budget.MaxGzipBytes))
	if rep.Delta != nil {
		rawLine += fmt.Sprintf(" [delta: %s]", formatSignedDelta(rep.Delta.RawBytes, rep.Delta.Baseline.RawBytes))
		gzipLine += fmt.Sprintf(" [delta: %s]", formatSignedDelta(rep.Delta.GzipBytes, rep.Delta.Baseline.GzipBytes))
	}
	fmt.Fprintln(&b, rawLine)
	fmt.Fprintln(&b, gzipLine)
	for _, v := range rep.Violations {
		fmt.Fprintf(&b, "  -> %s\n", v)
	}
	return b.String()
}

func formatBytes(n int64) string {
	const mib = 1024 * 1024
	const kib = 1024
	switch {
	case n >= mib:
		return fmt.Sprintf("%.2f MiB (%d B)", float64(n)/mib, n)
	case n >= kib:
		return fmt.Sprintf("%.2f KiB (%d B)", float64(n)/kib, n)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func formatBytesCompact(n int64) string {
	const mib = 1024 * 1024
	const kib = 1024
	switch {
	case n >= mib:
		return fmt.Sprintf("%.2f MiB", float64(n)/mib)
	case n >= kib:
		return fmt.Sprintf("%.2f KiB", float64(n)/kib)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func formatSignedDelta(delta, base int64) string {
	if delta == 0 {
		return "0 B (0.00%)"
	}
	sign := "+"
	abs := delta
	if delta < 0 {
		sign = "-"
		abs = -delta
	}
	if base > 0 {
		pct := (float64(abs) / float64(base)) * 100
		return fmt.Sprintf("%s%s (%s%.2f%%)", sign, formatBytesCompact(abs), sign, pct)
	}
	if delta > 0 {
		return fmt.Sprintf("+%s (new)", formatBytesCompact(abs))
	}
	return fmt.Sprintf("-%s", formatBytesCompact(abs))
}

func pctOf(val, limit int64) float64 {
	if limit <= 0 {
		return 0
	}
	return (float64(val) / float64(limit)) * 100
}

// LoadBudget reads and decodes a BudgetFile from path. Its errors are *loaderr.Error values that name path, with the line of the problem and how to fix it.
func LoadBudget(path string) (BudgetFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return BudgetFile{}, loaderr.Locate(err, path, nil, "check the budget file path")
	}
	var bf BudgetFile
	if err := json.Unmarshal(data, &bf); err != nil {
		return BudgetFile{}, loaderr.Locate(err, path, data, "correct the budget file; see https://nsgo.games/docs/package-size-budgets/")
	}
	return bf, nil
}

// LoadWasmBaseline reads a WebAssembly Measurement from a JSON report produced
// by `game size -kind wasm -json`. Its errors are *loaderr.Error values that
// name path.
func LoadWasmBaseline(path string) (Measurement, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Measurement{}, loaderr.Locate(err, path, nil, "check the baseline report path")
	}
	var payload struct {
		Kind     PackageKind `json:"kind"`
		Measured Measurement `json:"measured"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return Measurement{}, loaderr.Locate(err, path, data, "pass a JSON report generated by game size -kind wasm -json")
	}
	if payload.Kind != "" && payload.Kind != PackageKindWasm {
		return Measurement{}, loaderr.Locate(fmt.Errorf("baseline report has kind %q, expected %q", payload.Kind, PackageKindWasm), path, data, "pass a WebAssembly report generated by game size -kind wasm -json")
	}
	if payload.Measured.RawBytes <= 0 {
		return Measurement{}, loaderr.Locate(fmt.Errorf("baseline report has no measured raw_bytes"), path, data, "pass a JSON report generated by game size -kind wasm -json")
	}
	return payload.Measured, nil
}
