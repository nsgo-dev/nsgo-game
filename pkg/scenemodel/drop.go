package scenemodel

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// ErrDataDropped is returned when a [Renderer] or [ExportGLB] needs geometry that [Built.DropUploadedData] has freed.
var ErrDataDropped = errors.New("scenemodel: the vertex data was dropped after its upload")

// droppedData is what the renderer still asks about the vertex attributes DropUploadedData freed.
type droppedData struct {
	tangents, colors bool
}

// DropUploadedData frees the copies in b of what a [Renderer] has uploaded to the GPU, which take about as much memory there again: the pixels of the material textures, the normals, UVs, colors and tangents of rigid parts (including their rigid LOD levels and instanced drawables), and the normals, UVs, colors, tangents and skin influence slices of GPU-skinned parts (and GPU-skinned LOD levels) once their immutable GPU skin buffers have been uploaded. Positions and indices stay, for bounds, picking and colliders, and so does everything of parts that require CPU skinning, morph targets, a lightmap, a cloth or a soft body, which the renderer reads again.
//
// [Model.Doc] becomes a copy without the file's buffers and the vertices of its meshes; its nodes, skins, materials and animations stay.
//
// Call it once every Renderer that draws b exists and, with RendererOptions.SceneUploader, reports [Renderer.SceneReady]. After that b can only be drawn by them: adding it again and exporting it fail with [ErrDataDropped], as do a new device after a loss and a material that comes to need vertex data its mesh was uploaded without. Decals placed later take the flat normals of its triangles. The [Assets] that b was built with forgets its models and textures and loads them again for the next Build. Another scene whose textures it already shares loses their pictures too, so do not call this while such a scene still waits for its Renderer.
func (b *Built) DropUploadedData() {
	drop := func(t *Texture) {
		if t == nil {
			return
		}
		if t.Image != nil {
			if _, ok := t.Image.(*render3d.DroppedImage); !ok {
				t.Image = render3d.NewDroppedImage(t.Image)
			}
		}
		t.Encoded = nil
	}
	dropLOD := func(lv *PartLOD) {
		if lv.morph != nil {
			return
		}
		if lv.Skin != nil {
			if !lv.gpuSkinUploaded || lv.cpuSkinRequired {
				return
			}
			lv.Mesh = render3d.Mesh{Positions: lv.Mesh.Positions, Indices: lv.Mesh.Indices}
			lv.VertexColors = nil
			// Replace with an empty PartSkin rather than nil so cpuSkinReason still treats the part as skinned without mutating aliased caches.
			lv.Skin = &PartSkin{}
			return
		}
		lv.Mesh = render3d.Mesh{Positions: lv.Mesh.Positions, Indices: lv.Mesh.Indices}
		lv.VertexColors = nil
	}
	for _, d := range b.Drawables {
		if d == nil {
			continue
		}
		for i := range d.Parts {
			p := &d.Parts[i]
			eachMaterialPicture(&p.Material, drop)
			for li := range p.LODs {
				lv := &p.LODs[li]
				if lv.Material != nil {
					eachMaterialPicture(lv.Material, drop)
				}
				for x := range lv.Extra {
					if lv.Extra[x].Material != nil {
						eachMaterialPicture(lv.Extra[x].Material, drop)
					}
				}
			}
			if p.dropped != nil || p.morph != nil || p.Lightmap != nil || p.cloth != nil || p.softBody != nil {
				continue
			}
			if p.Skin != nil {
				if !p.gpuSkinUploaded || p.cpuSkinRequired {
					continue
				}
				p.dropped = &droppedData{tangents: hasTangents(p), colors: len(p.VertexColors) > 0}
				p.Mesh = render3d.Mesh{Positions: p.Mesh.Positions, Indices: p.Mesh.Indices}
				p.VertexColors = nil
				p.Skin = &PartSkin{}
				for li := range p.LODs {
					lv := &p.LODs[li]
					dropLOD(lv)
					for x := range lv.Extra {
						dropLOD(&lv.Extra[x])
					}
				}
				continue
			}
			p.dropped = &droppedData{tangents: hasTangents(p), colors: len(p.VertexColors) > 0}
			p.Mesh = render3d.Mesh{Positions: p.Mesh.Positions, Indices: p.Mesh.Indices}
			p.VertexColors = nil
			for li := range p.LODs {
				lv := &p.LODs[li]
				dropLOD(lv)
				for x := range lv.Extra {
					dropLOD(&lv.Extra[x])
				}
			}
		}
	}
	if a, ok := b.models.(*Assets); ok {
		a.forget()
	}
	slim := map[*gltf.Document]*gltf.Document{}
	for _, m := range b.Models {
		if m == nil || m.Doc == nil {
			continue
		}
		if slim[m.Doc] == nil {
			slim[m.Doc] = withoutGeometry(m.Doc)
		}
		m.Doc = slim[m.Doc]
	}
}

// forget drops the models and everything made from them and from picture files, so that the next use loads them again.
func (a *Assets) forget() {
	a.mu.Lock()
	a.cacheGen++
	clear(a.models)
	clear(a.modelInflight)
	clear(a.images)
	clear(a.encodedImages)
	clear(a.gltfTextures)
	clear(a.gltfTexturesByDigest)
	clear(a.fileTextures)
	clear(a.simplifiedMeshes)
	a.mu.Unlock()

	a.primMu.Lock()
	a.primCacheGen++
	clear(a.gltfPrimMeshes)
	clear(a.gltfPrimInflight)
	clear(a.gltfPrimMorphMeshes)
	clear(a.gltfPrimMorphInflight)
	clear(a.gltfPrimSkins)
	clear(a.gltfSkinLoss)
	clear(a.gltfSkinBindBounds)
	a.primMu.Unlock()
}

// withoutGeometry returns a copy of doc that shares everything with it but the buffers and the vertices, which it lacks.
func withoutGeometry(doc *gltf.Document) *gltf.Document {
	out := *doc
	out.Buffers = nil
	out.BufferViews = nil
	out.Accessors = nil
	if len(doc.Images) > 0 {
		imgs := slices.Clone(doc.Images)
		for i := range imgs {
			if strings.HasPrefix(imgs[i].URI, "data:") {
				imgs[i].URI = ""
			}
		}
		out.Images = imgs
	}
	out.Meshes = slices.Clone(doc.Meshes)
	for i := range out.Meshes {
		prims := make([]gltf.Primitive, len(out.Meshes[i].Primitives))
		for j, p := range out.Meshes[i].Primitives {
			prims[j] = gltf.Primitive{Mode: p.Mode, Material: p.Material}
		}
		out.Meshes[i].Primitives = prims
	}
	return &out
}

// eachMaterialPicture calls f with every uploaded texture on m, some of them nil.
func eachMaterialPicture(m *Material, f func(*Texture)) {
	for _, t := range [...]*Texture{
		m.BaseColorTexture,
		m.MetallicRoughnessTexture,
		m.NormalTexture,
		m.OcclusionTexture,
		m.EmissiveTexture,
		m.HeightTexture,
		m.TransmissionTexture,
		m.ThicknessTexture,
		m.OutlineWidthSource.Texture,
		m.Toon.ShadeMultiplyTexture,
		m.Toon.ShadingShiftTexture,
		m.Toon.MatcapTexture,
		m.Toon.RimMultiplyTexture,
		m.Toon.UVAnimationMaskTexture,
		m.ClearcoatTexture,
		m.ClearcoatRoughnessTexture,
		m.ClearcoatNormalTexture,
		m.SheenColorTexture,
		m.SheenRoughnessTexture,
		m.SubsurfaceTexture,
		m.SubsurfaceColorTexture,
		m.AnisotropyTexture,
		m.SpecularTexture,
		m.SpecularColorTexture,
		m.IridescenceTexture,
		m.IridescenceThicknessTexture,
		m.DisplacementTexture,
	} {
		f(t)
	}
}

// hasTangents reports whether p's mesh carries, or carried before DropUploadedData, a tangent for each vertex.
func hasTangents(p *Part) bool {
	if p.dropped != nil {
		return p.dropped.tangents
	}
	return len(p.Mesh.Tangents) > 0 && len(p.Mesh.Tangents) == len(p.Mesh.Positions)
}

// checkNotDropped returns ErrDataDropped for a part whose vertex data is gone.
func (p *Part) checkNotDropped() error {
	if p.dropped != nil {
		return ErrDataDropped
	}
	return nil
}

// checkNotDropped returns an error that wraps ErrDataDropped when DropUploadedData was called on b.
func (b *Built) checkNotDropped() error {
	for _, d := range b.Drawables {
		if d == nil {
			continue
		}
		for i := range d.Parts {
			if err := d.Parts[i].checkNotDropped(); err != nil {
				return fmt.Errorf("object %q part %d: %w", d.Object, i, err)
			}
		}
	}
	return nil
}
