package main

import (
	"strings"
	"testing"
)

const validReport = `version: 1
scenario: caverun-1000-sprites
targets:
  - target: macos
    status: measured
    device: MacBook Pro, Apple M4 Pro
    displayHz: 120
    minFPS: 119
    maxFPS: 120
  - target: windows
    status: pending
    notes: needs a physical display measurement
  - target: linux
    status: pending
    notes: needs a physical display measurement
  - target: web
    status: measured
    device: Chrome for Testing, Apple M4 Pro
    displayHz: 125
    minFPS: 119
    maxFPS: 119
  - target: ios
    status: measured
    device: iPhone 17
    displayHz: 60
    minFPS: 21
    maxFPS: 21
  - target: android
    status: measured
    device: Google Pixel 3 XL
    displayHz: 60
    minFPS: 59
    maxFPS: 60
    notes: 0% dropped
`

func TestLoadReport(t *testing.T) {
	report, err := LoadReport(strings.NewReader(validReport))
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Targets) != 6 {
		t.Fatalf("targets = %d, want 6", len(report.Targets))
	}
}

func TestLoadReportRejectsPendingFPS(t *testing.T) {
	bad := strings.Replace(validReport, "status: pending\n    notes:", "status: pending\n    minFPS: 1\n    notes:", 1)
	if _, err := LoadReport(strings.NewReader(bad)); err == nil {
		t.Fatal("pending record with FPS values was accepted")
	}
}

func TestMarkdown(t *testing.T) {
	report, err := LoadReport(strings.NewReader(validReport))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := report.Markdown(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "| Android | Google Pixel 3 XL | 60 Hz | 59–60 fps | measured | 0% dropped |") {
		t.Fatalf("markdown missing android row:\n%s", out.String())
	}
}
