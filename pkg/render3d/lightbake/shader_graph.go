package lightbake

import (
	"fmt"
	"image"
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func ownerObjectDoc(n *scene3d.Node) *sceneformat.ObjectDoc {
	for ; n != nil; n = n.Parent() {
		if o, ok := n.UserData.(*sceneformat.ObjectDoc); ok {
			return o
		}
	}
	return nil
}

// buildShaderGraphMaterial populates mat's CPU ShaderGraphEvaluator and material flags from p.Material.ShaderGraph, applying material-level parameter overrides (including KTX2 texture decoding) and any live per-object ObjectDoc.ShaderParams overrides.
func buildShaderGraphMaterial(p *scenemodel.Part, d *scenemodel.Drawable, built *scenemodel.Built, ktx2Cache map[*scenemodel.Texture]image.Image, mat *Material) error {
	ns := p.Material.ShaderGraph
	if ns == nil || ns.Graph == nil {
		return nil
	}
	eval, err := render3d.NewShaderGraphEvaluator(ns.Graph)
	if err != nil {
		return fmt.Errorf("shaderGraph %q: %w", ns.Path, err)
	}
	for _, sp := range ns.Params {
		switch sp.Type {
		case render3d.SocketFloat:
			if err := eval.SetFloat(sp.Name, sp.Float); err != nil {
				return fmt.Errorf("shaderGraph %q param %q: %w", ns.Path, sp.Name, err)
			}
		case render3d.SocketVec2:
			if err := eval.SetVec2(sp.Name, sp.Vec2); err != nil {
				return fmt.Errorf("shaderGraph %q param %q: %w", ns.Path, sp.Name, err)
			}
		case render3d.SocketVec3:
			if err := eval.SetVec3(sp.Name, sp.Vec3); err != nil {
				return fmt.Errorf("shaderGraph %q param %q: %w", ns.Path, sp.Name, err)
			}
		case render3d.SocketVec4:
			if err := eval.SetVec4(sp.Name, sp.Vec4); err != nil {
				return fmt.Errorf("shaderGraph %q param %q: %w", ns.Path, sp.Name, err)
			}
		case render3d.SocketColor:
			if err := eval.SetColor(sp.Name, sp.Color); err != nil {
				return fmt.Errorf("shaderGraph %q param %q: %w", ns.Path, sp.Name, err)
			}
		case render3d.SocketBool:
			if err := eval.SetBool(sp.Name, sp.Bool); err != nil {
				return fmt.Errorf("shaderGraph %q param %q: %w", ns.Path, sp.Name, err)
			}
		case render3d.SocketTexture2D:
			if sp.Texture == nil {
				continue
			}
			img := sp.Texture.Image
			if img == nil && sp.Texture.KTX2 != nil {
				if cached, ok := ktx2Cache[sp.Texture]; ok {
					img = cached
				} else {
					dec, err := ktx2.DecodeRGBA(sp.Texture.KTX2.Bytes, 0)
					if err != nil {
						return fmt.Errorf("shaderGraph %q texture %q: decode KTX2: %w", ns.Path, sp.Name, err)
					}
					ktx2Cache[sp.Texture] = dec
					img = dec
				}
			}
			samp := sp.Texture.Sampler
			if err := eval.SetTexture(sp.Name, &render3d.ShaderGraphEvalTexture{
				Image:   img,
				SRGB:    sp.SRGB,
				Sampler: &samp,
			}); err != nil {
				return fmt.Errorf("shaderGraph %q texture %q: %w", ns.Path, sp.Name, err)
			}
		}
	}
	if doc := ownerObjectDoc(d.Node); doc != nil && !doc.ShaderParams.IsEmpty() {
		if err := applyShaderParamsDocToEval(eval, ns.Graph, doc.ShaderParams); err != nil {
			return fmt.Errorf("shaderGraph %q: %w", ns.Path, err)
		}
	}

	mat.ShaderGraph = eval
	if built != nil {
		mat.ShaderGraphTime = float32(built.Time().Seconds())
	}
	mat.ObjectRandom = render3d.ShaderGraphObjectRandom(d.Object)
	mat.DoubleSided = eval.DoubleSided()
	mat.Unlit = eval.OutputMode() == render3d.ShaderOutputUnlit
	mat.AlphaMode = eval.AlphaMode()
	mat.AlphaCutoff = eval.AlphaCutoff()
	return nil
}

func applyShaderParamsDocToEval(eval *render3d.ShaderGraphEvaluator, graph *render3d.ShaderGraph, sp *sceneformat.ShaderParamsDoc) error {
	if sp == nil || graph == nil {
		return nil
	}
	declared := make(map[string]struct{}, len(graph.Params))
	for _, dp := range graph.Params {
		declared[dp.Name] = struct{}{}
	}
	for _, name := range slices.Sorted(maps.Keys(sp.Float)) {
		if _, ok := declared[name]; !ok {
			continue
		}
		if err := eval.SetFloat(name, sp.Float[name]); err != nil {
			return fmt.Errorf("shaderParams.float.%s: %w", name, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(sp.Vec2)) {
		if _, ok := declared[name]; !ok {
			continue
		}
		v := sp.Vec2[name]
		if err := eval.SetVec2(name, math3d.Vec2{X: v[0], Y: v[1]}); err != nil {
			return fmt.Errorf("shaderParams.vec2.%s: %w", name, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(sp.Vec3)) {
		if _, ok := declared[name]; !ok {
			continue
		}
		v := sp.Vec3[name]
		if err := eval.SetVec3(name, math3d.Vec3{X: v[0], Y: v[1], Z: v[2]}); err != nil {
			return fmt.Errorf("shaderParams.vec3.%s: %w", name, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(sp.Vec4)) {
		if _, ok := declared[name]; !ok {
			continue
		}
		v := sp.Vec4[name]
		if err := eval.SetVec4(name, math3d.Vec4{X: v[0], Y: v[1], Z: v[2], W: v[3]}); err != nil {
			return fmt.Errorf("shaderParams.vec4.%s: %w", name, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(sp.Color)) {
		if _, ok := declared[name]; !ok {
			continue
		}
		c, err := csscolor.Parse(sp.Color[name])
		if err != nil {
			return fmt.Errorf("shaderParams.color.%s: %w", name, err)
		}
		if err := eval.SetColor(name, c); err != nil {
			return fmt.Errorf("shaderParams.color.%s: %w", name, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(sp.Bool)) {
		if _, ok := declared[name]; !ok {
			continue
		}
		if err := eval.SetBool(name, sp.Bool[name]); err != nil {
			return fmt.Errorf("shaderParams.bool.%s: %w", name, err)
		}
	}
	return nil
}

func (rt *rayTracer) hasShaderGraph() bool {
	for i := range rt.materials {
		if rt.materials[i].ShaderGraph != nil {
			return true
		}
	}
	return false
}

func evalShaderGraphAtBary(cm *cameraMaps, td *cameraTriData, tri *bvhTriangle, ray Ray, u, v float32, worldPos, worldNormal math3d.Vec3, camPos math3d.Vec3, viewMat math3d.Mat4, hasViewMat bool) render3d.ShaderGraphEvalResult {
	w := 1 - u - v
	backFace := tri.faceNormal.Dot(ray.Dir) > 0
	unflippedNormal := worldNormal
	if cm.shaderGraph.DoubleSided() && backFace {
		unflippedNormal = worldNormal.Scale(-1)
	}
	var objPos math3d.Vec3
	if tri.origIdx < len(td.locals) {
		lc := &td.locals[tri.origIdx]
		objPos = lc[0].pos.Scale(w).Add(lc[1].pos.Scale(u)).Add(lc[2].pos.Scale(v))
	}
	var vcolor math3d.Vec4
	hasVColor := false
	if cm.vertexColors && tri.origIdx < len(td.colors) {
		vcolor = cm.vertexColor(td, tri.origIdx, w, u, v)
		hasVColor = true
	}
	var attrFn func(name string) math3d.Vec4
	if len(cm.sgAttrIdx) > 0 && tri.origIdx < len(td.sgAttrs) && len(td.sgAttrs[tri.origIdx]) > 0 {
		attrs := td.sgAttrs[tri.origIdx]
		attrFn = func(name string) math3d.Vec4 {
			idx, ok := cm.sgAttrIdx[name]
			if !ok || idx >= len(attrs) {
				return math3d.Vec4{W: 1}
			}
			c := attrs[idx]
			return math3d.Vec4{
				X: c[0].X*w + c[1].X*u + c[2].X*v,
				Y: c[0].Y*w + c[1].Y*u + c[2].Y*v,
				Z: c[0].Z*w + c[1].Z*u + c[2].Z*v,
				W: c[0].W*w + c[1].W*u + c[2].W*v,
			}
		}
	}
	uv0 := math3d.Vec2{
		X: tri.uv0.X*w + tri.uv1.X*u + tri.uv2.X*v,
		Y: tri.uv0.Y*w + tri.uv1.Y*u + tri.uv2.Y*v,
	}
	ctx := render3d.ShaderGraphEvalContext{
		Time:           cm.sgTime,
		WorldPos:       worldPos,
		ObjectPos:      objPos,
		ObjectBounds:   cm.sgBounds,
		ObjectRandom:   cm.sgRandom,
		WorldNormal:    unflippedNormal,
		UV:             uv0,
		VertexColor:    vcolor,
		HasVertexColor: hasVColor,
		CameraPos:      camPos,
		ViewDir:        ray.Dir.Scale(-1),
		ViewMatrix:     viewMat,
		HasViewMatrix:  hasViewMat,
		FrontFacing:    !backFace,
		VertexAttr:     attrFn,
	}
	return cm.shaderGraph.Evaluate(&ctx)
}

func (rt *rayTracer) evalShaderGraph(hit *Hit, tri *bvhTriangle, r Ray) render3d.ShaderGraphEvalResult {
	cm := rt.mapsFor(hit.MatIdx)
	if cm == nil || cm.shaderGraph == nil {
		return render3d.ShaderGraphEvalResult{}
	}
	return evalShaderGraphAtBary(cm, &rt.triData, tri, r, hit.U, hit.V, hit.Pos, hit.Normal, rt.cameraPos, rt.viewMatrix, rt.hasViewMatrix)
}
