package sceneformat

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"maps"
	"math"
	"slices"
)

// LightmapSceneHash returns a deterministic SHA-256 digest ("sha256:<64 hex>") of every field
// in doc that affects baked lightmaps and baked light probe grids: environment sky/ambient/IBL,
// static lightmapped geometry (and parent transforms/visibility), 3D lights, and light probe grids
// (excluding LightProbeGridDoc.Data so writing baked outputs does not self-invalidate the hash).
//
// Pass a resolved scene (from Resolve) when the scene inherits or instances other scenes so
// changes in inherited or instanced geometry and lights are reflected in the hash.
func LightmapSceneHash(doc *SceneDoc) string {
	h := sha256.New()
	writeTag(h, "nsgo-lightmap-scene-hash-v1")
	if doc == nil {
		return "sha256:" + hex.EncodeToString(h.Sum(nil))
	}
	hashEnvironment(h, doc.Environment)
	for li := range doc.Layers {
		l := &doc.Layers[li]
		if l.Visible != nil && !*l.Visible {
			continue
		}
		writeTag(h, "layer")
		writeString(h, l.Name)
		hashObjectsForLightmap(h, l.Objects)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func hashEnvironment(h hash.Hash, env *EnvironmentDoc) {
	if env == nil {
		writeTag(h, "env:nil")
		return
	}
	writeTag(h, "env")
	writeString(h, env.EffectiveAmbientColor())
	writeFloat32(h, env.EffectiveAmbientIntensity())
	writeFloat32(h, env.EffectiveIBLIntensity())
	if env.Sky != nil {
		s := env.Sky
		writeTag(h, "sky")
		writeString(h, string(s.Kind))
		writeString(h, s.EffectiveColor())
		writeString(h, s.EffectiveZenith())
		writeString(h, s.EffectiveHorizon())
		writeString(h, s.EffectiveGround())
		writeString(h, s.HDR)
		writeString(h, s.Top)
		writeFloat32(h, s.HorizonCurve)
		writeFloat32(h, s.Rotation[0])
		writeFloat32(h, s.Rotation[1])
		writeFloat32(h, s.Rotation[2])
		writeFloat32(h, s.SunDiskScale)
		if a := s.Atmosphere; a != nil {
			writeTag(h, "atmosphere")
			for _, v := range []*float32{a.PlanetRadius, a.AtmosphereHeight, a.ObserverAltitude, a.RayleighScaleHeight, a.MieScattering, a.MieScaleHeight, a.MieG} {
				writeBool(h, v != nil)
				if v != nil {
					writeFloat32(h, *v)
				}
			}
			for _, v := range []*[3]float32{a.RayleighScattering, a.OzoneAbsorption} {
				writeBool(h, v != nil)
				if v != nil {
					writeFloat32(h, v[0])
					writeFloat32(h, v[1])
					writeFloat32(h, v[2])
				}
			}
		}
	} else {
		writeTag(h, "sky:nil")
	}
	if env.Hemisphere != nil {
		hm := env.Hemisphere
		writeTag(h, "hemisphere")
		writeString(h, hm.EffectiveSkyColor())
		writeString(h, hm.EffectiveGroundColor())
		writeFloat32(h, hm.EffectiveIntensity())
		up := hm.EffectiveUp()
		writeFloat32(h, up[0])
		writeFloat32(h, up[1])
		writeFloat32(h, up[2])
		if hm.SkyColorLinear != nil {
			writeTag(h, "skyColorLinear")
			writeFloat32(h, hm.SkyColorLinear[0])
			writeFloat32(h, hm.SkyColorLinear[1])
			writeFloat32(h, hm.SkyColorLinear[2])
		}
		if hm.GroundColorLinear != nil {
			writeTag(h, "groundColorLinear")
			writeFloat32(h, hm.GroundColorLinear[0])
			writeFloat32(h, hm.GroundColorLinear[1])
			writeFloat32(h, hm.GroundColorLinear[2])
		}
	}
}

// subtreeAffectsLightmap reports whether o or any descendant contributes static geometry, a 3D light, or a light probe grid.
func subtreeAffectsLightmap(o *ObjectDoc) bool {
	if o == nil {
		return false
	}
	if (o.Lightmap != nil && o.Lightmap.Static) || o.Light != nil || o.LightProbeGrid != nil {
		return true
	}
	for i := range o.Children {
		if subtreeAffectsLightmap(&o.Children[i]) {
			return true
		}
	}
	return false
}

func hashObjectsForLightmap(h hash.Hash, objs []ObjectDoc) {
	for i := range objs {
		o := &objs[i]
		if !subtreeAffectsLightmap(o) {
			continue
		}
		writeTag(h, "obj")
		writeString(h, o.ID)
		x, y, z, rx, ry, rz, sx, sy, sz := o.clampedTransform3D()
		writeFloat32(h, x)
		writeFloat32(h, y)
		writeFloat32(h, z)
		writeFloat32(h, clampLimit(o.Limits, "rotation", o.Rotation))
		writeFloat32(h, rx)
		writeFloat32(h, ry)
		writeFloat32(h, rz)
		writeFloat32(h, sx)
		writeFloat32(h, sy)
		writeFloat32(h, sz)
		if o.Lightmap != nil && o.Lightmap.Static {
			writeTag(h, "static")
			writeFloat32(h, o.Lightmap.EffectiveTexelScale())
			writeString(h, o.Mesh)
			writeString(h, o.Model)
			writeString(h, o.ModelNode)
			writeString(h, o.ModelMesh)
			// Only objects that set morph weights hash them, so the digest of every other scene stays as it was.
			if len(o.MorphWeights) > 0 {
				writeTag(h, "morph")
				for _, key := range slices.Sorted(maps.Keys(o.MorphWeights)) {
					writeString(h, key)
					writeFloat32(h, o.MorphWeights[key])
				}
			}
			if len(o.NodeMasks) > 0 {
				writeTag(h, "nodeMasks")
				for _, key := range slices.Sorted(maps.Keys(o.NodeMasks)) {
					entry := o.NodeMasks[key]
					writeString(h, key)
					writeBool(h, entry.LightMask != nil)
					if entry.LightMask != nil {
						writeUint64(h, uint64(*entry.LightMask))
					}
					writeBool(h, entry.ShadowMask != nil)
					if entry.ShadowMask != nil {
						writeUint64(h, uint64(*entry.ShadowMask))
					}
				}
			}
			writeString(h, o.Material)
			writeString(h, o.GridMap)
			if a := o.Array; a != nil {
				writeTag(h, "array")
				writeInt(h, a.Count)
				for _, v := range [...][3]float32{a.Offset, a.Rotate, a.Pivot} {
					for _, c := range v {
						writeFloat32(h, c)
					}
				}
			}
			// A mesh occluder from a node of the object's own model removes that node from the drawn geometry; only objects that set one hash it, so the digest of every other scene stays as it was.
			if occ := o.Occluder; occ != nil && occ.Mode == OccluderMesh && (occ.Model == "" || occ.Model == o.Model) {
				writeTag(h, "occluderNode")
				writeString(h, occ.Node)
			}
			// Subdivision changes the baked geometry and its UVs; only objects that set it hash it, so the digest of every other scene stays as it was.
			if o.Subdivide != nil {
				writeTag(h, "subdivide")
				writeInt(h, o.Subdivide.Levels)
			}
			if f := o.Fur; f != nil {
				writeTag(h, "fur")
				writeInt(h, f.Count)
				writeUint64(h, f.Seed)
				writeFloat32(h, f.Length)
				writeFloat32(h, f.LengthVariation)
				writeFloat32(h, f.EffectiveRootWidth())
				writeFloat32(h, f.TipWidth)
				writeString(h, f.EffectiveRootColor())
				writeString(h, f.EffectiveTipColor())
				writeInt(h, f.EffectiveSegments())
				writeFloat32(h, f.Droop)
				writeFloat32(h, f.NormalJitter)
				// Grooming reshapes the strands; only fur that sets it hashes it, so the digest of every other scene stays as it was. The fur's own visibility range only culls by camera distance, which the bake ignores.
				if !f.Comb.IsZero() {
					writeTag(h, "furComb")
					for _, c := range f.Comb {
						writeFloat32(h, c)
					}
					writeString(h, f.CombSpace)
				}
				if f.Gravity != 0 {
					writeTag(h, "furGravity")
					writeFloat32(h, f.Gravity)
				}
				for _, m := range [...]struct {
					tag  string
					mask FurMaskDoc
				}{{"furDensityMap", f.DensityMap}, {"furLengthMap", f.LengthMap}} {
					if m.mask.IsSet() {
						writeTag(h, m.tag)
						writeString(h, m.mask.Image)
						writeString(h, m.mask.Channel)
					}
				}
				if f.Clump != (FurClumpDoc{}) {
					writeTag(h, "furClump")
					writeInt(h, f.Clump.Count)
					writeFloat32(h, f.Clump.Strength)
				}
			}
			hashCSGForLightmap(h, o.CSG, o.Children)
			// Deforms reshape the built mesh, so they are hashed in order; only objects that set them write the tag, so the digest of every other scene stays as it was.
			if len(o.Deform) > 0 {
				writeTag(h, "deform")
				writeInt(h, len(o.Deform))
				for _, d := range o.Deform {
					writeString(h, d.Kind)
					writeString(h, d.Axis)
					writeFloat32(h, d.Angle)
					writeFloat32(h, d.Factor)
					if d.Limits != nil {
						writeTag(h, "limits")
						writeFloat32(h, d.Limits[0])
						writeFloat32(h, d.Limits[1])
					} else {
						writeTag(h, "limits:nil")
					}
					writeInt(h, d.Slices)
				}
			}
			// Skinning retessellates skinned primitives and bakes rest geometry; only objects that set skin hash it, so every other scene keeps its digest.
			if s := o.Skin; s != nil {
				writeTag(h, "skin")
				writeInt(h, len(s.Joints))
				for _, jid := range s.Joints {
					writeString(h, jid)
				}
				writeFloat32(h, s.Radius)
				writeInt(h, s.Subdivisions)
			}
		}
		if o.Light != nil {
			l := o.Light
			writeTag(h, "light")
			writeString(h, string(l.Kind))
			writeString(h, l.EffectiveColor())
			writeFloat32(h, l.EffectiveIntensity())
			writeFloat32(h, l.Range)
			writeFloat32(h, l.InnerCone)
			writeFloat32(h, l.EffectiveOuterCone())
			writeBool(h, l.Shadows)
			writeString(h, l.Bake)
			// Written only when set, so scenes without a temperature keep the hash their baked outputs were stamped with; the tag keeps it distinct from what follows.
			if l.Temperature != nil {
				writeTag(h, "temperature")
				writeFloat32(h, *l.Temperature)
			}
			if l.Size != ([2]float32{}) {
				writeTag(h, "size")
				writeFloat32(h, l.Size[0])
				writeFloat32(h, l.Size[1])
			}
			// Written only when set so rectangular area lights ("rect" or unset) and non-hemisphere lights keep their existing hash.
			if l.Shape != "" && l.Shape != AreaRect {
				writeTag(h, "shape")
				writeString(h, string(l.Shape))
			}
			if l.TwoSided {
				writeTag(h, "twoSided")
			}
			if l.GroundColor != "" {
				writeTag(h, "groundColor")
				writeString(h, l.GroundColor)
			}
			if l.ColorLinear != nil {
				writeTag(h, "colorLinear")
				writeFloat32(h, l.ColorLinear[0])
				writeFloat32(h, l.ColorLinear[1])
				writeFloat32(h, l.ColorLinear[2])
			}
			if l.GroundColorLinear != nil {
				writeTag(h, "groundColorLinear")
				writeFloat32(h, l.GroundColorLinear[0])
				writeFloat32(h, l.GroundColorLinear[1])
				writeFloat32(h, l.GroundColorLinear[2])
			}
			if l.Angle != 0 {
				writeTag(h, "angle")
				writeFloat32(h, l.Angle)
			}
			if l.Radius != 0 {
				writeTag(h, "radius")
				writeFloat32(h, l.Radius)
			}
			// 180, the whole half-space, is what an unset spread means, so neither is written.
			if s := l.EffectiveSpread(); s != 180 {
				writeTag(h, "spread")
				writeFloat32(h, s)
			}
			if l.Portal {
				writeTag(h, "portal")
			}
			if l.Projector != "" {
				writeTag(h, "projector")
				writeString(h, l.Projector)
			}
		}
		if o.LightProbeGrid != nil {
			g := o.LightProbeGrid
			writeTag(h, "probegrid")
			c := g.EffectiveCenter()
			sz := g.EffectiveSize()
			cnt := g.EffectiveCounts()
			writeFloat32(h, c[0])
			writeFloat32(h, c[1])
			writeFloat32(h, c[2])
			writeFloat32(h, sz[0])
			writeFloat32(h, sz[1])
			writeFloat32(h, sz[2])
			writeInt(h, cnt[0])
			writeInt(h, cnt[1])
			writeInt(h, cnt[2])
			writeFloat32(h, g.EffectiveIntensity())
		}
		writeTag(h, "children")
		hashObjectsForLightmap(h, o.Children)
		writeTag(h, "endobj")
	}
}

func hashCSGForLightmap(h hash.Hash, c *CSGDoc, children []ObjectDoc) {
	if c == nil {
		return
	}
	writeTag(h, "csg")
	writeString(h, c.Op)
	writeString(h, c.Shape)
	writeFloat32(h, c.Size[0])
	writeFloat32(h, c.Size[1])
	writeFloat32(h, c.Size[2])
	writeFloat32(h, c.Radius)
	writeFloat32(h, c.TubeRadius)
	writeFloat32(h, c.Height)
	writeInt(h, c.Segments)
	writeInt(h, c.Rings)
	writeString(h, c.Mode)
	writeFloat32(h, c.Depth)
	writeFloat32(h, c.SpinDegrees)
	writeInt(h, c.SpinSides)
	writeInt(h, len(c.Points))
	for _, pt := range c.Points {
		writeFloat32(h, pt[0])
		writeFloat32(h, pt[1])
	}
	// TopRadius is hashed only when set so that existing lightmap sidecars stay fresh for scenes that do not use it.
	if c.TopRadius != 0 {
		writeTag(h, "topRadius")
		writeFloat32(h, c.TopRadius)
	}
	// Bevel and BevelSegments are hashed only when set for the same reason.
	if c.Bevel != 0 || c.BevelSegments != 0 {
		writeTag(h, "bevel")
		writeFloat32(h, c.Bevel)
		writeInt(h, c.BevelSegments)
	}
	// Shell is hashed only when set, for the same reason.
	if c.Shell != nil {
		writeTag(h, "shell")
		writeFloat32(h, c.Shell.Thickness)
		writeInt(h, len(c.Shell.Open))
		for _, side := range c.Shell.Open {
			writeString(h, side)
		}
	}
	// Text fields are hashed only when set, for the same reason.
	if c.Text != "" || c.Font != "" || c.FontSize != 0 || c.Align != "" || c.LineSpacing != 0 {
		writeTag(h, "text")
		writeString(h, c.Text)
		writeString(h, c.Font)
		writeFloat32(h, c.FontSize)
		writeString(h, c.Align)
		writeFloat32(h, c.LineSpacing)
	}
	// Shading and SmoothAngle are hashed only when non-auto so that existing lightmap sidecars stay fresh for scenes that omit them.
	if shading := c.EffectiveShading(); shading != "auto" {
		writeTag(h, "shading")
		writeString(h, shading)
		if shading == "smooth" {
			writeTag(h, "smoothAngle")
			writeFloat32(h, c.EffectiveSmoothAngle())
		}
	}
	// Holes are hashed only when set, for the same reason.
	if len(c.Holes) > 0 {
		writeTag(h, "holes")
		writeInt(h, len(c.Holes))
		for _, hole := range c.Holes {
			writeInt(h, len(hole))
			for _, pt := range hole {
				writeFloat32(h, pt[0])
				writeFloat32(h, pt[1])
			}
		}
	}
	// Include CSG children of a static CSG combiner even if they omit lightmap.static.
	if c.Shape == "" {
		for i := range children {
			ch := &children[i]
			if ch.CSG == nil {
				continue
			}
			writeTag(h, "csgchild")
			writeString(h, ch.ID)
			writeString(h, ch.Material)
			cx, cy, cz, crx, cry, crz, csx, csy, csz := ch.clampedTransform3D()
			writeFloat32(h, cx)
			writeFloat32(h, cy)
			writeFloat32(h, cz)
			writeFloat32(h, crx)
			writeFloat32(h, cry)
			writeFloat32(h, crz)
			writeFloat32(h, csx)
			writeFloat32(h, csy)
			writeFloat32(h, csz)
			hashCSGForLightmap(h, ch.CSG, ch.Children)
		}
	}
}

func writeTag(h hash.Hash, s string) {
	writeString(h, s)
}

func writeString(h hash.Hash, s string) {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], uint32(len(s)))
	_, _ = h.Write(b[:])
	_, _ = h.Write([]byte(s))
}

func writeInt(h hash.Hash, v int) {
	writeUint64(h, uint64(v))
}

func writeUint64(h hash.Hash, v uint64) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], v)
	_, _ = h.Write(b[:])
}

func writeBool(h hash.Hash, v bool) {
	if v {
		_, _ = h.Write([]byte{1})
	} else {
		_, _ = h.Write([]byte{0})
	}
}

func writeFloat32(h hash.Hash, v float32) {
	if v == 0 {
		v = 0 // normalize -0 to +0
	}
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], math.Float32bits(v))
	_, _ = h.Write(b[:])
}
