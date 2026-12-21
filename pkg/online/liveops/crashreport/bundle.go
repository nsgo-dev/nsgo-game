package crashreport

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// bundleDoc is the deterministic YAML layout written to crash.yaml inside an
// offline crash bundle.
type bundleDoc struct {
	Fingerprint string            `yaml:"fingerprint"`
	Timestamp   time.Time         `yaml:"timestamp,omitempty"`
	Message     string            `yaml:"message"`
	Panic       any               `yaml:"panic,omitempty"`
	Step        uint64            `yaml:"step"`
	Environment *Environment      `yaml:"environment,omitempty"`
	Metadata    map[string]string `yaml:"metadata,omitempty"`
	LastSteps   []StepRecord      `yaml:"last_steps,omitempty"`
	State       any               `yaml:"state,omitempty"`
	Logs        []LogLine         `yaml:"logs,omitempty"`
}

// defaultZipTime is used when CrashReport.Timestamp is zero or precedes the ZIP
// DOS epoch (1980-01-01 UTC), keeping exported archives byte-for-byte deterministic.
var defaultZipTime = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

var minZipTime = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)

// ExportBundle writes a scrubbed, deterministic offline diagnostic .zip archive
// for rep to w. ExportBundle clones rep and runs ScrubPII unconditionally so
// PII is never written to the archive even when the caller has not pre-scrubbed
// rep, and the caller's CrashReport is not mutated.
//
// Archive entries are written in deterministic order with deterministic UTC
// timestamps:
//   - crash.yaml: structured report, fingerprint, environment, metadata, steps, state and logs
//   - logs.txt: plain-text log tail (present when Logs is non-empty)
//   - replay.yaml: canonical replay recording (present when ReplayTail is non-nil)
//   - stack.txt: scrubbed goroutine stack trace (present when Stack is non-empty)
func ExportBundle(w io.Writer, rep CrashReport) error {
	if w == nil {
		return errors.New("crashreport: nil writer")
	}

	scrubbed := rep.Clone()
	ScrubPII(&scrubbed)

	modTime := bundleModTime(scrubbed.Timestamp)
	var docLogs []LogLine
	if len(scrubbed.Logs) > 0 {
		docLogs = make([]LogLine, len(scrubbed.Logs))
		for i, line := range scrubbed.Logs {
			line.Time = utcOrZero(line.Time)
			docLogs[i] = line
		}
	}
	doc := bundleDoc{
		Fingerprint: scrubbed.Fingerprint(),
		Timestamp:   utcOrZero(scrubbed.Timestamp),
		Message:     scrubbed.Message,
		Panic:       jsonSafePanic(scrubbed.Panic),
		Step:        scrubbed.Step,
		Environment: scrubbed.Environment,
		Metadata:    scrubbed.Metadata,
		LastSteps:   scrubbed.LastSteps,
		State:       scrubbed.State,
		Logs:        docLogs,
	}

	var yamlBuf bytes.Buffer
	enc := yaml.NewEncoder(&yamlBuf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		_ = enc.Close()
		return fmt.Errorf("crashreport: encode crash.yaml: %w", err)
	}
	if err := enc.Close(); err != nil {
		return fmt.Errorf("crashreport: encode crash.yaml: %w", err)
	}

	var replayYAML []byte
	if scrubbed.ReplayTail != nil {
		var err error
		replayYAML, err = scrubbed.ReplayTail.Encode()
		if err != nil {
			return fmt.Errorf("crashreport: encode replay.yaml: %w", err)
		}
	}

	zw := zip.NewWriter(w)
	if err := writeZipEntry(zw, "crash.yaml", modTime, yamlBuf.Bytes()); err != nil {
		_ = zw.Close()
		return err
	}
	if len(scrubbed.Logs) > 0 {
		if err := writeZipEntry(zw, "logs.txt", modTime, formatLogsText(scrubbed.Logs)); err != nil {
			_ = zw.Close()
			return err
		}
	}
	if scrubbed.ReplayTail != nil {
		if err := writeZipEntry(zw, "replay.yaml", modTime, replayYAML); err != nil {
			_ = zw.Close()
			return err
		}
	}
	if scrubbed.Stack != "" {
		stack := scrubbed.Stack
		if !strings.HasSuffix(stack, "\n") {
			stack += "\n"
		}
		if err := writeZipEntry(zw, "stack.txt", modTime, []byte(stack)); err != nil {
			_ = zw.Close()
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("crashreport: close bundle zip: %w", err)
	}
	return nil
}

func bundleModTime(ts time.Time) time.Time {
	if ts.IsZero() {
		return defaultZipTime
	}
	u := ts.UTC().Truncate(2 * time.Second)
	if u.Before(minZipTime) {
		return defaultZipTime
	}
	return u
}

func utcOrZero(ts time.Time) time.Time {
	if ts.IsZero() {
		return time.Time{}
	}
	return ts.UTC()
}

func writeZipEntry(zw *zip.Writer, name string, modTime time.Time, data []byte) error {
	hdr := &zip.FileHeader{
		Name:     name,
		Method:   zip.Deflate,
		Modified: modTime,
	}
	hdr.SetMode(0o644)
	fw, err := zw.CreateHeader(hdr)
	if err != nil {
		return fmt.Errorf("crashreport: create %s: %w", name, err)
	}
	if _, err := fw.Write(data); err != nil {
		return fmt.Errorf("crashreport: write %s: %w", name, err)
	}
	return nil
}

func formatLogsText(logs []LogLine) []byte {
	var b strings.Builder
	for _, line := range logs {
		wrotePrefix := false
		if !line.Time.IsZero() {
			b.WriteString(line.Time.UTC().Format(time.RFC3339Nano))
			wrotePrefix = true
		}
		if line.Level != "" {
			if wrotePrefix {
				b.WriteByte(' ')
			}
			b.WriteByte('[')
			b.WriteString(line.Level)
			b.WriteByte(']')
			wrotePrefix = true
		}
		if line.Category != "" {
			if wrotePrefix {
				b.WriteByte(' ')
			}
			b.WriteByte('[')
			b.WriteString(line.Category)
			b.WriteByte(']')
			wrotePrefix = true
		}
		if wrotePrefix {
			b.WriteByte(' ')
		}
		b.WriteString(line.Message)
		b.WriteByte('\n')
	}
	return []byte(b.String())
}
