package cutscene

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/expr"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// driverRef names one object channel a driver expression reads or a driver track writes.
type driverRef struct {
	object  string
	channel string
}

// driverTrackRuntime is a driver track bound against the scene: its parsed expression and the object channel behind every name the expression reads.
type driverTrackRuntime struct {
	trackIdx int
	write    driverRef
	expr     *expr.Expr
	// reads maps each object-channel name in the expression (a direct <objectID>.<channel> or a vars alias) to the channel it reads.
	reads map[string]driverRef
	// usesSelf reports that the expression reads self.
	usesSelf bool
	// reported is set once the track's first evaluation error has gone to OnDriverError, until Reset.
	reported bool
}

// driverFuncs are the functions every driver expression may call beside the pkg/expr builtins.
var driverFuncs = func() map[string]expr.Func {
	one := []expr.Kind{expr.KindNumber}
	two := []expr.Kind{expr.KindNumber, expr.KindNumber}
	num := func(v float64) (expr.Value, error) { return expr.Number(v), nil }
	arg := func(a []expr.Value, i int) float64 {
		v, _ := a[i].AsNumber()
		return v
	}
	return map[string]expr.Func{
		"sin":   {Params: one, Result: expr.KindNumber, Call: func(a []expr.Value) (expr.Value, error) { return num(math.Sin(arg(a, 0))) }},
		"cos":   {Params: one, Result: expr.KindNumber, Call: func(a []expr.Value) (expr.Value, error) { return num(math.Cos(arg(a, 0))) }},
		"tan":   {Params: one, Result: expr.KindNumber, Call: func(a []expr.Value) (expr.Value, error) { return num(math.Tan(arg(a, 0))) }},
		"atan2": {Params: two, Result: expr.KindNumber, Call: func(a []expr.Value) (expr.Value, error) { return num(math.Atan2(arg(a, 0), arg(a, 1))) }},
		"sqrt": {Params: one, Result: expr.KindNumber, Call: func(a []expr.Value) (expr.Value, error) {
			if v := arg(a, 0); v < 0 {
				return expr.Value{}, fmt.Errorf("expr: sqrt of negative number %v", v)
			}
			return num(math.Sqrt(arg(a, 0)))
		}},
		"pow": {Params: two, Result: expr.KindNumber, Call: func(a []expr.Value) (expr.Value, error) { return num(math.Pow(arg(a, 0), arg(a, 1))) }},
		"lerp": {Params: []expr.Kind{expr.KindNumber, expr.KindNumber, expr.KindNumber}, Result: expr.KindNumber, Call: func(a []expr.Value) (expr.Value, error) {
			from, to := arg(a, 0), arg(a, 1)
			return num(from + (to-from)*arg(a, 2))
		}},
		"mod": {Params: two, Result: expr.KindNumber, Call: func(a []expr.Value) (expr.Value, error) {
			x, y := arg(a, 0), arg(a, 1)
			if y == 0 {
				return expr.Value{}, expr.ErrDivisionByZero
			}
			r := math.Mod(x, y)
			if r != 0 && (r < 0) != (y < 0) {
				r += y
			}
			if r == y {
				r = 0
			}
			return num(r)
		}},
	}
}()

// isDriverOutOfScope reports whether ch is a light or camera parameter, which driver tracks do not read or write.
func isDriverOutOfScope(ch string) bool {
	return strings.HasPrefix(ch, "light.") || strings.HasPrefix(ch, "camera.")
}

// CheckDriverTracks binds every driver track of c against the scene objects hasObject reports, as NewTimelinePlayer does: each name the expression reads must be t, local, self, pi, a vars alias or <objectID>.<channel> of an existing object, every vars alias must name an existing object, the expression must be number-valued, and no two drivers may depend on each other in a cycle. It returns nil or a *TimelineFieldError whose Field is the offending track field. Whether a <component>.<field> channel exists on its object is checked only by NewTimelinePlayer, which holds the scene.
func CheckDriverTracks(c Cutscene, hasObject func(id string) bool) error {
	_, err := bindDriverTracks(c.Tracks, hasObject)
	return err
}

// bindDriverTracks parses and binds every driver track in tracks and returns them in evaluation order: dependency order, with file order between drivers that do not depend on each other.
func bindDriverTracks(tracks []Track, hasObject func(id string) bool) ([]driverTrackRuntime, error) {
	var drivers []driverTrackRuntime
	for ti := range tracks {
		tr := &tracks[ti]
		if tr.Kind != TrackDriver {
			continue
		}
		d, err := bindDriverTrack(ti, tr, hasObject)
		if err != nil {
			return nil, err
		}
		drivers = append(drivers, d)
	}
	return orderDriverTracks(tracks, drivers)
}

func bindDriverTrack(ti int, tr *Track, hasObject func(id string) bool) (driverTrackRuntime, error) {
	tPath := loaderr.Path("tracks", ti)
	prefix := fmt.Sprintf("cutscene: track %d (driver)", ti)
	if isDriverOutOfScope(tr.Property) {
		return driverTrackRuntime{}, timelineFieldError(loaderr.Join(tPath, "property"), fmt.Sprintf("%s: property %q: driver tracks do not drive light or camera parameters", prefix, tr.Property))
	}
	if !hasObject(tr.Target) {
		return driverTrackRuntime{}, timelineFieldError(loaderr.Join(tPath, "target"), fmt.Sprintf("%s: scene has no driver target %q", prefix, tr.Target))
	}
	names, err := expr.VarNames(tr.Expr)
	if err != nil {
		return driverTrackRuntime{}, timelineFieldErrorWrap(loaderr.Join(tPath, "expr"), fmt.Sprintf("%s: invalid expr: %v", prefix, err), err)
	}
	d := driverTrackRuntime{trackIdx: ti, write: driverRef{object: tr.Target, channel: tr.Property}, reads: make(map[string]driverRef)}
	kinds := make(map[string]expr.Kind, len(names))
	for _, name := range names {
		kinds[name] = expr.KindNumber
		if slices.Contains(driverReservedVars, name) {
			d.usesSelf = d.usesSelf || name == "self"
			continue
		}
		if ref, ok := tr.Vars[name]; ok {
			obj, ch, _ := splitDriverVarRef(ref)
			vPath := loaderr.Join(tPath, "vars", name)
			if isDriverOutOfScope(ch) {
				return driverTrackRuntime{}, timelineFieldError(vPath, fmt.Sprintf("%s: vars alias %q: driver tracks do not read light or camera parameters", prefix, name))
			}
			if !hasObject(obj) {
				return driverTrackRuntime{}, timelineFieldError(vPath, fmt.Sprintf("%s: vars alias %q: scene has no object %q", prefix, name, obj))
			}
			d.reads[name] = driverRef{object: obj, channel: ch}
			continue
		}
		ePath := loaderr.Join(tPath, "expr")
		obj, ch, ok := strings.Cut(name, ".")
		if !ok {
			return driverTrackRuntime{}, timelineFieldError(ePath, fmt.Sprintf("%s: unknown variable %q; use t, local, self, pi, a vars alias or <objectID>.<channel>", prefix, name))
		}
		if !hasObject(obj) {
			return driverTrackRuntime{}, timelineFieldError(ePath, fmt.Sprintf("%s: %q: scene has no object %q", prefix, name, obj))
		}
		if !isDriverChannel(ch) || isDriverOutOfScope(ch) {
			return driverTrackRuntime{}, timelineFieldError(ePath, fmt.Sprintf("%s: %q: unknown channel %q; use x, y, posZ, originX, originY, rotation, rotX, rotY, rotZ, scaleX, scaleY, scaleZ, alpha or <component>.<field>", prefix, name, ch))
		}
		d.reads[name] = driverRef{object: obj, channel: ch}
	}
	// Unused aliases still name scene objects, so a typo in vars is caught even before the expression uses it.
	for _, alias := range slices.Sorted(maps.Keys(tr.Vars)) {
		if _, used := kinds[alias]; used {
			continue
		}
		obj, _, _ := splitDriverVarRef(tr.Vars[alias])
		if !hasObject(obj) {
			return driverTrackRuntime{}, timelineFieldError(loaderr.Join(tPath, "vars", alias), fmt.Sprintf("%s: vars alias %q: scene has no object %q", prefix, alias, obj))
		}
	}
	e, err := expr.ParseVars(tr.Expr, kinds, driverFuncs)
	if err != nil {
		return driverTrackRuntime{}, timelineFieldErrorWrap(loaderr.Join(tPath, "expr"), fmt.Sprintf("%s: invalid expr: %v", prefix, err), err)
	}
	if e.Kind() != expr.KindNumber {
		return driverTrackRuntime{}, timelineFieldError(loaderr.Join(tPath, "expr"), fmt.Sprintf("%s: expr is %s, want number", prefix, e.Kind()))
	}
	d.expr = e
	return d, nil
}

// orderDriverTracks sorts drivers so each runs after every driver that writes a channel it reads, keeping file order otherwise, and refuses a dependency cycle with the tracks on it. Reading the channel a driver writes itself (directly or as self) is the value before that driver runs, not a dependency.
func orderDriverTracks(tracks []Track, drivers []driverTrackRuntime) ([]driverTrackRuntime, error) {
	n := len(drivers)
	if n < 2 {
		return drivers, nil
	}
	// deps[i] lists the drivers i must run after.
	deps := make([][]int, n)
	for i := range drivers {
		for _, ref := range drivers[i].reads {
			for j := range drivers {
				if j != i && drivers[j].write == ref && !slices.Contains(deps[i], j) {
					deps[i] = append(deps[i], j)
				}
			}
		}
		slices.Sort(deps[i])
	}
	done := make([]bool, n)
	order := make([]driverTrackRuntime, 0, n)
	for len(order) < n {
		next := -1
		for i := range drivers {
			if done[i] {
				continue
			}
			ready := true
			for _, j := range deps[i] {
				if !done[j] {
					ready = false
					break
				}
			}
			if ready {
				next = i
				break
			}
		}
		if next < 0 {
			return nil, driverCycleError(tracks, drivers, deps, done)
		}
		done[next] = true
		order = append(order, drivers[next])
	}
	return order, nil
}

// driverCycleError names the tracks on one dependency cycle among the drivers not yet ordered.
func driverCycleError(tracks []Track, drivers []driverTrackRuntime, deps [][]int, done []bool) error {
	start := slices.Index(done, false)
	var path []int
	at := start
	for !slices.Contains(path, at) {
		path = append(path, at)
		for _, j := range deps[at] {
			if !done[j] {
				at = j
				break
			}
		}
	}
	cycle := append(path[slices.Index(path, at):], at)
	names := make([]string, len(cycle))
	for k, i := range cycle {
		ti := drivers[i].trackIdx
		names[k] = fmt.Sprintf("track %d", ti)
		if id := tracks[ti].ID; id != "" {
			names[k] += fmt.Sprintf(" (%s)", id)
		}
	}
	first := drivers[cycle[0]].trackIdx
	return timelineFieldError(loaderr.Path("tracks", first, "expr"), fmt.Sprintf("cutscene: driver tracks depend on each other in a cycle: %s", strings.Join(names, " -> ")))
}

// initDriverTracks binds the driver tracks against the scene, checks that every channel they read or write exists on its object, and registers each target channel in the per-frame snapshot restore.
func (p *TimelinePlayer) initDriverTracks(hasScene bool) error {
	hasObject := func(id string) bool {
		if !hasScene {
			return true
		}
		if p.mode3D {
			p.trackObject3D(id)
		}
		return p.docObjects[id] != nil
	}
	drivers, err := bindDriverTracks(p.c.Tracks, hasObject)
	if err != nil {
		return err
	}
	for i := range drivers {
		d := &drivers[i]
		tPath := loaderr.Path("tracks", d.trackIdx)
		if hasScene {
			if _, ok := p.driverRead(d.write); !ok {
				return timelineFieldError(loaderr.Join(tPath, "property"), fmt.Sprintf("cutscene: track %d (driver): object %q has no numeric channel %q", d.trackIdx, d.write.object, d.write.channel))
			}
			for _, name := range slices.Sorted(maps.Keys(d.reads)) {
				ref := d.reads[name]
				if _, ok := p.driverRead(ref); !ok {
					field := loaderr.Join(tPath, "expr")
					if _, alias := p.c.Tracks[d.trackIdx].Vars[name]; alias {
						field = loaderr.Join(tPath, "vars", name)
					}
					return timelineFieldError(field, fmt.Sprintf("cutscene: track %d (driver): %q: object %q has no numeric channel %q", d.trackIdx, name, ref.object, ref.channel))
				}
			}
		}
		if snap := p.initObjects[d.write.object]; snap != nil {
			snap.touchedByAnimation = true
		}
		if comp, field, ok := strings.Cut(d.write.channel, "."); ok {
			p.snapshotComponentField(d.write.object, comp, field)
		}
	}
	p.driverTracks = drivers
	return nil
}

// driverRead returns the current value of an object channel a driver reads, through the same accessors applyAnimNumeric blends from.
func (p *TimelinePlayer) driverRead(ref driverRef) (float64, bool) {
	o := p.docObjects[ref.object]
	if o == nil {
		return 0, false
	}
	var v float32
	switch ref.channel {
	case "x":
		v = o.X
	case "y":
		v = o.Y
	case "posZ":
		v = o.PosZ
	case "originX":
		v = o.OriginX
	case "originY":
		v = o.OriginY
	case "rotation":
		v = o.Rotation
	case "rotX":
		v = o.RotX
	case "rotY":
		v = o.RotY
	case "rotZ":
		v = o.RotZ
	case "scaleX":
		v = o.EffectiveScaleX()
	case "scaleY":
		v = o.EffectiveScaleY()
	case "scaleZ":
		v = o.EffectiveScaleZ()
	case "alpha":
		v = o.EffectiveAlpha()
	default:
		comp, field, ok := strings.Cut(ref.channel, ".")
		if !ok || isDriverOutOfScope(ref.channel) {
			return 0, false
		}
		cm, ok := o.Components[comp].(map[string]any)
		if !ok {
			return 0, false
		}
		switch c := cm[field].(type) {
		case float64:
			return c, true
		case float32:
			return float64(c), true
		case int:
			return float64(c), true
		case int8:
			return float64(c), true
		case int16:
			return float64(c), true
		case int32:
			return float64(c), true
		case int64:
			return float64(c), true
		case uint:
			return float64(c), true
		case uint8:
			return float64(c), true
		case uint16:
			return float64(c), true
		case uint32:
			return float64(c), true
		case uint64:
			return float64(c), true
		case bool:
			if c {
				return 1, true
			}
			return 0, true
		default:
			return 0, false
		}
	}
	return float64(v), true
}

// errDriverChannel reports a channel a driver could not read or write during evaluation.
var errDriverChannel = errors.New("cutscene: driver channel unavailable")

// evalDriverTracks evaluates the driver tracks in dependency order at timeline time at. A clip blends the driven value over the channel's undriven value with its easeIn and easeOut weight, and a held clip keeps driving after its end. An evaluation error leaves the channel undriven for that frame and goes to OnDriverError once per track until Reset. It returns false when OnDriverError re-entered the player (Reset, Stop, Seek or Skip), so the caller abandons the stale pose.
func (p *TimelinePlayer) evalDriverTracks(at time.Duration) bool {
	return p.evalDriverTracksAt(at, false, true)
}

func (p *TimelinePlayer) evalDriverTracksAt(at time.Duration, inclusiveEnd, reportErrors bool) bool {
	gen, poseGen := p.gen, p.poseGen
	for i := range p.driverTracks {
		d := &p.driverTracks[i]
		tr := &p.c.Tracks[d.trackIdx]
		var (
			hasClip bool
			local   time.Duration
			weight  float64
		)
		lastEnded := -1
		for ci := range tr.Clips {
			cl := &tr.Clips[ci]
			start := time.Duration(cl.Start)
			dur := time.Duration(cl.Duration)
			end := start + dur
			if at < start {
				break
			}
			if at < end || (at == p.length && end == p.length) || (inclusiveEnd && at == end) {
				local = at - start
				weight = clipBlendWeight(local, dur, time.Duration(cl.EaseIn), time.Duration(cl.EaseOut), cl.Easing)
				hasClip = true
				break
			}
			lastEnded = ci
		}
		if !hasClip && lastEnded >= 0 {
			cl := &tr.Clips[lastEnded]
			if cl.effectiveHold(false) && cl.EaseOut == 0 {
				local = time.Duration(cl.Duration)
				weight = 1
				hasClip = true
			}
		}
		if !hasClip || weight <= 0 {
			continue
		}
		v, err := p.evalDriver(d, at, local)
		if err != nil {
			if reportErrors {
				p.reportDriverError(d, err)
				if p.gen != gen || p.poseGen != poseGen {
					return false
				}
			}
			continue
		}
		if !p.applyAnimNumeric(d.write.object, d.write.channel, v, weight, false) {
			if reportErrors {
				p.reportDriverError(d, fmt.Errorf("%w: cannot write %s.%s", errDriverChannel, d.write.object, d.write.channel))
				if p.gen != gen || p.poseGen != poseGen {
					return false
				}
			}
			continue
		}
		if o := p.docObjects[d.write.object]; o != nil && !p.mode3D && (d.write.channel == "x" || d.write.channel == "y") {
			// Keep ActorPosition in step with the driven object, as evalAnimations does for animation clips.
			p.curActors[d.write.object] = vec2{x: o.X, y: o.Y}
		}
		if bo := p.builtObjects[d.write.object]; bo != nil {
			bo.Sync()
		}
		if p.mode3D {
			p.writeAnimNode3D(d.write.object, animNodeChannel(d.write.channel))
		}
	}
	return true
}

// isAffectedByDriverTrack reports whether id or any of its authored ancestors has a 3D transform channel driven by a driver track.
func (p *TimelinePlayer) isAffectedByDriverTrack(id string) bool {
	for i := range p.driverTracks {
		d := &p.driverTracks[i]
		if animNodeChannel(d.write.channel) != 0 && p.isSelfOrDescendant3D(id, d.write.object) {
			return true
		}
	}
	return false
}

type savedDriverNonTransform struct {
	alpha      map[string]*float32
	components map[driverRef]any
}

func (p *TimelinePlayer) saveDriverNonTransform3D() savedDriverNonTransform {
	var saved savedDriverNonTransform
	for i := range p.driverTracks {
		d := &p.driverTracks[i]
		o := p.docObjects[d.write.object]
		if o == nil {
			continue
		}
		if d.write.channel == "alpha" {
			if saved.alpha == nil {
				saved.alpha = make(map[string]*float32)
			}
			if _, ok := saved.alpha[d.write.object]; !ok {
				if o.Alpha != nil {
					v := *o.Alpha
					saved.alpha[d.write.object] = &v
				} else {
					saved.alpha[d.write.object] = nil
				}
			}
			continue
		}
		if comp, field, isComp := strings.Cut(d.write.channel, "."); isComp && o.Components != nil {
			if cm, ok := o.Components[comp].(map[string]any); ok {
				if val, exists := cm[field]; exists {
					if saved.components == nil {
						saved.components = make(map[driverRef]any)
					}
					if _, ok := saved.components[d.write]; !ok {
						saved.components[d.write] = val
					}
				}
			}
		}
	}
	return saved
}

func (p *TimelinePlayer) restoreDriverNonTransform3D(saved savedDriverNonTransform) {
	for id, alpha := range saved.alpha {
		if o := p.docObjects[id]; o != nil {
			if alpha != nil {
				v := *alpha
				o.Alpha = &v
			} else {
				o.Alpha = nil
			}
		}
	}
	for key, val := range saved.components {
		o := p.docObjects[key.object]
		if o == nil || o.Components == nil {
			continue
		}
		comp, field, _ := strings.Cut(key.channel, ".")
		if cm, ok := o.Components[comp].(map[string]any); ok {
			cm[field] = val
		}
	}
}

func (p *TimelinePlayer) restoreDriverNonTransformSnapshot3D() {
	for i := range p.driverTracks {
		d := &p.driverTracks[i]
		o := p.docObjects[d.write.object]
		snap := p.initObjects[d.write.object]
		if o == nil || snap == nil {
			continue
		}
		if d.write.channel == "alpha" {
			if snap.alpha != nil {
				v := *snap.alpha
				o.Alpha = &v
			} else {
				o.Alpha = nil
			}
			continue
		}
		if comp, field, isComp := strings.Cut(d.write.channel, "."); isComp && snap.components != nil && o.Components != nil {
			if scm, ok := snap.components[comp]; ok {
				if val, exists := scm[field]; exists {
					if cm, ok := o.Components[comp].(map[string]any); ok {
						cm[field] = val
					}
				}
			}
		}
	}
}

func (p *TimelinePlayer) evalDriver(d *driverTrackRuntime, at, local time.Duration) (float64, error) {
	var readErr error
	env := &expr.Env{Vars: func(name string) (expr.Value, bool) {
		var (
			v  float64
			ok bool
		)
		switch name {
		case "t":
			v, ok = at.Seconds(), true
		case "local":
			v, ok = local.Seconds(), true
		case "pi":
			v, ok = math.Pi, true
		case "self":
			v, ok = p.driverRead(d.write)
		default:
			var ref driverRef
			if ref, ok = d.reads[name]; ok {
				v, ok = p.driverRead(ref)
			}
		}
		if !ok && readErr == nil {
			readErr = fmt.Errorf("%w: %q", errDriverChannel, name)
		}
		return expr.Number(v), ok
	}}
	v, err := d.expr.Number(env)
	if readErr != nil {
		return 0, readErr
	}
	if err != nil {
		return 0, err
	}
	if math.IsNaN(v) || math.IsInf(v, 0) || (!strings.Contains(d.write.channel, ".") && math.IsInf(float64(float32(v)), 0)) {
		return 0, fmt.Errorf("cutscene: driver result %v is not a finite number", v)
	}
	return v, nil
}

func (p *TimelinePlayer) reportDriverError(d *driverTrackRuntime, err error) {
	if d.reported {
		return
	}
	d.reported = true
	if p.target.OnDriverError != nil {
		p.target.OnDriverError(d.trackIdx, fmt.Errorf("cutscene: track %d (driver): %w", d.trackIdx, err))
	}
}

// resetDriverTracks lets each driver report its next evaluation error again.
func (p *TimelinePlayer) resetDriverTracks() {
	for i := range p.driverTracks {
		p.driverTracks[i].reported = false
	}
}
