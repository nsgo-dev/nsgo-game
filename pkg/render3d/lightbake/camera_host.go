package lightbake

import (
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// CameraHostProgress is how far a render is that traces on the CPU; see [CameraRenderOptions].OnHost.
type CameraHostProgress struct {
	// Done is the share of the pixels that are traced: 0 before the first ray, 1 after the last.
	Done float64
	// Fallback says why the device the options name does not trace the scene, and is empty when they name none.
	Fallback CameraFallback
}

// CameraFallback is why a render given a ray-query device does not trace whole paths on it.
type CameraFallback struct {
	// Reason is the text of [CameraImage].FallbackReason.
	Reason string
	// Feature is what the device's shader lacks or what went wrong there: Reason without the number of a material or light, which counts the meshes and lights of the prepared scene.
	Feature string
	// Object is the ID of the first scene object whose part, light or mask needs Feature, and empty when the options or the scene as a whole do, or when that object has no ID.
	Object string
	// Node is the name of the node that draws the part of Object, when it has one: of a model object, the glTF node. It is empty for a light, a label, a sprite, a fur and a terrain.
	Node string
}

// hostProgressEvery is how often OnHost hears of a render that goes on.
const hostProgressEvery = time.Second

// hostProgress reports to OnHost for the workers of a render. A nil one reports nothing.
type hostProgress struct {
	mu     sync.Mutex
	hears  func(CameraHostProgress)
	why    CameraFallback
	done   int
	pixels int
	last   time.Time
}

// newHostProgress reports the start of a render of so many pixels.
func newHostProgress(hears func(CameraHostProgress), why CameraFallback, pixels int) *hostProgress {
	if hears == nil {
		return nil
	}
	hears(CameraHostProgress{Fallback: why})
	return &hostProgress{hears: hears, why: why, pixels: pixels, last: time.Now()}
}

// add counts pixels that are done.
func (p *hostProgress) add(pixels int) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.done += pixels
	if now := time.Now(); p.done == p.pixels || now.Sub(p.last) >= hostProgressEvery {
		p.last = now
		p.hears(CameraHostProgress{Done: float64(p.done) / float64(p.pixels), Fallback: p.why})
	}
}

// rayQueryCameraFallback returns why RenderCamera cannot trace whole paths on a ray-query device, or a zero value when it can.
func (rt *rayTracer) rayQueryCameraFallback(opts CameraRenderOptions, lens *cameraLens) CameraFallback {
	whole := func(feature string) CameraFallback { return CameraFallback{Reason: feature, Feature: feature} }
	// at names mesh i, if there is one. A tracer made without a scene has no names.
	at := func(i int, f CameraFallback) CameraFallback {
		if rt.scene != nil && i >= 0 && i < len(rt.scene.Meshes) {
			m := &rt.scene.Meshes[i]
			f.Object = m.Object
			if d, ok := m.source.owner.(*scenemodel.Drawable); ok && d.Node != nil {
				f.Node = d.Node.Name
			}
		}
		return f
	}
	// of names the first mesh that has feature.
	of := func(feature string, has func(m *StaticMesh) bool) CameraFallback {
		if rt.scene == nil {
			return whole(feature)
		}
		return at(slices.IndexFunc(rt.scene.Meshes, func(m StaticMesh) bool { return has(&m) }), whole(feature))
	}
	switch {
	case rt == nil || len(rt.tris) == 0:
		return whole("no geometry")
	case opts.Passes&^PassDenoise != 0 || len(opts.lightGroups()) > 0:
		return whole("camera passes or light groups")
	case rt.guide != nil:
		return whole("path guiding")
	case rt.fog != nil:
		return whole("fog")
	case rt.media != nil:
		return whole("volumes")
	case rt.motion != nil:
		return whole("motion blur")
	case opts.Panorama.Kind != PanoramaNone || (lens != nil && lens.panorama != nil):
		return whole("panorama")
	case rt.pixelFilter != nil:
		return whole("non-box pixel filter")
	case opts.TransparentBounces > 0 && rt.bvh.alpha != nil:
		return whole("transparent bounce limit")
	case rt.causticMap != nil:
		return whole("caustics")
	case rt.transmissiveShadows && rt.hasTransmissive:
		return of("transmissive shadows", func(m *StaticMesh) bool { return m.Material.Transmission > 0 && !m.Material.Unlit })
	case rt.hasRandomWalkSubsurface:
		return of("random-walk subsurface", func(m *StaticMesh) bool { return materialHasRandomWalkSubsurface(&m.Material) })
	case rt.vis != nil && (rt.vis.film || rt.vis.with != nil):
		return of("holdout or shadow catcher", func(m *StaticMesh) bool { return m.rays.Holdout || m.rays.ShadowCatcher })
	case rt.paths != nil && (rt.paths.limited || rt.paths.noReflective || rt.paths.noRefractive):
		return whole("bounce limits by kind or caustic switches")
	case rt.links != nil:
		return at(rt.links.leftOut(), whole("light linking"))
	case rt.bvh.curves != nil:
		return whole("hair curves")
	}
	for i, sc := range rt.spotCookies {
		if sc != nil && sc.point {
			f := CameraFallback{Feature: "point projector cookie", Object: rt.lights[i].object}
			f.Reason = fmt.Sprintf("light %d: %s", i, f.Feature)
			return f
		}
	}
	// material names the mesh of material i, which each mesh has one of. text is the feature as FallbackReason puts it.
	material := func(i int, text, feature string) CameraFallback {
		return at(i, CameraFallback{Reason: fmt.Sprintf("material %d: %s", i, text), Feature: feature})
	}
	for i := range rt.materials {
		m := &rt.materials[i]
		cm := rt.mapsFor(i)
		const drawnOver = "effect blend, overlay or strand"
		switch {
		case m.strand:
			return material(i, drawnOver, "fur")
		case m.overlay:
			return material(i, drawnOver, "label or sprite")
		case m.isEffect():
			return material(i, drawnOver, "effect blend")
		case m.ShaderGraph != nil:
			return material(i, "shader graph", "shader graph")
		case m.Dispersion != 0 && m.Transmission > 0:
			return material(i, "dispersion", "dispersion")
		case m.BevelRadius > 0:
			return material(i, "bevel or material AO", "bevel")
		case m.occludesBase():
			return material(i, "bevel or material AO", "material AO")
		case cm != nil && cm.terrain != nil:
			return material(i, "terrain or decals", "terrain")
		case cm != nil && len(cm.decals) > 0:
			return material(i, "terrain or decals", "decals")
		}
	}
	if rt.vis != nil {
		for i := range rt.tris {
			t := &rt.tris[i]
			if m := &rt.materials[t.matIdx]; t.hidden&scenemodel.RayPaths != 0 && m.Emissive != (math3d.Vec3{}) && !m.Unlit {
				const hidden = "emissive and hidden from some rays"
				return material(t.matIdx, hidden, hidden)
			}
		}
	}
	return CameraFallback{}
}

// leftOut returns the index of the first mesh that some light's mask leaves out, or -1 when only furs are.
func (k *lightLinks) leftOut() int {
	for i := range k.layers {
		for j := range k.lights {
			if l := &k.lights[j]; l.lit&k.layers[i] == 0 || l.blockers != 0 && l.blockers&k.shadowLayers[i] == 0 {
				return i
			}
		}
	}
	return -1
}
