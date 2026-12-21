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

	"github.com/andybalholm/brotli"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// DefaultWasmBrotliLevel is the Brotli compression quality MeasureWasm uses, matching NSGo's web builder.
const DefaultWasmBrotliLevel = 8

// BudgetFile is the JSON schema stored in benchmarks/web-budget.json.
type BudgetFile struct {
	Target                     string `json:"target"`
	LDFlags                    string `json:"ldflags"`
	MaxRawBytes                int64  `json:"max_raw_bytes"`
	MaxGzipBytes               int64  `json:"max_gzip_bytes"`
	MaxBrotliBytes             int64  `json:"max_brotli_bytes,omitempty"`
	MaxMiniGameMainBytes       int64  `json:"max_minigame_main_bytes,omitempty"`
	MaxMiniGameSubpackageBytes int64  `json:"max_minigame_subpackage_bytes,omitempty"`
	TopPackages                int    `json:"top_packages,omitempty"`
	TopSymbols                 int    `json:"top_symbols,omitempty"`
	Note                       string `json:"note,omitempty"`
}

// Measurement stores measured raw, gzip-compressed, and Brotli-compressed WebAssembly sizes.
type Measurement struct {
	RawBytes    int64 `json:"raw_bytes"`
	GzipBytes   int64 `json:"gzip_bytes"`
	BrotliBytes int64 `json:"brotli_bytes"`
}

// WasmDelta stores byte differences between a current WebAssembly report
// and a baseline WebAssembly report.
type WasmDelta struct {
	Baseline    Measurement        `json:"baseline"`
	RawBytes    int64              `json:"raw_bytes"`
	GzipBytes   int64              `json:"gzip_bytes"`
	BrotliBytes int64              `json:"brotli_bytes"`
	Packages    []PackageSizeDelta `json:"packages,omitempty"`
	Symbols     []SymbolSizeDelta  `json:"symbols,omitempty"`
}

// WasmBaseline holds the measured sizes and optional attribution loaded from a prior `game size -kind wasm -json` report.
type WasmBaseline struct {
	Measured    Measurement      `json:"measured"`
	Attribution *WasmAttribution `json:"attribution,omitempty"`
}

// BudgetReport holds the result of comparing a Measurement against a BudgetFile.
type BudgetReport struct {
	Budget      BudgetFile       `json:"budget"`
	Measured    Measurement      `json:"measured"`
	Attribution *WasmAttribution `json:"attribution,omitempty"`
	Delta       *WasmDelta       `json:"delta,omitempty"`
	Violations  []string         `json:"violations,omitempty"`
}

// CompareWasm attaches a byte delta against baseline to rep.
func CompareWasm(rep BudgetReport, baseline Measurement) BudgetReport {
	return CompareWasmReport(rep, WasmBaseline{Measured: baseline})
}

// CompareWasmReport attaches size and package/symbol attribution deltas against baseline to rep.
func CompareWasmReport(rep BudgetReport, baseline WasmBaseline) BudgetReport {
	delta := &WasmDelta{
		Baseline:    baseline.Measured,
		RawBytes:    rep.Measured.RawBytes - baseline.Measured.RawBytes,
		GzipBytes:   rep.Measured.GzipBytes - baseline.Measured.GzipBytes,
		BrotliBytes: rep.Measured.BrotliBytes - baseline.Measured.BrotliBytes,
	}
	if rep.Attribution != nil && baseline.Attribution != nil {
		delta.Packages = computePackageDeltas(rep.Attribution.TopPackages, baseline.Attribution.TopPackages)
		delta.Symbols = computeSymbolDeltas(rep.Attribution.TopSymbols, baseline.Attribution.TopSymbols)
	}
	rep.Delta = delta
	return rep
}

// Passed reports whether all configured WebAssembly budgets passed.
func (r BudgetReport) Passed() bool {
	return len(r.Violations) == 0
}

// MeasureWasm returns the raw, gzipped (BestCompression), and Brotli-compressed (DefaultWasmBrotliLevel) byte sizes of wasm.
func MeasureWasm(wasm []byte) (Measurement, error) {
	var gzBuf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&gzBuf, gzip.BestCompression)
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

	var brBuf bytes.Buffer
	br := brotli.NewWriterLevel(&brBuf, DefaultWasmBrotliLevel)
	if _, err := br.Write(wasm); err != nil {
		_ = br.Close()
		return Measurement{}, err
	}
	if err := br.Close(); err != nil {
		return Measurement{}, err
	}

	return Measurement{
		RawBytes:    int64(len(wasm)),
		GzipBytes:   int64(gzBuf.Len()),
		BrotliBytes: int64(brBuf.Len()),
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
	if budget.MaxBrotliBytes > 0 && got.BrotliBytes > budget.MaxBrotliBytes {
		rep.Violations = append(rep.Violations, fmt.Sprintf("brotli wasm size %s exceeds budget %s (+%s)",
			formatBytes(got.BrotliBytes), formatBytes(budget.MaxBrotliBytes), formatBytes(got.BrotliBytes-budget.MaxBrotliBytes)))
	}
	if budget.MaxMiniGameMainBytes > 0 && got.BrotliBytes > budget.MaxMiniGameMainBytes {
		rep.Violations = append(rep.Violations, fmt.Sprintf("brotli wasm size %s exceeds mini-game main-package cap %s (+%s)",
			formatBytes(got.BrotliBytes), formatBytes(budget.MaxMiniGameMainBytes), formatBytes(got.BrotliBytes-budget.MaxMiniGameMainBytes)))
	}
	if budget.MaxMiniGameSubpackageBytes > 0 && got.BrotliBytes > budget.MaxMiniGameSubpackageBytes {
		rep.Violations = append(rep.Violations, fmt.Sprintf("brotli wasm size %s exceeds mini-game subpackage cap %s (+%s)",
			formatBytes(got.BrotliBytes), formatBytes(budget.MaxMiniGameSubpackageBytes), formatBytes(got.BrotliBytes-budget.MaxMiniGameSubpackageBytes)))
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
	rawLine := fmt.Sprintf("  raw:    %s / %s (%.1f%%)",
		formatBytes(rep.Measured.RawBytes),
		formatBytes(rep.Budget.MaxRawBytes),
		pctOf(rep.Measured.RawBytes, rep.Budget.MaxRawBytes))
	gzipLine := fmt.Sprintf("  gzip:   %s / %s (%.1f%%)",
		formatBytes(rep.Measured.GzipBytes),
		formatBytes(rep.Budget.MaxGzipBytes),
		pctOf(rep.Measured.GzipBytes, rep.Budget.MaxGzipBytes))
	var brotliLine string
	if rep.Measured.BrotliBytes > 0 || rep.Budget.MaxBrotliBytes > 0 {
		if rep.Budget.MaxBrotliBytes > 0 {
			brotliLine = fmt.Sprintf("  brotli: %s / %s (%.1f%%)",
				formatBytes(rep.Measured.BrotliBytes),
				formatBytes(rep.Budget.MaxBrotliBytes),
				pctOf(rep.Measured.BrotliBytes, rep.Budget.MaxBrotliBytes))
		} else {
			brotliLine = fmt.Sprintf("  brotli: %s", formatBytes(rep.Measured.BrotliBytes))
		}
	}
	if rep.Delta != nil {
		rawLine += fmt.Sprintf(" [delta: %s]", formatSignedDelta(rep.Delta.RawBytes, rep.Delta.Baseline.RawBytes))
		gzipLine += fmt.Sprintf(" [delta: %s]", formatSignedDelta(rep.Delta.GzipBytes, rep.Delta.Baseline.GzipBytes))
		if brotliLine != "" {
			brotliLine += fmt.Sprintf(" [delta: %s]", formatSignedDelta(rep.Delta.BrotliBytes, rep.Delta.Baseline.BrotliBytes))
		}
	}
	fmt.Fprintln(&b, rawLine)
	fmt.Fprintln(&b, gzipLine)
	if brotliLine != "" {
		fmt.Fprintln(&b, brotliLine)
	}
	if rep.Attribution != nil && len(rep.Attribution.TopPackages) > 0 {
		pkgDeltas := map[string]PackageSizeDelta{}
		if rep.Delta != nil {
			for _, d := range rep.Delta.Packages {
				pkgDeltas[d.Package] = d
			}
		}
		fmt.Fprintf(&b, "  top packages (%s, %d funcs, %s code):\n",
			rep.Attribution.Source, rep.Attribution.TotalFunctions, formatBytes(rep.Attribution.TotalCodeBytes))
		for _, p := range rep.Attribution.TopPackages {
			line := fmt.Sprintf("    %-48s %s (%d syms)", p.Package, formatBytes(p.CodeBytes), p.SymbolCount)
			if d, ok := pkgDeltas[p.Package]; ok {
				line += fmt.Sprintf(" [delta: %s]", formatSignedDelta(d.DeltaBytes, d.BaselineCodeBytes))
			}
			fmt.Fprintln(&b, line)
		}
	}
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
	base, err := LoadWasmBaselineReport(path)
	if err != nil {
		return Measurement{}, err
	}
	return base.Measured, nil
}

// LoadWasmBaselineReport reads both measured sizes and optional attribution from a JSON report
// produced by `game size -kind wasm -json`.
func LoadWasmBaselineReport(path string) (WasmBaseline, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return WasmBaseline{}, loaderr.Locate(err, path, nil, "check the baseline report path")
	}
	var payload struct {
		Kind        PackageKind      `json:"kind"`
		Measured    Measurement      `json:"measured"`
		Attribution *WasmAttribution `json:"attribution,omitempty"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return WasmBaseline{}, loaderr.Locate(err, path, data, "pass a JSON report generated by game size -kind wasm -json")
	}
	if payload.Kind != "" && payload.Kind != PackageKindWasm {
		return WasmBaseline{}, loaderr.Locate(fmt.Errorf("baseline report has kind %q, expected %q", payload.Kind, PackageKindWasm), path, data, "pass a WebAssembly report generated by game size -kind wasm -json")
	}
	if payload.Measured.RawBytes <= 0 {
		return WasmBaseline{}, loaderr.Locate(fmt.Errorf("baseline report has no measured raw_bytes"), path, data, "pass a JSON report generated by game size -kind wasm -json")
	}
	return WasmBaseline{
		Measured:    payload.Measured,
		Attribution: payload.Attribution,
	}, nil
}
