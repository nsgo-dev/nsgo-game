//go:build !js && !android && !ios

package main

import (
	"fmt"
	"os"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo/core"
)

// caveRunModSurface declares Cave Run's mod-facing API once in Go. It drives
// both the runtime modding.Manager and `game mod sdk -out <dir> examples/caverun`.
func caveRunModSurface() modding.Surface {
	return modding.Surface{
		Version:      modding.SurfaceVersion,
		Game:         "Cave Run",
		GameID:       "dev.nsgo.game.examples.caverun",
		GameVersion:  "0.1.0",
		Capabilities: modding.CapAll,
		Events: []modding.EventSpec{
			{
				Name: "jump",
				Doc:  "Fired when the explorer jumps.",
				Payload: []modding.FieldSpec{
					{Name: "x", Type: "number", Doc: "Explorer world X coordinate."},
					{Name: "y", Type: "number", Doc: "Explorer world Y coordinate."},
				},
			},
			{
				Name: "gem_collected",
				Doc:  "Fired when the explorer collects a gem.",
				Payload: []modding.FieldSpec{
					{Name: "value", Type: "number", Doc: "Points awarded by the gem."},
					{Name: "gems", Type: "number", Doc: "Total gems collected in this run."},
					{Name: "score", Type: "number", Doc: "Current score after collecting the gem."},
				},
			},
			{
				Name: "player_hurt",
				Doc:  "Fired when the explorer takes damage.",
				Payload: []modding.FieldSpec{
					{Name: "hearts", Type: "number", Doc: "Remaining hearts."},
				},
			},
			{
				Name: "level_victory",
				Doc:  "Fired when the explorer reaches the goal portal.",
				Payload: []modding.FieldSpec{
					{Name: "score", Type: "number"},
					{Name: "gems", Type: "number"},
					{Name: "hearts", Type: "number"},
				},
			},
			{
				Name: "game_over",
				Doc:  "Fired when hearts reach zero.",
				Payload: []modding.FieldSpec{
					{Name: "score", Type: "number"},
					{Name: "gems", Type: "number"},
				},
			},
		},
		Prefabs: []modding.PrefabSpec{
			{
				Name: "gem",
				Doc:  "Collectible cave gem.",
				Props: []modding.FieldSpec{
					{Name: "value", Type: "number", Optional: true, Doc: "Score value (default 100)."},
				},
			},
			{
				Name: "slime",
				Doc:  "Patrolling cave slime enemy.",
				Props: []modding.FieldSpec{
					{Name: "speed", Type: "number", Optional: true, Doc: "Patrol speed in pixels/sec (default 36)."},
					{Name: "patrolWidth", Type: "number", Optional: true, Doc: "Total patrol width in pixels (default 64)."},
				},
			},
			{
				Name: "popup",
				Doc:  "Floating world-space text popup.",
				Props: []modding.FieldSpec{
					{Name: "text", Type: "string", Optional: true, Doc: "Label displayed above (x, y)."},
				},
			},
		},
		State: []modding.StateKeySpec{
			{Key: "score", Type: "number", Writable: true, Default: 0, Doc: "Current run score."},
			{Key: "hearts", Type: "number", Writable: true, Default: maxHearts, Doc: "Explorer's remaining hearts (1..3)."},
			{Key: "gems", Type: "number", Writable: false, Default: 0, Doc: "Gems collected so far in this run."},
			{Key: "totalGems", Type: "number", Writable: false, Default: 0, Doc: "Total gems in the current level."},
			{Key: "phase", Type: "string", Writable: false, Default: "title", Doc: "Game phase: title, playing, victory, or gameOver."},
			{Key: "playerX", Type: "number", Writable: false, Default: 0, Doc: "Explorer world X coordinate."},
			{Key: "playerY", Type: "number", Writable: false, Default: 0, Doc: "Explorer world Y coordinate."},
		},
		Sounds: []modding.SoundSpec{
			{Name: "jump", Doc: "Explorer jump effect."},
			{Name: "gem", Doc: "Gem pickup chime."},
			{Name: "hurt", Doc: "Damage hurt sound."},
			{Name: "win", Doc: "Victory fanfare."},
		},
		Slots: []modding.SlotSpec{
			{Name: "hud", Doc: "Overlay slot shown while playing."},
		},
		SampleMod: &modding.SampleModSpec{
			ID:           "com.caverun.bonus-gems",
			Name:         "Bonus Gems",
			Description:  "Awards +50 bonus points on every gem pickup, spawns a floating popup, and shows a HUD combo badge.",
			Capabilities: modding.CapReadState | modding.CapWriteState | modding.CapSpawnEntity | modding.CapUI,
			Code: `import { Text, View } from "nsgo";
import { onEvent, getState, setState, spawn, mountPanel, log } from "game";

let combo = 0;

onEvent("gem_collected", (payload) => {
  combo += 1;
  const cur = (getState("score") as number) ?? 0;
  const bonus = 50;
  setState("score", cur + bonus);
  const px = (getState("playerX") as number) ?? 0;
  const py = (getState("playerY") as number) ?? 0;
  spawn("popup", px, py - 12, { text: "+50 BONUS" });
  log("Gem combo", combo, "score:", cur + bonus, "value:", payload?.value ?? 0);
});

mountPanel("bonus-gems-badge", () => (
  <View>
    <Text>Bonus Gems Active</Text>
  </View>
), "hud");
`,
			TestYAML: `version: 1
name: Cave Run Bonus Gems sample mod
mod: .
kit: ../modkit.yaml
state:
  score: 100
  playerX: 64
  playerY: 120
cases:
  - name: awards bonus points and spawns popup on gem pickup
    steps:
      - emit:
          name: gem_collected
          payload:
            value: 100
            gems: 1
            score: 100
    expect:
      state:
        score: 150
      stateWrites:
        - key: score
          value: 150
      spawns:
        - prefab: popup
          x: 64
          "y": 108
          props:
            text: "+50 BONUS"
      logs:
        - contains: "Gem combo 1 score: 150"
      panels:
        - id: bonus-gems-badge
          slot: hud
`,
		},
	}
}

func handleModSDK() bool {
	handled, err := modding.HandleSDKEnv(caveRunModSurface())
	if !handled {
		return false
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "caverun: %v\n", err)
		os.Exit(1)
	}
	return true
}

type modHost struct {
	mgr   *modding.Manager
	extra map[string]any
}

func (g *caveRun) initMods(cx *core.Scope) {
	extra := map[string]any{}
	bridge := modding.GameBridge{
		OnSpawn: func(req modding.SpawnRequest) (string, error) {
			if g.level == nil {
				return "", fmt.Errorf("level not loaded")
			}
			switch req.Prefab {
			case "gem":
				val := 100
				if v, ok := propFloat(req.Props, "value"); ok && v > 0 {
					val = int(v)
				}
				id := g.level.spawnGem(float32(req.X), float32(req.Y), val)
				g.syncHUD()
				return id, nil
			case "slime":
				speed := float32(36)
				if v, ok := propFloat(req.Props, "speed"); ok && v > 0 {
					speed = float32(v)
				}
				patrolHalf := float32(32)
				if v, ok := propFloat(req.Props, "patrolWidth"); ok && v > 0 {
					patrolHalf = float32(v) / 2
				}
				id := g.level.spawnSlime(float32(req.X), float32(req.Y), speed, patrolHalf)
				g.syncHUD()
				return id, nil
			case "popup":
				text := "MOD!"
				if req.Props != nil {
					if s, ok := req.Props["text"].(string); ok && s != "" {
						text = s
					}
				}
				return g.level.spawnPopup(text, float32(req.X), float32(req.Y)), nil
			default:
				return "", fmt.Errorf("unknown prefab %q", req.Prefab)
			}
		},
		OnGetState: func(_, key string) (any, bool) {
			switch key {
			case "score":
				if g.level != nil {
					return g.level.score, true
				}
				return g.score.GetUntracked(), true
			case "hearts":
				if g.level != nil {
					return g.level.hearts, true
				}
				return g.hearts.GetUntracked(), true
			case "gems":
				if g.level != nil {
					return g.level.gemsCollected, true
				}
				return g.gems.GetUntracked(), true
			case "totalGems":
				if g.level != nil {
					return len(g.level.gems), true
				}
				return g.totalGems.GetUntracked(), true
			case "phase":
				return g.phaseName(), true
			case "playerX":
				if g.level != nil && g.level.playerBody != nil {
					return float64(g.level.playerBody.Bounds().X), true
				}
				return 0.0, true
			case "playerY":
				if g.level != nil && g.level.playerBody != nil {
					return float64(g.level.playerBody.Bounds().Y), true
				}
				return 0.0, true
			default:
				v, ok := extra[key]
				return v, ok
			}
		},
		OnSetState: func(_, key string, val any) error {
			switch key {
			case "score":
				if n, ok := asModNumber(val); ok {
					if g.level != nil {
						g.level.score = int(n)
						g.syncHUD()
					} else {
						g.score.Set(int(n))
					}
				}
				return nil
			case "hearts":
				if n, ok := asModNumber(val); ok {
					hp := int(n)
					if hp < 0 {
						hp = 0
					}
					if hp > maxHearts {
						hp = maxHearts
					}
					if g.level != nil {
						g.level.hearts = hp
						g.syncHUD()
					} else {
						g.hearts.Set(hp)
					}
				}
				return nil
			default:
				extra[key] = val
				return nil
			}
		},
		OnPlaySound: func(req modding.SoundRequest) error {
			switch req.Name {
			case "jump":
				g.playFX(g.fxJump)
			case "gem":
				g.playFX(g.fxGem)
			case "hurt":
				g.playFX(g.fxHurt)
			case "win":
				g.playFX(g.fxWin)
			default:
				return fmt.Errorf("unknown sound %q", req.Name)
			}
			return nil
		},
	}

	opts := caveRunModSurface().ManagerOptions(bridge)
	opts.StorageKey = "caverun.mods"
	mgr := modding.NewManager(cx, opts)
	g.mods = &modHost{mgr: mgr, extra: extra}

	// Discover local ./mods directory if present.
	if info, err := os.Stat("mods"); err == nil && info.IsDir() {
		_, _ = mgr.Discover("mods")
		_ = mgr.LoadAll()
	}
	// Attach a dev mod when launched via `game mod run`.
	_, _ = modding.AttachDevMod(cx, mgr, 250*time.Millisecond)
}

func (g *caveRun) phaseName() string {
	switch g.phase.GetUntracked() {
	case phaseTitle:
		return "title"
	case phasePlaying:
		return "playing"
	case phaseVictory:
		return "victory"
	case phaseGameOver:
		return "gameOver"
	default:
		return "title"
	}
}

func (g *caveRun) stepMods(dt time.Duration) {
	if g.mods != nil && g.mods.mgr != nil && g.phase.GetUntracked() == phasePlaying && !g.paused.GetUntracked() {
		g.mods.mgr.Step(dt)
	}
}

func (g *caveRun) emitModEvent(name string, payload any) {
	if g.mods != nil && g.mods.mgr != nil {
		g.mods.mgr.Emit(name, payload)
	}
}

func (g *caveRun) renderModHUDPanels() core.Node {
	if g.mods == nil || g.mods.mgr == nil {
		return nil
	}
	return g.mods.mgr.PanelsView("hud")
}

func propFloat(props map[string]any, key string) (float64, bool) {
	if props == nil {
		return 0, false
	}
	return asModNumber(props[key])
}

func asModNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case float32:
		return float64(n), true
	case float64:
		return n, true
	default:
		return 0, false
	}
}
