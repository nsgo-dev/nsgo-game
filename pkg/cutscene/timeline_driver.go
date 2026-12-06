package cutscene

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/nsgo-dev/game/pkg/expr"
	"github.com/nsgo-dev/game/pkg/loaderr"
	"github.com/nsgo-dev/game/pkg/sceneformat"
)

var builtinDriverChannels = []string{
	"x",
	"y",
	"posZ",
	"originX",
	"originY",
	"rotation",
	"rotX",
	"rotY",
	"rotZ",
	"scaleX",
	"scaleY",
	"scaleZ",
	"alpha",
}

type driverChannelRef struct {
	object   string
	property string
}

type driverTrackRuntime struct {
	trackIdx      int
	label         string
	track         *Track
	target        string
	property      string
	compiled      *expr.Expr
	bindings      map[string]driverChannelRef
	errorReported bool
}

func isBuiltinDriverChannel(name string) bool {
	return slices.Contains(builtinDriverChannels, name)
}

func containsWhitespace(s string) bool {
	return strings.IndexFunc(s, unicode.IsSpace) >= 0
}

func isValidDriverComponentProp(prop string) bool {
	comp, field, ok := strings.Cut(prop, ".")
	if !ok || comp == "" || field == "" || strings.Contains(field, ".") {
		return false
	}
	if containsWhitespace(comp) || containsWhitespace(field) {
		return false
	}
	// Driving light parameters and sprite.frame is out of scope for driver tracks.
	if comp == "light" || (comp == "sprite" && field == "frame") {
		return false
	}
	return true
}

func isValidDriverProperty(prop string) bool {
	return isBuiltinDriverChannel(prop) || isValidDriverComponentProp(prop)
}

func isValidDriverVarAlias(name string) bool {
	if name == "" {
		return false
	}
	switch name {
	case "t", "local", "self", "pi", "true", "false":
		return false
	}
	for i := range len(name) {
		c := name[i]
		if i == 0 {
			if c != '_' && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
				return false
			}
			continue
		}
		if c != '_' && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

func looksLikeDriverChannelRef(ref string) bool {
	if ref == "" || containsWhitespace(ref) || !strings.Contains(ref, ".") {
		return false
	}
	for seg := range strings.SplitSeq(ref, ".") {
		if seg == "" {
			return false
		}
	}
	return true
}

func driverMathFuncs() map[string]expr.Func {
	one := []expr.Kind{expr.KindNumber}
	two := []expr.Kind{expr.KindNumber, expr.KindNumber}
	three := []expr.Kind{expr.KindNumber, expr.KindNumber, expr.KindNumber}
	checkFiniteNum := func(name string, v float64) (expr.Value, error) {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return expr.Value{}, fmt.Errorf("%s produced non-finite result %v", name, v)
		}
		return expr.Number(v), nil
	}
	return map[string]expr.Func{
		"sin": {Params: one, Result: expr.KindNumber, Call: func(a []expr.Value) (expr.Value, error) {
			x, _ := a[0].AsNumber()
			return checkFiniteNum("sin", math.Sin(x))
		}},
		"cos": {Params: one, Result: expr.KindNumber, Call: func(a []expr.Value) (expr.Value, error) {
			x, _ := a[0].AsNumber()
			return checkFiniteNum("cos", math.Cos(x))
		}},
		"tan": {Params: one, Result: expr.KindNumber, Call: func(a []expr.Value) (expr.Value, error) {
			x, _ := a[0].AsNumber()
			return checkFiniteNum("tan", math.Tan(x))
		}},
		"atan2": {Params: two, Result: expr.KindNumber, Call: func(a []expr.Value) (expr.Value, error) {
			y, _ := a[0].AsNumber()
			x, _ := a[1].AsNumber()
			return checkFiniteNum("atan2", math.Atan2(y, x))
		}},
		"sqrt": {Params: one, Result: expr.KindNumber, Call: func(a []expr.Value) (expr.Value, error) {
			x, _ := a[0].AsNumber()
			if x < 0 || math.IsNaN(x) {
				return expr.Value{}, fmt.Errorf("sqrt of negative number %v", x)
			}
			return checkFiniteNum("sqrt", math.Sqrt(x))
		}},
		"pow": {Params: two, Result: expr.KindNumber, Call: func(a []expr.Value) (expr.Value, error) {
			base, _ := a[0].AsNumber()
			exp, _ := a[1].AsNumber()
			return checkFiniteNum("pow", math.Pow(base, exp))
		}},
		"lerp": {Params: three, Result: expr.KindNumber, Call: func(a []expr.Value) (expr.Value, error) {
			lo, _ := a[0].AsNumber()
			hi, _ := a[1].AsNumber()
			u, _ := a[2].AsNumber()
			return checkFiniteNum("lerp", lo+(hi-lo)*u)
		}},
		"mod": {Params: two, Result: expr.KindNumber, Call: func(a []expr.Value) (expr.Value, error) {
			x, _ := a[0].AsNumber()
			y, _ := a[1].AsNumber()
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
			return checkFiniteNum("mod", r)
		}},
	}
}

func numericComponentValue(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case int32:
		return float64(x), true
	case int16:
		return float64(x), true
	case int8:
		return float64(x), true
	case uint:
		return float64(x), true
	case uint64:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint16:
		return float64(x), true
	case uint8:
		return float64(x), true
	default:
		return 0, false
	}
}

func objectHasDriverChannel(o *sceneformat.ObjectDoc, prop string) bool {
	if o == nil {
		return false
	}
	if isBuiltinDriverChannel(prop) {
		return true
	}
	if !isValidDriverComponentProp(prop) || o.Components == nil {
		return false
	}
	comp, field, _ := strings.Cut(prop, ".")
	cm, ok := o.Components[comp].(map[string]any)
	if !ok {
		return false
	}
	val, exists := cm[field]
	if !exists {
		return false
	}
	_, num := numericComponentValue(val)
	return num
}

func readDriverChannel(o *sceneformat.ObjectDoc, prop string) (float64, bool) {
	if o == nil {
		return 0, false
	}
	switch prop {
	case "x":
		return float64(o.X), true
	case "y":
		return float64(o.Y), true
	case "posZ":
		return float64(o.PosZ), true
	case "originX":
		return float64(o.OriginX), true
	case "originY":
		return float64(o.OriginY), true
	case "rotation":
		return float64(o.Rotation), true
	case "rotX":
		return float64(o.RotX), true
	case "rotY":
		return float64(o.RotY), true
	case "rotZ":
		return float64(o.RotZ), true
	case "scaleX":
		return float64(o.EffectiveScaleX()), true
	case "scaleY":
		return float64(o.EffectiveScaleY()), true
	case "scaleZ":
		return float64(o.EffectiveScaleZ()), true
	case "alpha":
		return float64(o.EffectiveAlpha()), true
	default:
		comp, field, ok := strings.Cut(prop, ".")
		if !ok || o.Components == nil {
			return 0, false
		}
		cm, ok := o.Components[comp].(map[string]any)
		if !ok {
			return 0, false
		}
		val, exists := cm[field]
		if !exists {
			return 0, false
		}
		return numericComponentValue(val)
	}
}

func resolveDriverChannelRef(ref string, docObjects map[string]*sceneformat.ObjectDoc, hasScene bool) (driverChannelRef, error) {
	if !looksLikeDriverChannelRef(ref) {
		return driverChannelRef{}, fmt.Errorf("%q must be <objectID>.<channel>", ref)
	}
	if !hasScene {
		firstObj, firstProp, ok := strings.Cut(ref, ".")
		if ok && firstObj != "" && isValidDriverProperty(firstProp) {
			return driverChannelRef{object: firstObj, property: firstProp}, nil
		}
		if last := strings.LastIndexByte(ref, '.'); last > 0 && isBuiltinDriverChannel(ref[last+1:]) {
			return driverChannelRef{object: ref[:last], property: ref[last+1:]}, nil
		}
		return driverChannelRef{}, fmt.Errorf("unknown channel in %q", ref)
	}
	last := strings.LastIndexByte(ref, '.')
	lastObj, lastCh := ref[:last], ref[last+1:]
	if o := docObjects[lastObj]; o != nil && isBuiltinDriverChannel(lastCh) {
		return driverChannelRef{object: lastObj, property: lastCh}, nil
	}
	if prev := strings.LastIndexByte(lastObj, '.'); prev > 0 {
		compObj, compProp := ref[:prev], ref[prev+1:]
		if o := docObjects[compObj]; o != nil {
			if objectHasDriverChannel(o, compProp) {
				return driverChannelRef{object: compObj, property: compProp}, nil
			}
			return driverChannelRef{}, fmt.Errorf("object %q has no numeric channel %q", compObj, compProp)
		}
	}
	firstObj, firstProp, _ := strings.Cut(ref, ".")
	if docObjects[firstObj] != nil {
		return driverChannelRef{}, fmt.Errorf("object %q has no numeric channel %q", firstObj, firstProp)
	}
	if docObjects[lastObj] != nil {
		return driverChannelRef{}, fmt.Errorf("object %q has no numeric channel %q", lastObj, lastCh)
	}
	return driverChannelRef{}, fmt.Errorf("scene has no object %q", firstObj)
}

// scanExprVarNames extracts unique candidate variable identifiers from src using the same lexical rules as pkg/expr, skipping string literals, boolean keywords and function call names.
func scanExprVarNames(src string) []string {
	var out []string
	seen := make(map[string]struct{})
	i := 0
	for i < len(src) {
		c := src[i]
		if c == '"' || c == '\'' {
			quote := c
			i++
			for i < len(src) {
				if src[i] == '\\' && i+1 < len(src) {
					i += 2
					continue
				}
				if src[i] == quote {
					i++
					break
				}
				i++
			}
			continue
		}
		if c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			begin := i
			for i < len(src) {
				ch := src[i]
				if ch == '_' || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') {
					i++
					continue
				}
				if ch == '.' && i+1 < len(src) {
					next := src[i+1]
					if next == '_' || (next >= 'a' && next <= 'z') || (next >= 'A' && next <= 'Z') || (next >= '0' && next <= '9') {
						i += 2
						continue
					}
				}
				break
			}
			word := src[begin:i]
			if word == "true" || word == "false" {
				continue
			}
			j := i
			for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\r' || src[j] == '\n') {
				j++
			}
			if j < len(src) && src[j] == '(' {
				continue
			}
			if _, ok := seen[word]; !ok {
				seen[word] = struct{}{}
				out = append(out, word)
			}
			continue
		}
		i++
	}
	return out
}

func driverTrackLabel(tr *Track, ti int) string {
	if tr.ID != "" {
		return tr.ID
	}
	if tr.Name != "" {
		return tr.Name
	}
	return fmt.Sprintf("track %d", ti)
}

func buildSceneDriverVarMap(docObjects map[string]*sceneformat.ObjectDoc) map[string]driverChannelRef {
	out := make(map[string]driverChannelRef, len(docObjects)*len(builtinDriverChannels))
	for id, o := range docObjects {
		if o == nil {
			continue
		}
		for _, ch := range builtinDriverChannels {
			out[id+"."+ch] = driverChannelRef{object: id, property: ch}
		}
		for comp, raw := range o.Components {
			if comp == "light" {
				continue
			}
			cm, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			for field, val := range cm {
				if comp == "sprite" && field == "frame" {
					continue
				}
				if _, num := numericComponentValue(val); num {
					prop := comp + "." + field
					out[id+"."+prop] = driverChannelRef{object: id, property: prop}
				}
			}
		}
	}
	return out
}

func compileDriverTracks(c Cutscene, docObjects map[string]*sceneformat.ObjectDoc, hasScene bool) ([]*driverTrackRuntime, error) {
	var drivers []*driverTrackRuntime
	var sceneVars map[string]driverChannelRef
	funcs := driverMathFuncs()

	for ti := range c.Tracks {
		tr := &c.Tracks[ti]
		if tr.Kind != TrackDriver {
			continue
		}
		if hasScene && sceneVars == nil {
			sceneVars = buildSceneDriverVarMap(docObjects)
		}
		tPath := loaderr.Path("tracks", ti)

		if hasScene {
			o := docObjects[tr.Target]
			if o == nil {
				return nil, timelineFieldError(loaderr.Join(tPath, "target"), fmt.Sprintf("cutscene: track %d (driver): scene has no driver target %q", ti, tr.Target))
			}
			if !objectHasDriverChannel(o, tr.Property) {
				return nil, timelineFieldError(loaderr.Join(tPath, "property"), fmt.Sprintf("cutscene: track %d (driver): object %q has no numeric channel %q", ti, tr.Target, tr.Property))
			}
		}

		aliasRefs := make(map[string]driverChannelRef, len(tr.Vars))
		for _, alias := range slices.Sorted(maps.Keys(tr.Vars)) {
			ref := tr.Vars[alias]
			resolved, err := resolveDriverChannelRef(ref, docObjects, hasScene)
			if err != nil {
				return nil, timelineFieldError(loaderr.Join(tPath, "vars", alias), fmt.Sprintf("cutscene: track %d (driver): vars[%q]: %v", ti, alias, err))
			}
			aliasRefs[alias] = resolved
		}

		varKinds := make(map[string]expr.Kind, 4+len(aliasRefs)+len(sceneVars))
		varKinds["t"] = expr.KindNumber
		varKinds["local"] = expr.KindNumber
		varKinds["self"] = expr.KindNumber
		varKinds["pi"] = expr.KindNumber
		for alias := range aliasRefs {
			varKinds[alias] = expr.KindNumber
		}
		exprRefs := make(map[string]driverChannelRef)
		if hasScene {
			for name := range sceneVars {
				varKinds[name] = expr.KindNumber
			}
		} else {
			for _, name := range scanExprVarNames(tr.Expr) {
				if _, ok := varKinds[name]; ok {
					continue
				}
				if resolved, err := resolveDriverChannelRef(name, nil, false); err == nil {
					varKinds[name] = expr.KindNumber
					exprRefs[name] = resolved
				}
			}
		}

		compiled, err := expr.ParseVars(tr.Expr, varKinds, funcs)
		if err != nil {
			return nil, timelineFieldErrorWrap(loaderr.Join(tPath, "expr"), fmt.Sprintf("cutscene: track %d (driver): %v", ti, err), err)
		}
		if compiled.Kind() != expr.KindNumber {
			return nil, timelineFieldError(loaderr.Join(tPath, "expr"), fmt.Sprintf("cutscene: track %d (driver): expr evaluates to %s, want number", ti, compiled.Kind()))
		}

		bindings := make(map[string]driverChannelRef)
		for _, name := range compiled.Vars() {
			switch name {
			case "t", "local", "self", "pi":
				continue
			}
			if ref, ok := aliasRefs[name]; ok {
				bindings[name] = ref
				continue
			}
			if hasScene {
				if ref, ok := sceneVars[name]; ok {
					bindings[name] = ref
				}
			} else if ref, ok := exprRefs[name]; ok {
				bindings[name] = ref
			}
		}

		drivers = append(drivers, &driverTrackRuntime{
			trackIdx: ti,
			label:    driverTrackLabel(tr, ti),
			track:    tr,
			target:   tr.Target,
			property: tr.Property,
			compiled: compiled,
			bindings: bindings,
		})
	}

	if len(drivers) == 0 {
		return nil, nil
	}
	return orderDriverTracks(drivers)
}

func orderDriverTracks(drivers []*driverTrackRuntime) ([]*driverTrackRuntime, error) {
	n := len(drivers)
	writers := make(map[driverChannelRef][]int, n)
	for i, dr := range drivers {
		key := driverChannelRef{object: dr.target, property: dr.property}
		writers[key] = append(writers[key], i)
	}

	evalAdj := make([][]int, n)
	readsAdj := make([][]int, n)
	addUnique := func(adj [][]int, from, to int) {
		if !slices.Contains(adj[from], to) {
			adj[from] = append(adj[from], to)
		}
	}

	for u, dr := range drivers {
		for _, name := range slices.Sorted(maps.Keys(dr.bindings)) {
			ref := dr.bindings[name]
			for _, w := range writers[ref] {
				addUnique(readsAdj, u, w)
				addUnique(evalAdj, w, u)
			}
		}
	}
	// Preserve file order when several drivers write the same (object, property).
	for _, ws := range writers {
		for i := 0; i+1 < len(ws); i++ {
			addUnique(evalAdj, ws[i], ws[i+1])
		}
	}
	for i := range n {
		slices.Sort(evalAdj[i])
		slices.Sort(readsAdj[i])
	}

	inDeg := make([]int, n)
	for u := range n {
		for _, v := range evalAdj[u] {
			inDeg[v]++
		}
	}

	done := make([]bool, n)
	ordered := make([]*driverTrackRuntime, 0, n)
	for range n {
		next := -1
		for i := range n {
			if !done[i] && inDeg[i] == 0 {
				next = i
				break
			}
		}
		if next < 0 {
			cycle := findDriverCycle(readsAdj)
			names := make([]string, len(cycle))
			for i, idx := range cycle {
				names[i] = drivers[idx].label
			}
			firstTrack := drivers[cycle[0]].trackIdx
			return nil, timelineFieldError(
				loaderr.Path("tracks", firstTrack, "expr"),
				fmt.Sprintf("cutscene: driver dependency cycle detected (%s)", strings.Join(names, " -> ")),
			)
		}
		done[next] = true
		ordered = append(ordered, drivers[next])
		for _, v := range evalAdj[next] {
			inDeg[v]--
		}
	}
	return ordered, nil
}

// findDriverCycle finds a deterministic elementary directed cycle in readsAdj and rotates it so it begins at its lowest file-order index.
func findDriverCycle(readsAdj [][]int) []int {
	n := len(readsAdj)
	color := make([]uint8, n) // 0=unvisited, 1=visiting, 2=done
	var stack []int
	var found []int

	var dfs func(u int) bool
	dfs = func(u int) bool {
		color[u] = 1
		stack = append(stack, u)
		for _, v := range readsAdj[u] {
			if color[v] == 1 {
				pos := slices.Index(stack, v)
				found = slices.Clone(stack[pos:])
				return true
			}
			if color[v] == 0 && dfs(v) {
				return true
			}
		}
		stack = stack[:len(stack)-1]
		color[u] = 2
		return false
	}

	for i := range n {
		if color[i] == 0 && dfs(i) {
			break
		}
	}
	if len(found) == 0 {
		return []int{0, 0}
	}
	minPos := 0
	for i := 1; i < len(found); i++ {
		if found[i] < found[minPos] {
			minPos = i
		}
	}
	rotated := make([]int, 0, len(found)+1)
	rotated = append(rotated, found[minPos:]...)
	rotated = append(rotated, found[:minPos]...)
	rotated = append(rotated, found[minPos])
	return rotated
}

// ValidateDrivers binds every "driver" track in c against doc (when non-nil), refusing unknown objects or channels in target, property, expr or vars, non-number expressions, and dependency cycles between drivers. The returned error carries a *loaderr.Error field path via errors.As.
func ValidateDrivers(c Cutscene, doc *sceneformat.SceneDoc) error {
	var docObjects map[string]*sceneformat.ObjectDoc
	if doc != nil {
		docObjects = make(map[string]*sceneformat.ObjectDoc)
		for li := range doc.Layers {
			sceneformat.WalkObjects(doc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
				docObjects[o.ID] = o
				return true
			})
		}
	}
	_, err := compileDriverTracks(c, docObjects, doc != nil)
	return err
}

func (p *TimelinePlayer) initDriverTracks(hasScene bool) error {
	if p.mode3D {
		// Resolve custom Scene3D.Node lookups for every object a driver writes or reads.
		for ti := range p.c.Tracks {
			tr := &p.c.Tracks[ti]
			if tr.Kind != TrackDriver {
				continue
			}
			p.trackObject3D(tr.Target)
			for _, ref := range tr.Vars {
				if obj, _, ok := strings.Cut(ref, "."); ok && obj != "" {
					p.trackObject3D(obj)
				}
				if last := strings.LastIndexByte(ref, '.'); last > 0 {
					p.trackObject3D(ref[:last])
				}
			}
			for _, name := range scanExprVarNames(tr.Expr) {
				if obj, _, ok := strings.Cut(name, "."); ok && obj != "" {
					p.trackObject3D(obj)
				}
				if last := strings.LastIndexByte(name, '.'); last > 0 {
					p.trackObject3D(name[:last])
				}
			}
		}
	}

	drivers, err := compileDriverTracks(p.c, p.docObjects, hasScene)
	if err != nil {
		return err
	}
	for _, dr := range drivers {
		if snap := p.initObjects[dr.target]; snap != nil {
			snap.touchedByDriver = true
		}
		if comp, field, isComp := strings.Cut(dr.property, "."); isComp {
			p.snapshotComponentField(dr.target, comp, field)
		}
	}
	p.driverTracks = drivers
	if len(drivers) > 0 {
		p.driverFuncs = driverMathFuncs()
	}
	return nil
}

func (p *TimelinePlayer) evalDrivers(at time.Duration) {
	if len(p.driverTracks) == 0 {
		return
	}
	tSec := at.Seconds()
	for _, dr := range p.driverTracks {
		for ci := range dr.track.Clips {
			cl := &dr.track.Clips[ci]
			start := time.Duration(cl.Start)
			dur := time.Duration(cl.Duration)
			end := start + dur
			if at < start {
				break
			}
			var (
				local  time.Duration
				weight float64
			)
			active := at >= start && (at < end || (at == p.length && end == p.length))
			if active {
				local = at - start
				weight = clipBlendWeight(local, dur, time.Duration(cl.EaseIn), time.Duration(cl.EaseOut), cl.Easing)
			} else if cl.Hold && cl.EaseOut == 0 {
				local = dur
				weight = 1
			} else {
				continue
			}
			if weight <= 0 {
				continue
			}
			val, err := p.evalDriverExpr(dr, tSec, local.Seconds())
			if err != nil {
				p.reportDriverError(dr, err)
				continue
			}
			if p.applyAnimNumeric(dr.target, dr.property, val, weight) {
				if o := p.docObjects[dr.target]; o != nil && !p.mode3D {
					p.curActors[dr.target] = vec2{x: o.X, y: o.Y}
				}
				if bo := p.builtObjects[dr.target]; bo != nil {
					bo.Sync()
				}
				if p.mode3D {
					if ch := animNodeChannel(dr.property); ch != 0 {
						p.writeAnimNode3D(dr.target, ch)
					}
				}
			}
		}
	}
}

func (p *TimelinePlayer) evalDriverExpr(dr *driverTrackRuntime, tSec, localSec float64) (float64, error) {
	selfVal, _ := readDriverChannel(p.docObjects[dr.target], dr.property)
	env := &expr.Env{
		Funcs: p.driverFuncs,
		Vars: func(name string) (expr.Value, bool) {
			switch name {
			case "t":
				return expr.Number(tSec), true
			case "local":
				return expr.Number(localSec), true
			case "self":
				return expr.Number(selfVal), true
			case "pi":
				return expr.Number(math.Pi), true
			}
			ref, ok := dr.bindings[name]
			if !ok {
				return expr.Value{}, false
			}
			v, ok := readDriverChannel(p.docObjects[ref.object], ref.property)
			if !ok {
				return expr.Value{}, false
			}
			return expr.Number(v), true
		},
	}
	val, err := dr.compiled.Number(env)
	if err != nil {
		return 0, err
	}
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, fmt.Errorf("expr produced non-finite result %v", val)
	}
	return val, nil
}

func (p *TimelinePlayer) reportDriverError(dr *driverTrackRuntime, err error) {
	if dr.errorReported {
		return
	}
	dr.errorReported = true
	if p.target.OnError != nil {
		p.target.OnError(fmt.Errorf("cutscene: track %d (%s): %w", dr.trackIdx, dr.label, err))
	}
}
