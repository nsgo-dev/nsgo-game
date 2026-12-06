package main

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"
)

var expectedTargets = []string{"macos", "windows", "linux", "web", "ios", "android"}

type Report struct {
	Version  int      `yaml:"version"`
	Scenario string   `yaml:"scenario"`
	Targets  []Target `yaml:"targets"`
}

type Target struct {
	Target    string  `yaml:"target"`
	Status    string  `yaml:"status"`
	Device    string  `yaml:"device,omitempty"`
	DisplayHz float64 `yaml:"displayHz,omitempty"`
	MinFPS    float64 `yaml:"minFPS,omitempty"`
	MaxFPS    float64 `yaml:"maxFPS,omitempty"`
	Notes     string  `yaml:"notes,omitempty"`
}

func LoadReport(r io.Reader) (Report, error) {
	var report Report
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)
	if err := dec.Decode(&report); err != nil {
		return Report{}, fmt.Errorf("decode caverun performance report: %w", err)
	}
	if err := report.Validate(); err != nil {
		return Report{}, err
	}
	return report, nil
}

func LoadReportFile(path string) (Report, error) {
	f, err := os.Open(path)
	if err != nil {
		return Report{}, err
	}
	defer f.Close()
	return LoadReport(f)
}

func (r Report) Validate() error {
	if r.Version != 1 {
		return fmt.Errorf("caverun performance report: version must be 1")
	}
	if r.Scenario != "caverun-1000-sprites" {
		return fmt.Errorf("caverun performance report: scenario must be caverun-1000-sprites")
	}
	if len(r.Targets) != len(expectedTargets) {
		return fmt.Errorf("caverun performance report: want one record for each of %s", strings.Join(expectedTargets, ", "))
	}
	seen := make(map[string]bool, len(r.Targets))
	for _, target := range r.Targets {
		if seen[target.Target] {
			return fmt.Errorf("caverun performance report: duplicate target %q", target.Target)
		}
		seen[target.Target] = true
		if !slices.Contains(expectedTargets, target.Target) {
			return fmt.Errorf("caverun performance report: unknown target %q", target.Target)
		}
		switch target.Status {
		case "pending":
			if target.MinFPS != 0 || target.MaxFPS != 0 {
				return fmt.Errorf("caverun performance report: pending target %q cannot include FPS values", target.Target)
			}
			if strings.TrimSpace(target.Notes) == "" {
				return fmt.Errorf("caverun performance report: pending target %q needs notes", target.Target)
			}
		case "measured":
			if strings.TrimSpace(target.Device) == "" {
				return fmt.Errorf("caverun performance report: measured target %q needs a device", target.Target)
			}
			if target.DisplayHz <= 0 || target.MinFPS <= 0 || target.MaxFPS < target.MinFPS {
				return fmt.Errorf("caverun performance report: measured target %q has invalid displayHz or FPS range", target.Target)
			}
		default:
			return fmt.Errorf("caverun performance report: target %q has unknown status %q", target.Target, target.Status)
		}
	}
	for _, target := range expectedTargets {
		if !seen[target] {
			return fmt.Errorf("caverun performance report: missing target %q", target)
		}
	}
	return nil
}

func (r Report) Markdown(w io.Writer) error {
	if _, err := fmt.Fprintln(w, "| Target | Device | Display rate | With 1000 sprites | Status | Notes |\n| --- | --- | ---: | ---: | --- | --- |"); err != nil {
		return err
	}
	for _, target := range r.Targets {
		fps := "pending"
		if target.Status == "measured" {
			fps = fmt.Sprintf("%.0f fps", target.MinFPS)
			if target.MaxFPS != target.MinFPS {
				fps = fmt.Sprintf("%.0f–%.0f fps", target.MinFPS, target.MaxFPS)
			}
		}
		notes := strings.ReplaceAll(target.Notes, "|", "\\|")
		device := target.Device
		if device == "" {
			device = "—"
		}
		display := "—"
		if target.DisplayHz > 0 {
			display = fmt.Sprintf("%.0f Hz", target.DisplayHz)
		}
		if _, err := fmt.Fprintf(w, "| %s | %s | %s | %s | %s | %s |\n", displayTarget(target.Target), device, display, fps, target.Status, notes); err != nil {
			return err
		}
	}
	return nil
}

func displayTarget(target string) string {
	if target == "ios" {
		return "iOS"
	}
	if target == "macos" {
		return "macOS"
	}
	runes := []rune(target)
	if len(runes) > 0 {
		runes[0] = unicode.ToUpper(runes[0])
	}
	return string(runes)
}
