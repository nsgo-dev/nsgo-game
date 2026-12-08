package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
)

// FormatVersion is the only startup budget schema version supported by startupcheck.
const FormatVersion = 1

// NetworkProfile describes the throttled network conditions used to measure web startup.
type NetworkProfile struct {
	Name        string  `json:"name"`
	DownloadBPS int64   `json:"download_bps"`
	UploadBPS   int64   `json:"upload_bps"`
	LatencyMs   float64 `json:"latency_ms"`
}

// Budget is the JSON schema stored in tools/benchmarks/startup-budget.json.
type Budget struct {
	Version            int             `json:"version"`
	Target             string          `json:"target"`
	Platform           string          `json:"platform"`
	NetworkProfile     *NetworkProfile `json:"network_profile,omitempty"`
	MaxFirstFrameMs    float64         `json:"max_first_frame_ms"`
	MaxFirstPlayableMs float64         `json:"max_first_playable_ms"`
	Note               string          `json:"note,omitempty"`
}

// Measurement stores one startup timing run in milliseconds from navigation start.
type Measurement struct {
	WasmResponseEndMs float64 `json:"wasm_response_end_ms,omitempty"`
	WasmTransferBytes int64   `json:"wasm_transfer_bytes,omitempty"`
	WasmEncoding      string  `json:"wasm_encoding,omitempty"`
	FirstFrameMs      float64 `json:"first_frame_ms"`
	FirstPlayableMs   float64 `json:"first_playable_ms"`
}

// Report holds the result of comparing a Measurement against a Budget.
type Report struct {
	Budget     Budget      `json:"budget"`
	Measured   Measurement `json:"measured"`
	Violations []string    `json:"violations,omitempty"`
	Passed     bool        `json:"passed"`
}

// LoadBudget reads, strictly decodes, and validates a startup budget JSON file.
func LoadBudget(path string) (Budget, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Budget{}, fmt.Errorf("read budget %s: %w", path, err)
	}
	b, err := DecodeBudget(data)
	if err != nil {
		return Budget{}, fmt.Errorf("parse budget %s: %w", path, err)
	}
	return b, nil
}

// DecodeBudget strictly decodes and validates a startup budget JSON payload.
func DecodeBudget(data []byte) (Budget, error) {
	var b Budget
	if err := decodeStrictJSON(data, &b); err != nil {
		return Budget{}, err
	}
	if err := b.Validate(); err != nil {
		return Budget{}, err
	}
	return b, nil
}

// EncodeBudget formats a validated Budget as deterministic indented JSON.
func EncodeBudget(b Budget) ([]byte, error) {
	if err := b.Validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(b); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Validate checks that b has a supported version, target, platform, network profile, and monotonic positive limits.
func (b Budget) Validate() error {
	if b.Version != FormatVersion {
		return fmt.Errorf("unsupported version %d (want %d)", b.Version, FormatVersion)
	}
	if strings.TrimSpace(b.Target) == "" {
		return errors.New("target must not be empty")
	}
	switch b.Platform {
	case "web", "android":
	default:
		return fmt.Errorf("unsupported platform %q (want web or android)", b.Platform)
	}
	if b.NetworkProfile != nil {
		np := b.NetworkProfile
		if strings.TrimSpace(np.Name) == "" {
			return errors.New("network_profile.name must not be empty")
		}
		if np.DownloadBPS <= 0 {
			return fmt.Errorf("network_profile.download_bps must be > 0 (got %d)", np.DownloadBPS)
		}
		if np.UploadBPS <= 0 {
			return fmt.Errorf("network_profile.upload_bps must be > 0 (got %d)", np.UploadBPS)
		}
		if !isFiniteNonNeg(np.LatencyMs) {
			return fmt.Errorf("network_profile.latency_ms must be finite and >= 0 (got %v)", np.LatencyMs)
		}
	}
	if !isFinitePos(b.MaxFirstFrameMs) {
		return fmt.Errorf("max_first_frame_ms must be finite and > 0 (got %v)", b.MaxFirstFrameMs)
	}
	if !isFinitePos(b.MaxFirstPlayableMs) {
		return fmt.Errorf("max_first_playable_ms must be finite and > 0 (got %v)", b.MaxFirstPlayableMs)
	}
	if b.MaxFirstPlayableMs < b.MaxFirstFrameMs {
		return fmt.Errorf("max_first_playable_ms (%.1f) must be >= max_first_frame_ms (%.1f)", b.MaxFirstPlayableMs, b.MaxFirstFrameMs)
	}
	return nil
}

// DecodeMeasurement strictly decodes a startup Measurement JSON payload.
func DecodeMeasurement(data []byte) (Measurement, error) {
	var m Measurement
	if err := decodeStrictJSON(data, &m); err != nil {
		return Measurement{}, err
	}
	if err := m.Validate(); err != nil {
		return Measurement{}, err
	}
	return m, nil
}

// Validate checks that m contains finite, non-negative, properly ordered startup timings.
func (m Measurement) Validate() error {
	if !isFinitePos(m.FirstFrameMs) {
		return fmt.Errorf("first_frame_ms must be finite and > 0 (got %v)", m.FirstFrameMs)
	}
	if !isFinitePos(m.FirstPlayableMs) {
		return fmt.Errorf("first_playable_ms must be finite and > 0 (got %v)", m.FirstPlayableMs)
	}
	if !isFiniteNonNeg(m.WasmResponseEndMs) {
		return fmt.Errorf("wasm_response_end_ms must be finite and >= 0 (got %v)", m.WasmResponseEndMs)
	}
	if m.WasmTransferBytes < 0 {
		return fmt.Errorf("wasm_transfer_bytes must be >= 0 (got %d)", m.WasmTransferBytes)
	}
	if m.FirstPlayableMs < m.FirstFrameMs {
		return fmt.Errorf("first_playable_ms (%.1f ms) precedes first_frame_ms (%.1f ms)", m.FirstPlayableMs, m.FirstFrameMs)
	}
	return nil
}

// Evaluate checks measured against budget and returns a structured Report.
func Evaluate(budget Budget, measured Measurement) Report {
	rep := Report{
		Budget:   budget,
		Measured: measured,
	}
	if err := measured.Validate(); err != nil {
		rep.Violations = append(rep.Violations, err.Error())
		rep.Passed = false
		return rep
	}
	if measured.FirstFrameMs > budget.MaxFirstFrameMs {
		rep.Violations = append(rep.Violations, fmt.Sprintf(
			"first frame %.1f ms exceeds budget %.1f ms (+%.1f ms)",
			measured.FirstFrameMs, budget.MaxFirstFrameMs, measured.FirstFrameMs-budget.MaxFirstFrameMs,
		))
	}
	if measured.FirstPlayableMs > budget.MaxFirstPlayableMs {
		rep.Violations = append(rep.Violations, fmt.Sprintf(
			"first playable %.1f ms exceeds budget %.1f ms (+%.1f ms)",
			measured.FirstPlayableMs, budget.MaxFirstPlayableMs, measured.FirstPlayableMs-budget.MaxFirstPlayableMs,
		))
	}
	rep.Passed = len(rep.Violations) == 0
	return rep
}

// FormatText renders a human-readable terminal summary of rep.
func FormatText(rep Report) string {
	var b strings.Builder
	status := "PASS"
	if !rep.Passed {
		status = "FAIL"
	}
	fmt.Fprintf(&b, "Startup budget [%s] (%s · %s", status, rep.Budget.Target, rep.Budget.Platform)
	if np := rep.Budget.NetworkProfile; np != nil {
		fmt.Fprintf(&b, " · %s", np.Name)
	}
	b.WriteString(")\n")
	fmt.Fprintf(&b, "  first frame:    %8.1f ms / %8.1f ms (%.1f%%)\n",
		rep.Measured.FirstFrameMs, rep.Budget.MaxFirstFrameMs, pct(rep.Measured.FirstFrameMs, rep.Budget.MaxFirstFrameMs))
	fmt.Fprintf(&b, "  first playable: %8.1f ms / %8.1f ms (%.1f%%)\n",
		rep.Measured.FirstPlayableMs, rep.Budget.MaxFirstPlayableMs, pct(rep.Measured.FirstPlayableMs, rep.Budget.MaxFirstPlayableMs))
	if rep.Measured.WasmResponseEndMs > 0 || rep.Measured.WasmTransferBytes > 0 {
		fmt.Fprintf(&b, "  wasm download:  %s\n", formatWasmBreakdown(rep.Measured))
	}
	for _, v := range rep.Violations {
		fmt.Fprintf(&b, "  -> %s\n", v)
	}
	return b.String()
}

// FormatMarkdown renders a GitHub-flavored Markdown report suitable for $GITHUB_STEP_SUMMARY.
func FormatMarkdown(rep Report) string {
	var b strings.Builder
	status := "PASS"
	if !rep.Passed {
		status = "FAIL"
	}
	fmt.Fprintf(&b, "### Startup Time Budget — %s\n\n", status)
	fmt.Fprintf(&b, "- **Target:** `%s` (`%s`)\n", rep.Budget.Target, rep.Budget.Platform)
	if np := rep.Budget.NetworkProfile; np != nil {
		fmt.Fprintf(&b, "- **Network profile:** `%s` (%s down / %s up, %.0f ms RTT)\n",
			np.Name, formatRate(np.DownloadBPS), formatRate(np.UploadBPS), np.LatencyMs)
	}
	if rep.Measured.WasmResponseEndMs > 0 || rep.Measured.WasmTransferBytes > 0 {
		fmt.Fprintf(&b, "- **Wasm transfer:** %s\n", formatWasmBreakdown(rep.Measured))
	}
	b.WriteString("\n| Metric | Measured | Budget | Usage | Status |\n")
	b.WriteString("| --- | ---: | ---: | ---: | --- |\n")
	writeRow := func(label string, got, limit float64) {
		rowStatus := "PASS"
		if got > limit {
			rowStatus = fmt.Sprintf("FAIL (+%.1f ms)", got-limit)
		}
		fmt.Fprintf(&b, "| %s | %.1f ms | %.1f ms | %.1f%% | %s |\n",
			label, got, limit, pct(got, limit), rowStatus)
	}
	writeRow("Time to first frame", rep.Measured.FirstFrameMs, rep.Budget.MaxFirstFrameMs)
	writeRow("Time to first playable", rep.Measured.FirstPlayableMs, rep.Budget.MaxFirstPlayableMs)
	if len(rep.Violations) > 0 {
		b.WriteString("\n**Violations:**\n")
		for _, v := range rep.Violations {
			fmt.Fprintf(&b, "- %s\n", v)
		}
	}
	return b.String()
}

func formatWasmBreakdown(m Measurement) string {
	var parts []string
	if m.WasmTransferBytes > 0 {
		s := formatMiB(m.WasmTransferBytes)
		if m.WasmEncoding != "" {
			s += " (" + m.WasmEncoding + ")"
		}
		parts = append(parts, s)
	}
	if m.WasmResponseEndMs > 0 {
		parts = append(parts, fmt.Sprintf("response end at %.1f ms", m.WasmResponseEndMs))
	}
	return strings.Join(parts, ", ")
}

func formatMiB(n int64) string {
	const mib = 1024 * 1024
	const kib = 1024
	switch {
	case n >= mib:
		return fmt.Sprintf("%.2f MiB", float64(n)/mib)
	case n >= kib:
		return fmt.Sprintf("%.1f KiB", float64(n)/kib)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func formatRate(bps int64) string {
	bitsPerSec := float64(bps) * 8
	if bitsPerSec >= 1_000_000 {
		return fmt.Sprintf("%.2f Mbps", bitsPerSec/1_000_000)
	}
	return fmt.Sprintf("%.0f Kbps", bitsPerSec/1_000)
}

func pct(got, limit float64) float64 {
	if limit <= 0 {
		return 0
	}
	return (got / limit) * 100
}

func isFinitePos(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0
}

func isFiniteNonNeg(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0
}

func decodeStrictJSON(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		if err == nil {
			return errors.New("unexpected trailing JSON value")
		}
		return err
	}
	return nil
}
