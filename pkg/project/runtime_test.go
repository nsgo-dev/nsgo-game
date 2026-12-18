package project

import (
	"bytes"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
)

func TestTitleBarDefaultsHiddenAndSystemRestores(t *testing.T) {
	var nilFile *File
	if got := nilFile.TitleBar(); got != core.TitleBarHidden {
		t.Fatalf("nil file title bar = %v, want hidden", got)
	}
	omitted := MustParse([]byte("version: 2\nname: G\nid: dev.example.g\nappVersion: '1'\nwindow: {width: 1, height: 1}\n"))
	if got := omitted.TitleBar(); got != core.TitleBarHidden {
		t.Fatalf("default title bar = %v, want hidden", got)
	}
	explicitHiddenSrc := []byte("version: 2\nname: G\nid: dev.example.g\nappVersion: \"1\"\nwindow:\n  width: 1\n  height: 1\n  titleBar: hidden\n")
	explicitHidden := MustParse(explicitHiddenSrc)
	if got := explicitHidden.TitleBar(); got != core.TitleBarHidden {
		t.Fatalf("explicit hidden title bar = %v, want hidden", got)
	}
	encodedHidden, err := Encode(explicitHidden)
	if err != nil {
		t.Fatalf("Encode explicit hidden: %v", err)
	}
	if !bytes.Equal(encodedHidden, explicitHiddenSrc) {
		t.Fatalf("hidden round-trip mismatch:\ngot:\n%s\nwant:\n%s", encodedHidden, explicitHiddenSrc)
	}

	systemSrc := []byte("version: 2\nname: G\nid: dev.example.g\nappVersion: \"1\"\nwindow:\n  width: 1\n  height: 1\n  titleBar: system\n")
	system := MustParse(systemSrc)
	if got := system.TitleBar(); got != core.TitleBarDefault {
		t.Fatalf("system title bar = %v, want default", got)
	}
	encodedSystem, err := Encode(system)
	if err != nil {
		t.Fatalf("Encode system: %v", err)
	}
	if !bytes.Equal(encodedSystem, systemSrc) {
		t.Fatalf("system round-trip mismatch:\ngot:\n%s\nwant:\n%s", encodedSystem, systemSrc)
	}

	if _, err := Parse([]byte("version: 2\nname: G\nid: dev.example.g\nappVersion: '1'\nwindow: {width: 1, height: 1, titleBar: custom}\n")); err == nil {
		t.Fatal("Parse accepted invalid window.titleBar")
	} else {
		le, ok := loaderr.As(err)
		if !ok || le.Field != "window.titleBar" {
			t.Fatalf("invalid titleBar error = %v (loaderr=%+v), want field window.titleBar", err, le)
		}
	}
}

const runtimeYAML = `version: 2
name: Demo
id: dev.nsgo.demo
appVersion: 0.1.0
window:
  width: 640
  height: 360
runtime:
  memory:
    limitMB:
      ios: 512
      macos: 2048
      web: 768
    gcPercent: 80
`

func TestRuntimeMemoryRoundTrip(t *testing.T) {
	f, err := Parse([]byte(runtimeYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	encoded, err := Encode(f)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(encoded, []byte(runtimeYAML)) {
		t.Fatalf("round trip changed the file:\ngot:\n%s\nwant:\n%s", encoded, runtimeYAML)
	}
	c := f.Clone()
	c.Runtime.Memory.LimitMB["ios"] = 1
	*c.Runtime.Memory.GCPercent = 1
	if f.Runtime.Memory.LimitMB["ios"] != 512 || *f.Runtime.Memory.GCPercent != 80 {
		t.Fatal("Clone shares runtime.memory with the original")
	}
}

func TestRuntimeMemoryRefused(t *testing.T) {
	for _, tc := range []struct {
		name, from, to, want string
	}{
		{"unknown field", "    gcPercent: 80", "    gcPercent: 80\n    heapMB: 1", "heapMB"},
		{"unknown platform", "      ios: 512", "      darwin: 512", "runtime.memory.limitMB.darwin"},
		{"zero limit", "      web: 768", "      web: 0", "runtime.memory.limitMB.web"},
		{"overflowing limit", "      web: 768", "      web: 9223372036854775807", "runtime.memory.limitMB.web"},
		{"gcPercent out of range", "gcPercent: 80", "gcPercent: 1001", "runtime.memory.gcPercent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := strings.Replace(runtimeYAML, tc.from, tc.to, 1)
			if _, err := Parse([]byte(raw)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want one naming %s", err, tc.want)
			}
		})
	}
}

func TestApplyRuntimeUsesPlatformNames(t *testing.T) {
	for goos, want := range map[string]string{"darwin": "macos", "js": "web", "ios": "ios", "android": "android", "windows": "windows", "linux": "linux"} {
		if got := runtimePlatform(goos); got != want {
			t.Errorf("runtimePlatform(%q) = %q, want %q", goos, got, want)
		}
	}

	f, err := Parse([]byte(runtimeYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	limit := debug.SetMemoryLimit(-1)
	gc := debug.SetGCPercent(100)
	t.Cleanup(func() {
		debug.SetMemoryLimit(limit)
		debug.SetGCPercent(gc)
	})
	f.applyRuntime("macos")
	if got := debug.SetMemoryLimit(-1); got != 2048<<20 {
		t.Fatalf("memory limit = %d, want %d", got, int64(2048<<20))
	}
	if got := debug.SetGCPercent(80); got != 80 {
		t.Fatalf("GC percent = %d, want 80", got)
	}
	f.applyRuntime("linux")
	if got := debug.SetMemoryLimit(-1); got != 2048<<20 {
		t.Fatalf("a platform without an entry changed the memory limit to %d", got)
	}
}
