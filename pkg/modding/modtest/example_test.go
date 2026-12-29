package modtest_test

import (
	"fmt"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/modding/modtest"
)

func ExampleNew() {
	surface := modding.Surface{
		Version:      modding.SurfaceVersion,
		Game:         "Example Game",
		GameVersion:  "0.1.0",
		Capabilities: modding.CapReadState | modding.CapWriteState,
		State: []modding.StateKeySpec{
			{Key: "score", Type: "number", Writable: true, Default: 10},
		},
	}

	// The default 10ms per call is wall-clock time, which a busy machine can use up before the mod has run.
	limits := modding.DefaultModLimits
	limits.Call = limits.CallTotal
	h, err := modtest.New(modtest.Options{Surface: &surface, Limits: &limits})
	if err != nil {
		panic(err)
	}
	defer h.Close()

	mods := fstest.MapFS{
		"bonus/mod.yaml": &fstest.MapFile{Data: []byte("manifestVersion: 2\nid: com.example.bonus\nname: Bonus\nversion: 0.1.0\nentry: mod.tsx\ncapabilities: [readState, writeState]\n")},
		"bonus/mod.tsx":  &fstest.MapFile{Data: []byte(`import { onEvent, getState, setState } from "game"; onEvent("pickup", () => { setState("score", ((getState("score") as number) ?? 0) + 5); });`)},
	}
	if _, err := h.LoadFS(mods); err != nil {
		panic(err)
	}
	h.Emit("pickup", nil)
	score, _ := h.State("score")
	fmt.Println(score)
	// Output:
	// 15
}
