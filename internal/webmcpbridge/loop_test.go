package webmcpbridge_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/webmcpbridge"
)

// fakeLoop is a loop at 60 Hz whose StepNow advances its step count and clock.
type fakeLoop struct {
	paused bool
	scale  float64
	steps  uint64
}

func (f *fakeLoop) control() webmcpbridge.LoopControl {
	return webmcpbridge.LoopControl{
		Paused:         func() bool { return f.paused },
		SetPaused:      func(p bool) { f.paused = p },
		TimeScale:      func() float64 { return f.scale },
		SetTimeScale:   func(s float64) { f.scale = s },
		StepSeconds:    func() float64 { return 1.0 / 60 },
		StepRate:       func() int { return 60 },
		Steps:          func() uint64 { return f.steps },
		ElapsedSeconds: func() float64 { return float64(f.steps) / 60 },
		StepNow: func(n int) int {
			f.steps += uint64(n)
			return n
		},
	}
}

func call(t *testing.T, c webmcpbridge.LoopControl, name, args string) map[string]any {
	t.Helper()
	out, err := c.Call(name, json.RawMessage(args))
	if err != nil {
		t.Fatalf("%s(%s): %v", name, args, err)
	}
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("%s result %s: %v", name, out, err)
	}
	return m
}

func TestLoopControlDrivesTheLoop(t *testing.T) {
	f := &fakeLoop{scale: 1}
	c := f.control()

	if got := call(t, c, "game_loop_pause", ""); got["paused"] != true || !f.paused {
		t.Fatalf("pause = %v, loop paused = %v", got, f.paused)
	}
	step := call(t, c, "game_loop_step", `{"count":60}`)
	if step["steps_advanced"] != float64(60) || step["total_steps"] != float64(60) || step["delta_seconds"] != float64(1) {
		t.Fatalf("step = %v, want 60 steps over 1s", step)
	}
	if got := call(t, c, "game_loop_time_scale", `{"time_scale":0.5}`); got["time_scale"] != 0.5 || f.scale != 0.5 {
		t.Fatalf("time scale = %v, loop scale = %v", got, f.scale)
	}
	if got := call(t, c, "game_loop_resume", "null"); got["paused"] != false {
		t.Fatalf("resume = %v", got)
	}
	dump := call(t, c, "game_state_dump", "{}")
	if dump["yaml"] != "version: 1\nrate: 60\nsteps: 60\n" {
		t.Fatalf("state dump yaml = %q", dump["yaml"])
	}
	if len(webmcpbridge.LoopTools()) != 6 {
		t.Fatalf("LoopTools lists %d tools, want 6", len(webmcpbridge.LoopTools()))
	}
}

func TestLoopControlRefusesBadArguments(t *testing.T) {
	c := (&fakeLoop{scale: 1}).control()
	for _, tc := range []struct{ name, args, want string }{
		{"game_loop_step", `{"count":0}`, "between 1 and 3600"},
		{"game_loop_step", `{"count":3601}`, "between 1 and 3600"},
		{"game_loop_step", `{"steps":2}`, "invalid arguments"},
		{"game_loop_step", `{"count":2} {}`, "trailing data"},
		{"game_loop_time_scale", `{}`, "finite number"},
		{"game_loop_time_scale", `{"time_scale":-1}`, "finite number"},
		{"game_loop_pause", `{"now":true}`, "invalid arguments"},
		{"game_scene_list", `{}`, "not available without mcp.Attach"},
	} {
		_, err := c.Call(tc.name, json.RawMessage(tc.args))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s(%s) error = %v, want it to mention %q", tc.name, tc.args, err, tc.want)
		}
	}
}
