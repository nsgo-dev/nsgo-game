package modtest_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/modding/modtest"
)

func TestBossRushHarness(t *testing.T) {
	h, err := modtest.New(modtest.Options{
		GameVersion:  "0.2.0",
		InitialState: map[string]any{"score": 420},
	})
	if err != nil {
		t.Fatalf("modtest.New: %v", err)
	}
	defer h.Close()

	bossRushDir := filepath.Join("..", "testdata", "mods", "boss-rush")
	manifest, err := h.LoadDir(bossRushDir)
	if err != nil {
		t.Fatalf("LoadDir(boss-rush): %v", err)
	}
	if manifest.ID != "com.example.boss-rush" {
		t.Fatalf("manifest.ID = %q, want com.example.boss-rush", manifest.ID)
	}

	// Step 5 seconds in 1-second steps to trigger wave 1.
	h.Step(5, 1.0)
	h.Emit("boss_defeated", map[string]any{"name": "King Slime"})

	spawns := h.Spawns()
	if len(spawns) != 1 || spawns[0].Prefab != "slime" || spawns[0].X != 120 || spawns[0].Y != 80 {
		t.Fatalf("spawns = %+v, want 1 slime at (120,80)", spawns)
	}
	events := h.Events()
	if len(events) != 1 || events[0].Name != "boss-rush:wave" {
		t.Fatalf("events = %+v, want 1 boss-rush:wave", events)
	}
	logs := h.Logs()
	if len(logs) != 1 || !strings.Contains(logs[0].Message, "King Slime") || !strings.Contains(logs[0].Message, "420") {
		t.Fatalf("logs = %+v, want Defeated King Slime score 420", logs)
	}
	panels := h.Panels("hud")
	if len(panels) != 1 || panels[0].ID != "boss-timer" {
		t.Fatalf("panels = %+v, want boss-timer in hud slot", panels)
	}
}

func TestBossRushYAMLSuite(t *testing.T) {
	report, err := modtest.RunFile(filepath.Join("testdata", "boss-rush.test.yaml"), modtest.RunOptions{})
	if err != nil {
		t.Fatalf("RunFile(boss-rush.test.yaml): %v", err)
	}
	if !report.OK() {
		t.Fatalf("boss-rush suite failed:\n%s", report.String())
	}
	if len(report.Results) != 2 {
		t.Fatalf("results = %d, want 2", len(report.Results))
	}
}

func TestSuiteWithKitDefaultsAndStateWrites(t *testing.T) {
	kitDir := t.TempDir()
	surface := modding.Surface{
		Version:      modding.SurfaceVersion,
		Game:         "Counter Game",
		GameVersion:  "1.0.0",
		Capabilities: modding.CapAll,
		Prefabs:      []modding.PrefabSpec{{Name: "coin"}},
		State: []modding.StateKeySpec{
			{Key: "score", Type: "number", Writable: true, Default: 100},
		},
		Sounds: []modding.SoundSpec{{Name: "bling"}},
	}
	if err := modding.WriteSDK(kitDir, surface); err != nil {
		t.Fatalf("WriteSDK: %v", err)
	}

	modDir := filepath.Join(kitDir, "bonus-mod")
	if err := os.MkdirAll(modDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(modDir, "mod.yaml"), []byte(`manifestVersion: 2
id: com.example.bonus
name: Bonus
version: 1.0.0
entry: mod.tsx
gameVersion: '>=1.0.0'
capabilities: [readState, writeState, spawnEntity, audio]
`), 0o644)
	_ = os.WriteFile(filepath.Join(modDir, "mod.tsx"), []byte(`import { onEvent, getState, setState, spawn, playSound, log } from "game";
onEvent("pickup", (p) => {
  const cur = (getState("score") as number) ?? 0;
  const next = cur + (p?.amount ?? 10);
  setState("score", next);
  spawn("coin", 10, 20, { bonus: true });
  playSound("bling");
  log("new score", next);
});
`), 0o644)
	testYAML := `version: 1
name: Bonus mod tests
mod: .
kit: ../modkit.yaml
cases:
  - name: adds pickup amount to kit default score
    steps:
      - emit:
          name: pickup
          payload:
            amount: 25
    expect:
      state:
        score: 125
      stateWrites:
        - key: score
          value: 125
      spawns:
        - prefab: coin
          x: 10
          "y": 20
          props:
            bonus: true
      sounds:
        - name: bling
      logs:
        - contains: "new score 125"
`
	testPath := filepath.Join(modDir, "mod.test.yaml")
	_ = os.WriteFile(testPath, []byte(testYAML), 0o644)

	report, err := modtest.RunFile(testPath, modtest.RunOptions{})
	if err != nil {
		t.Fatalf("RunFile: %v", err)
	}
	if !report.OK() {
		t.Fatalf("suite failed:\n%s", report.String())
	}
}

func TestParseAndEncodeSuiteStrict(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "boss-rush.test.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := modtest.ParseSuite(raw)
	if err != nil {
		t.Fatalf("ParseSuite: %v", err)
	}
	enc1, err := modtest.EncodeSuite(s)
	if err != nil {
		t.Fatalf("EncodeSuite(1): %v", err)
	}
	s2, err := modtest.ParseSuite(enc1)
	if err != nil {
		t.Fatalf("ParseSuite(2): %v", err)
	}
	enc2, err := modtest.EncodeSuite(s2)
	if err != nil {
		t.Fatalf("EncodeSuite(2): %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("EncodeSuite not deterministic:\n%s\n---\n%s", enc1, enc2)
	}

	bad := []string{
		"",
		"version: 2\nname: Bad\ncases:\n  - name: a\n",
		"version: 0x1\nname: Bad\ncases:\n  - name: a\n",
		"version: 1\nname: Bad\nunknown: 1\ncases:\n  - name: a\n",
		"version: 1\nname: Bad\ncases: []\n",
		"version: 1\nname: Bad\ncases:\n  - name: a\n    steps:\n      - {}\n",
	}
	for i, b := range bad {
		if _, err := modtest.ParseSuite([]byte(b)); !errors.Is(err, modtest.ErrInvalidSuite) {
			t.Errorf("case %d: ParseSuite = %v, want ErrInvalidSuite", i, err)
		}
	}
}
