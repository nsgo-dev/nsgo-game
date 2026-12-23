package scenemodel

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

// partShaderInstance is a part's per-object parameter values for one custom material variant it draws with.
type partShaderInstance struct {
	cm   *render3d.CustomMaterial
	inst *render3d.CustomMaterialInstance
}

// shaderParamKinds is a set of parameter kinds, one bit per kind.
type shaderParamKinds uint32

// shaderParamKindBool is the kind of a shaderParams.bool value, which only shader graph materials declare; it is kept apart from render3d.ParamBool so a custom shader's bool parameter is not overridden per object.
const shaderParamKindBool render3d.ShaderParamKind = 30

// shaderParamKindName names kind in error messages.
func shaderParamKindName(kind render3d.ShaderParamKind) string {
	if kind == shaderParamKindBool {
		return "bool"
	}
	return kind.String()
}

func (k shaderParamKinds) has(kind render3d.ShaderParamKind) bool { return k&(1<<kind) != 0 }

// writeFrameUniform writes the frame block custom shader materials read: frame.time is the time Built.SeekTime last set on the Built the renderer was created with, frame.delta its change since the previous prepared frame and frame.frame how many frames were prepared before this one.
func (r *Renderer) writeFrameUniform() {
	var t time.Duration
	if r.built != nil {
		t = r.built.seekTime
	}
	var delta time.Duration
	if r.frameStarted {
		delta = t - r.frameTime
	}
	r.frame.Write(render3d.FrameUniform{Time: float32(t.Seconds()), Delta: float32(delta.Seconds()), Frame: r.frameCount})
	r.frameTime, r.frameStarted = t, true
	r.frameCount++
}

// ownerObjectDoc returns the ObjectDoc of the object that owns node n: the nearest node at or above n whose UserData is a *sceneformat.ObjectDoc, as objectColor finds it, so the nodes made for a model's nodes and a grid map's tiles belong to their object. It returns nil when there is none.
func ownerObjectDoc(n *scene3d.Node) *sceneformat.ObjectDoc {
	for ; n != nil; n = n.Parent() {
		if o, ok := n.UserData.(*sceneformat.ObjectDoc); ok {
			return o
		}
	}
	return nil
}

// syncPartShaderParams makes pr draw its custom material variant cm with its object's own shader parameter values (ObjectDoc.ShaderParams, read live): it creates pr's instance of cm on first use, resets it to the material's values, applies the object's and uploads them. A part whose object sets none, or whose material declares no uniform parameter, draws with cm itself. cm may be nil when the variant does not exist yet.
func (r *Renderer) syncPartShaderParams(pr *partRecord, cm *render3d.CustomMaterial) error {
	var sp *sceneformat.ShaderParamsDoc
	if doc := ownerObjectDoc(pr.drawable.Node); doc != nil {
		sp = doc.ShaderParams
	}
	pr.shaderParams = !sp.IsEmpty() && cm != nil && cm.UniformSize() > 0
	if !pr.shaderParams {
		return nil
	}
	inst := pr.shaderInstanceFor(cm)
	if inst == nil {
		// Drop this variant's stale instance and any whose material variant was closed since (a reloaded or released material), so a part does not accumulate dead instances.
		pr.shaderInsts = slices.DeleteFunc(pr.shaderInsts, func(e partShaderInstance) bool {
			if e.cm != cm && e.inst.Valid() {
				return false
			}
			r.releaseShaderInstance(e.inst)
			return true
		})
		var err error
		if inst, err = cm.NewInstance(nil, r.dev); err != nil {
			return err
		}
		pr.shaderInsts = append(pr.shaderInsts, partShaderInstance{cm: cm, inst: inst})
		r.residentBufferBytes += inst.ByteSize()
	}
	inst.Reset()
	applyShaderParamsDoc(inst, sp)
	return inst.Sync(r.dev)
}

// shaderInstanceFor returns pr's valid instance of cm, or nil.
func (pr *partRecord) shaderInstanceFor(cm *render3d.CustomMaterial) *render3d.CustomMaterialInstance {
	for _, e := range pr.shaderInsts {
		if e.cm == cm && e.inst.Valid() {
			return e.inst
		}
	}
	return nil
}

// closePartShaderInstances closes every per-object parameter instance pr holds.
func (r *Renderer) closePartShaderInstances(pr *partRecord) {
	for _, e := range pr.shaderInsts {
		r.releaseShaderInstance(e.inst)
	}
	pr.shaderInsts, pr.shaderParams = nil, false
}

// releaseShaderInstance closes inst and removes its buffer from the resident byte count.
func (r *Renderer) releaseShaderInstance(inst *render3d.CustomMaterialInstance) {
	size := inst.ByteSize()
	_ = inst.Close()
	if r.residentBufferBytes >= size {
		r.residentBufferBytes -= size
	} else {
		r.residentBufferBytes = 0
	}
}

// applyShaderParamsDoc sets every value of sp that inst's material declares with the same kind. A name the material does not declare, or declares with another kind, is skipped: it belongs to another material the object draws, or was written to the document directly with a mistake that Build and Built.SetShaderParam would have refused.
func applyShaderParamsDoc(inst *render3d.CustomMaterialInstance, sp *sceneformat.ShaderParamsDoc) {
	for name, v := range sp.Float {
		_ = inst.SetFloat(name, v)
	}
	for name, v := range sp.Vec2 {
		_ = inst.SetVec2(name, math3d.Vec2{X: v[0], Y: v[1]})
	}
	for name, v := range sp.Vec3 {
		_ = inst.SetVec3(name, math3d.Vec3{X: v[0], Y: v[1], Z: v[2]})
	}
	for name, v := range sp.Vec4 {
		_ = inst.SetVec4(name, math3d.Vec4{X: v[0], Y: v[1], Z: v[2], W: v[3]})
	}
	for name, s := range sp.Color {
		if c, err := csscolor.Parse(s); err == nil {
			_ = inst.SetColor(name, c)
		}
	}
}

// addShaderParamKinds adds the uniform parameters that the custom shader and shader graph materials of ds's parts declare to kinds, keyed by name.
func addShaderParamKinds(kinds map[string]shaderParamKinds, ds []*Drawable) {
	for _, d := range ds {
		for pi := range d.Parts {
			if cs := d.Parts[pi].Material.Shader; cs != nil {
				for _, p := range cs.Params {
					if p.Kind.IsUniform() {
						kinds[p.Name] |= 1 << p.Kind
					}
				}
			}
			if ns := d.Parts[pi].Material.ShaderGraph; ns != nil && ns.Graph != nil {
				for _, p := range ns.Graph.Params {
					switch p.Type {
					case render3d.SocketFloat:
						kinds[p.Name] |= 1 << render3d.ParamFloat
					case render3d.SocketVec2:
						kinds[p.Name] |= 1 << render3d.ParamVec2
					case render3d.SocketVec3:
						kinds[p.Name] |= 1 << render3d.ParamVec3
					case render3d.SocketVec4:
						kinds[p.Name] |= 1 << render3d.ParamVec4
					case render3d.SocketColor:
						kinds[p.Name] |= (1 << render3d.ParamColor) | (1 << render3d.ParamVec4)
					case render3d.SocketBool:
						kinds[p.Name] |= 1 << shaderParamKindBool
					}
				}
			}
		}
	}
}

// shaderParamEntry names one value of a ShaderParamsDoc: its kind, the YAML key of that kind and the parameter name.
type shaderParamEntry struct {
	kind render3d.ShaderParamKind
	key  string
	name string
}

// shaderParamEntries lists sp's values in a deterministic order: float, vec2, vec3, vec4 then color, sorted by name within each.
func shaderParamEntries(sp *sceneformat.ShaderParamsDoc) []shaderParamEntry {
	var out []shaderParamEntry
	add := func(kind render3d.ShaderParamKind, key string, names []string) {
		for _, name := range names {
			out = append(out, shaderParamEntry{kind: kind, key: key, name: name})
		}
	}
	add(render3d.ParamFloat, "float", slices.Sorted(maps.Keys(sp.Float)))
	add(render3d.ParamVec2, "vec2", slices.Sorted(maps.Keys(sp.Vec2)))
	add(render3d.ParamVec3, "vec3", slices.Sorted(maps.Keys(sp.Vec3)))
	add(render3d.ParamVec4, "vec4", slices.Sorted(maps.Keys(sp.Vec4)))
	add(render3d.ParamColor, "color", slices.Sorted(maps.Keys(sp.Color)))
	add(shaderParamKindBool, "bool", slices.Sorted(maps.Keys(sp.Bool)))
	return out
}

// validateObjectShaderParams reports the first value of o.ShaderParams that no custom shader material of ds, the drawables o's build made, declares with that kind.
func validateObjectShaderParams(o *sceneformat.ObjectDoc, ds []*Drawable) error {
	if o.ShaderParams.IsEmpty() {
		return nil
	}
	kinds := make(map[string]shaderParamKinds)
	addShaderParamKinds(kinds, ds)
	for _, e := range shaderParamEntries(o.ShaderParams) {
		if !kinds[e.name].has(e.kind) {
			return &objectFieldError{field: "shaderParams", path: []string{e.key, e.name}, err: fmt.Errorf("shaderParams.%s.%s: no custom shader material of object %q declares a %s parameter %q", e.key, e.name, o.ID, shaderParamKindName(e.kind), e.name)}
		}
	}
	return nil
}

// ErrUnknownShaderParam is wrapped by the error Built.SetShaderParam returns when no custom shader material of the object declares the parameter with the kind of the value.
var ErrUnknownShaderParam = errors.New("scenemodel: unknown shader parameter")

// SetShaderParam sets the object's own value of the uniform parameter name that the custom shader materials of its parts declare, as ObjectDoc.ShaderParams does in the scene file: the next Renderer.Prepare draws the object's parts whose material declares name with v, while other objects that share the material keep their values. It writes the object's ObjectDoc, which Renderer reads on every Prepare.
//
// v is a float32 or float64 for a float parameter, a math3d.Vec2 or [2]float32 for vec2, a math3d.Vec3 or [3]float32 for vec3, a math3d.Vec4 or [4]float32 for vec4, and a core.Color or CSS color string (core.ParseColor) for color. A nil v removes the object's value, so its parts draw with their materials' value again. It returns an error, changing nothing, when object is not in the scene, v has another type or is not finite, or no custom shader material of the object's parts declares name with v's kind (wrapping ErrUnknownShaderParam).
func (b *Built) SetShaderParam(object, name string, v any) error {
	if b == nil {
		return errors.New("scenemodel: SetShaderParam on a nil Built")
	}
	doc := ownerObjectDoc(b.Objects[object])
	if doc == nil || doc.ID != object {
		return fmt.Errorf("scenemodel: SetShaderParam: no object %q in the scene", object)
	}
	if v == nil {
		doc.ShaderParams.Delete(name)
		if doc.ShaderParams.IsEmpty() {
			doc.ShaderParams = nil
		}
		return nil
	}
	finite := func(fs ...float32) error {
		for _, f := range fs {
			if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
				return fmt.Errorf("scenemodel: SetShaderParam: object %q parameter %q value %v must be finite", object, name, v)
			}
		}
		return nil
	}
	var (
		kind render3d.ShaderParamKind
		set  func(sp *sceneformat.ShaderParamsDoc)
		err  error
	)
	switch x := v.(type) {
	case float32:
		kind, err = render3d.ParamFloat, finite(x)
		set = func(sp *sceneformat.ShaderParamsDoc) { sp.Float = setShaderParam(sp.Float, name, x) }
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Abs(x) > math.MaxFloat32 {
			return fmt.Errorf("scenemodel: SetShaderParam: object %q parameter %q value %v must be a finite float32", object, name, x)
		}
		f := float32(x)
		kind = render3d.ParamFloat
		set = func(sp *sceneformat.ShaderParamsDoc) { sp.Float = setShaderParam(sp.Float, name, f) }
	case math3d.Vec2:
		return b.SetShaderParam(object, name, [2]float32{x.X, x.Y})
	case [2]float32:
		kind, err = render3d.ParamVec2, finite(x[:]...)
		set = func(sp *sceneformat.ShaderParamsDoc) { sp.Vec2 = setShaderParam(sp.Vec2, name, x) }
	case math3d.Vec3:
		return b.SetShaderParam(object, name, [3]float32{x.X, x.Y, x.Z})
	case [3]float32:
		kind, err = render3d.ParamVec3, finite(x[:]...)
		set = func(sp *sceneformat.ShaderParamsDoc) { sp.Vec3 = setShaderParam(sp.Vec3, name, x) }
	case math3d.Vec4:
		return b.SetShaderParam(object, name, [4]float32{x.X, x.Y, x.Z, x.W})
	case [4]float32:
		kind, err = render3d.ParamVec4, finite(x[:]...)
		set = func(sp *sceneformat.ShaderParamsDoc) { sp.Vec4 = setShaderParam(sp.Vec4, name, x) }
	case core.Color:
		if x.IsDeferred() {
			return fmt.Errorf("scenemodel: SetShaderParam: object %q parameter %q: color is not a concrete color: currentColor has no value in game data", object, name)
		}
		return b.SetShaderParam(object, name, fmt.Sprintf("#%08x", uint32(x)))
	case string:
		if _, perr := csscolor.Parse(x); perr != nil {
			return fmt.Errorf("scenemodel: SetShaderParam: object %q parameter %q color %q: %w", object, name, x, perr)
		}
		kind = render3d.ParamColor
		set = func(sp *sceneformat.ShaderParamsDoc) { sp.Color = setShaderParam(sp.Color, name, x) }
	case bool:
		kind = shaderParamKindBool
		set = func(sp *sceneformat.ShaderParamsDoc) { sp.Bool = setShaderParam(sp.Bool, name, x) }
	default:
		return fmt.Errorf("scenemodel: SetShaderParam: object %q parameter %q: unsupported value type %T", object, name, v)
	}
	if err != nil {
		return err
	}
	if !b.objectShaderParamKinds(doc)[name].has(kind) {
		return fmt.Errorf("%w: no custom shader material of object %q declares a %s parameter %q", ErrUnknownShaderParam, object, shaderParamKindName(kind), name)
	}
	if doc.ShaderParams == nil {
		doc.ShaderParams = &sceneformat.ShaderParamsDoc{}
	}
	doc.ShaderParams.Delete(name)
	set(doc.ShaderParams)
	return nil
}

// setShaderParam returns m with name set to v, allocating m when it is nil.
func setShaderParam[V any](m map[string]V, name string, v V) map[string]V {
	if m == nil {
		m = make(map[string]V, 1)
	}
	m[name] = v
	return m
}

// objectShaderParamKinds returns the uniform parameters that the custom shader materials of the parts owned by doc declare, indexing every object's on first use.
func (b *Built) objectShaderParamKinds(doc *sceneformat.ObjectDoc) map[string]shaderParamKinds {
	if b.shaderParamKinds == nil {
		b.shaderParamKinds = make(map[*sceneformat.ObjectDoc]map[string]shaderParamKinds)
		for _, d := range b.Drawables {
			owner := ownerObjectDoc(d.Node)
			if owner == nil {
				continue
			}
			kinds := b.shaderParamKinds[owner]
			if kinds == nil {
				kinds = make(map[string]shaderParamKinds)
				b.shaderParamKinds[owner] = kinds
			}
			addShaderParamKinds(kinds, []*Drawable{d})
		}
	}
	return b.shaderParamKinds[doc]
}
