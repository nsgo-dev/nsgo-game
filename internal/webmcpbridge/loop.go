package webmcpbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
)

// LoopControl is the part of gameloop.Loop the fallback Play-mode tools read and drive. gameloop.Loop fills it with its own methods; it lives here so the tools build and test on every target, while Register stays a no-op outside js/wasm.
type LoopControl struct {
	Paused         func() bool
	SetPaused      func(bool)
	TimeScale      func() float64
	SetTimeScale   func(float64)
	StepSeconds    func() float64
	StepRate       func() int
	Steps          func() uint64
	ElapsedSeconds func() float64
	StepNow        func(int) int
}

// LoopTools lists the fallback tools RegisterLoop serves.
func LoopTools() []ToolInfo {
	return []ToolInfo{
		{Name: "game_state_dump", Description: "Capture the running game's state dump (loop rate, steps and YAML)."},
		{Name: "game_loop_status", Description: "Report the game loop's paused state, time scale, step rate, steps and elapsed seconds."},
		{Name: "game_loop_pause", Description: "Pause the game loop's fixed updates."},
		{Name: "game_loop_resume", Description: "Resume the game loop's fixed updates."},
		{Name: "game_loop_step", Description: "Synchronously advance the game loop by count fixed updates."},
		{Name: "game_loop_time_scale", Description: "Set the game loop's simulation time scale."},
	}
}

// RegisterLoop registers the fallback loop tools at PriorityLoop, running each call through post on the loop's goroutine. It returns the unregister function, a no-op outside js/wasm.
func RegisterLoop(post func(func()), c LoopControl) (unregister func()) {
	return Register(Config{
		Source:    "gameloop.Loop",
		Priority:  PriorityLoop,
		Post:      post,
		ListTools: LoopTools,
		CallTool: func(_ context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
			return c.Call(name, args)
		},
	})
}

// Call runs the fallback loop tool name with its JSON arguments and returns its JSON result.
func (c LoopControl) Call(name string, raw json.RawMessage) (json.RawMessage, error) {
	status := func() map[string]any {
		return map[string]any{
			"paused":            c.Paused(),
			"time_scale":        c.TimeScale(),
			"step_seconds":      c.StepSeconds(),
			"step_hz":           c.StepRate(),
			"steps":             c.Steps(),
			"game_time_seconds": c.ElapsedSeconds(),
			"seed_configured":   false,
		}
	}
	decodeStrict := func(dst any) error {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			return nil
		}
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.DisallowUnknownFields()
		if err := dec.Decode(dst); err != nil {
			return fmt.Errorf("game: invalid arguments: %w", err)
		}
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			return errors.New("game: invalid arguments: unexpected trailing data")
		}
		return nil
	}

	switch name {
	case "game_state_dump":
		var in struct{}
		if err := decodeStrict(&in); err != nil {
			return nil, err
		}
		rate := c.StepRate()
		steps := c.Steps()
		yamlText := fmt.Sprintf("version: 1\nrate: %d\nsteps: %d\n", rate, steps)
		return json.Marshal(map[string]any{
			"version":           1,
			"rate":              rate,
			"steps":             steps,
			"game_time_seconds": c.ElapsedSeconds(),
			"yaml":              yamlText,
		})
	case "game_loop_status":
		var in struct{}
		if err := decodeStrict(&in); err != nil {
			return nil, err
		}
		return json.Marshal(status())
	case "game_loop_pause":
		var in struct{}
		if err := decodeStrict(&in); err != nil {
			return nil, err
		}
		c.SetPaused(true)
		return json.Marshal(status())
	case "game_loop_resume":
		var in struct{}
		if err := decodeStrict(&in); err != nil {
			return nil, err
		}
		c.SetPaused(false)
		return json.Marshal(status())
	case "game_loop_step":
		var in struct {
			Count *int `json:"count"`
		}
		if err := decodeStrict(&in); err != nil {
			return nil, err
		}
		count := 1
		if in.Count != nil {
			count = *in.Count
		}
		if count < 1 || count > 3600 {
			return nil, fmt.Errorf("game_loop_step: count must be between 1 and 3600, got %d", count)
		}
		before := c.ElapsedSeconds()
		ran := c.StepNow(count)
		after := c.ElapsedSeconds()
		return json.Marshal(map[string]any{
			"steps_advanced":    ran,
			"total_steps":       c.Steps(),
			"game_time_seconds": after,
			"delta_seconds":     after - before,
			"paused":            c.Paused(),
		})
	case "game_loop_time_scale":
		var in struct {
			TimeScale *float64 `json:"time_scale"`
		}
		if err := decodeStrict(&in); err != nil {
			return nil, err
		}
		if in.TimeScale == nil || math.IsNaN(*in.TimeScale) || math.IsInf(*in.TimeScale, 0) || *in.TimeScale < 0 {
			return nil, errors.New("game_loop_time_scale: time_scale must be a finite number >= 0")
		}
		c.SetTimeScale(*in.TimeScale)
		return json.Marshal(status())
	default:
		return nil, fmt.Errorf("game: tool %q is not available without mcp.Attach", name)
	}
}
