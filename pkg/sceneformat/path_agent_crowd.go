package sceneformat

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo/core"
)

const defaultSceneNavCrowdMaxReplans = 32

// PathAgentUnreachableEvent is emitted with "path_agent.unreachable" when no valid
// navigation path exists to a path_agent's requested target.
type PathAgentUnreachableEvent struct {
	ObjectID string
	X, Y     float32
	TargetX  float32
	TargetY  float32
}

// PathAgentLinkEnteredEvent is emitted with "path_agent.link_entered" when a path_agent
// enters an off-mesh nav_link or flagged navigation portal.
type PathAgentLinkEnteredEvent struct {
	ObjectID string
	LinkID   int
	Area     pathfind.NavArea
	Flags    uint32
	UserData any
	Start    core.Point
	End      core.Point
	OffMesh  bool
}

var navAreaNames = map[string]pathfind.NavArea{
	"default":  pathfind.NavAreaDefault,
	"road":     pathfind.NavAreaRoad,
	"grass":    pathfind.NavAreaGrass,
	"mud":      pathfind.NavAreaMud,
	"water":    pathfind.NavAreaWater,
	"door":     pathfind.NavAreaDoor,
	"hazard":   pathfind.NavAreaHazard,
	"jump":     pathfind.NavAreaJump,
	"climb":    pathfind.NavAreaClimb,
	"teleport": pathfind.NavAreaTeleport,
}

type pathAgentSpec struct {
	enabled           bool
	maxSpeed          float32
	maxAcceleration   float32
	radius            float32
	stoppingDistance  float32
	arrivalRadius     float32
	rotateObject      bool
	avoidanceEnabled  bool
	avoidanceLayer    uint32
	avoidanceMask     uint32
	avoidancePriority float32
	stationary        bool
	filter            *pathfind.NavFilter
	follow            string
	loop              bool
}

func normalizeNavAreaMap(v any) (map[string]any, string) {
	if v == nil {
		return nil, ""
	}
	if m, ok := v.(map[string]any); ok {
		return checkAnyMap(m)
	}
	raw, ok := v.(map[any]any)
	if !ok {
		return nil, "want mapping of values, got " + describeValue(v)
	}
	out := make(map[string]any, len(raw))
	for k, val := range raw {
		var key string
		switch kv := k.(type) {
		case string:
			key = kv
		case int:
			key = strconv.Itoa(kv)
		case int64:
			key = strconv.FormatInt(kv, 10)
		case uint64:
			key = strconv.FormatUint(kv, 10)
		default:
			return nil, fmt.Sprintf("mapping key must be a string or integer, got %s", describeValue(k))
		}
		if _, dup := out[key]; dup {
			return nil, fmt.Sprintf("duplicate navigation area key %q", key)
		}
		out[key] = val
	}
	return checkAnyMap(out)
}

func parseNavAreaKey(k string) (pathfind.NavArea, bool) {
	if area, ok := navAreaNames[k]; ok {
		return area, true
	}
	if k == "" {
		return 0, false
	}
	for i := range len(k) {
		if k[i] < '0' || k[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseUint(k, 10, 8)
	if err != nil {
		return 0, false
	}
	return pathfind.NavArea(v), true
}

func parsePathAgentAreaCosts(objID string, raw map[string]any) (map[pathfind.NavArea]float64, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make(map[pathfind.NavArea]float64, len(raw))
	for _, k := range slices.Sorted(maps.Keys(raw)) {
		area, ok := parseNavAreaKey(k)
		if !ok {
			return nil, &ComponentError{
				Object:    objID,
				Component: PathAgentComponentName,
				Field:     "areaCosts",
				Msg:       fmt.Sprintf("invalid navigation area %q (want 0..255 or area name)", k),
			}
		}
		if _, dup := out[area]; dup {
			return nil, &ComponentError{
				Object:    objID,
				Component: PathAgentComponentName,
				Field:     "areaCosts",
				Msg:       fmt.Sprintf("duplicate navigation area %d (%q)", area, k),
			}
		}
		v, ok := toFloat(raw[k])
		if !ok {
			return nil, &ComponentError{
				Object:    objID,
				Component: PathAgentComponentName,
				Field:     "areaCosts",
				Msg:       fmt.Sprintf("area %q cost must be a number, got %s", k, describeValue(raw[k])),
			}
		}
		if !isFinite64(v) || v < 0 {
			return nil, &ComponentError{
				Object:    objID,
				Component: PathAgentComponentName,
				Field:     "areaCosts",
				Msg:       fmt.Sprintf("area %q cost %v must be finite and >= 0", k, v),
			}
		}
		out[area] = v
	}
	return out, nil
}

func parsePathAgentAreaEnterCosts(objID string, raw map[string]any) (map[pathfind.NavArea]float32, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make(map[pathfind.NavArea]float32, len(raw))
	for _, k := range slices.Sorted(maps.Keys(raw)) {
		area, ok := parseNavAreaKey(k)
		if !ok {
			return nil, &ComponentError{
				Object:    objID,
				Component: PathAgentComponentName,
				Field:     "areaEnterCosts",
				Msg:       fmt.Sprintf("invalid navigation area %q (want 0..255 or area name)", k),
			}
		}
		if _, dup := out[area]; dup {
			return nil, &ComponentError{
				Object:    objID,
				Component: PathAgentComponentName,
				Field:     "areaEnterCosts",
				Msg:       fmt.Sprintf("duplicate navigation area %d (%q)", area, k),
			}
		}
		v, ok := toFloat(raw[k])
		if !ok {
			return nil, &ComponentError{
				Object:    objID,
				Component: PathAgentComponentName,
				Field:     "areaEnterCosts",
				Msg:       fmt.Sprintf("area %q enter cost must be a number, got %s", k, describeValue(raw[k])),
			}
		}
		f32 := float32(v)
		if !isFinite64(v) || !isFinite64(float64(f32)) || f32 < 0 {
			return nil, &ComponentError{
				Object:    objID,
				Component: PathAgentComponentName,
				Field:     "areaEnterCosts",
				Msg:       fmt.Sprintf("area %q enter cost %v must be a finite float32 >= 0", k, v),
			}
		}
		out[area] = f32
	}
	return out, nil
}

func checkPathAgentFloat32(objID, field string, v float64) (float32, error) {
	f32 := float32(v)
	if !isFinite64(v) || !isFinite64(float64(f32)) || f32 < 0 {
		return 0, &ComponentError{
			Object:    objID,
			Component: PathAgentComponentName,
			Field:     field,
			Msg:       fmt.Sprintf("%s must be a finite float32 >= 0", field),
		}
	}
	return f32, nil
}

func decodePathAgentComponent(objID string, raw any) (pathAgentSpec, error) {
	res, err := decodeControllerComponent(objID, PathAgentComponentName, raw)
	if err != nil {
		return pathAgentSpec{}, err
	}
	return buildPathAgentSpec(objID, res)
}

func checkPathAgentCrossFields(objID string, raw any) error {
	_, err := decodePathAgentComponent(objID, raw)
	return err
}

func buildPathAgentSpec(objID string, res map[string]any) (pathAgentSpec, error) {
	maxSpeed, err := checkPathAgentFloat32(objID, "maxSpeed", res["maxSpeed"].(float64))
	if err != nil {
		return pathAgentSpec{}, err
	}
	maxAccel, err := checkPathAgentFloat32(objID, "maxAcceleration", res["maxAcceleration"].(float64))
	if err != nil {
		return pathAgentSpec{}, err
	}
	radius, err := checkPathAgentFloat32(objID, "radius", res["radius"].(float64))
	if err != nil {
		return pathAgentSpec{}, err
	}
	stoppingDist, err := checkPathAgentFloat32(objID, "stoppingDistance", res["stoppingDistance"].(float64))
	if err != nil {
		return pathAgentSpec{}, err
	}
	arrivalRad, err := checkPathAgentFloat32(objID, "arrivalRadius", res["arrivalRadius"].(float64))
	if err != nil {
		return pathAgentSpec{}, err
	}
	priority, err := checkPathAgentFloat32(objID, "avoidancePriority", res["avoidancePriority"].(float64))
	if err != nil {
		return pathAgentSpec{}, err
	}

	rawCosts, _ := res["areaCosts"].(map[string]any)
	areaCosts, err := parsePathAgentAreaCosts(objID, rawCosts)
	if err != nil {
		return pathAgentSpec{}, err
	}
	rawEnterCosts, _ := res["areaEnterCosts"].(map[string]any)
	areaEnterCosts, err := parsePathAgentAreaEnterCosts(objID, rawEnterCosts)
	if err != nil {
		return pathAgentSpec{}, err
	}

	includeFlags := pathfind.NavFlags(uint32(res["includeFlags"].(int)))
	excludeFlags := pathfind.NavFlags(uint32(res["excludeFlags"].(int)))

	var filter *pathfind.NavFilter
	if includeFlags != 0 || excludeFlags != 0 || len(areaCosts) > 0 || len(areaEnterCosts) > 0 {
		f := pathfind.DefaultNavFilter()
		if includeFlags != 0 {
			f.IncludeFlags = includeFlags
		}
		if excludeFlags != 0 {
			f.ExcludeFlags |= excludeFlags
		}
		if len(areaCosts) > 0 {
			f.AreaCosts = areaCosts
		}
		if len(areaEnterCosts) > 0 {
			f.AreaEnterCosts = areaEnterCosts
		}
		filter = &f
	}

	follow, _ := res["follow"].(ObjectRef)
	return pathAgentSpec{
		enabled:           res["enabled"].(bool),
		maxSpeed:          maxSpeed,
		maxAcceleration:   maxAccel,
		radius:            radius,
		stoppingDistance:  stoppingDist,
		arrivalRadius:     arrivalRad,
		rotateObject:      res["rotateObject"].(bool),
		avoidanceEnabled:  res["avoidanceEnabled"].(bool),
		avoidanceLayer:    uint32(res["avoidanceLayer"].(int)),
		avoidanceMask:     uint32(res["avoidanceMask"].(int)),
		avoidancePriority: priority,
		stationary:        res["stationary"].(bool),
		filter:            filter,
		follow:            follow.ID,
		loop:              res["loop"].(bool),
	}, nil
}

func cloneNavFilterPtr(f *pathfind.NavFilter) *pathfind.NavFilter {
	if f == nil {
		return nil
	}
	cp := f.Clone()
	return &cp
}

func newPathAgentRuntimeFromSpec(spec pathAgentSpec) pathAgentRuntime {
	return pathAgentRuntime{
		enabled:           spec.enabled,
		maxSpeed:          spec.maxSpeed,
		maxAcceleration:   spec.maxAcceleration,
		radius:            spec.radius,
		stoppingDistance:  spec.stoppingDistance,
		arrivalRadius:     spec.arrivalRadius,
		rotateObject:      spec.rotateObject,
		avoidanceEnabled:  spec.avoidanceEnabled,
		avoidanceLayer:    spec.avoidanceLayer,
		avoidanceMask:     spec.avoidanceMask,
		avoidancePriority: spec.avoidancePriority,
		stationary:        spec.stationary,
		filter:            cloneNavFilterPtr(spec.filter),
	}
}

func wrapControllerComponentFieldErr(err error, doc *SceneDoc) error {
	if err == nil || doc == nil {
		return err
	}
	var fe *FieldError
	if errors.As(err, &fe) {
		return err
	}
	var ce *ComponentError
	if !errors.As(err, &ce) || ce.Object == "" {
		return err
	}
	p := docObjectPath(doc, -1, ce.Object)
	if len(p) == 0 {
		return err
	}
	p = append(p, "components")
	if ce.Component != "" {
		p = append(p, ce.Component)
	}
	if ce.Field != "" {
		p = append(p, ce.Field)
	}
	return &FieldError{Path: p, Err: err}
}

// NavCrowd2D returns the BuiltScene-owned 2D ai.NavCrowd managing active path_agent components,
// or nil if no crowd has been initialized yet.
func (s *BuiltScene) NavCrowd2D() *ai.NavCrowd {
	if s == nil {
		return nil
	}
	return s.navCrowd2D
}

func (s *BuiltScene) ensureNavCrowd2D() *ai.NavCrowd {
	if s == nil {
		return nil
	}
	if s.navCrowd2D == nil {
		s.navCrowd2D = ai.NewNavCrowd(ai.NavCrowdConfig{
			Group: pathfind.NavAgentGroupConfig{
				MaxReplansPerStep: defaultSceneNavCrowdMaxReplans,
			},
		})
	}
	return s.navCrowd2D
}

func (pa *pathAgentRuntime) crowdOptions() ai.NavCrowdAgentOptions {
	return ai.NavCrowdAgentOptions{
		Priority:         pa.avoidancePriority,
		Stationary:       pa.stationary,
		Layer:            pa.avoidanceLayer,
		Mask:             pa.avoidanceMask,
		DisableAvoidance: !pa.avoidanceEnabled,
	}
}

func (pa *pathAgentRuntime) isCrowdEligible(bo *BuiltObject) bool {
	return pa.agent != nil && pa.enabled && bo != nil && !bo.isDead() && bo.Active() && bo.Doc != nil
}

func (s *BuiltScene) detachPathAgentFromCrowd(pa *pathAgentRuntime) {
	if pa == nil {
		return
	}
	if s != nil && s.navCrowd2D != nil && pa.agent != nil && pa.inCrowd {
		s.navCrowd2D.Remove(pa.agent)
	}
	pa.inCrowd = false
	pa.inLink = false
	pa.pendingLinks = pa.pendingLinks[:0]
}

func (s *BuiltScene) syncPathAgentCrowdMembership(bo *BuiltObject, pa *pathAgentRuntime) {
	if s == nil || pa == nil {
		return
	}
	if !pa.isCrowdEligible(bo) || s.onScreenPaused(bo, onScreenPauseControllers) {
		s.detachPathAgentFromCrowd(pa)
		return
	}
	crowd := s.ensureNavCrowd2D()
	if !pa.inCrowd {
		wx, wy := objectWorldPos(bo)
		pa.agent.SetPosition(core.Point{X: core.Points(wx), Y: core.Points(wy)})
		pa.hasSyncedPos = true
		pa.lastSyncedX = wx
		pa.lastSyncedY = wy
		crowd.AddAgent(pa.agent, pa.crowdOptions())
		pa.inCrowd = true
		return
	}
	crowd.SetAgentOptions(pa.agent, pa.crowdOptions())
}

func (pa *pathAgentRuntime) onLinkCallback() func(*pathfind.NavAgent, pathfind.NavLinkEvent, time.Duration) bool {
	return func(agent *pathfind.NavAgent, link pathfind.NavLinkEvent, dt time.Duration) bool {
		if !pa.inLink {
			pa.inLink = true
			pa.pendingLinks = append(pa.pendingLinks, link)
		}
		if !link.OffMesh {
			pa.inLink = false
			return true
		}
		pos := agent.Pos()
		dx := float64(link.End.X - pos.X)
		dy := float64(link.End.Y - pos.Y)
		d := math.Hypot(dx, dy)
		spd := float64(agent.Config().MaxSpeed)
		stepDist := spd * dt.Seconds()
		if d <= stepDist || d <= 1e-6 {
			agent.SetPosition(link.End)
			agent.SetVelocity(core.Point{})
			pa.inLink = false
			return true
		}
		agent.SetVelocity(core.Point{
			X: core.Points(dx * spd / d),
			Y: core.Points(dy * spd / d),
		})
		agent.SetPosition(core.Point{
			X: core.Points(float64(pos.X) + dx*stepDist/d),
			Y: core.Points(float64(pos.Y) + dy*stepDist/d),
		})
		return false
	}
}

func (pa *pathAgentRuntime) ensureAgent(s *BuiltScene, bo *BuiltObject) *pathfind.NavAgent {
	agent, _ := pa.ensureAgentWithSwitch(s, bo)
	return agent
}

func (pa *pathAgentRuntime) ensureAgentWithSwitch(s *BuiltScene, bo *BuiltObject) (*pathfind.NavAgent, bool) {
	if s == nil || bo == nil || bo.Doc == nil || pa.is3D {
		return nil, false
	}
	tiled := s.TiledNavMesh2D
	plain := s.NavMesh2D
	if tiled == nil && plain == nil {
		s.detachPathAgentFromCrowd(pa)
		if pa.agent != nil {
			pa.agent.SetMesh(nil)
			pa.mesh = nil
			pa.tiledMesh = nil
		}
		return nil, false
	}

	if pa.agent == nil {
		cfg := pathfind.NavAgentConfig{
			MaxSpeed:         pa.maxSpeed,
			MaxAcceleration:  pa.maxAcceleration,
			Radius:           pa.radius,
			StoppingDistance: pa.stoppingDistance,
			ArrivalRadius:    pa.arrivalRadius,
			Filter:           cloneNavFilterPtr(pa.filter),
			OnLink:           pa.onLinkCallback(),
		}
		wx, wy := objectWorldPos(bo)
		start := core.Point{X: core.Points(wx), Y: core.Points(wy)}
		if tiled != nil {
			pa.agent = pathfind.NewNavAgentTiled(tiled, start, cfg)
			pa.tiledMesh = tiled
			pa.mesh = nil
		} else {
			pa.agent = pathfind.NewNavAgent(plain, start, cfg)
			pa.mesh = plain
			pa.tiledMesh = nil
		}
		pa.hasSyncedPos = true
		pa.lastSyncedX = wx
		pa.lastSyncedY = wy
		s.syncPathAgentCrowdMembership(bo, pa)
		if pa.hasPending {
			pa.arrivedEmitted = false
			pa.unreachableEmitted = false
			pa.agent.SetTarget(core.Point{X: core.Points(pa.pendingX), Y: core.Points(pa.pendingY)})
			pa.hasPending = false
		}
		return pa.agent, false
	}

	meshSwitched := false
	if tiled != nil {
		if pa.tiledMesh != tiled {
			pa.agent.SetTiledMesh(tiled)
			pa.tiledMesh = tiled
			pa.mesh = nil
			pa.unreachableEmitted = false
			meshSwitched = true
			if s.navCrowd2D != nil {
				s.navCrowd2D.InvalidateAgentBoundary(pa.agent)
			}
		}
	} else if pa.tiledMesh != nil || pa.mesh != plain {
		pa.agent.SetMesh(plain)
		pa.mesh = plain
		pa.tiledMesh = nil
		pa.unreachableEmitted = false
		meshSwitched = true
		if s.navCrowd2D != nil {
			s.navCrowd2D.InvalidateAgentBoundary(pa.agent)
		}
	}

	s.syncPathAgentCrowdMembership(bo, pa)
	if pa.hasPending {
		pa.arrivedEmitted = false
		pa.unreachableEmitted = false
		pa.agent.SetTarget(core.Point{X: core.Points(pa.pendingX), Y: core.Points(pa.pendingY)})
		pa.hasPending = false
	}
	return pa.agent, meshSwitched
}

type pathAgentStepItem struct {
	oc           *objectControllers
	meshSwitched bool
}

type navObstaclePolyEdge2D struct {
	ax, ay, bx, by float64
	nx, ny         float64
}

func setObjectWorldPosLocal2D(bo *BuiltObject, wx, wy float32) {
	if bo == nil || bo.Doc == nil {
		return
	}
	if bo.Parent == nil || bo.Doc.TopLevel {
		bo.Doc.X = wx
		bo.Doc.Y = wy
		return
	}
	if inv, ok := bo.Parent.World.Invert(); ok {
		lp := inv.TransformPoint(math2d.Vec2{X: wx, Y: wy})
		bo.Doc.X = lp.X
		bo.Doc.Y = lp.Y
	} else {
		bo.Doc.X = wx
		bo.Doc.Y = wy
	}
}

func setObjectWorldRotLocal2D(bo *BuiltObject, wrot float32) {
	if bo == nil || bo.Doc == nil {
		return
	}
	if bo.Parent == nil || bo.Doc.TopLevel {
		bo.Doc.Rotation = wrot
		return
	}
	if _, _, prot, psx, psy, ok := decomposeTRS(bo.Parent.World); ok {
		if psx*psy < 0 {
			bo.Doc.Rotation = prot - wrot
		} else {
			bo.Doc.Rotation = wrot - prot
		}
	} else {
		bo.Doc.Rotation = wrot
	}
}

func (s *BuiltScene) stepPathAgents(dt time.Duration) {
	if s == nil || dt <= 0 || len(s.controllers) == 0 {
		return
	}

	s.pathAgentStepScratch = s.pathAgentStepScratch[:0]
	for _, oc := range s.controllers {
		if oc == nil || !oc.hasPathAgent {
			continue
		}
		bo := oc.bo
		pa := &oc.pathAgent
		if bo.isDead() || bo.Doc == nil || !bo.Active() || !pa.enabled || s.onScreenPaused(bo, onScreenPauseControllers) {
			s.detachPathAgentFromCrowd(pa)
			continue
		}
		if pa.is3D {
			// A 3D agent walks BuiltScene.NavMesh3D on its own; the 2D crowd does not include it.
			s.stepPathAgent3D(oc, dt)
			continue
		}
		agent, meshSwitched := pa.ensureAgentWithSwitch(s, bo)
		if agent == nil {
			continue
		}
		wx, wy := objectWorldPos(bo)
		if !pa.hasSyncedPos || wx != pa.lastSyncedX || wy != pa.lastSyncedY {
			agent.SetPosition(core.Point{X: core.Points(wx), Y: core.Points(wy)})
			pa.hasSyncedPos = true
			pa.lastSyncedX = wx
			pa.lastSyncedY = wy
		}
		if pa.inLink {
			if _, trav := agent.TraversingLink(); !trav {
				pa.inLink = false
			}
		}
		s.pathAgentStepScratch = append(s.pathAgentStepScratch, pathAgentStepItem{
			oc:           oc,
			meshSwitched: meshSwitched,
		})
	}

	if len(s.pathAgentStepScratch) == 0 || s.navCrowd2D == nil {
		return
	}

	s.syncNavCrowdStaticObstacles2D()
	s.navCrowd2D.Step(dt)

	for i := range s.pathAgentStepScratch {
		item := s.pathAgentStepScratch[i]
		bo := item.oc.bo
		pa := &item.oc.pathAgent
		agent := pa.agent
		if bo.isDead() || bo.Doc == nil || agent == nil {
			continue
		}

		pos := agent.Pos()
		vel := agent.Vel()
		state := agent.State()
		stepTarget := agent.Target()
		stepHasTarget := agent.HasTarget()

		changed := false
		wx, wy, wrot := objectWorldPose(bo)
		nx, ny := float32(pos.X), float32(pos.Y)
		if nx != wx || ny != wy {
			setObjectWorldPosLocal2D(bo, nx, ny)
			changed = true
		}
		if pa.rotateObject && (vel.X != 0 || vel.Y != 0) {
			newRot := float32(math.Atan2(float64(vel.Y), float64(vel.X)))
			if newRot != wrot {
				setObjectWorldRotLocal2D(bo, newRot)
				changed = true
			}
		}
		if changed && !bo.isDead() {
			bo.Sync()
			if s.Physics != nil {
				s.Physics.syncMovedObject2D(bo)
			}
		}
		syncedX, syncedY := objectWorldPos(bo)
		pa.hasSyncedPos = true
		pa.lastSyncedX = syncedX
		pa.lastSyncedY = syncedY

		if len(pa.pendingLinks) > 0 {
			links := slices.Clone(pa.pendingLinks)
			pa.pendingLinks = pa.pendingLinks[:0]
			for _, link := range links {
				if bo.isDead() || pa.agent == nil {
					break
				}
				s.emitBehaviorEvent(bo.ID, PathAgentComponentName+".link_entered", PathAgentLinkEnteredEvent{
					ObjectID: bo.ID,
					LinkID:   link.LinkID,
					Area:     link.Area,
					Flags:    link.Flags,
					UserData: link.UserData,
					Start:    link.Start,
					End:      link.End,
					OffMesh:  link.OffMesh,
				})
			}
			if bo.isDead() || pa.agent == nil {
				continue
			}
			agent = pa.agent
			state = agent.State()
		}

		if state == pathfind.NavAgentArrived {
			if !pa.arrivedEmitted && stepHasTarget && agent.HasTarget() && agent.Target() == stepTarget {
				pa.arrivedEmitted = true
				s.emitBehaviorEvent(bo.ID, PathAgentComponentName+".arrived", PathAgentArrivedEvent{
					ObjectID: bo.ID,
					X:        nx,
					Y:        ny,
					TargetX:  float32(stepTarget.X),
					TargetY:  float32(stepTarget.Y),
				})
				if bo.isDead() || pa.agent == nil {
					continue
				}
				agent = pa.agent
				state = agent.State()
			}
		} else if !item.meshSwitched || state != pathfind.NavAgentMoving {
			pa.arrivedEmitted = false
		}

		if state == pathfind.NavAgentUnreachable {
			if !pa.unreachableEmitted {
				tgt := agent.Target()
				curPos := agent.Pos()
				pa.unreachableEmitted = true
				pa.lastUnreachableTarget = tgt
				pa.lastUnreachableRev = agent.MeshRevision()
				s.emitBehaviorEvent(bo.ID, PathAgentComponentName+".unreachable", PathAgentUnreachableEvent{
					ObjectID: bo.ID,
					X:        float32(curPos.X),
					Y:        float32(curPos.Y),
					TargetX:  float32(tgt.X),
					TargetY:  float32(tgt.Y),
				})
			}
		} else {
			pa.unreachableEmitted = false
		}
	}
}

func (s *BuiltScene) syncNavCrowdStaticObstacles2D() {
	if s == nil || s.navCrowd2D == nil {
		return
	}
	s.navCrowdStaticScratch = s.navCrowdStaticScratch[:0]

	if s.NavBake2D != nil {
		s.navCrowdObstKeys = s.navCrowdObstKeys[:0]
		for id := range s.navObstacles2D {
			s.navCrowdObstKeys = append(s.navCrowdObstKeys, id)
		}
		slices.Sort(s.navCrowdObstKeys)
		for _, id := range s.navCrowdObstKeys {
			bo := s.Objects[id]
			if bo == nil || bo.isDead() || !bo.Active() || bo.Doc == nil {
				continue
			}
			layer := s.Layer(bo.Layer)
			if layer == nil || !layer.Visible || layer.Space != SpaceWorld {
				continue
			}
			if !navObstacle2DHasAvoidanceEnabled(bo.Doc) {
				continue
			}
			s.appendNavObstacleORCASegments(s.navObstacles2D[id].obs)
		}
	} else {
		// Manual NavMesh2D/TiledNavMesh2D scene without navregion2d baking: always walk visible
		// world-space layers so untouched obstacles stay included even if one obstacle called Sync.
		var walk func(objs []*BuiltObject)
		walk = func(objs []*BuiltObject) {
			for _, bo := range objs {
				if bo == nil || bo.isDead() || !bo.Active() || bo.Doc == nil {
					continue
				}
				if navObstacle2DHasAvoidanceEnabled(bo.Doc) {
					if st, ok := s.navObstacles2D[bo.ID]; ok {
						s.appendNavObstacleORCASegments(st.obs)
					} else if dbg, ok, err := ExtractNavObstacle2D(bo.Doc, &bo.World); err == nil && ok && dbg.Enabled && dbg.AvoidanceEnabled && dbg.ValidObstacle {
						s.appendNavObstacleORCASegments(dbg.Obstacle)
					}
				}
				if len(bo.Children) > 0 {
					walk(bo.Children)
				}
			}
		}
		for _, layer := range s.Layers {
			if layer == nil || !layer.Visible || layer.Space != SpaceWorld {
				continue
			}
			walk(layer.Objects)
		}
	}

	s.navCrowd2D.SetStaticObstacles(s.navCrowdStaticScratch)
}

func navObstacle2DHasAvoidanceEnabled(od *ObjectDoc) bool {
	if od == nil || len(od.Components) == 0 {
		return false
	}
	raw, ok := od.Components[NavObstacle2DComponentName]
	if !ok {
		return false
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return false
	}
	av, _ := m["avoidanceEnabled"].(bool)
	if !av {
		return false
	}
	if en, has := m["enabled"].(bool); has && !en {
		return false
	}
	return true
}

func (s *BuiltScene) appendNavObstacleORCASegments(obs pathfind.NavObstacle) {
	margin := float64(obs.Margin)
	if !isFinite64(margin) || margin < 0 {
		margin = 0
	}
	switch obs.Kind {
	case pathfind.NavObstacleBox:
		hx := float64(obs.HalfExtents.X) + margin
		hy := float64(obs.HalfExtents.Y) + margin
		if !(hx > 0) || !(hy > 0) {
			return
		}
		cx, cy := float64(obs.Center.X), float64(obs.Center.Y)
		cosA, sinA := math.Cos(float64(obs.Angle)), math.Sin(float64(obs.Angle))
		local := [4][2]float64{
			{-hx, -hy},
			{hx, -hy},
			{hx, hy},
			{-hx, hy},
		}
		var verts [4]math2d.Vec2
		for i, lp := range local {
			vx := cx + lp[0]*cosA - lp[1]*sinA
			vy := cy + lp[0]*sinA + lp[1]*cosA
			verts[i] = math2d.Vec2{X: float32(vx), Y: float32(vy)}
		}
		for i := range 4 {
			s.navCrowdStaticScratch = append(s.navCrowdStaticScratch, ai.ORCAObstacle{
				A:     verts[i],
				B:     verts[(i+1)%4],
				Layer: ai.ORCAMaskAll,
			})
		}

	case pathfind.NavObstacleCircle:
		r := float64(obs.Radius) + margin
		if !(r > 0) {
			return
		}
		segs := obs.Segments
		if segs < 3 {
			segs = 16
		}
		rOuter := r / math.Cos(math.Pi/float64(segs))
		cx, cy := float64(obs.Center.X), float64(obs.Center.Y)
		var first, prev math2d.Vec2
		for i := range segs {
			ang := 2 * math.Pi * float64(i) / float64(segs)
			cur := math2d.Vec2{
				X: float32(cx + rOuter*math.Cos(ang)),
				Y: float32(cy + rOuter*math.Sin(ang)),
			}
			if i == 0 {
				first = cur
			} else {
				s.navCrowdStaticScratch = append(s.navCrowdStaticScratch, ai.ORCAObstacle{A: prev, B: cur, Layer: ai.ORCAMaskAll})
			}
			prev = cur
		}
		s.navCrowdStaticScratch = append(s.navCrowdStaticScratch, ai.ORCAObstacle{A: prev, B: first, Layer: ai.ORCAMaskAll})

	case pathfind.NavObstaclePolygon:
		n := len(obs.Vertices)
		if n < 3 {
			return
		}
		pts := obs.Vertices
		if margin > 0 {
			s.navCrowdPolyEdges, s.navCrowdPolyPts = offsetNavObstaclePoly2DScratch(s.navCrowdPolyEdges[:0], s.navCrowdPolyPts[:0], pts, margin)
			pts = s.navCrowdPolyPts
			n = len(pts)
			if n < 3 {
				return
			}
		}
		for i := range n {
			a := pts[i]
			b := pts[(i+1)%n]
			s.navCrowdStaticScratch = append(s.navCrowdStaticScratch, ai.ORCAObstacle{
				A:     math2d.Vec2{X: float32(a.X), Y: float32(a.Y)},
				B:     math2d.Vec2{X: float32(b.X), Y: float32(b.Y)},
				Layer: ai.ORCAMaskAll,
			})
		}
	}
}

// offsetNavObstaclePoly2DScratch inflates a CCW 2D polygon outward by margin > 0 for static ORCA
// avoidance segments, reusing caller-provided scratch slices to avoid per-frame allocations.
func offsetNavObstaclePoly2DScratch(edges []navObstaclePolyEdge2D, out []core.Point, poly []core.Point, margin float64) ([]navObstaclePolyEdge2D, []core.Point) {
	n := len(poly)
	if n < 3 || !(margin > 0) {
		return edges, append(out, poly...)
	}
	for i := range n {
		a := poly[i]
		b := poly[(i+1)%n]
		dx := float64(b.X - a.X)
		dy := float64(b.Y - a.Y)
		l := math.Hypot(dx, dy)
		if l <= 1e-9 {
			continue
		}
		// Outward unit normal for CCW edge a->b is (dy/l, -dx/l).
		nx, ny := dy/l, -dx/l
		edges = append(edges, navObstaclePolyEdge2D{
			ax: float64(a.X) + nx*margin,
			ay: float64(a.Y) + ny*margin,
			bx: float64(b.X) + nx*margin,
			by: float64(b.Y) + ny*margin,
			nx: nx,
			ny: ny,
		})
	}
	m := len(edges)
	if m < 3 {
		return edges, append(out, poly...)
	}
	for i := range m {
		e0 := edges[(i+m-1)%m]
		e1 := edges[i]
		d0x, d0y := e0.bx-e0.ax, e0.by-e0.ay
		d1x, d1y := e1.bx-e1.ax, e1.by-e1.ay
		denom := d0x*d1y - d0y*d1x
		dot := e0.nx*e1.nx + e0.ny*e1.ny
		if math.Abs(denom) > 1e-9 && dot >= 0 {
			t := ((e1.ax-e0.ax)*d1y - (e1.ay-e0.ay)*d1x) / denom
			out = append(out, core.Point{
				X: core.Points(e0.ax + d0x*t),
				Y: core.Points(e0.ay + d0y*t),
			})
		} else {
			out = append(out,
				core.Point{X: core.Points(e0.bx), Y: core.Points(e0.by)},
				core.Point{X: core.Points(e1.ax), Y: core.Points(e1.ay)},
			)
		}
	}
	return edges, out
}

func handlePathAgentSetAvoidance(c Call) {
	bs, oc := resolveControllerScene(c)
	if bs == nil || oc == nil || !oc.hasPathAgent {
		return
	}
	enabled, _ := c.Args["enabled"].(bool)
	bs.pathAgentSetAvoidanceOn(oc, enabled)
}

func handlePathAgentSetStationary(c Call) {
	bs, oc := resolveControllerScene(c)
	if bs == nil || oc == nil || !oc.hasPathAgent {
		return
	}
	stationary, _ := c.Args["stationary"].(bool)
	bs.pathAgentSetStationaryOn(oc, stationary)
}

func (s *BuiltScene) pathAgentSetAvoidanceOn(oc *objectControllers, enabled bool) bool {
	if !oc.hasPathAgent || oc.bo.isDead() {
		return false
	}
	oc.pathAgent.avoidanceEnabled = enabled
	s.syncPathAgentCrowdMembership(oc.bo, &oc.pathAgent)
	return true
}

func (s *BuiltScene) pathAgentSetStationaryOn(oc *objectControllers, stationary bool) bool {
	if !oc.hasPathAgent || oc.bo.isDead() {
		return false
	}
	oc.pathAgent.stationary = stationary
	if stationary && oc.pathAgent.agent != nil {
		if _, trav := oc.pathAgent.agent.TraversingLink(); !trav {
			oc.pathAgent.agent.SetVelocity(core.Point{})
		}
	}
	s.syncPathAgentCrowdMembership(oc.bo, &oc.pathAgent)
	return true
}

// PathAgentSetAvoidance enables or disables ORCA local avoidance on objectID's "path_agent" component.
func (s *BuiltScene) PathAgentSetAvoidance(objectID string, enabled bool) bool {
	if s == nil || s.controllerByID == nil {
		return false
	}
	oc := s.controllerByID[objectID]
	if oc == nil || oc.bo.isDead() || !oc.hasPathAgent {
		return false
	}
	return s.pathAgentSetAvoidanceOn(oc, enabled)
}

// PathAgentSetStationary marks objectID's "path_agent" component as stationary (holding position
// as an obstacle for avoiding neighbors) or mobile.
func (s *BuiltScene) PathAgentSetStationary(objectID string, stationary bool) bool {
	if s == nil || s.controllerByID == nil {
		return false
	}
	oc := s.controllerByID[objectID]
	if oc == nil || oc.bo.isDead() || !oc.hasPathAgent {
		return false
	}
	return s.pathAgentSetStationaryOn(oc, stationary)
}
