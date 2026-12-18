package sceneformat

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/expr"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
	"go.yaml.in/yaml/v3"
)

// MapEventComponentVersion is the schema version of the built-in "map_event" scene component.
const MapEventComponentVersion = 1

// MapEventComponentName is the canonical scene YAML component key for map events.
const MapEventComponentName = "map_event"

// DefaultMapEventAction is the Input action name checked for "action" trigger map events when BuiltScene.EventAction is empty.
const DefaultMapEventAction = "action"

// IsMapEventComponent reports whether name is the built-in "map_event" component type.
func IsMapEventComponent(name string) bool {
	return name == MapEventComponentName
}

// MapEventComponent returns the ComponentType schema for the built-in "map_event" component.
func MapEventComponent() ComponentType {
	return ComponentType{
		Name: MapEventComponentName,
		Doc:  "Page-based map event with conditions, triggers (action, touch, autorun, parallel), and resumable command lists.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: MapEventComponentVersion, Min: Float64(MapEventComponentVersion), Max: Float64(MapEventComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "enabled", Kind: FieldBool, Default: true, Doc: "Whether the map event starts enabled."},
			{Name: "source", Kind: FieldString, Default: "", Doc: "Optional project-relative path to a standalone map-event YAML file (mutually exclusive with pages)."},
			{Name: "pages", Kind: FieldEventPages, Doc: "Ordered event pages; the last page whose conditions hold is active."},
		},
		Events: []Event{
			{Name: "started", Doc: "Emitted when a map-event page starts executing."},
			{Name: "finished", Doc: "Emitted when a map-event page finishes executing."},
			{Name: "page_changed", Doc: "Emitted when the active page changes."},
			{Name: "say", Doc: "Emitted when a say command executes."},
			{Name: "give", Doc: "Emitted when a give command executes."},
			{Name: "take", Doc: "Emitted when a take command executes."},
			{Name: "transfer", Doc: "Emitted when a transfer command executes."},
			{Name: "sound", Doc: "Emitted when a sound command executes."},
		},
		Handlers: []Handler{
			{
				Name: "trigger",
				Doc:  "Starts the active page of this map event if enabled and idle.",
				Func: handleMapEventTrigger,
			},
			{
				Name: "setEnabled",
				Doc:  "Enables or disables the map event.",
				Params: []Field{
					{Name: "enabled", Kind: FieldBool, Default: true, Doc: "Target enabled state."},
				},
				Func: handleMapEventSetEnabled,
			},
		},
	}
}

// RegisterMapEventComponent registers the built-in "map_event" component type on reg.
func RegisterMapEventComponent(reg *ComponentRegistry) error {
	return reg.Register(MapEventComponent())
}

// MapEventComponentRegistry returns a new ComponentRegistry pre-populated with the built-in "map_event" component.
func MapEventComponentRegistry() *ComponentRegistry {
	reg := NewComponentRegistry()
	if err := RegisterMapEventComponent(reg); err != nil {
		panic(err)
	}
	return reg
}

var (
	builtinMapEventOnce sync.Once
	builtinMapEventReg  *ComponentRegistry
)

func getBuiltinMapEventReg() *ComponentRegistry {
	builtinMapEventOnce.Do(func() {
		builtinMapEventReg = MapEventComponentRegistry()
	})
	return builtinMapEventReg
}

// MapEventCallbacks configures game-level hooks invoked when built-in "map_event" components run commands.
type MapEventCallbacks struct {
	OnSay      func(objectID string, cmd flow.SayCommand) bool
	OnChoose   func(objectID string, prompt flow.ChoosePrompt)
	OnGive     func(objectID string, cmd flow.ItemCommand) error
	OnTake     func(objectID string, cmd flow.ItemCommand) error
	OnTransfer func(objectID string, cmd flow.TransferCommand) error
	OnSound    func(objectID string, cmd flow.SoundCommand)
	OnDialogue func(objectID string, node string) flow.Step
	ItemCount  func(item string) int
	Funcs      map[string]expr.Func
}

// Signal event payloads emitted on BuiltScene.Signals during map_event execution.

// MapEventStartedEvent is emitted with "map_event.started" when a page begins running.
type MapEventStartedEvent struct {
	ObjectID string
	Page     int
	Trigger  string
}

// MapEventFinishedEvent is emitted with "map_event.finished" when a page finishes running.
type MapEventFinishedEvent struct {
	ObjectID string
	Page     int
}

// MapEventPageChangedEvent is emitted with "map_event.page_changed" when an event's active page changes.
type MapEventPageChangedEvent struct {
	ObjectID string
	Page     int
	Sprite   string
}

// MapEventSayEvent is emitted with "map_event.say" when a say command runs.
type MapEventSayEvent struct {
	ObjectID string
	Text     string
	Speaker  string
}

// MapEventItemEvent is emitted with "map_event.give" or "map_event.take" when an item command runs.
type MapEventItemEvent struct {
	ObjectID string
	Item     string
	Count    int
}

// MapEventTransferEvent is emitted with "map_event.transfer" when a transfer command runs.
type MapEventTransferEvent struct {
	ObjectID string
	Map      string
	Scene    string
	X, Y     int
	HasAt    bool
	Facing   string
}

// MapEventSoundEvent is emitted with "map_event.sound" when a sound command runs.
type MapEventSoundEvent struct {
	ObjectID string
	Cue      string
	Path     string
	Volume   float64
}

// MapEventRuntimeState is the readable runtime status of an object's "map_event" component.
type MapEventRuntimeState struct {
	Enabled    bool
	ActivePage int
	Trigger    string
	Sprite     string
	Running    bool
	Waiting    flow.CommandWaitKind
	Err        error
}

// MapEventObjectSnapshot captures the serializable runtime state of one "map_event" object.
type MapEventObjectSnapshot struct {
	ID          string             `yaml:"id" json:"id"`
	Enabled     bool               `yaml:"enabled" json:"enabled"`
	ActivePage  int                `yaml:"activePage" json:"activePage"`
	WasTouching bool               `yaml:"wasTouching,omitempty" json:"wasTouching,omitempty"`
	Event       flow.EventSnapshot `yaml:"event" json:"event"`
	MoveRoute   *MoveRouteSnapshot `yaml:"moveRoute,omitempty" json:"moveRoute,omitempty"`
}

// MoveRouteSnapshot saves the active position of a tile_movement route started by a move command.
type MoveRouteSnapshot struct {
	TargetID      string   `yaml:"targetId" json:"targetId"`
	Route         []string `yaml:"route" json:"route"`
	Index         int      `yaml:"index" json:"index"`
	StartedStep   bool     `yaml:"startedStep,omitempty" json:"startedStep,omitempty"`
	WaitRemaining float64  `yaml:"waitRemaining,omitempty" json:"waitRemaining,omitempty"`
}

type mapEventRuntime struct {
	bo          *BuiltObject
	enabled     bool
	doc         flow.MapEventDoc
	runner      *flow.EventRunner
	activePage  int
	runningPage int
	wasTouching bool
	activeMove  *tileMoveRouteStep
	bgMoves     []*tileMoveRouteStep
}

func (me *mapEventRuntime) hasActiveBgMoves() bool {
	for _, st := range me.bgMoves {
		if st != nil && !st.done {
			return true
		}
	}
	return false
}

func (me *mapEventRuntime) pruneBgMoves() {
	if len(me.bgMoves) == 0 {
		return
	}
	kept := me.bgMoves[:0]
	for _, st := range me.bgMoves {
		if st != nil && !st.done {
			kept = append(kept, st)
		}
	}
	clear(me.bgMoves[len(kept):])
	me.bgMoves = kept
}

func checkEventPages(v any) ([]flow.EventPage, string) {
	if v == nil {
		return nil, ""
	}
	if pages, ok := v.([]flow.EventPage); ok {
		if len(pages) == 0 {
			return nil, ""
		}
		if err := flow.ValidateMapEvent(flow.MapEventDoc{Version: flow.MapEventVersion, Pages: pages}); err != nil {
			return nil, err.Error()
		}
		return cloneEventPages(pages), ""
	}
	rawBytes, err := yaml.Marshal(map[string]any{
		"version": flow.MapEventVersion,
		"pages":   v,
	})
	if err != nil {
		return nil, fmt.Sprintf("invalid pages: %v", err)
	}
	doc, err := flow.ParseMapEvent(rawBytes)
	if err != nil {
		return nil, err.Error()
	}
	return doc.Pages, ""
}

func cloneEventPages(src []flow.EventPage) []flow.EventPage {
	if len(src) == 0 {
		return nil
	}
	// Round-trip through Marshal/Parse only if needed? No, shallow slice + deep map clone is cheap,
	// or YAML round-trip ensures zero shared mutable state including nested commands.
	raw, err := flow.EncodeMapEvent(flow.MapEventDoc{Version: flow.MapEventVersion, Pages: src})
	if err != nil {
		return slices.Clone(src)
	}
	doc, err := flow.ParseMapEvent(raw)
	if err != nil {
		return slices.Clone(src)
	}
	return doc.Pages
}

func extractMapEvents(s *BuiltScene, resolver AssetResolver) ([]*mapEventRuntime, map[string]*mapEventRuntime, error) {
	if s == nil || s.Doc == nil {
		return nil, nil, nil
	}
	var list []*mapEventRuntime
	byID := make(map[string]*mapEventRuntime)
	for li := range s.Doc.Layers {
		var walkErr error
		WalkObjects(s.Doc.Layers[li].Objects, func(o, _ *ObjectDoc) bool {
			bo := s.Objects[o.ID]
			if bo == nil || bo.isDead() {
				return true
			}
			me, has, err := buildMapEventForObject(s, bo, resolver)
			if err != nil {
				walkErr = err
				return false
			}
			if has {
				list = append(list, me)
				byID[bo.ID] = me
			}
			return true
		})
		if walkErr != nil {
			return nil, nil, walkErr
		}
	}
	if len(list) == 0 {
		return nil, nil, nil
	}
	return list, byID, nil
}

func buildMapEventForObject(s *BuiltScene, bo *BuiltObject, resolver AssetResolver) (*mapEventRuntime, bool, error) {
	if bo == nil || bo.Doc == nil || len(bo.Doc.Components) == 0 {
		return nil, false, nil
	}
	raw, has := bo.Doc.Components[MapEventComponentName]
	if !has {
		return nil, false, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, false, &ComponentError{
			Object:    bo.ID,
			Component: MapEventComponentName,
			Msg:       fmt.Sprintf("must be a mapping of fields, got %s", describeValue(raw)),
		}
	}
	resolved, err := getBuiltinMapEventReg().Resolve(MapEventComponentName, m)
	if err != nil {
		if ce, ok := err.(*ComponentError); ok {
			ce.Object = bo.ID
		}
		return nil, false, err
	}

	source, _ := resolved["source"].(string)
	pages, _ := resolved["pages"].([]flow.EventPage)
	var doc flow.MapEventDoc
	switch {
	case source != "" && len(pages) > 0:
		return nil, false, &ComponentError{
			Object:    bo.ID,
			Component: MapEventComponentName,
			Field:     "source",
			Msg:       "cannot set both source and inline pages",
		}
	case source != "":
		if !validFilePath(source) {
			return nil, false, &ComponentError{
				Object:    bo.ID,
				Component: MapEventComponentName,
				Field:     "source",
				Msg:       fmt.Sprintf("source %q must be a slash-separated path relative to the project root", source),
			}
		}
		fr, ok := resolver.(FileResolver)
		if !ok || fr == nil {
			return nil, false, &ComponentError{
				Object:    bo.ID,
				Component: MapEventComponentName,
				Field:     "source",
				Msg:       fmt.Sprintf("cannot load %q without a FileResolver", source),
			}
		}
		data, err := fr.ReadFile(source)
		if err != nil {
			return nil, false, &ComponentError{
				Object:    bo.ID,
				Component: MapEventComponentName,
				Field:     "source",
				Msg:       err.Error(),
			}
		}
		doc, err = flow.ParseMapEventWith(data, s.EventCommands)
		if err != nil {
			return nil, false, &ComponentError{
				Object:    bo.ID,
				Component: MapEventComponentName,
				Field:     "source",
				Msg:       err.Error(),
			}
		}
	case len(pages) > 0:
		doc = flow.MapEventDoc{Version: flow.MapEventVersion, Pages: pages}
		if err := flow.ValidateMapEventWith(doc, s.EventCommands); err != nil {
			return nil, false, &ComponentError{
				Object:    bo.ID,
				Component: MapEventComponentName,
				Field:     "pages",
				Msg:       err.Error(),
			}
		}
	default:
		return nil, false, &ComponentError{
			Object:    bo.ID,
			Component: MapEventComponentName,
			Field:     "pages",
			Msg:       "must define at least one page or a source file",
		}
	}

	enabled, _ := resolved["enabled"].(bool)
	me := &mapEventRuntime{
		bo:          bo,
		enabled:     enabled,
		doc:         doc,
		activePage:  -1,
		runningPage: -1,
	}
	me.runner = flow.NewEventRunnerWith(doc, s.mapEventRunnerOptions(me))
	me.activePage = me.runner.ActivePage(s.EventCallbacks.ItemCount)
	s.applyMapEventSprite(me)
	return me, true, nil
}

func (s *BuiltScene) mapEventRunnerOptions(me *mapEventRuntime) flow.CommandsOptions {
	id := me.bo.ID
	return flow.CommandsOptions{
		Vars:      s.Vars,
		ObjectID:  id,
		Registry:  s.EventCommands,
		Lists:     s.EventLists,
		Funcs:     s.EventCallbacks.Funcs,
		ItemCount: s.EventCallbacks.ItemCount,
		OnSay: func(cmd flow.SayCommand) bool {
			s.emitBehaviorEvent(id, MapEventComponentName+".say", MapEventSayEvent{
				ObjectID: id,
				Text:     cmd.Text,
				Speaker:  cmd.Speaker,
			})
			if s.EventCallbacks.OnSay != nil {
				return s.EventCallbacks.OnSay(id, cmd)
			}
			return true
		},
		OnChoose: func(prompt flow.ChoosePrompt) {
			if s.EventCallbacks.OnChoose != nil {
				s.EventCallbacks.OnChoose(id, prompt)
			}
		},
		OnGive: func(cmd flow.ItemCommand) error {
			s.emitBehaviorEvent(id, MapEventComponentName+".give", MapEventItemEvent{
				ObjectID: id,
				Item:     cmd.Item,
				Count:    cmd.Quantity(),
			})
			if s.EventCallbacks.OnGive != nil {
				return s.EventCallbacks.OnGive(id, cmd)
			}
			return nil
		},
		OnTake: func(cmd flow.ItemCommand) error {
			s.emitBehaviorEvent(id, MapEventComponentName+".take", MapEventItemEvent{
				ObjectID: id,
				Item:     cmd.Item,
				Count:    cmd.Quantity(),
			})
			if s.EventCallbacks.OnTake != nil {
				return s.EventCallbacks.OnTake(id, cmd)
			}
			return nil
		},
		OnMove: func(cmd flow.MoveCommand) flow.Step {
			st := s.newTileMoveRouteStep(id, cmd)
			if cmd.Wait {
				me.activeMove = st
			} else {
				me.bgMoves = append(me.bgMoves, st)
			}
			return st
		},
		OnTransfer: func(cmd flow.TransferCommand) error {
			x, y := cmd.X, cmd.Y
			hasAt := cmd.At != nil
			if hasAt {
				x, y = cmd.At[0], cmd.At[1]
			}
			s.emitBehaviorEvent(id, MapEventComponentName+".transfer", MapEventTransferEvent{
				ObjectID: id,
				Map:      cmd.Map,
				Scene:    cmd.Scene,
				X:        x,
				Y:        y,
				HasAt:    hasAt,
				Facing:   cmd.Facing,
			})
			if s.EventCallbacks.OnTransfer != nil {
				return s.EventCallbacks.OnTransfer(id, cmd)
			}
			return nil
		},
		OnSound: func(cmd flow.SoundCommand) {
			s.emitBehaviorEvent(id, MapEventComponentName+".sound", MapEventSoundEvent{
				ObjectID: id,
				Cue:      cmd.Cue,
				Path:     cmd.Path,
				Volume:   cmd.Volume,
			})
			if s.EventCallbacks.OnSound != nil {
				s.EventCallbacks.OnSound(id, cmd)
			}
		},
		OnDialogue: func(node string) flow.Step {
			if s.EventCallbacks.OnDialogue != nil {
				return s.EventCallbacks.OnDialogue(id, node)
			}
			return nil
		},
	}
}

func (s *BuiltScene) syncMapEventOptions(me *mapEventRuntime) {
	if me == nil || me.runner == nil {
		return
	}
	me.runner.SetOptions(s.mapEventRunnerOptions(me))
}

func (s *BuiltScene) applyMapEventSprite(me *mapEventRuntime) {
	if me == nil || me.bo == nil || me.bo.Doc == nil || me.activePage < 0 || me.activePage >= len(me.doc.Pages) {
		return
	}
	frame := me.doc.Pages[me.activePage].Sprite
	if frame == "" || me.bo.Doc.Sprite == nil {
		return
	}
	if me.bo.Doc.Sprite.Frame != frame {
		me.bo.Doc.Sprite.Frame = frame
		me.bo.Sync()
	}
}

func (s *BuiltScene) reconcileMapEventPages() {
	for _, me := range s.mapEvents {
		if me == nil || me.bo.isDead() {
			continue
		}
		s.syncMapEventOptions(me)
		nextPage := me.runner.ActivePage(s.EventCallbacks.ItemCount)
		if nextPage != me.activePage {
			me.activePage = nextPage
			spriteName := ""
			if nextPage >= 0 && nextPage < len(me.doc.Pages) {
				spriteName = me.doc.Pages[nextPage].Sprite
			}
			s.applyMapEventSprite(me)
			s.emitBehaviorEvent(me.bo.ID, MapEventComponentName+".page_changed", MapEventPageChangedEvent{
				ObjectID: me.bo.ID,
				Page:     nextPage,
				Sprite:   spriteName,
			})
		}
	}
}

func (s *BuiltScene) startMapEventPage(me *mapEventRuntime, page int) error {
	if me == nil || me.runner == nil || !me.enabled {
		return nil
	}
	if page < 0 || page >= len(me.doc.Pages) {
		return fmt.Errorf("sceneformat: map_event %q has no active page %d", me.bo.ID, page)
	}
	s.syncMapEventOptions(me)
	me.activeMove = nil
	me.bgMoves = nil
	me.runningPage = page
	if err := me.runner.Start(page); err != nil {
		me.runningPage = -1
		return err
	}
	trigger := me.doc.Pages[page].Trigger
	if trigger == flow.TriggerAutorun && s.activeAutorun == "" {
		s.activeAutorun = me.bo.ID
	}
	s.emitBehaviorEvent(me.bo.ID, MapEventComponentName+".started", MapEventStartedEvent{
		ObjectID: me.bo.ID,
		Page:     page,
		Trigger:  trigger,
	})
	return nil
}

func (s *BuiltScene) refreshActiveAutorun() {
	if s.activeAutorun != "" {
		aut := s.mapEventByID[s.activeAutorun]
		if aut != nil && !aut.bo.isDead() && aut.runner.Running() &&
			aut.runningPage >= 0 && aut.runningPage < len(aut.doc.Pages) &&
			aut.doc.Pages[aut.runningPage].Trigger == flow.TriggerAutorun {
			return
		}
		s.activeAutorun = ""
	}
	for _, me := range s.mapEvents {
		if me != nil && !me.bo.isDead() && me.runner.Running() &&
			me.runningPage >= 0 && me.runningPage < len(me.doc.Pages) &&
			me.doc.Pages[me.runningPage].Trigger == flow.TriggerAutorun {
			s.activeAutorun = me.bo.ID
			return
		}
	}
}

func (s *BuiltScene) stepMapEvents(dt time.Duration) {
	if s == nil || len(s.mapEvents) == 0 {
		return
	}
	s.reconcileMapEventPages()
	s.refreshActiveAutorun()

	// Start first eligible autorun if none is currently blocking.
	if s.activeAutorun == "" {
		for _, me := range s.mapEvents {
			if me == nil || me.bo.isDead() || !me.enabled || me.runner.Running() {
				continue
			}
			if me.activePage >= 0 && me.doc.Pages[me.activePage].Trigger == flow.TriggerAutorun {
				_ = s.startMapEventPage(me, me.activePage)
				break
			}
		}
	}

	// When no autorun is blocking, evaluate touch and action triggers.
	player := s.resolveEventPlayer()
	actionPressed := false
	if s.activeAutorun == "" && s.Input != nil {
		act := s.EventAction
		if act == "" {
			act = DefaultMapEventAction
		}
		actionPressed = s.Input.JustPressed(act)
	}

	if player != nil {
		for _, me := range s.mapEvents {
			if me == nil || me.bo.isDead() || me.bo == player {
				continue
			}
			touching := s.objectsTouch(player, me.bo)
			if s.activeAutorun == "" && me.enabled && !me.runner.Running() && me.activePage >= 0 {
				if me.doc.Pages[me.activePage].Trigger == flow.TriggerTouch && touching && !me.wasTouching {
					_ = s.startMapEventPage(me, me.activePage)
				}
			}
			me.wasTouching = touching
		}
	}

	if s.activeAutorun == "" && actionPressed {
		if target := s.findActionMapEvent(player); target != nil {
			_ = s.startMapEventPage(target, target.activePage)
		}
	}

	// Start eligible parallel events.
	for _, me := range s.mapEvents {
		if me == nil || me.bo.isDead() || !me.enabled || me.runner.Running() {
			continue
		}
		if me.activePage >= 0 && me.doc.Pages[me.activePage].Trigger == flow.TriggerParallel {
			_ = s.startMapEventPage(me, me.activePage)
		}
	}

	// Step all running events (autorun + parallels, or active action/touch) and any background move routes.
	for _, me := range s.mapEvents {
		if me == nil || me.bo.isDead() {
			continue
		}
		wasRunning := me.runner.Running()
		hasBG := me.hasActiveBgMoves()
		if !wasRunning && !hasBG {
			continue
		}
		s.syncMapEventOptions(me)
		idle := me.runner.Update(dt)
		me.pruneBgMoves()
		if wasRunning && idle {
			finishedPage := me.runningPage
			me.runningPage = -1
			me.activeMove = nil
			if s.activeAutorun == me.bo.ID {
				s.activeAutorun = ""
			}
			s.emitBehaviorEvent(me.bo.ID, MapEventComponentName+".finished", MapEventFinishedEvent{
				ObjectID: me.bo.ID,
				Page:     finishedPage,
			})
		}
	}
	s.refreshActiveAutorun()

	s.reconcileMapEventPages()
}

func (s *BuiltScene) resolveEventPlayer() *BuiltObject {
	if s == nil {
		return nil
	}
	if s.EventPlayerID != "" {
		if bo := s.Objects[s.EventPlayerID]; bo != nil && !bo.isDead() {
			return bo
		}
	}
	if grp := s.InGroup("player"); len(grp) > 0 {
		return grp[0]
	}
	if bo := s.Objects["player"]; bo != nil && !bo.isDead() {
		return bo
	}
	return nil
}

func (s *BuiltScene) objectTileSize(bo *BuiltObject) float64 {
	if oc := s.controllerByID[bo.ID]; oc != nil && oc.hasTileMove && oc.tileMove.tileSize > 0 {
		return oc.tileMove.tileSize
	}
	for _, l := range s.Layers {
		if l != nil && l.Map != nil && l.Map.TileWidth > 0 {
			return float64(l.Map.TileWidth)
		}
	}
	return 16
}

func (s *BuiltScene) objectsTouch(a, b *BuiltObject) bool {
	if a == nil || b == nil {
		return false
	}
	ax, ay := objectWorldPos(a)
	bx, by := objectWorldPos(b)
	ts := s.objectTileSize(a)
	half := ts * 0.5
	return math.Abs(float64(ax-bx)) < half && math.Abs(float64(ay-by)) < half
}

func (s *BuiltScene) findActionMapEvent(player *BuiltObject) *mapEventRuntime {
	if player == nil {
		// Without an explicit player object, trigger the first idle enabled action event if any?
		// Better: require a player object unless TriggerMapEvent is called explicitly.
		return nil
	}
	px, py := objectWorldPos(player)
	ts := s.objectTileSize(player)
	fx, fy := 0, 1
	if oc := s.controllerByID[player.ID]; oc != nil && oc.hasTileMove {
		if oc.tileMove.facingX != 0 || oc.tileMove.facingY != 0 {
			fx, fy = oc.tileMove.facingX, oc.tileMove.facingY
		}
	}
	aheadX := float64(px) + float64(fx)*ts
	aheadY := float64(py) + float64(fy)*ts
	tol := ts * 0.6

	// Prefer an action event on the tile directly in front of the player, then overlapping the player.
	for _, me := range s.mapEvents {
		if me == nil || me.bo.isDead() || !me.enabled || me.runner.Running() || me.activePage < 0 {
			continue
		}
		if me.doc.Pages[me.activePage].Trigger != flow.TriggerAction {
			continue
		}
		ex, ey := objectWorldPos(me.bo)
		if math.Abs(float64(ex)-aheadX) <= tol && math.Abs(float64(ey)-aheadY) <= tol {
			return me
		}
	}
	for _, me := range s.mapEvents {
		if me == nil || me.bo.isDead() || !me.enabled || me.runner.Running() || me.activePage < 0 {
			continue
		}
		if me.doc.Pages[me.activePage].Trigger != flow.TriggerAction {
			continue
		}
		if s.objectsTouch(player, me.bo) {
			return me
		}
	}
	return nil
}

// IsMapEventBlocking reports whether an autorun map_event is currently blocking player controller input.
func (s *BuiltScene) IsMapEventBlocking() bool {
	if s == nil || s.activeAutorun == "" {
		return false
	}
	me := s.mapEventByID[s.activeAutorun]
	return me != nil && !me.bo.isDead() && me.runner.Running()
}

// MapEventState returns the runtime status of objectID's built-in "map_event" component.
func (s *BuiltScene) MapEventState(objectID string) (MapEventRuntimeState, bool) {
	if s == nil {
		return MapEventRuntimeState{}, false
	}
	me := s.mapEventByID[objectID]
	if me == nil || me.bo.isDead() {
		return MapEventRuntimeState{}, false
	}
	var trigger, sprite string
	if me.activePage >= 0 && me.activePage < len(me.doc.Pages) {
		trigger = me.doc.Pages[me.activePage].Trigger
		sprite = me.doc.Pages[me.activePage].Sprite
	}
	return MapEventRuntimeState{
		Enabled:    me.enabled,
		ActivePage: me.activePage,
		Trigger:    trigger,
		Sprite:     sprite,
		Running:    me.runner.Running(),
		Waiting:    me.runner.Waiting(),
		Err:        me.runner.Err(),
	}, true
}

// TriggerMapEvent starts objectID's active map-event page (when enabled and idle).
func (s *BuiltScene) TriggerMapEvent(objectID string) error {
	if s == nil {
		return errors.New("sceneformat: nil BuiltScene")
	}
	me := s.mapEventByID[objectID]
	if me == nil || me.bo.isDead() {
		return fmt.Errorf("sceneformat: object %q has no live map_event component", objectID)
	}
	if !me.enabled {
		return fmt.Errorf("sceneformat: map_event %q is disabled", objectID)
	}
	if me.runner.Running() {
		return fmt.Errorf("sceneformat: map_event %q is already running", objectID)
	}
	s.syncMapEventOptions(me)
	page := me.runner.ActivePage(s.EventCallbacks.ItemCount)
	me.activePage = page
	if page < 0 {
		return fmt.Errorf("sceneformat: map_event %q has no eligible page", objectID)
	}
	return s.startMapEventPage(me, page)
}

// InteractMapEvent finds the idle action-triggered map_event facing or overlapping the player and starts it.
func (s *BuiltScene) InteractMapEvent() (string, bool) {
	if s == nil || s.IsMapEventBlocking() {
		return "", false
	}
	s.reconcileMapEventPages()
	target := s.findActionMapEvent(s.resolveEventPlayer())
	if target == nil {
		return "", false
	}
	if err := s.startMapEventPage(target, target.activePage); err != nil {
		return "", false
	}
	return target.bo.ID, true
}

// ContinueMapEvent advances past a paused say command on objectID's map event.
func (s *BuiltScene) ContinueMapEvent(objectID string) error {
	if s == nil {
		return errors.New("sceneformat: nil BuiltScene")
	}
	me := s.mapEventByID[objectID]
	if me == nil || me.bo.isDead() {
		return fmt.Errorf("sceneformat: object %q has no live map_event component", objectID)
	}
	return me.runner.Continue()
}

// ChooseMapEvent selects choice index for a paused choose command on objectID's map event.
func (s *BuiltScene) ChooseMapEvent(objectID string, choice int) error {
	if s == nil {
		return errors.New("sceneformat: nil BuiltScene")
	}
	me := s.mapEventByID[objectID]
	if me == nil || me.bo.isDead() {
		return fmt.Errorf("sceneformat: object %q has no live map_event component", objectID)
	}
	return me.runner.Choose(choice)
}

// SetMapEventEnabled enables or disables objectID's map_event component.
func (s *BuiltScene) SetMapEventEnabled(objectID string, enabled bool) bool {
	if s == nil {
		return false
	}
	me := s.mapEventByID[objectID]
	if me == nil || me.bo.isDead() {
		return false
	}
	me.enabled = enabled
	return true
}

func handleMapEventTrigger(c Call) {
	bs, _ := resolveControllerScene(c)
	if bs == nil || c.Target == nil {
		return
	}
	_ = bs.TriggerMapEvent(c.Target.ID)
}

func handleMapEventSetEnabled(c Call) {
	bs, _ := resolveControllerScene(c)
	if bs == nil || c.Target == nil {
		return
	}
	enabled := true
	if v, ok := c.Args["enabled"].(bool); ok {
		enabled = v
	}
	bs.SetMapEventEnabled(c.Target.ID, enabled)
}

// tileMoveRouteStep executes a flow.MoveCommand route through BuiltScene's tile_movement controller.
type tileMoveRouteStep struct {
	scene         *BuiltScene
	targetID      string
	route         []string
	index         int
	startedStep   bool
	waitRemaining float64
	done          bool
}

func (s *BuiltScene) newTileMoveRouteStep(ownerID string, cmd flow.MoveCommand) *tileMoveRouteStep {
	targetID := cmd.Target
	switch targetID {
	case "", "self":
		targetID = ownerID
	case "player":
		if p := s.resolveEventPlayer(); p != nil {
			targetID = p.ID
		}
	}
	return &tileMoveRouteStep{
		scene:    s,
		targetID: targetID,
		route:    slices.Clone(cmd.Route),
	}
}

func (st *tileMoveRouteStep) Update(dt time.Duration) (time.Duration, bool) {
	if st == nil || st.done || st.scene == nil {
		return dt, true
	}
	oc := st.scene.controllerByID[st.targetID]
	if oc == nil || oc.bo.isDead() || !oc.hasTileMove || !oc.tileMove.enabled {
		st.done = true
		return dt, true
	}
	tm := &oc.tileMove

	for st.index < len(st.route) {
		step := st.route[st.index]
		if st.waitRemaining > 0 {
			sec := dt.Seconds()
			if sec < st.waitRemaining {
				st.waitRemaining -= sec
				return 0, false
			}
			dt -= time.Duration(st.waitRemaining * float64(time.Second))
			st.waitRemaining = 0
			st.index++
			st.startedStep = false
			continue
		}

		if st.startedStep {
			if tm.moving {
				return 0, false
			}
			// Previous step finished (arrived or blocked).
			tm.blocked = false
			st.startedStep = false
			st.index++
			continue
		}

		switch step {
		case "up":
			tm.simMask |= simUp
			st.startedStep = true
			return 0, false
		case "down":
			tm.simMask |= simDown
			st.startedStep = true
			return 0, false
		case "left":
			tm.simMask |= simLeft
			st.startedStep = true
			return 0, false
		case "right":
			tm.simMask |= simRight
			st.startedStep = true
			return 0, false
		case "face_up":
			tm.facingX, tm.facingY = 0, -1
			st.index++
		case "face_down":
			tm.facingX, tm.facingY = 0, 1
			st.index++
		case "face_left":
			tm.facingX, tm.facingY = -1, 0
			st.index++
		case "face_right":
			tm.facingX, tm.facingY = 1, 0
			st.index++
		case "wait":
			if tm.speed > 0 {
				st.waitRemaining = 1.0 / tm.speed
			} else {
				st.waitRemaining = 0.25
			}
			st.startedStep = true
			return 0, false
		default:
			if rest, ok := strings.CutPrefix(step, "wait:"); ok {
				sec, err := strconv.ParseFloat(rest, 64)
				if err != nil || !finite64(sec) || sec <= 0 || sec >= float64(math.MaxInt64-1024)/float64(time.Second) {
					st.index++
					continue
				}
				st.waitRemaining = sec
				st.startedStep = true
				return 0, false
			}
			st.index++
		}
	}

	st.done = true
	return dt, true
}

func (st *tileMoveRouteStep) Cancel() {
	if st != nil {
		st.done = true
	}
}

func (st *tileMoveRouteStep) snapshot() *MoveRouteSnapshot {
	if st == nil || st.done {
		return nil
	}
	return &MoveRouteSnapshot{
		TargetID:      st.targetID,
		Route:         slices.Clone(st.route),
		Index:         st.index,
		StartedStep:   st.startedStep,
		WaitRemaining: st.waitRemaining,
	}
}

func (s *BuiltScene) removeMapEventObject(id string) {
	me := s.mapEventByID[id]
	if me == nil {
		return
	}
	if s.activeAutorun == id {
		s.activeAutorun = ""
	}
	delete(s.mapEventByID, id)
	if s.stepping == 0 {
		s.mapEvents = removeMapEventCompact(s.mapEvents, me)
	}
	s.refreshActiveAutorun()
}

func removeMapEventCompact(list []*mapEventRuntime, target *mapEventRuntime) []*mapEventRuntime {
	for i, item := range list {
		if item == target {
			copy(list[i:], list[i+1:])
			list[len(list)-1] = nil
			return list[:len(list)-1]
		}
	}
	return list
}

func (s *BuiltScene) compactMapEvents() {
	if s == nil || len(s.mapEvents) == 0 {
		return
	}
	kept := s.mapEvents[:0]
	for _, me := range s.mapEvents {
		if me == nil || me.bo.isDead() {
			continue
		}
		kept = append(kept, me)
	}
	if len(kept) < len(s.mapEvents) {
		clear(s.mapEvents[len(kept):])
		s.mapEvents = kept
	}
}

func (s *BuiltScene) snapshotMapEvents() []MapEventObjectSnapshot {
	if s == nil || len(s.mapEvents) == 0 {
		return nil
	}
	var out []MapEventObjectSnapshot
	for _, me := range s.mapEvents {
		if me == nil || me.bo.isDead() {
			continue
		}
		snap := MapEventObjectSnapshot{
			ID:          me.bo.ID,
			Enabled:     me.enabled,
			ActivePage:  me.activePage,
			WasTouching: me.wasTouching,
			Event:       me.runner.Snapshot(),
		}
		if me.activeMove != nil && !me.activeMove.done {
			snap.MoveRoute = me.activeMove.snapshot()
		}
		out = append(out, snap)
	}
	return out
}

func (s *BuiltScene) validateMapEventSnapshots(snaps []MapEventObjectSnapshot) ([]*mapEventRuntime, error) {
	if len(snaps) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(snaps))
	resolved := make([]*mapEventRuntime, len(snaps))
	for i := range snaps {
		ms := &snaps[i]
		if ms.ID == "" {
			return nil, fmt.Errorf("sceneformat: snapshot mapEvent[%d] has empty id", i)
		}
		if _, dup := seen[ms.ID]; dup {
			return nil, fmt.Errorf("sceneformat: snapshot contains duplicate mapEvent id %q", ms.ID)
		}
		seen[ms.ID] = struct{}{}
		me := s.mapEventByID[ms.ID]
		if me == nil || me.bo.isDead() {
			return nil, fmt.Errorf("sceneformat: snapshot references unknown or dead map_event object %q", ms.ID)
		}
		if ms.ActivePage < -1 || ms.ActivePage >= len(me.doc.Pages) {
			return nil, fmt.Errorf("sceneformat: snapshot map_event %q activePage %d out of range", ms.ID, ms.ActivePage)
		}
		dry := flow.NewEventRunnerWith(me.doc, s.mapEventRunnerOptions(me))
		if err := dry.Restore(ms.Event); err != nil {
			return nil, fmt.Errorf("sceneformat: snapshot map_event %q: %w", ms.ID, err)
		}
		if mr := ms.MoveRoute; mr != nil {
			if mr.Index < 0 || mr.Index > len(mr.Route) {
				return nil, fmt.Errorf("sceneformat: snapshot map_event %q moveRoute index %d out of range", ms.ID, mr.Index)
			}
			if !finite64(mr.WaitRemaining) || mr.WaitRemaining < 0 {
				return nil, fmt.Errorf("sceneformat: snapshot map_event %q moveRoute waitRemaining invalid", ms.ID)
			}
		}
		resolved[i] = me
	}
	return resolved, nil
}

func (s *BuiltScene) commitMapEventSnapshots(snaps []MapEventObjectSnapshot, resolved []*mapEventRuntime) {
	s.activeAutorun = ""
	for i := range snaps {
		ms := &snaps[i]
		me := resolved[i]
		me.enabled = ms.Enabled
		me.activePage = ms.ActivePage
		me.wasTouching = ms.WasTouching
		s.syncMapEventOptions(me)
		_ = me.runner.Restore(ms.Event)
		me.runningPage = ms.Event.Page
		me.bgMoves = nil
		if mr := ms.MoveRoute; mr != nil {
			me.activeMove = &tileMoveRouteStep{
				scene:         s,
				targetID:      mr.TargetID,
				route:         slices.Clone(mr.Route),
				index:         mr.Index,
				startedStep:   mr.StartedStep,
				waitRemaining: mr.WaitRemaining,
			}
			me.runner.SetActiveStep(me.activeMove)
		} else {
			me.activeMove = nil
		}
		if me.runningPage >= 0 && me.runningPage < len(me.doc.Pages) && me.doc.Pages[me.runningPage].Trigger == flow.TriggerAutorun {
			s.activeAutorun = me.bo.ID
		}
		s.applyMapEventSprite(me)
	}
}

// eventPageSchema returns a self-contained JSON Schema for a single flow.EventPage element of FieldEventPages.
func eventPageSchema() *jsonschema.Schema {
	boolS := &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeBoolean}}
	intS := &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeInteger}}
	strS := &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeString}}
	scalarS := &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeBoolean, jsonschema.TypeNumber, jsonschema.TypeString}}
	cmdListS := &jsonschema.Schema{
		Description: "Sequence of map-event commands executed in order.",
		Types:       []jsonschema.Type{jsonschema.TypeArray},
		Items: &jsonschema.Schema{
			Types: []jsonschema.Type{jsonschema.TypeObject},
			Properties: []jsonschema.Property{
				{Name: "say", Schema: &jsonschema.Schema{
					Types: []jsonschema.Type{jsonschema.TypeObject},
					Properties: []jsonschema.Property{
						{Name: "text", Schema: strS},
						{Name: "speaker", Schema: strS},
					},
					Required:             []string{"text"},
					AdditionalProperties: jsonschema.False(),
				}},
				{Name: "choose", Schema: &jsonschema.Schema{
					Types: []jsonschema.Type{jsonschema.TypeObject},
					Properties: []jsonschema.Property{
						{Name: "prompt", Schema: strS},
						{Name: "choices", Schema: &jsonschema.Schema{
							Types: []jsonschema.Type{jsonschema.TypeArray},
							Items: &jsonschema.Schema{
								Types: []jsonschema.Type{jsonschema.TypeObject},
								Properties: []jsonschema.Property{
									{Name: "text", Schema: strS},
									{Name: "when", Schema: strS},
									{Name: "commands", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeArray}, Items: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeObject}}}},
								},
								Required:             []string{"text"},
								AdditionalProperties: jsonschema.False(),
							},
						}},
					},
					Required:             []string{"choices"},
					AdditionalProperties: jsonschema.False(),
				}},
				{Name: "if", Schema: &jsonschema.Schema{
					Types: []jsonschema.Type{jsonschema.TypeObject},
					Properties: []jsonschema.Property{
						{Name: "when", Schema: strS},
						{Name: "then", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeArray}, Items: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeObject}}}},
						{Name: "else", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeArray}, Items: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeObject}}}},
					},
					Required:             []string{"when"},
					AdditionalProperties: jsonschema.False(),
				}},
				{Name: "wait", Schema: &jsonschema.Schema{
					Types: []jsonschema.Type{jsonschema.TypeObject},
					Properties: []jsonschema.Property{
						{Name: "seconds", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeNumber}, Minimum: Float64(0)}},
					},
					AdditionalProperties: jsonschema.False(),
				}},
				{Name: "set", Schema: &jsonschema.Schema{
					Types: []jsonschema.Type{jsonschema.TypeObject},
					Properties: []jsonschema.Property{
						{Name: "name", Schema: strS},
						{Name: "value", Schema: scalarS},
						{Name: "expr", Schema: strS},
					},
					Required:             []string{"name"},
					AdditionalProperties: jsonschema.False(),
				}},
				{Name: "self", Schema: &jsonschema.Schema{
					Types: []jsonschema.Type{jsonschema.TypeObject},
					Properties: []jsonschema.Property{
						{Name: "name", Schema: strS},
						{Name: "value", Schema: boolS},
					},
					Required:             []string{"name"},
					AdditionalProperties: jsonschema.False(),
				}},
				{Name: "give", Schema: &jsonschema.Schema{
					Types: []jsonschema.Type{jsonschema.TypeObject},
					Properties: []jsonschema.Property{
						{Name: "item", Schema: strS},
						{Name: "count", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeInteger}, Minimum: Float64(0)}},
					},
					Required:             []string{"item"},
					AdditionalProperties: jsonschema.False(),
				}},
				{Name: "take", Schema: &jsonschema.Schema{
					Types: []jsonschema.Type{jsonschema.TypeObject},
					Properties: []jsonschema.Property{
						{Name: "item", Schema: strS},
						{Name: "count", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeInteger}, Minimum: Float64(0)}},
					},
					Required:             []string{"item"},
					AdditionalProperties: jsonschema.False(),
				}},
				{Name: "move", Schema: &jsonschema.Schema{
					Types: []jsonschema.Type{jsonschema.TypeObject},
					Properties: []jsonschema.Property{
						{Name: "target", Schema: strS},
						{Name: "route", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeArray}, Items: strS}},
						{Name: "wait", Schema: boolS},
					},
					Required:             []string{"route"},
					AdditionalProperties: jsonschema.False(),
				}},
				{Name: "transfer", Schema: &jsonschema.Schema{
					Types: []jsonschema.Type{jsonschema.TypeObject},
					Properties: []jsonschema.Property{
						{Name: "map", Schema: strS},
						{Name: "scene", Schema: strS},
						{Name: "at", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeArray}, Items: intS}},
						{Name: "x", Schema: intS},
						{Name: "y", Schema: intS},
						{Name: "facing", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeString}, Enum: []any{"up", "down", "left", "right"}}},
					},
					AdditionalProperties: jsonschema.False(),
				}},
				{Name: "sound", Schema: &jsonschema.Schema{
					Types: []jsonschema.Type{jsonschema.TypeObject},
					Properties: []jsonschema.Property{
						{Name: "cue", Schema: strS},
						{Name: "path", Schema: strS},
						{Name: "volume", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeNumber}, Minimum: Float64(0), Maximum: Float64(1)}},
					},
					AdditionalProperties: jsonschema.False(),
				}},
				{Name: "run", Schema: &jsonschema.Schema{
					Types: []jsonschema.Type{jsonschema.TypeObject},
					Properties: []jsonschema.Property{
						{Name: "list", Schema: strS},
						{Name: "dialogue", Schema: strS},
					},
					AdditionalProperties: jsonschema.False(),
				}},
				{Name: "call", Schema: &jsonschema.Schema{
					Types: []jsonschema.Type{jsonschema.TypeObject},
					Properties: []jsonschema.Property{
						{Name: "name", Schema: strS},
						{Name: "args", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeObject}, AdditionalProperties: scalarS}},
					},
					Required:             []string{"name"},
					AdditionalProperties: jsonschema.False(),
				}},
			},
			AdditionalProperties: jsonschema.False(),
		},
	}

	return &jsonschema.Schema{
		Types: []jsonschema.Type{jsonschema.TypeObject},
		Properties: []jsonschema.Property{
			{Name: "when", Schema: &jsonschema.Schema{
				Types: []jsonschema.Type{jsonschema.TypeObject},
				Properties: []jsonschema.Property{
					{Name: "self", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeObject}, AdditionalProperties: boolS}},
					{Name: "switches", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeObject}, AdditionalProperties: boolS}},
					{Name: "variables", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeObject}, AdditionalProperties: intS}},
					{Name: "items", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeObject}, AdditionalProperties: intS}},
					{Name: "expr", Schema: strS},
				},
				AdditionalProperties: jsonschema.False(),
			}},
			{Name: "trigger", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeString}, Enum: []any{flow.TriggerAction, flow.TriggerTouch, flow.TriggerAutorun, flow.TriggerParallel}}},
			{Name: "sprite", Schema: strS},
			{Name: "commands", Schema: cmdListS},
		},
		AdditionalProperties: jsonschema.False(),
	}
}

var _ = bytes.MinRead
