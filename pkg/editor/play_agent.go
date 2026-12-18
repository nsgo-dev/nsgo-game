package editor

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	gamemcp "github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
)

// PlayStartOptions configures StartPlayAgent for an editor-MCP-driven Play session.
type PlayStartOptions struct {
	Paused     bool
	Seed       *uint64
	Replay     *replay.Recording
	ReplayPath string
	Agent      bool
}

// PlayAgentPlaying reports whether Play mode is currently active under agent control.
func (e *Editor) PlayAgentPlaying() bool {
	return e != nil && e.playing && e.playAgentPlaying
}

// PlayBridge returns the in-process mcp.Bridge attached to the active Play session, or nil when stopped.
// Calling PlayBridge synchronizes the bridge's entity world with the latest Play scene state.
func (e *Editor) PlayBridge() *gamemcp.Bridge {
	if e == nil || !e.playing {
		return nil
	}
	e.SyncPlayBridgeWorld()
	return e.playBridge
}

// PlayEntityByRef resolves a bridge entity ref (from game_entities_list) back to its live BuiltObject.
func (e *Editor) PlayEntityByRef(ref string) (*sceneformat.BuiltObject, bool) {
	if e == nil || !e.playing || e.playWorld == nil {
		return nil, false
	}
	ent, err := gamemcp.ParseEntityRef(ref)
	if err != nil {
		return nil, false
	}
	bo := e.playEntityObject[ent]
	if bo == nil || bo.Freed() {
		return nil, false
	}
	return bo, true
}

// PlayEntityRefForID returns the bridge entity ref for a live BuiltObject ID in Play mode.
func (e *Editor) PlayEntityRefForID(id string) (string, bool) {
	if e == nil || !e.playing || e.playWorld == nil {
		return "", false
	}
	ent, ok := e.playEntities[id]
	if !ok || !e.playWorld.Alive(ent) {
		return "", false
	}
	return gamemcp.FormatEntityRef(ent), true
}

// UnsavedStagedPlayBlockers returns sorted project-relative paths of any unsaved staged edits
// (from an active or kept agent turn, or non-active open documents) that the Play scene would not include.
func (e *Editor) UnsavedStagedPlayBlockers() []string {
	if e == nil {
		return nil
	}
	seen := make(map[string]struct{})
	add := func(rel string) {
		if rel == "" {
			return
		}
		seen[rel] = struct{}{}
	}
	for rel, s := range e.stagedFiles {
		if s == nil {
			continue
		}
		if !(s.dirty || s.shouldDelete || s.fromPending) {
			continue
		}
		if e.isTurnFileActiveScene(rel, s.abs) {
			continue
		}
		add(rel)
	}
	if e.agentTurn != nil {
		switch e.agentTurn.status {
		case AgentTurnWorking, AgentTurnPending, AgentTurnStopped:
			for _, rel := range e.agentTurn.fileOrder {
				tf := e.agentTurn.files[rel]
				if tf == nil || tf.kind == TurnFileProject || e.isTurnFileActiveScene(tf.rel, tf.abs) {
					continue
				}
				if !turnFileHasUnsavedStagedEdits(tf) {
					continue
				}
				if idx := e.findTabByPath(tf.rel, tf.abs); idx >= 0 && idx != e.activeTab && e.tabDirtyAt(idx) {
					add(tf.displayPath())
				} else if tf.kind == TurnFileDataTable && e.table != nil && e.dataTableMatchPath(e.table.path) == tf.rel && e.DataTableDirty() {
					add(tf.displayPath())
				} else if tf.kind == TurnFileClip && e.clip != nil && e.clipMeta.path != "" {
					if clipRel, ok := e.projectRel(e.clipMeta.path); ok && clipRel == tf.rel && e.ClipDirty() {
						add(tf.displayPath())
					}
				}
			}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(seen))
}

func turnFileHasUnsavedStagedEdits(tf *turnFile) bool {
	if tf == nil {
		return false
	}
	for _, ch := range tf.changes() {
		if !tf.reverted[ch.ID] {
			return true
		}
	}
	return false
}

// StartPlayAgent starts Play mode on behalf of an agent (or scripted MCP caller) with explicit
// pause, seed, and optional replay recording options.
func (e *Editor) StartPlayAgent(opts PlayStartOptions) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.Doc == nil {
		return errors.New("editor: cannot play nil scene document")
	}
	if e.playing {
		return errors.New("editor: Play mode is already active")
	}
	if blockers := e.UnsavedStagedPlayBlockers(); len(blockers) > 0 {
		return fmt.Errorf("editor: Play refuses while unsaved staged edits exist outside the active scene (%s); save or keep/revert them first", strings.Join(blockers, ", "))
	}
	if !opts.Paused && !e.HasScope() {
		return errors.New("editor: unpaused Play mode requires an open editor window (pass paused: true for headless stepping)")
	}

	if opts.Seed != nil {
		e.playPrevSeed = e.PlaySeed
		e.playHasPrevSeed = true
		e.PlaySeed = *opts.Seed
	}
	var playback *replay.Recording
	if opts.Replay != nil {
		playback = opts.Replay.Clone()
		e.playReplay = playback
		e.playReplayPlayer = replay.NewPlayer(playback)
		e.playReplayPath = opts.ReplayPath
		e.playReplayRunIndex = 0
	}
	e.playAgentPlaying = opts.Agent

	if err := e.startPlaySession(e.scope, playback, opts.Paused); err != nil {
		e.playAgentPlaying = false
		e.playReplay = nil
		e.playReplayPlayer = nil
		e.playReplayPath = ""
		e.playReplayRunIndex = 0
		if e.playHasPrevSeed {
			e.PlaySeed = e.playPrevSeed
			e.playPrevSeed = 0
			e.playHasPrevSeed = false
		}
		return err
	}
	if opts.Agent {
		e.playMarks.agentActive = true
		e.notify()
	}
	return nil
}

// StopPlayAgent stops Play mode on behalf of an agent, restoring the pre-play scene snapshot,
// while refusing if a turn holds unsaved staged edits the scene would not include.
func (e *Editor) StopPlayAgent() error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if blockers := e.UnsavedStagedPlayBlockers(); len(blockers) > 0 {
		return fmt.Errorf("editor: stop refuses while unsaved staged edits exist outside the active scene (%s); save or keep/revert them first", strings.Join(blockers, ", "))
	}
	if !e.playing {
		return errors.New("editor: Play mode is not active")
	}
	return e.Stop()
}

func (e *Editor) newPlayAgentActions(rate int) *input.Actions {
	a := input.NewActions()
	if rate > 0 {
		a.SetStepRate(rate)
	}
	if e != nil && e.Project != nil {
		e.Project.BindInput(a)
	}
	return a
}

func (e *Editor) initPlayBridge(playOverlay *gamedebug.Overlay, playProf *gamedebug.Profiler, playGC *gamedebug.GCMonitor) *gamemcp.Bridge {
	profileDir := filepath.Join(os.TempDir(), "nsgo-editor-profiles")
	if root := e.codeReviewProjectRoot(); root != "" {
		profileDir = filepath.Join(root, ".nsgo", "profiles")
	}
	w := entities.NewWorld()
	sc := &scene.Scene{}
	e.playWorld = w
	e.playSceneMirror = sc
	e.playEntities = make(map[string]entities.Entity)
	e.playEntityObject = make(map[entities.Entity]*sceneformat.BuiltObject)
	e.playRegComps = make(map[string]bool)

	bridge := gamemcp.New(gamemcp.Config{
		Overlay:    playOverlay,
		Profiler:   playProf,
		GC:         playGC,
		ProfileDir: profileDir,
		WorldFunc: func() *entities.World {
			return e.playWorld
		},
		EntityName: func(ent entities.Entity) string {
			if bo := e.playEntityObject[ent]; bo != nil && bo.Doc != nil && bo.Doc.Name != "" {
				return bo.Doc.Name
			}
			return ""
		},
		EntityLayer: func(ent entities.Entity) string {
			if bo := e.playEntityObject[ent]; bo != nil {
				return bo.Layer
			}
			return ""
		},
		EntityTags: func(ent entities.Entity) []string {
			if bo := e.playEntityObject[ent]; bo != nil && bo.Doc != nil && len(bo.Doc.Groups) > 0 {
				return slices.Clone(bo.Doc.Groups)
			}
			return nil
		},
		SceneFunc: func() *scene.Scene {
			return e.playSceneMirror
		},
		LoopFunc: func() *gameloop.Loop {
			return e.playLoop
		},
		ActionsFunc: func() *input.Actions {
			return e.playAgentActions
		},
		ViewportFunc: func() screen.Viewport {
			vw, vh := e.ViewportSize()
			return screen.Viewport{
				Width:  vw,
				Height: vh,
				Mode:   screen.ModeFit,
			}
		},
		ViewSizeFunc: func() core.Size {
			cw, ch := e.CanvasSize()
			if cw <= 0 || ch <= 0 {
				cw, ch = e.ViewportSize()
			}
			return core.Size{Width: core.Points(cw), Height: core.Points(ch)}
		},
		CameraFunc: func() *tilemap.Camera {
			if e.playScene != nil {
				return e.playScene.NewCamera()
			}
			return nil
		},
		RenderStatsFunc: func() gamemcp.PerfRender3DStats {
			if e.ViewMode != ViewMode3D {
				return gamemcp.PerfRender3DStats{}
			}
			rs := e.RenderStats3D()
			out := gamemcp.PerfRender3DStats{
				TotalItems:       rs.TotalItems,
				CulledItems:      rs.CulledItems,
				Occluded:         rs.Occluded,
				VisibleItems:     rs.VisibleItems,
				OpaqueDraws:      rs.OpaqueDraws,
				TransparentDraws: rs.TransparentDraws,
				InstancedBatches: rs.InstancedBatches,
				TotalDrawCalls:   rs.TotalDrawCalls,
				Triangles:        rs.Triangles,
				Vertices:         rs.Vertices,
				MaterialSwitches: rs.MaterialSwitches,
				PipelineSwitches: rs.PipelineSwitches,
				TextureBytes:     rs.TextureBytes,
				BufferBytes:      rs.BufferBytes,
				GPUMs:            rs.GPUMs,
				Particles:        rs.Particles,
				GPUParticles:     rs.GPUParticles,

				DepthPrepassDraws:     rs.DepthPrepassDraws,
				DepthPrepassTriangles: rs.DepthPrepassTriangles,
				DepthPrepassVertices:  rs.DepthPrepassVertices,
			}
			if len(rs.Passes) > 0 {
				out.Passes = make([]gamemcp.PerfPassTime, len(rs.Passes))
				for i, pt := range rs.Passes {
					out.Passes[i] = gamemcp.PerfPassTime{Label: pt.Label, DurationMs: pt.Ms(), Frame: pt.Frame}
				}
			}
			return out
		},
	})
	e.playBridge = bridge
	e.SyncPlayBridgeWorld()
	return bridge
}

// SyncPlayBridgeWorld updates the Play-mode mcp.Bridge's entity world and camera mirror from e.playScene.
func (e *Editor) SyncPlayBridgeWorld() {
	if e == nil || !e.playing || e.playScene == nil || e.playWorld == nil || e.playWorld.Disposed() {
		return
	}
	w := e.playWorld
	if e.playSceneMirror != nil {
		e.playSceneMirror.Camera = e.playScene.NewCamera()
	}

	aliveIDs := make(map[string]bool)
	h := w.Hierarchy2D()
	refs := entities.Component[sceneformat.ObjectRef](w)

	var registerComp = func(compName string) {
		if e.playBridge == nil || e.playRegComps[compName] {
			return
		}
		if compName == "object_ref" || compName == "transform2d" || compName == "world_transform2d" {
			return
		}
		e.playRegComps[compName] = true
		name := compName
		_ = gamemcp.RegisterComponentFunc(e.playBridge, name, func(_ *entities.World, ent entities.Entity) (any, bool, error) {
			bo := e.playEntityObject[ent]
			if bo == nil || bo.Freed() || bo.Doc == nil || len(bo.Doc.Components) == 0 {
				return nil, false, nil
			}
			val, ok := bo.Doc.Components[name]
			if !ok {
				return nil, false, nil
			}
			return cloneAny(val), true, nil
		})
	}

	var syncObj func(bo *sceneformat.BuiltObject, parentEnt entities.Entity)
	syncObj = func(bo *sceneformat.BuiltObject, parentEnt entities.Entity) {
		if bo == nil || bo.Doc == nil || bo.Freed() {
			return
		}
		aliveIDs[bo.ID] = true
		ent, ok := e.playEntities[bo.ID]
		if !ok || !w.Alive(ent) {
			ent = w.Spawn()
			e.playEntities[bo.ID] = ent
		}
		e.playEntityObject[ent] = bo
		h.SetLocal(ent, entities.Transform2D{
			X:        bo.Doc.X,
			Y:        bo.Doc.Y,
			Rotation: bo.Doc.Rotation,
			ScaleX:   bo.Doc.EffectiveScaleX(),
			ScaleY:   bo.Doc.EffectiveScaleY(),
			Hidden:   !bo.WorldVisible,
		})
		refs.Set(ent, sceneformat.ObjectRef{ID: bo.ID, Layer: bo.Layer})
		if len(bo.Doc.Groups) > 0 {
			entities.Set(w, ent, entities.Groups{Names: slices.Clone(bo.Doc.Groups)})
		} else if entities.Has[entities.Groups](w, ent) {
			entities.Remove[entities.Groups](w, ent)
		}
		if parentEnt != entities.Zero {
			_ = h.SetParent(ent, parentEnt, false)
		} else if _, hasP := w.ParentOf(ent); hasP {
			h.Detach(ent, false)
		}
		for compName := range bo.Doc.Components {
			registerComp(compName)
		}
		for _, ch := range bo.Children {
			syncObj(ch, ent)
		}
	}

	for _, layer := range e.playScene.Layers {
		if layer == nil {
			continue
		}
		for _, bo := range layer.Objects {
			syncObj(bo, entities.Zero)
		}
	}

	for id, ent := range e.playEntities {
		if !aliveIDs[id] {
			delete(e.playEntities, id)
			delete(e.playEntityObject, ent)
			if w.Alive(ent) {
				w.Destroy(ent)
			}
		}
	}
}

// compositePlayInput merges the person's Editor.PlayInputSource and the agent's MCP input.Actions
// so the person's own Play input always wins over any agent-driven input.
type compositePlayInput struct {
	ed        *Editor
	agent     *input.Actions
	personWon bool
}

func (c *compositePlayInput) personSource() replay.ActionSource {
	if c == nil || c.ed == nil {
		return nil
	}
	return c.ed.PlayInputSource
}

func (c *compositePlayInput) Step() {
	if c == nil {
		return
	}
	person := c.personSource()
	if person != nil {
		person.Step()
	}
	if c.agent != nil {
		c.agent.Step()
	}
	c.personWon = c.isPersonActive(person)
	if c.personWon && c.agent != nil {
		// Release any held agent input when the person intervenes so the person takes clean control.
		c.agent.Reset()
	}
}

func (c *compositePlayInput) isPersonActive(person replay.ActionSource) bool {
	if person == nil {
		return false
	}
	checkAction := func(name string) bool {
		if name == "" {
			return false
		}
		return person.Pressed(name) || person.JustPressed(name) || person.JustReleased(name)
	}
	checkAxis := func(name string) bool {
		if name == "" {
			return false
		}
		return person.Axis(name) != 0
	}
	if c.ed != nil {
		for _, a := range c.ed.playWatchedActions() {
			if checkAction(a) {
				return true
			}
		}
		for _, ax := range c.ed.PlayInputAxes {
			if checkAxis(ax) {
				return true
			}
		}
	}
	if c.agent != nil {
		for _, a := range c.agent.ActionNames() {
			if checkAction(a) {
				return true
			}
		}
		for _, ax := range c.agent.AxisNames() {
			if checkAxis(ax) {
				return true
			}
		}
	}
	if pa, ok := person.(*input.Actions); ok && pa != nil {
		for _, a := range pa.ActionNames() {
			if checkAction(a) {
				return true
			}
		}
		for _, ax := range pa.AxisNames() {
			if checkAxis(ax) {
				return true
			}
		}
		for _, vn := range pa.VectorNames() {
			if pa.Vector(vn) != (math2d.Vec2{}) {
				return true
			}
		}
	} else if pv, ok := person.(sceneformat.VectorInput); ok && c.agent != nil {
		for _, vn := range c.agent.VectorNames() {
			if pv.Vector(vn) != (math2d.Vec2{}) {
				return true
			}
		}
	}
	return false
}

func (c *compositePlayInput) Pressed(name string) bool {
	if c == nil {
		return false
	}
	person := c.personSource()
	if c.personWon {
		return person != nil && person.Pressed(name)
	}
	if person != nil && (person.Pressed(name) || person.JustPressed(name) || person.JustReleased(name)) {
		return person.Pressed(name)
	}
	return c.agent != nil && c.agent.Pressed(name)
}

func (c *compositePlayInput) JustPressed(name string) bool {
	if c == nil {
		return false
	}
	person := c.personSource()
	if c.personWon {
		return person != nil && person.JustPressed(name)
	}
	if person != nil && (person.Pressed(name) || person.JustPressed(name) || person.JustReleased(name)) {
		return person.JustPressed(name)
	}
	return c.agent != nil && c.agent.JustPressed(name)
}

func (c *compositePlayInput) JustReleased(name string) bool {
	if c == nil {
		return false
	}
	person := c.personSource()
	if c.personWon {
		return person != nil && person.JustReleased(name)
	}
	if person != nil && (person.Pressed(name) || person.JustPressed(name) || person.JustReleased(name)) {
		return person.JustReleased(name)
	}
	return c.agent != nil && c.agent.JustReleased(name)
}

func (c *compositePlayInput) Axis(name string) float64 {
	if c == nil {
		return 0
	}
	person := c.personSource()
	if c.personWon {
		if person == nil {
			return 0
		}
		return person.Axis(name)
	}
	if person != nil {
		if v := person.Axis(name); v != 0 {
			return v
		}
	}
	if c.agent != nil {
		return c.agent.Axis(name)
	}
	return 0
}

func (c *compositePlayInput) Vector(name string) math2d.Vec2 {
	if c == nil {
		return math2d.Vec2{}
	}
	person := c.personSource()
	if c.personWon {
		if pv, ok := person.(sceneformat.VectorInput); ok {
			return pv.Vector(name)
		}
		return math2d.Vec2{}
	}
	if pv, ok := person.(sceneformat.VectorInput); ok {
		if v := pv.Vector(name); v != (math2d.Vec2{}) {
			return v
		}
	}
	if c.agent != nil {
		return c.agent.Vector(name)
	}
	return math2d.Vec2{}
}
