package ai

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
)

// Built-in behavior-tree action names for smart-object discovery, claiming, and execution.
const (
	// BTActionFindSmartObject searches a SmartObjects registry for a free matching slot and writes its details to the blackboard.
	BTActionFindSmartObject = "find_smart_object"
	// BTActionClaimSlot claims the smart-object slot named on the blackboard (or in params) for the agent.
	BTActionClaimSlot = "claim_slot"
	// BTActionUseSlot runs a claimed slot's interaction while verifying each tick that the claim still stands, releasing on completion or reset.
	BTActionUseSlot = "use_slot"
)

// Default blackboard keys shared by FindSmartObjectAction, ClaimSlotAction, and UseSlotAction.
const (
	SmartBBObjectKey   = "smart_object"
	SmartBBSlotKey     = "smart_slot"
	SmartBBPosKey      = "smart_pos"
	SmartBBFacingKey   = "smart_facing"
	SmartBBBehaviorKey = "smart_behavior"
	SmartBBAgentPosKey = "position"
)

// SmartBehaviorFunc executes one behavior-tree tick of an agent using slot on obj.
// Returning StatusRunning continues the interaction on the next tick; returning StatusSuccess or
// StatusFailure ends it (and releases the claim unless KeepClaim is set).
type SmartBehaviorFunc func(dt time.Duration, obj SmartObject, slot SmartSlot) Status

// FindSmartObjectConfig configures [FindSmartObjectAction].
type FindSmartObjectConfig struct {
	// Radius is the search radius around the agent position. Must be finite and >= 0.
	Radius float64
	// Query filters candidate slots by hierarchical tags, QueryDoc, and optional predicate.
	Query SmartQuery
	// Nearest picks the matching free slot whose world position is closest to the search origin
	// (breaking ties deterministically by ObjectID then SlotID). When false, the first slot in
	// deterministic (ObjectID, SlotID) order is chosen.
	Nearest bool
	// Pos optionally supplies the search origin directly. When nil, the origin is read from
	// AgentPosKey (default SmartBBAgentPosKey) on the blackboard, falling back to (0, 0).
	Pos func() (x, y float64)
	// Blackboard key overrides; empty strings use the SmartBB* defaults.
	AgentPosKey string
	ObjectKey   string
	SlotKey     string
	PosKey      string
	FacingKey   string
	BehaviorKey string
}

// ClaimSlotConfig configures [ClaimSlotAction].
type ClaimSlotConfig struct {
	// ObjectID and SlotID optionally pin a specific slot instead of reading ObjectKey and SlotKey from the blackboard.
	ObjectID string
	SlotID   string
	// Lease is an optional claim timeout passed to ClaimWithTimeout (0 holds until released or disabled).
	Lease time.Duration
	// Blackboard key overrides; empty strings use the SmartBB* defaults.
	ObjectKey   string
	SlotKey     string
	PosKey      string
	FacingKey   string
	BehaviorKey string
}

// UseSlotConfig configures [UseSlotAction].
type UseSlotConfig struct {
	// ObjectID and SlotID optionally pin a specific slot instead of reading ObjectKey and SlotKey from the blackboard.
	ObjectID string
	SlotID   string
	// Duration is how long to occupy the slot when no OnUse or matching Handlers entry is provided.
	// When 0 and no handler matches, the action succeeds immediately and releases the slot.
	Duration time.Duration
	// OnUse optionally runs every tick for any slot behavior, taking precedence over Handlers.
	OnUse SmartBehaviorFunc
	// Handlers optionally maps SmartSlot.Behavior names to behavior tick functions.
	Handlers map[string]SmartBehaviorFunc
	// KeepClaim leaves the claim held when the action finishes or is reset instead of releasing it automatically.
	KeepClaim bool
	// Blackboard key overrides; empty strings use the SmartBB* defaults.
	ObjectKey string
	SlotKey   string
}

func bbKeyOr(k, def string) string {
	if k != "" {
		return k
	}
	return def
}

// FindSmartObjectAction returns a behavior-tree leaf node that searches reg for a free slot matching
// cfg.Query within cfg.Radius of the agent's position, writes the chosen slot's IDs, world position,
// facing, and behavior name to bb, and succeeds. It fails when no matching free slot exists.
func FindSmartObjectAction(reg *SmartObjects, bb *Blackboard, cfg FindSmartObjectConfig) Node {
	return &findSmartObjectNode{
		reg:         reg,
		bb:          bb,
		cfg:         cfg,
		agentPosKey: bbKeyOr(cfg.AgentPosKey, SmartBBAgentPosKey),
		objectKey:   bbKeyOr(cfg.ObjectKey, SmartBBObjectKey),
		slotKey:     bbKeyOr(cfg.SlotKey, SmartBBSlotKey),
		posKey:      bbKeyOr(cfg.PosKey, SmartBBPosKey),
		facingKey:   bbKeyOr(cfg.FacingKey, SmartBBFacingKey),
		behaviorKey: bbKeyOr(cfg.BehaviorKey, SmartBBBehaviorKey),
	}
}

type findSmartObjectNode struct {
	reg         *SmartObjects
	bb          *Blackboard
	cfg         FindSmartObjectConfig
	agentPosKey string
	objectKey   string
	slotKey     string
	posKey      string
	facingKey   string
	behaviorKey string
	clockState  btClockState
	trace       btTraceState
}

func (n *findSmartObjectNode) btClockRef() *btClockState { return &n.clockState }
func (n *findSmartObjectNode) btKind() string            { return BTActionFindSmartObject }
func (n *findSmartObjectNode) btLastStatus() (Status, bool) {
	return n.trace.status()
}
func (n *findSmartObjectNode) btChildCount() int      { return 0 }
func (n *findSmartObjectNode) btChildAt(int) Node     { return nil }
func (n *findSmartObjectNode) btChildActive(int) bool { return false }
func (n *findSmartObjectNode) Reset()                 { n.trace.resetTrace() }

func (n *findSmartObjectNode) Tick(dt time.Duration) Status {
	n.clockState.advanceIfRoot(dt)
	if n.reg == nil || n.bb == nil || !isFiniteSmart64(n.cfg.Radius) || n.cfg.Radius < 0 {
		return n.trace.record(StatusFailure)
	}
	var ox, oy float64
	if n.cfg.Pos != nil {
		ox, oy = n.cfg.Pos()
	} else if v, ok := n.bb.Get(n.agentPosKey); ok && v.Kind == BlackboardVec2 {
		ox, oy = float64(v.Vec2.X), float64(v.Vec2.Y)
	}
	if !isFiniteSmart64(ox) || !isFiniteSmart64(oy) {
		return n.trace.record(StatusFailure)
	}
	candidates := n.reg.FindInRadius(ox, oy, n.cfg.Radius, n.cfg.Query)
	if len(candidates) == 0 {
		return n.trace.record(StatusFailure)
	}
	var chosen SmartClaim
	var chosenX, chosenY, chosenFacing float64
	var ok bool
	if n.cfg.Nearest {
		bestDist := math.Inf(1)
		for _, c := range candidates {
			wx, wy, wf, wOk := n.reg.SlotWorldPose(c.ObjectID, c.SlotID)
			if !wOk {
				continue
			}
			d := math.Hypot(wx-ox, wy-oy)
			if !ok || d < bestDist {
				bestDist = d
				chosen = c
				chosenX, chosenY, chosenFacing = wx, wy, wf
				ok = true
			}
		}
	} else {
		chosen = candidates[0]
		chosenX, chosenY, chosenFacing, ok = n.reg.SlotWorldPose(chosen.ObjectID, chosen.SlotID)
	}
	if !ok {
		return n.trace.record(StatusFailure)
	}
	slot, slotOK := n.reg.Slot(chosen.ObjectID, chosen.SlotID)
	if !slotOK {
		return n.trace.record(StatusFailure)
	}
	n.bb.Set(n.objectKey, BBString(chosen.ObjectID))
	n.bb.Set(n.slotKey, BBString(chosen.SlotID))
	n.bb.Set(n.posKey, BBVec2(math2d.V2(float32(chosenX), float32(chosenY))))
	n.bb.Set(n.facingKey, BBFloat(chosenFacing))
	n.bb.Set(n.behaviorKey, BBString(slot.Behavior))
	return n.trace.record(StatusSuccess)
}

// ClaimSlotAction returns a behavior-tree leaf node that claims the smart-object slot identified by
// cfg (or by the blackboard's object/slot keys) for agentID. It succeeds when the claim is granted
// and refreshes the slot's world position, facing, and behavior keys on bb.
func ClaimSlotAction(reg *SmartObjects, bb *Blackboard, agentID string, cfg ClaimSlotConfig) Node {
	return &claimSlotNode{
		reg:         reg,
		bb:          bb,
		agentID:     agentID,
		cfg:         cfg,
		objectKey:   bbKeyOr(cfg.ObjectKey, SmartBBObjectKey),
		slotKey:     bbKeyOr(cfg.SlotKey, SmartBBSlotKey),
		posKey:      bbKeyOr(cfg.PosKey, SmartBBPosKey),
		facingKey:   bbKeyOr(cfg.FacingKey, SmartBBFacingKey),
		behaviorKey: bbKeyOr(cfg.BehaviorKey, SmartBBBehaviorKey),
	}
}

type claimSlotNode struct {
	reg         *SmartObjects
	bb          *Blackboard
	agentID     string
	cfg         ClaimSlotConfig
	objectKey   string
	slotKey     string
	posKey      string
	facingKey   string
	behaviorKey string
	clockState  btClockState
	trace       btTraceState
}

func (n *claimSlotNode) btClockRef() *btClockState { return &n.clockState }
func (n *claimSlotNode) btKind() string            { return BTActionClaimSlot }
func (n *claimSlotNode) btLastStatus() (Status, bool) {
	return n.trace.status()
}
func (n *claimSlotNode) btChildCount() int      { return 0 }
func (n *claimSlotNode) btChildAt(int) Node     { return nil }
func (n *claimSlotNode) btChildActive(int) bool { return false }
func (n *claimSlotNode) Reset()                 { n.trace.resetTrace() }

func (n *claimSlotNode) Tick(dt time.Duration) Status {
	n.clockState.advanceIfRoot(dt)
	if n.reg == nil || n.agentID == "" || n.cfg.Lease < 0 {
		return n.trace.record(StatusFailure)
	}
	objID := n.cfg.ObjectID
	slotID := n.cfg.SlotID
	if n.bb != nil {
		if objID == "" {
			if v, ok := n.bb.Get(n.objectKey); ok && v.Kind == BlackboardString {
				objID = v.String
			}
		}
		if slotID == "" {
			if v, ok := n.bb.Get(n.slotKey); ok && v.Kind == BlackboardString {
				slotID = v.String
			}
		}
	}
	if objID == "" || slotID == "" {
		return n.trace.record(StatusFailure)
	}
	if _, ok := n.reg.ClaimWithTimeout(n.agentID, objID, slotID, n.cfg.Lease); !ok {
		return n.trace.record(StatusFailure)
	}
	if n.bb != nil {
		n.bb.Set(n.objectKey, BBString(objID))
		n.bb.Set(n.slotKey, BBString(slotID))
		if wx, wy, wf, ok := n.reg.SlotWorldPose(objID, slotID); ok {
			n.bb.Set(n.posKey, BBVec2(math2d.V2(float32(wx), float32(wy))))
			n.bb.Set(n.facingKey, BBFloat(wf))
		}
		if sl, ok := n.reg.Slot(objID, slotID); ok {
			n.bb.Set(n.behaviorKey, BBString(sl.Behavior))
		}
	}
	return n.trace.record(StatusSuccess)
}

// UseSlotAction returns a behavior-tree leaf node that runs an agent's interaction on its claimed
// smart-object slot. Every tick it verifies that the claim still stands via reg.Use; if the claim
// was lost (for instance because the object was disabled, destroyed, or its lease expired), the node
// fails. On completion or Reset (preemption), it automatically releases the claim unless cfg.KeepClaim
// is true.
func UseSlotAction(reg *SmartObjects, bb *Blackboard, agentID string, cfg UseSlotConfig) Node {
	return &useSlotNode{
		reg:       reg,
		bb:        bb,
		agentID:   agentID,
		cfg:       cfg,
		objectKey: bbKeyOr(cfg.ObjectKey, SmartBBObjectKey),
		slotKey:   bbKeyOr(cfg.SlotKey, SmartBBSlotKey),
	}
}

type useSlotNode struct {
	reg        *SmartObjects
	bb         *Blackboard
	agentID    string
	cfg        UseSlotConfig
	objectKey  string
	slotKey    string
	active     bool
	claim      SmartClaim
	elapsed    time.Duration
	clockState btClockState
	trace      btTraceState
}

func (n *useSlotNode) btClockRef() *btClockState { return &n.clockState }
func (n *useSlotNode) btKind() string            { return BTActionUseSlot }
func (n *useSlotNode) btLastStatus() (Status, bool) {
	return n.trace.status()
}
func (n *useSlotNode) btChildCount() int      { return 0 }
func (n *useSlotNode) btChildAt(int) Node     { return nil }
func (n *useSlotNode) btChildActive(int) bool { return false }

func (n *useSlotNode) Reset() {
	if n.active && !n.cfg.KeepClaim && n.reg != nil {
		n.reg.Release(n.claim)
	}
	n.active = false
	n.claim = SmartClaim{}
	n.elapsed = 0
	n.trace.resetTrace()
}

func (n *useSlotNode) Tick(dt time.Duration) Status {
	n.clockState.advanceIfRoot(dt)
	if n.reg == nil || n.agentID == "" {
		return n.trace.record(StatusFailure)
	}
	if !n.active {
		objID := n.cfg.ObjectID
		slotID := n.cfg.SlotID
		if n.bb != nil {
			if objID == "" {
				if v, ok := n.bb.Get(n.objectKey); ok && v.Kind == BlackboardString {
					objID = v.String
				}
			}
			if slotID == "" {
				if v, ok := n.bb.Get(n.slotKey); ok && v.Kind == BlackboardString {
					slotID = v.String
				}
			}
		}
		if objID == "" || slotID == "" {
			return n.trace.record(StatusFailure)
		}
		n.claim = SmartClaim{ObjectID: objID, SlotID: slotID, Agent: n.agentID}
		n.elapsed = 0
		n.active = true
	}

	if !n.reg.Use(n.claim) {
		n.active = false
		n.claim = SmartClaim{}
		n.elapsed = 0
		return n.trace.record(StatusFailure)
	}
	obj, okObj := n.reg.Object(n.claim.ObjectID)
	slot, okSlot := n.reg.Slot(n.claim.ObjectID, n.claim.SlotID)
	if !okObj || !okSlot {
		n.active = false
		n.claim = SmartClaim{}
		n.elapsed = 0
		return n.trace.record(StatusFailure)
	}

	handler := n.cfg.OnUse
	if handler == nil && n.cfg.Handlers != nil {
		handler = n.cfg.Handlers[slot.Behavior]
	}

	var st Status
	switch {
	case handler != nil:
		st = handler(dt, obj, slot)
	case n.cfg.Duration > 0:
		if dt > 0 {
			n.elapsed += dt
		}
		if n.elapsed < n.cfg.Duration {
			st = StatusRunning
		} else {
			st = StatusSuccess
		}
	default:
		st = StatusSuccess
	}

	if st != StatusRunning {
		claim := n.claim
		n.active = false
		n.claim = SmartClaim{}
		n.elapsed = 0
		if !n.cfg.KeepClaim {
			n.reg.Release(claim)
		}
	}
	return n.trace.record(st)
}

// SmartObjectActions returns a map of [BTBindings.Actions] factories for the built-in smart-object
// actions ("find_smart_object", "claim_slot", and "use_slot") bound to reg and agentID.
// Optional behavior handlers in handlers are dispatched by SmartSlot.Behavior during use_slot.
func SmartObjectActions(reg *SmartObjects, agentID string, handlers map[string]SmartBehaviorFunc) map[string]func(BTNodeContext) (Node, error) {
	out := make(map[string]func(BTNodeContext) (Node, error), 3)
	RegisterSmartObjectActions(out, reg, agentID, handlers)
	return out
}

// RegisterSmartObjectActions installs the "find_smart_object", "claim_slot", and "use_slot" action
// factories into dst (typically [BTBindings.Actions]).
func RegisterSmartObjectActions(dst map[string]func(BTNodeContext) (Node, error), reg *SmartObjects, agentID string, handlers map[string]SmartBehaviorFunc) {
	if dst == nil {
		return
	}
	var clonedHandlers map[string]SmartBehaviorFunc
	if len(handlers) > 0 {
		clonedHandlers = make(map[string]SmartBehaviorFunc, len(handlers))
		for k, fn := range handlers {
			clonedHandlers[k] = fn
		}
	}

	dst[BTActionFindSmartObject] = func(ctx BTNodeContext) (Node, error) {
		radius := 128.0
		if _, has := ctx.Params["radius"]; has {
			r, ok := ctx.Params.Float("radius")
			if !ok || !isFiniteSmart64(r) || r < 0 {
				return nil, fmt.Errorf("ai: %s: radius must be a finite number >= 0", BTActionFindSmartObject)
			}
			radius = r
		}
		reqTags, err := btParamStringList(ctx.Params, "tags", BTActionFindSmartObject)
		if err != nil {
			return nil, err
		}
		allTags, err := btParamStringList(ctx.Params, "all", BTActionFindSmartObject)
		if err != nil {
			return nil, err
		}
		anyTags, err := btParamStringList(ctx.Params, "any", BTActionFindSmartObject)
		if err != nil {
			return nil, err
		}
		noneTags, err := btParamStringList(ctx.Params, "none", BTActionFindSmartObject)
		if err != nil {
			return nil, err
		}
		var qdoc *SmartTagQuery
		if len(allTags) > 0 || len(anyTags) > 0 || len(noneTags) > 0 {
			qdoc = &SmartTagQuery{
				All:  allTags,
				Any:  anyTags,
				None: noneTags,
			}
		}
		nearest, _ := ctx.Params.Bool("nearest")
		cfg := FindSmartObjectConfig{
			Radius: radius,
			Query: SmartQuery{
				Tags:     reqTags,
				TagQuery: qdoc,
			},
			Nearest:     nearest,
			AgentPosKey: ctx.Key(btParamKey(ctx.Params, "agentPosKey", SmartBBAgentPosKey)),
			ObjectKey:   ctx.Key(btParamKey(ctx.Params, "objectKey", SmartBBObjectKey)),
			SlotKey:     ctx.Key(btParamKey(ctx.Params, "slotKey", SmartBBSlotKey)),
			PosKey:      ctx.Key(btParamKey(ctx.Params, "posKey", SmartBBPosKey)),
			FacingKey:   ctx.Key(btParamKey(ctx.Params, "facingKey", SmartBBFacingKey)),
			BehaviorKey: ctx.Key(btParamKey(ctx.Params, "behaviorKey", SmartBBBehaviorKey)),
		}
		return FindSmartObjectAction(reg, ctx.Blackboard, cfg), nil
	}

	dst[BTActionClaimSlot] = func(ctx BTNodeContext) (Node, error) {
		lease, err := btParamDuration(ctx.Params, "lease", BTActionClaimSlot)
		if err != nil {
			return nil, err
		}
		objID, _ := ctx.Params.String("object")
		slotID, _ := ctx.Params.String("slot")
		cfg := ClaimSlotConfig{
			ObjectID:    objID,
			SlotID:      slotID,
			Lease:       lease,
			ObjectKey:   ctx.Key(btParamKey(ctx.Params, "objectKey", SmartBBObjectKey)),
			SlotKey:     ctx.Key(btParamKey(ctx.Params, "slotKey", SmartBBSlotKey)),
			PosKey:      ctx.Key(btParamKey(ctx.Params, "posKey", SmartBBPosKey)),
			FacingKey:   ctx.Key(btParamKey(ctx.Params, "facingKey", SmartBBFacingKey)),
			BehaviorKey: ctx.Key(btParamKey(ctx.Params, "behaviorKey", SmartBBBehaviorKey)),
		}
		return ClaimSlotAction(reg, ctx.Blackboard, agentID, cfg), nil
	}

	dst[BTActionUseSlot] = func(ctx BTNodeContext) (Node, error) {
		dur, err := btParamDuration(ctx.Params, "duration", BTActionUseSlot)
		if err != nil {
			return nil, err
		}
		keepClaim, _ := ctx.Params.Bool("keepClaim")
		objID, _ := ctx.Params.String("object")
		slotID, _ := ctx.Params.String("slot")
		cfg := UseSlotConfig{
			ObjectID:  objID,
			SlotID:    slotID,
			Duration:  dur,
			Handlers:  clonedHandlers,
			KeepClaim: keepClaim,
			ObjectKey: ctx.Key(btParamKey(ctx.Params, "objectKey", SmartBBObjectKey)),
			SlotKey:   ctx.Key(btParamKey(ctx.Params, "slotKey", SmartBBSlotKey)),
		}
		return UseSlotAction(reg, ctx.Blackboard, agentID, cfg), nil
	}
}

func btParamKey(p BTParams, name, def string) string {
	if s, ok := p.String(name); ok && s != "" {
		return s
	}
	return def
}

func btParamDuration(p BTParams, name, action string) (time.Duration, error) {
	raw, ok := p[name]
	if !ok || raw == nil {
		return 0, nil
	}
	s, ok := raw.(string)
	if !ok {
		return 0, fmt.Errorf("ai: %s: %s must be a duration string", action, name)
	}
	if s == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("ai: %s: %s must be a non-negative Go duration string, got %q", action, name, s)
	}
	return d, nil
}

func btParamStringList(p BTParams, name, action string) ([]string, error) {
	raw, ok := p[name]
	if !ok || raw == nil {
		return nil, nil
	}
	switch v := raw.(type) {
	case string:
		var out []string
		for part := range strings.SplitSeq(v, ",") {
			if s := strings.TrimSpace(part); s != "" {
				out = append(out, s)
			}
		}
		return out, nil
	case []string:
		return append([]string(nil), v...), nil
	case []any:
		out := make([]string, len(v))
		for i, elem := range v {
			s, ok := elem.(string)
			if !ok {
				return nil, fmt.Errorf("ai: %s: %s[%d] must be a string", action, name, i)
			}
			out[i] = s
		}
		return out, nil
	default:
		return nil, fmt.Errorf("ai: %s: %s must be a string or list of strings", action, name)
	}
}
