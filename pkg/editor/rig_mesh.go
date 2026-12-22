package editor

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/skeletal"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
)

// RigMeshMaxWeights is the maximum number of bone weights per mesh vertex,
// matching pkg/skeletal's 1..4 vertex weight validation limit.
const RigMeshMaxWeights = 4

// RigToolMode selects the active interactive tool on the 2D skeletal rig canvas.
type RigToolMode int

const (
	// RigToolPose edits bones and attachment origins (default).
	RigToolPose RigToolMode = iota
	// RigToolMeshEdit picks, drags, inserts, and deletes mesh vertices (and keys FFD offsets in animate mode).
	RigToolMeshEdit
	// RigToolWeightPaint paints and smooths per-vertex bone weights with an on-canvas brush and heatmap overlay.
	RigToolWeightPaint
)

// String returns a human-readable label for m.
func (m RigToolMode) String() string {
	switch m {
	case RigToolMeshEdit:
		return "Mesh Edit"
	case RigToolWeightPaint:
		return "Weight Paint"
	default:
		return "Pose"
	}
}

// RigWeightBrushMode selects how the interactive bone-weight brush modifies vertices.
type RigWeightBrushMode int

const (
	// RigBrushPaintWeight adds (or subtracts when Subtract is set) influence for the active bone.
	RigBrushPaintWeight RigWeightBrushMode = iota
	// RigBrushSubtractWeight subtracts influence for the active bone.
	RigBrushSubtractWeight
	// RigBrushSmoothWeight averages vertex weights with 1-ring mesh neighbors.
	RigBrushSmoothWeight
)

// String returns a human-readable label for m.
func (m RigWeightBrushMode) String() string {
	switch m {
	case RigBrushSubtractWeight:
		return "Subtract Weight"
	case RigBrushSmoothWeight:
		return "Smooth Weight"
	default:
		return "Paint Weight"
	}
}

// RigWeightBrushConfig configures the interactive bone-weight paint and smooth brush.
type RigWeightBrushConfig struct {
	Mode     RigWeightBrushMode
	Radius   float32
	Strength float32
	Subtract bool
}

func defaultRigWeightBrush() RigWeightBrushConfig {
	return RigWeightBrushConfig{
		Mode:     RigBrushPaintWeight,
		Radius:   16,
		Strength: 0.35,
	}
}

// RigMeshConvertOptions configures converting a rigid sprite attachment into a triangulated MeshAttachment.
type RigMeshConvertOptions struct {
	// SubdivX and SubdivY set horizontal and vertical grid subdivisions along the sprite rectangle.
	// Values <= 0 default to 2 (generating boundary hull points plus interior grid Steiner points).
	SubdivX int
	SubdivY int
	// InteriorPoints optionally specifies additional interior Steiner points in normalized UV space (0, 1) x (0, 1).
	InteriorPoints []math2d.Vec2
	// Width and Height optionally supply fallback dimensions when no atlas frame is resolved (defaults to 32x32).
	Width  float32
	Height float32
}

type rigWeightStrokeState struct {
	active    bool
	skinName  string
	slotName  string
	boneName  string
	brush     RigWeightBrushConfig
	startSnap *rigState
	cursor    math2d.Vec2
	hasCursor bool
}

func cleanZero32(v float32) float32 {
	if v == 0 {
		return 0
	}
	return v
}

func rigMeshKey(skin, slot string) string {
	return skin + "\x00" + slot
}

// RigTool returns the active rig canvas tool mode.
func (e *Editor) RigTool() RigToolMode {
	if !e.RigOpen() {
		return RigToolPose
	}
	return e.rig.tool
}

// SetRigTool switches the active rig canvas tool mode, cancelling any active drag or weight stroke.
func (e *Editor) SetRigTool(mode RigToolMode) {
	if !e.RigOpen() {
		return
	}
	if mode < RigToolPose || mode > RigToolWeightPaint {
		return
	}
	e.cancelRigInteractions()
	e.rig.tool = mode
	if mode == RigToolWeightPaint {
		e.rig.showWeightHeatmap = true
		if e.rig.weightBone == "" {
			e.rig.weightBone = e.rig.selectedBone
		}
		if e.rig.weightBrush.Radius <= 0 || e.rig.weightBrush.Strength <= 0 {
			e.rig.weightBrush = defaultRigWeightBrush()
		}
	}
	e.notify()
}

// RigWeightHeatmap reports whether the bone-weight heatmap overlay is shown on the rig canvas.
func (e *Editor) RigWeightHeatmap() bool {
	if !e.RigOpen() {
		return false
	}
	return e.rig.showWeightHeatmap
}

// SetRigWeightHeatmap toggles the persistent bone-weight heatmap overlay.
func (e *Editor) SetRigWeightHeatmap(show bool) {
	if !e.RigOpen() {
		return
	}
	e.rig.showWeightHeatmap = show
	e.notify()
}

// RigWeightBone returns the bone currently targeted by the weight painter and heatmap overlay.
func (e *Editor) RigWeightBone() string {
	if !e.RigOpen() {
		return ""
	}
	if e.rig.weightBone != "" && findRigBone(e.rig.data, e.rig.weightBone) >= 0 {
		return e.rig.weightBone
	}
	return e.rig.selectedBone
}

// SetRigWeightBone selects the bone targeted by the weight painter and heatmap overlay.
func (e *Editor) SetRigWeightBone(bone string) error {
	if !e.RigOpen() {
		return ErrNoRig
	}
	e.cancelRigInteractions()
	if bone != "" && findRigBone(e.rig.data, bone) < 0 {
		return fmt.Errorf("editor: unknown bone %q", bone)
	}
	e.rig.weightBone = bone
	e.notify()
	return nil
}

// RigWeightBrush returns the current bone-weight brush configuration.
func (e *Editor) RigWeightBrush() RigWeightBrushConfig {
	if !e.RigOpen() {
		return defaultRigWeightBrush()
	}
	cfg := e.rig.weightBrush
	if cfg.Radius <= 0 {
		cfg.Radius = defaultRigWeightBrush().Radius
	}
	if cfg.Strength <= 0 {
		cfg.Strength = defaultRigWeightBrush().Strength
	}
	return cfg
}

// SetRigWeightBrush updates the bone-weight brush mode, radius (> 0), strength (in (0, 1]), and subtract flag.
// Any active drag or weight paint stroke is cancelled first.
func (e *Editor) SetRigWeightBrush(cfg RigWeightBrushConfig) error {
	if !e.RigOpen() {
		return ErrNoRig
	}
	if cfg.Mode < RigBrushPaintWeight || cfg.Mode > RigBrushSmoothWeight {
		return fmt.Errorf("editor: invalid weight brush mode %d", cfg.Mode)
	}
	if !isFiniteFloat32(cfg.Radius) || cfg.Radius <= 0 {
		return fmt.Errorf("editor: weight brush radius %v must be finite and positive", cfg.Radius)
	}
	if !isFiniteFloat32(cfg.Strength) || cfg.Strength <= 0 || cfg.Strength > 1 {
		return fmt.Errorf("editor: weight brush strength %v must be in (0, 1]", cfg.Strength)
	}
	e.cancelRigInteractions()
	e.rig.weightBrush = cfg
	e.notify()
	return nil
}

// SelectedRigMeshVertices returns a sorted copy of the currently selected mesh vertex indices.
func (e *Editor) SelectedRigMeshVertices() []int {
	if !e.RigOpen() || len(e.rig.selectedVertices) == 0 {
		return nil
	}
	return slices.Clone(e.rig.selectedVertices)
}

// SelectRigMeshVertices replaces the selected mesh vertex indices with valid unique indices for the selected slot's mesh.
func (e *Editor) SelectRigMeshVertices(indices []int) {
	if !e.RigOpen() {
		return
	}
	_, att, _, ok := e.resolveRigSlotAttachment(e.rig.selectedSlot)
	if !ok || att.Mesh == nil {
		e.rig.selectedVertices = nil
		e.notify()
		return
	}
	nVerts := len(att.Mesh.Vertices) / 2
	e.rig.selectedVertices = cleanVertexIndices(indices, nVerts)
	e.notify()
}

// ToggleRigMeshVertex toggles index in the selected mesh vertex set.
func (e *Editor) ToggleRigMeshVertex(index int) {
	if !e.RigOpen() {
		return
	}
	_, att, _, ok := e.resolveRigSlotAttachment(e.rig.selectedSlot)
	if !ok || att.Mesh == nil {
		return
	}
	nVerts := len(att.Mesh.Vertices) / 2
	if index < 0 || index >= nVerts {
		return
	}
	if pos, found := slices.BinarySearch(e.rig.selectedVertices, index); found {
		e.rig.selectedVertices = slices.Delete(e.rig.selectedVertices, pos, pos+1)
	} else {
		e.rig.selectedVertices = slices.Insert(e.rig.selectedVertices, pos, index)
	}
	e.notify()
}

// ClearRigMeshVertexSelection clears the mesh vertex selection.
func (e *Editor) ClearRigMeshVertexSelection() {
	if !e.RigOpen() || len(e.rig.selectedVertices) == 0 {
		return
	}
	e.rig.selectedVertices = nil
	e.notify()
}

func cleanVertexIndices(indices []int, nVerts int) []int {
	if len(indices) == 0 || nVerts <= 0 {
		return nil
	}
	out := make([]int, 0, len(indices))
	for _, idx := range indices {
		if idx >= 0 && idx < nVerts {
			out = append(out, idx)
		}
	}
	if len(out) == 0 {
		return nil
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (e *Editor) cancelRigInteractions() {
	e.CancelRigDrag()
	e.CancelRigWeightStroke()
}

// resolveSkinSlotForEdit resolves empty skin/slot names to the active skin ("default" fallback) and selected slot.
func resolveSkinSlotNames(st *rigState, skin, slot string) (string, string) {
	if skin == "" {
		skin = st.skin
		if skin == "" {
			skin = "default"
		}
	}
	if slot == "" {
		slot = st.selectedSlot
	}
	return skin, slot
}

func lookupMeshForEdit(sd *skeletal.SkeletonData, st *rigState, skin, slot string) (resolvedSkin, resolvedSlot string, att skeletal.Attachment, slotIdx int, err error) {
	explicitSkin := skin != ""
	resolvedSkin, resolvedSlot = resolveSkinSlotNames(st, skin, slot)
	slotIdx = findRigSlot(sd, resolvedSlot)
	if slotIdx < 0 {
		return "", "", skeletal.Attachment{}, -1, fmt.Errorf("editor: unknown slot %q", resolvedSlot)
	}
	if sk, ok := sd.Skins[resolvedSkin]; ok {
		if a, hasAtt := sk[resolvedSlot]; hasAtt {
			if a.Mesh == nil {
				return "", "", skeletal.Attachment{}, -1, fmt.Errorf("editor: skin %q slot %q has no mesh attachment", resolvedSkin, resolvedSlot)
			}
			return resolvedSkin, resolvedSlot, a, slotIdx, nil
		}
		if explicitSkin {
			return "", "", skeletal.Attachment{}, -1, fmt.Errorf("editor: skin %q has no attachment for slot %q", resolvedSkin, resolvedSlot)
		}
	} else if explicitSkin {
		return "", "", skeletal.Attachment{}, -1, fmt.Errorf("editor: unknown skin %q", resolvedSkin)
	}
	// Match pkg/skeletal and resolveRigSlotAttachment: when skin was defaulted to the active skin
	// and that skin has no override for resolvedSlot, fall back to "default".
	if resolvedSkin != "default" {
		if sk, ok := sd.Skins["default"]; ok {
			if a, hasAtt := sk[resolvedSlot]; hasAtt {
				if a.Mesh == nil {
					return "", "", skeletal.Attachment{}, -1, fmt.Errorf("editor: skin %q slot %q has no mesh attachment", "default", resolvedSlot)
				}
				return "default", resolvedSlot, a, slotIdx, nil
			}
		}
	}
	if _, ok := sd.Skins[resolvedSkin]; !ok {
		return "", "", skeletal.Attachment{}, -1, fmt.Errorf("editor: unknown skin %q", resolvedSkin)
	}
	return "", "", skeletal.Attachment{}, -1, fmt.Errorf("editor: skin %q has no attachment for slot %q", resolvedSkin, resolvedSlot)
}

// RigMeshAttachment returns a deep clone of the MeshAttachment on skin/slot (defaulting empty skin/slot to active selection), or (nil, false).
func (e *Editor) RigMeshAttachment(skin, slot string) (*skeletal.MeshAttachment, bool) {
	if !e.RigOpen() {
		return nil, false
	}
	_, _, att, _, err := lookupMeshForEdit(e.rig.data, e.rig, skin, slot)
	if err != nil || att.Mesh == nil {
		return nil, false
	}
	cp := *att.Mesh
	cp.UVs = slices.Clone(cp.UVs)
	cp.Vertices = slices.Clone(cp.Vertices)
	cp.Triangles = slices.Clone(cp.Triangles)
	if cp.Weights != nil {
		ws := make([][]skeletal.MeshWeight, len(cp.Weights))
		for i, row := range cp.Weights {
			ws[i] = slices.Clone(row)
		}
		cp.Weights = ws
	}
	return &cp, true
}

// --- Mesh Conversion & Geometry Editing ---

// ConvertRigAttachmentToMesh converts a rigid sprite attachment on skin/slot into a triangulated
// MeshAttachment with exact normalized UVs in [0, 1] and initial single-bone weight to the slot's bone.
// It records a single undoable command on Editor.History.
func (e *Editor) ConvertRigAttachmentToMesh(skin, slot string, opts RigMeshConvertOptions) error {
	if !e.RigOpen() {
		return ErrNoRig
	}
	if !isFiniteFloat32(opts.Width) || !isFiniteFloat32(opts.Height) || opts.Width < 0 || opts.Height < 0 {
		return errors.New("editor: mesh conversion dimensions must be finite and non-negative")
	}
	for i, p := range opts.InteriorPoints {
		if !isFiniteFloat32(p.X) || !isFiniteFloat32(p.Y) {
			return fmt.Errorf("editor: interior point %d must be finite", i)
		}
		if p.X <= 0 || p.X >= 1 || p.Y <= 0 || p.Y >= 1 {
			return fmt.Errorf("editor: interior point %d (%v, %v) must lie strictly inside (0, 1)", i, p.X, p.Y)
		}
	}
	subX := opts.SubdivX
	if subX <= 0 {
		subX = 2
	}
	subY := opts.SubdivY
	if subY <= 0 {
		subY = 2
	}
	const maxGridSubdiv = 32
	if subX > maxGridSubdiv || subY > maxGridSubdiv {
		return fmt.Errorf("editor: mesh subdivisions (%d x %d) exceed maximum %d", subX, subY, maxGridSubdiv)
	}

	atlas := e.resolveRigAtlas(e.rig.atlasName)
	return e.editRig("Convert attachment to mesh", func(sd *skeletal.SkeletonData, st *rigState) error {
		rSkin, rSlot := resolveSkinSlotNames(st, skin, slot)
		si := findRigSlot(sd, rSlot)
		if si < 0 {
			return fmt.Errorf("editor: unknown slot %q", rSlot)
		}
		if sd.Skins == nil {
			sd.Skins = make(map[string]skeletal.Skin)
		}
		sk := sd.Skins[rSkin]
		var att skeletal.Attachment
		var hasAtt bool
		if sk != nil {
			att, hasAtt = sk[rSlot]
		}
		if !hasAtt {
			if sd.Slots[si].Attachment == "" {
				return fmt.Errorf("editor: skin %q has no attachment for slot %q", rSkin, rSlot)
			}
			att = skeletal.Attachment{
				Frame:  sd.Slots[si].Attachment,
				ScaleX: 1,
				ScaleY: 1,
			}
			if sk == nil {
				sk = make(skeletal.Skin)
				sd.Skins[rSkin] = sk
			}
		}
		if att.Clipping != nil {
			return fmt.Errorf("editor: slot %q has a clipping attachment; remove clipping before converting to mesh", rSlot)
		}
		if att.Mesh != nil {
			return fmt.Errorf("editor: slot %q already has a mesh attachment", rSlot)
		}

		frameName := att.Frame
		if frameName == "" {
			frameName = sd.Slots[si].Attachment
		}
		fw, fh := resolveMeshFrameSize(atlas, frameName, opts.Width, opts.Height)

		// Build boundary hull + interior grid points in UV space [0, 1] x [0, 1].
		uvPts := make([]math2d.Vec2, 0, (subX+1)*(subY+1)+len(opts.InteriorPoints))
		for iy := 0; iy <= subY; iy++ {
			v := float32(iy) / float32(subY)
			for ix := 0; ix <= subX; ix++ {
				u := float32(ix) / float32(subX)
				uvPts = append(uvPts, math2d.Vec2{X: cleanZero32(u), Y: cleanZero32(v)})
			}
		}
		for _, p := range opts.InteriorPoints {
			dup := false
			for _, q := range uvPts {
				dx := float64(p.X - q.X)
				dy := float64(p.Y - q.Y)
				if dx*dx+dy*dy < 1e-8 {
					dup = true
					break
				}
			}
			if !dup {
				uvPts = append(uvPts, math2d.Vec2{X: cleanZero32(p.X), Y: cleanZero32(p.Y)})
			}
		}

		nVerts := len(uvPts)
		if nVerts > 65535 {
			return errors.New("editor: mesh vertex count exceeds uint16 limit")
		}
		verts := make([]float32, nVerts*2)
		uvs := make([]float32, nVerts*2)
		weights := make([][]skeletal.MeshWeight, nVerts)
		slotBone := sd.Slots[si].Bone
		for i, uv := range uvPts {
			uvs[2*i] = cleanZero32(uv.X)
			uvs[2*i+1] = cleanZero32(uv.Y)
			verts[2*i] = cleanZero32(uv.X*fw - att.OriginX)
			verts[2*i+1] = cleanZero32(uv.Y*fh - att.OriginY)
			weights[i] = []skeletal.MeshWeight{{Bone: slotBone, Weight: 1}}
		}

		var tris []uint16
		if len(opts.InteriorPoints) == 0 {
			tris = make([]uint16, 0, subX*subY*6)
			stride := subX + 1
			for iy := 0; iy < subY; iy++ {
				for ix := 0; ix < subX; ix++ {
					i00 := uint16(iy*stride + ix)
					i10 := uint16(iy*stride + ix + 1)
					i01 := uint16((iy+1)*stride + ix)
					i11 := uint16((iy+1)*stride + ix + 1)
					tris = append(tris, i00, i10, i11, i00, i11, i01)
				}
			}
		} else {
			tris = delaunayTriangulate2D(verts)
			if len(tris) < 3 {
				return errors.New("editor: triangulation produced no valid triangles")
			}
		}

		att.Frame = frameName
		att.Mesh = &skeletal.MeshAttachment{
			Frame:     frameName,
			UVs:       uvs,
			Vertices:  verts,
			Triangles: tris,
			Weights:   weights,
		}
		sk[rSlot] = att
		st.skin = rSkin
		st.selectedSlot = rSlot
		st.selectedVertices = nil
		if st.meshBoundBones == nil {
			st.meshBoundBones = make(map[string][]string)
		}
		st.meshBoundBones[rigMeshKey(rSkin, rSlot)] = []string{slotBone}
		return nil
	})
}

func resolveMeshFrameSize(atlas *sprite.Atlas, frameName string, fallbackW, fallbackH float32) (float32, float32) {
	if atlas != nil && frameName != "" {
		if fr, ok := atlas.Frames[frameName]; ok {
			fw, fh := fr.Width, fr.Height
			if fw <= 0 {
				fw = fr.W
			}
			if fh <= 0 {
				fh = fr.H
			}
			if fw > 0 && fh > 0 {
				return fw, fh
			}
		}
	}
	if fallbackW > 0 && fallbackH > 0 {
		return fallbackW, fallbackH
	}
	return 32, 32
}

// MoveRigMeshVertex moves mesh vertex index on skin/slot to attachment-space (x, y) as an undoable command.
func (e *Editor) MoveRigMeshVertex(skin, slot string, index int, x, y float32) error {
	if !isFiniteFloat32(x) || !isFiniteFloat32(y) {
		return errors.New("editor: mesh vertex coordinates must be finite")
	}
	return e.editRig("Move mesh vertex", func(sd *skeletal.SkeletonData, st *rigState) error {
		rSkin, rSlot, att, _, err := lookupMeshForEdit(sd, st, skin, slot)
		if err != nil {
			return err
		}
		nVerts := len(att.Mesh.Vertices) / 2
		if index < 0 || index >= nVerts {
			return fmt.Errorf("editor: mesh vertex %d out of range [0, %d)", index, nVerts)
		}
		att.Mesh.Vertices[2*index] = cleanZero32(x)
		att.Mesh.Vertices[2*index+1] = cleanZero32(y)
		sd.Skins[rSkin][rSlot] = att
		return nil
	})
}

// MoveRigMeshVertices translates the given mesh vertices on skin/slot by attachment-space (dx, dy) as one undoable command.
func (e *Editor) MoveRigMeshVertices(skin, slot string, indices []int, dx, dy float32) error {
	if !isFiniteFloat32(dx) || !isFiniteFloat32(dy) {
		return errors.New("editor: mesh vertex delta must be finite")
	}
	if len(indices) == 0 {
		return errors.New("editor: no mesh vertices specified")
	}
	return e.editRig("Move mesh vertices", func(sd *skeletal.SkeletonData, st *rigState) error {
		rSkin, rSlot, att, _, err := lookupMeshForEdit(sd, st, skin, slot)
		if err != nil {
			return err
		}
		nVerts := len(att.Mesh.Vertices) / 2
		seen := make(map[int]bool, len(indices))
		for _, idx := range indices {
			if idx < 0 || idx >= nVerts {
				return fmt.Errorf("editor: mesh vertex %d out of range [0, %d)", idx, nVerts)
			}
			if seen[idx] {
				continue
			}
			seen[idx] = true
			att.Mesh.Vertices[2*idx] = cleanZero32(att.Mesh.Vertices[2*idx] + dx)
			att.Mesh.Vertices[2*idx+1] = cleanZero32(att.Mesh.Vertices[2*idx+1] + dy)
		}
		sd.Skins[rSkin][rSlot] = att
		return nil
	})
}

// InsertRigMeshVertex inserts a new vertex at attachment-space (x, y) into the mesh on skin/slot,
// interpolating UVs, bone weights, and all animations' SlotTimeline.Deform keyframes cleanly and
// deterministically re-triangulating the affected region. Inserting inside an existing triangle or
// on an edge splits only the incident triangle(s); inserting outside all existing triangles
// retriangulates the convex hull of all mesh vertices via deterministic Delaunay triangulation.
// Returns the inserted vertex index.
func (e *Editor) InsertRigMeshVertex(skin, slot string, x, y float32) (int, error) {
	if !isFiniteFloat32(x) || !isFiniteFloat32(y) {
		return -1, errors.New("editor: mesh vertex coordinates must be finite")
	}
	newIdx := -1
	err := e.editRig("Insert mesh vertex", func(sd *skeletal.SkeletonData, st *rigState) error {
		rSkin, rSlot, att, si, err := lookupMeshForEdit(sd, st, skin, slot)
		if err != nil {
			return err
		}
		m := att.Mesh
		nVerts := len(m.Vertices) / 2
		if nVerts >= 65535 {
			return errors.New("editor: mesh vertex count exceeds uint16 limit")
		}
		for i := range nVerts {
			dx := float64(m.Vertices[2*i] - x)
			dy := float64(m.Vertices[2*i+1] - y)
			if dx*dx+dy*dy < 1e-8 {
				return fmt.Errorf("editor: vertex already exists at (%v, %v)", x, y)
			}
		}

		// Locate containing triangle (or edge) to interpolate UV, weights, and deform offsets.
		triIdx, b0, b1, b2, foundTri := findContainingMeshTriangle(m.Vertices, m.Triangles, x, y)
		var triV0, triV1, triV2 int
		var newU, newV float32
		var newWeights []skeletal.MeshWeight
		slotBone := sd.Slots[si].Bone

		if foundTri {
			triV0 = int(m.Triangles[3*triIdx])
			triV1 = int(m.Triangles[3*triIdx+1])
			triV2 = int(m.Triangles[3*triIdx+2])
			newU = cleanZero32(b0*m.UVs[2*triV0] + b1*m.UVs[2*triV1] + b2*m.UVs[2*triV2])
			newV = cleanZero32(b0*m.UVs[2*triV0+1] + b1*m.UVs[2*triV1+1] + b2*m.UVs[2*triV2+1])
			newWeights = blendTriangleWeights(m.Weights[triV0], m.Weights[triV1], m.Weights[triV2], b0, b1, b2, slotBone)
		} else {
			newU, newV, newWeights = extrapolateMeshVertexAttributes(m, x, y, slotBone)
		}

		newIdx = nVerts
		m.Vertices = append(m.Vertices, cleanZero32(x), cleanZero32(y))
		m.UVs = append(m.UVs, newU, newV)
		m.Weights = append(m.Weights, newWeights)

		// Update topology: split shared edge, split containing triangle, or Delaunay retriangulate if outside.
		if foundTri {
			const edgeEps = 1e-4
			i0 := m.Triangles[3*triIdx]
			i1 := m.Triangles[3*triIdx+1]
			i2 := m.Triangles[3*triIdx+2]
			var edgeA, edgeB uint16
			onEdge := false
			switch {
			case b2 <= edgeEps:
				edgeA, edgeB, onEdge = i0, i1, true
			case b0 <= edgeEps:
				edgeA, edgeB, onEdge = i1, i2, true
			case b1 <= edgeEps:
				edgeA, edgeB, onEdge = i2, i0, true
			}
			if onEdge {
				m.Triangles = splitTrianglesOnEdge(m.Triangles, edgeA, edgeB, uint16(newIdx))
			} else {
				// Replace triIdx with 3 triangles around newIdx.
				nv := uint16(newIdx)
				m.Triangles[3*triIdx] = i0
				m.Triangles[3*triIdx+1] = i1
				m.Triangles[3*triIdx+2] = nv
				m.Triangles = append(m.Triangles, i1, i2, nv, i2, i0, nv)
			}
		} else {
			tris := delaunayTriangulate2D(m.Vertices)
			if len(tris) < 3 {
				return errors.New("editor: triangulation after vertex insertion produced no valid triangles")
			}
			m.Triangles = tris
		}

		// Sync SlotTimeline.Deform across all animations for this slot.
		for _, anim := range sd.Animations {
			if anim == nil || anim.Slots == nil {
				continue
			}
			tl, ok := anim.Slots[rSlot]
			if !ok || len(tl.Deform) == 0 {
				continue
			}
			changed := false
			for di := range tl.Deform {
				offs := tl.Deform[di].Offsets
				if len(offs) != 2*nVerts {
					continue
				}
				var ox, oy float32
				if foundTri {
					ox = b0*offs[2*triV0] + b1*offs[2*triV1] + b2*offs[2*triV2]
					oy = b0*offs[2*triV0+1] + b1*offs[2*triV1+1] + b2*offs[2*triV2+1]
				}
				tl.Deform[di].Offsets = append(offs, cleanZero32(ox), cleanZero32(oy))
				changed = true
			}
			if changed {
				anim.Slots[rSlot] = tl
			}
		}

		sd.Skins[rSkin][rSlot] = att
		st.selectedVertices = []int{newIdx}
		return nil
	})
	if err != nil {
		return -1, err
	}
	return newIdx, nil
}

// SplitRigMeshEdge inserts a new vertex along edge (a, b) at parameter t in (0, 1),
// splitting all incident triangles and interpolating UVs, bone weights, and SlotTimeline.Deform offsets.
func (e *Editor) SplitRigMeshEdge(skin, slot string, a, b int, t float32) (int, error) {
	if !isFiniteFloat32(t) || t <= 0 || t >= 1 {
		return -1, fmt.Errorf("editor: edge split parameter %v must lie in (0, 1)", t)
	}
	if a == b {
		return -1, errors.New("editor: edge endpoints must be distinct")
	}
	newIdx := -1
	err := e.editRig("Split mesh edge", func(sd *skeletal.SkeletonData, st *rigState) error {
		rSkin, rSlot, att, si, err := lookupMeshForEdit(sd, st, skin, slot)
		if err != nil {
			return err
		}
		m := att.Mesh
		nVerts := len(m.Vertices) / 2
		if a < 0 || a >= nVerts || b < 0 || b >= nVerts {
			return fmt.Errorf("editor: mesh edge (%d, %d) out of range [0, %d)", a, b, nVerts)
		}
		if nVerts >= 65535 {
			return errors.New("editor: mesh vertex count exceeds uint16 limit")
		}
		if !meshHasEdge(m.Triangles, uint16(a), uint16(b)) {
			return fmt.Errorf("editor: mesh has no triangle edge (%d, %d)", a, b)
		}
		oneMinusT := 1 - t
		vx := cleanZero32(m.Vertices[2*a]*oneMinusT + m.Vertices[2*b]*t)
		vy := cleanZero32(m.Vertices[2*a+1]*oneMinusT + m.Vertices[2*b+1]*t)
		vu := cleanZero32(m.UVs[2*a]*oneMinusT + m.UVs[2*b]*t)
		vv := cleanZero32(m.UVs[2*a+1]*oneMinusT + m.UVs[2*b+1]*t)
		ws := blendTwoWeights(m.Weights[a], m.Weights[b], oneMinusT, t, sd.Slots[si].Bone)

		newIdx = nVerts
		m.Vertices = append(m.Vertices, vx, vy)
		m.UVs = append(m.UVs, vu, vv)
		m.Weights = append(m.Weights, ws)
		m.Triangles = splitTrianglesOnEdge(m.Triangles, uint16(a), uint16(b), uint16(newIdx))

		// Sync SlotTimeline.Deform across all animations, linearly interpolating offsets along (a, b).
		for _, anim := range sd.Animations {
			if anim == nil || anim.Slots == nil {
				continue
			}
			tl, ok := anim.Slots[rSlot]
			if !ok || len(tl.Deform) == 0 {
				continue
			}
			changed := false
			for di := range tl.Deform {
				offs := tl.Deform[di].Offsets
				if len(offs) != 2*nVerts {
					continue
				}
				ox := cleanZero32(offs[2*a]*oneMinusT + offs[2*b]*t)
				oy := cleanZero32(offs[2*a+1]*oneMinusT + offs[2*b+1]*t)
				tl.Deform[di].Offsets = append(offs, ox, oy)
				changed = true
			}
			if changed {
				anim.Slots[rSlot] = tl
			}
		}

		sd.Skins[rSkin][rSlot] = att
		st.selectedVertices = []int{newIdx}
		return nil
	})
	if err != nil {
		return -1, err
	}
	return newIdx, nil
}

// DeleteRigMeshVertex deletes vertex index from the mesh on skin/slot (requiring at least 3 vertices to remain),
// updates triangles and weights, fills any interior hole deterministically, and synchronizes all
// animations' SlotTimeline.Deform keyframes so the rig remains valid.
func (e *Editor) DeleteRigMeshVertex(skin, slot string, index int) error {
	return e.editRig("Delete mesh vertex", func(sd *skeletal.SkeletonData, st *rigState) error {
		rSkin, rSlot, att, _, err := lookupMeshForEdit(sd, st, skin, slot)
		if err != nil {
			return err
		}
		m := att.Mesh
		nVerts := len(m.Vertices) / 2
		if index < 0 || index >= nVerts {
			return fmt.Errorf("editor: mesh vertex %d out of range [0, %d)", index, nVerts)
		}
		if nVerts <= 3 {
			return errors.New("editor: mesh must keep at least 3 vertices")
		}

		// Collect triangles not referencing index, and directed boundary edges of the star around index.
		hadTris := len(m.Triangles) >= 3
		target := uint16(index)
		kept := make([]uint16, 0, len(m.Triangles))
		var holeEdges []rigMeshDirEdge
		for i := 0; i+2 < len(m.Triangles); i += 3 {
			i0, i1, i2 := m.Triangles[i], m.Triangles[i+1], m.Triangles[i+2]
			switch {
			case i0 == target:
				holeEdges = append(holeEdges, rigMeshDirEdge{i1, i2})
			case i1 == target:
				holeEdges = append(holeEdges, rigMeshDirEdge{i2, i0})
			case i2 == target:
				holeEdges = append(holeEdges, rigMeshDirEdge{i0, i1})
			default:
				kept = append(kept, i0, i1, i2)
			}
		}

		// If the removed vertex's star formed a closed ring, ear-clip the hole before remapping indices.
		if ring, closed := buildClosedHoleRing(holeEdges); closed && len(ring) >= 3 {
			filled := earClipRingIndices(m.Vertices, ring)
			kept = append(kept, filled...)
		}

		// Remove vertex from Vertices, UVs, Weights.
		m.Vertices = slices.Delete(m.Vertices, 2*index, 2*index+2)
		m.UVs = slices.Delete(m.UVs, 2*index, 2*index+2)
		m.Weights = slices.Delete(m.Weights, index, index+1)

		// Remap triangle indices > index down by 1.
		for i, v := range kept {
			if v > target {
				kept[i] = v - 1
			}
		}
		if len(kept) < 3 {
			kept = delaunayTriangulate2D(m.Vertices)
		}
		if hadTris && len(kept) < 3 {
			return errors.New("editor: deleting vertex leaves degenerate mesh with no valid triangles")
		}
		m.Triangles = kept

		// Synchronize SlotTimeline.Deform across all animations for this slot.
		for _, anim := range sd.Animations {
			if anim == nil || anim.Slots == nil {
				continue
			}
			tl, ok := anim.Slots[rSlot]
			if !ok || len(tl.Deform) == 0 {
				continue
			}
			changed := false
			for di := range tl.Deform {
				offs := tl.Deform[di].Offsets
				if len(offs) == 2*nVerts {
					tl.Deform[di].Offsets = slices.Delete(offs, 2*index, 2*index+2)
					changed = true
				}
			}
			if changed {
				anim.Slots[rSlot] = tl
			}
		}

		// Update selected vertex indices.
		if len(st.selectedVertices) > 0 {
			nextSel := make([]int, 0, len(st.selectedVertices))
			for _, v := range st.selectedVertices {
				if v == index {
					continue
				}
				if v > index {
					v--
				}
				nextSel = append(nextSel, v)
			}
			st.selectedVertices = nextSel
		}

		sd.Skins[rSkin][rSlot] = att
		return nil
	})
}

// AddMeshTriangle appends a validated, non-degenerate triangle (i0, i1, i2) to the mesh on skin/slot
// (normalizing winding to positive CW in Y-down screen space) as an undoable command.
func (e *Editor) AddMeshTriangle(skin, slot string, i0, i1, i2 int) error {
	return e.editRig("Add mesh triangle", func(sd *skeletal.SkeletonData, st *rigState) error {
		rSkin, rSlot, att, _, err := lookupMeshForEdit(sd, st, skin, slot)
		if err != nil {
			return err
		}
		m := att.Mesh
		nVerts := len(m.Vertices) / 2
		if i0 < 0 || i0 >= nVerts || i1 < 0 || i1 >= nVerts || i2 < 0 || i2 >= nVerts {
			return fmt.Errorf("editor: triangle indices (%d, %d, %d) out of range [0, %d)", i0, i1, i2, nVerts)
		}
		if i0 == i1 || i1 == i2 || i2 == i0 {
			return fmt.Errorf("editor: triangle indices (%d, %d, %d) must be distinct", i0, i1, i2)
		}
		area2 := triSignedArea2(
			float64(m.Vertices[2*i0]), float64(m.Vertices[2*i0+1]),
			float64(m.Vertices[2*i1]), float64(m.Vertices[2*i1+1]),
			float64(m.Vertices[2*i2]), float64(m.Vertices[2*i2+1]),
		)
		if math.Abs(area2) <= 1e-6 {
			return fmt.Errorf("editor: triangle (%d, %d, %d) is degenerate (zero area)", i0, i1, i2)
		}
		if area2 < 0 {
			i1, i2 = i2, i1
		}
		u0, u1, u2 := uint16(i0), uint16(i1), uint16(i2)
		key := canonicalTriKey(u0, u1, u2)
		for i := 0; i+2 < len(m.Triangles); i += 3 {
			if canonicalTriKey(m.Triangles[i], m.Triangles[i+1], m.Triangles[i+2]) == key {
				return fmt.Errorf("editor: triangle (%d, %d, %d) already exists", i0, i1, i2)
			}
		}
		m.Triangles = append(m.Triangles, u0, u1, u2)
		sd.Skins[rSkin][rSlot] = att
		return nil
	})
}

// RemoveMeshTriangle removes triangle triIndex from the mesh on skin/slot as an undoable command.
func (e *Editor) RemoveMeshTriangle(skin, slot string, triIndex int) error {
	return e.editRig("Remove mesh triangle", func(sd *skeletal.SkeletonData, st *rigState) error {
		rSkin, rSlot, att, _, err := lookupMeshForEdit(sd, st, skin, slot)
		if err != nil {
			return err
		}
		m := att.Mesh
		nTris := len(m.Triangles) / 3
		if triIndex < 0 || triIndex >= nTris {
			return fmt.Errorf("editor: mesh triangle %d out of range [0, %d)", triIndex, nTris)
		}
		m.Triangles = slices.Delete(m.Triangles, 3*triIndex, 3*triIndex+3)
		sd.Skins[rSkin][rSlot] = att
		return nil
	})
}

// RetriangulateMesh deterministically re-triangulates all vertices of the mesh on skin/slot using
// 2D Delaunay triangulation while preserving vertex positions, UVs, weights, and deform keyframes.
func (e *Editor) RetriangulateMesh(skin, slot string) error {
	return e.editRig("Retriangulate mesh", func(sd *skeletal.SkeletonData, st *rigState) error {
		rSkin, rSlot, att, _, err := lookupMeshForEdit(sd, st, skin, slot)
		if err != nil {
			return err
		}
		m := att.Mesh
		if len(m.Vertices)/2 < 3 {
			return errors.New("editor: mesh needs at least 3 vertices to triangulate")
		}
		tris := delaunayTriangulate2D(m.Vertices)
		if len(tris) < 3 {
			return errors.New("editor: retriangulation produced no valid non-degenerate triangles")
		}
		m.Triangles = tris
		sd.Skins[rSkin][rSlot] = att
		return nil
	})
}

// SetMeshVertexUV updates the normalized UV coordinates (u, v) of vertex index on skin/slot as an undoable command.
func (e *Editor) SetMeshVertexUV(skin, slot string, index int, u, v float32) error {
	if !isFiniteFloat32(u) || !isFiniteFloat32(v) {
		return errors.New("editor: mesh vertex UV must be finite")
	}
	return e.editRig("Set mesh vertex UV", func(sd *skeletal.SkeletonData, st *rigState) error {
		rSkin, rSlot, att, _, err := lookupMeshForEdit(sd, st, skin, slot)
		if err != nil {
			return err
		}
		nVerts := len(att.Mesh.Vertices) / 2
		if index < 0 || index >= nVerts {
			return fmt.Errorf("editor: mesh vertex %d out of range [0, %d)", index, nVerts)
		}
		att.Mesh.UVs[2*index] = cleanZero32(u)
		att.Mesh.UVs[2*index+1] = cleanZero32(v)
		sd.Skins[rSkin][rSlot] = att
		return nil
	})
}

// --- Bone Weight Assignment & Painting ---

// RigMeshBoundBones returns the sorted list of bone names bound to the mesh on skin/slot
// (combining explicitly bound bones and any bones referenced in the mesh's vertex weights).
func (e *Editor) RigMeshBoundBones(skin, slot string) []string {
	if !e.RigOpen() {
		return nil
	}
	rSkin, rSlot, att, _, err := lookupMeshForEdit(e.rig.data, e.rig, skin, slot)
	if err != nil {
		return nil
	}
	return collectBoundBones(e.rig.data, e.rig, rSkin, rSlot, att.Mesh)
}

func collectBoundBones(sd *skeletal.SkeletonData, st *rigState, skin, slot string, m *skeletal.MeshAttachment) []string {
	seen := make(map[string]bool)
	if st != nil && st.meshBoundBones != nil {
		for _, bn := range st.meshBoundBones[rigMeshKey(skin, slot)] {
			if findRigBone(sd, bn) >= 0 {
				seen[bn] = true
			}
		}
	}
	if m != nil {
		for _, ws := range m.Weights {
			for _, w := range ws {
				if w.Weight > 0 && findRigBone(sd, w.Bone) >= 0 {
					seen[w.Bone] = true
				}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for bn := range seen {
		out = append(out, bn)
	}
	slices.Sort(out)
	return out
}

// BindRigMeshBone binds bone to the mesh on skin/slot so it is included in auto-binding and weight painting.
func (e *Editor) BindRigMeshBone(skin, slot, bone string) error {
	return e.editRig("Bind bone "+bone+" to mesh", func(sd *skeletal.SkeletonData, st *rigState) error {
		rSkin, rSlot, att, _, err := lookupMeshForEdit(sd, st, skin, slot)
		if err != nil {
			return err
		}
		if findRigBone(sd, bone) < 0 {
			return fmt.Errorf("editor: unknown bone %q", bone)
		}
		bound := collectBoundBones(sd, st, rSkin, rSlot, att.Mesh)
		if !slices.Contains(bound, bone) {
			bound = append(bound, bone)
			slices.Sort(bound)
		}
		if st.meshBoundBones == nil {
			st.meshBoundBones = make(map[string][]string)
		}
		st.meshBoundBones[rigMeshKey(rSkin, rSlot)] = bound
		st.weightBone = bone
		return nil
	})
}

// UnbindRigMeshBone removes bone from the mesh on skin/slot and redistributes its weights on every
// vertex (normalized to top-4 summing to 1.0) as an undoable command.
func (e *Editor) UnbindRigMeshBone(skin, slot, bone string) error {
	return e.editRig("Unbind bone "+bone+" from mesh", func(sd *skeletal.SkeletonData, st *rigState) error {
		rSkin, rSlot, att, si, err := lookupMeshForEdit(sd, st, skin, slot)
		if err != nil {
			return err
		}
		if findRigBone(sd, bone) < 0 {
			return fmt.Errorf("editor: unknown bone %q", bone)
		}
		bound := collectBoundBones(sd, st, rSkin, rSlot, att.Mesh)
		remaining := make([]string, 0, len(bound))
		for _, bn := range bound {
			if bn != bone {
				remaining = append(remaining, bn)
			}
		}
		fallback := sd.Slots[si].Bone
		if fallback == bone {
			if len(remaining) > 0 {
				fallback = remaining[0]
			} else {
				return fmt.Errorf("editor: cannot unbind the only bone %q from mesh on slot %q", bone, rSlot)
			}
		}
		m := att.Mesh
		for vi, ws := range m.Weights {
			filtered := make([]skeletal.MeshWeight, 0, len(ws))
			for _, w := range ws {
				if w.Bone != bone {
					filtered = append(filtered, w)
				}
			}
			m.Weights[vi] = normalizeMeshWeights(filtered, fallback)
		}
		if st.meshBoundBones == nil {
			st.meshBoundBones = make(map[string][]string)
		}
		if !slices.Contains(remaining, fallback) {
			remaining = append(remaining, fallback)
			slices.Sort(remaining)
		}
		st.meshBoundBones[rigMeshKey(rSkin, rSlot)] = remaining
		if st.weightBone == bone {
			st.weightBone = fallback
		}
		sd.Skins[rSkin][rSlot] = att
		return nil
	})
}

// SetRigMeshVertexWeights sets and normalizes (top-4 summing to 1.0) the bone weights of vertex index on skin/slot.
func (e *Editor) SetRigMeshVertexWeights(skin, slot string, index int, weights []skeletal.MeshWeight) error {
	if len(weights) == 0 {
		return errors.New("editor: mesh vertex requires at least one bone weight")
	}
	for _, w := range weights {
		if !isFiniteFloat32(w.Weight) || w.Weight < 0 {
			return fmt.Errorf("editor: invalid weight %v for bone %q", w.Weight, w.Bone)
		}
	}
	return e.editRig("Set mesh vertex weights", func(sd *skeletal.SkeletonData, st *rigState) error {
		rSkin, rSlot, att, si, err := lookupMeshForEdit(sd, st, skin, slot)
		if err != nil {
			return err
		}
		m := att.Mesh
		nVerts := len(m.Vertices) / 2
		if index < 0 || index >= nVerts {
			return fmt.Errorf("editor: mesh vertex %d out of range [0, %d)", index, nVerts)
		}
		var positive bool
		for _, w := range weights {
			if findRigBone(sd, w.Bone) < 0 {
				return fmt.Errorf("editor: unknown bone %q", w.Bone)
			}
			if w.Weight > 0 {
				positive = true
			}
		}
		if !positive {
			return errors.New("editor: mesh vertex weights must include a positive weight")
		}
		m.Weights[index] = normalizeMeshWeights(weights, sd.Slots[si].Bone)
		sd.Skins[rSkin][rSlot] = att
		return nil
	})
}

// AutoBindMeshWeights computes automatic inverse-distance (bone-segment distance) bind weights
// across bones for every vertex of the mesh on skin/slot, enforcing normalization to top-4
// weights per vertex summing to 1.0 as an undoable command.
// When bones is empty, it uses the mesh's bound bones if more than one bone is bound, or all rig bones otherwise.
func (e *Editor) AutoBindMeshWeights(skin, slot string, bones []string) error {
	return e.editRig("Auto-bind mesh weights", func(sd *skeletal.SkeletonData, st *rigState) error {
		rSkin, rSlot, att, si, err := lookupMeshForEdit(sd, st, skin, slot)
		if err != nil {
			return err
		}
		candidates := make([]string, 0, len(bones))
		if len(bones) > 0 {
			seen := make(map[string]bool, len(bones))
			for _, bn := range bones {
				if findRigBone(sd, bn) < 0 {
					return fmt.Errorf("editor: unknown bone %q", bn)
				}
				if !seen[bn] {
					seen[bn] = true
					candidates = append(candidates, bn)
				}
			}
		} else {
			bound := collectBoundBones(sd, st, rSkin, rSlot, att.Mesh)
			if len(bound) > 1 {
				candidates = bound
			} else {
				for _, b := range sd.Bones {
					candidates = append(candidates, b.Name)
				}
			}
		}
		if len(candidates) == 0 {
			return errors.New("editor: no bones available for auto-binding")
		}
		slices.Sort(candidates)

		bindBones := computeRigBindBones(sd)
		slotBind := composeBoneLocal(bindBones[sd.Slots[si].Bone], att.X, att.Y, att.Rotation, att.ScaleX, att.ScaleY)
		slotBindAff := rigAffineFromBone(slotBind)

		type boneSeg struct {
			name string
			a, b math2d.Vec2
		}
		segs := make([]boneSeg, len(candidates))
		for i, bn := range candidates {
			bi := findRigBone(sd, bn)
			wb := bindBones[bn]
			origin := math2d.Vec2{X: wb.X, Y: wb.Y}
			tip := boneTipWorld(wb, sd.Bones[bi].Length)
			segs[i] = boneSeg{name: bn, a: origin, b: tip}
		}

		m := att.Mesh
		nVerts := len(m.Vertices) / 2
		slotBone := sd.Slots[si].Bone
		const idwEps = 1.0
		for vi := range nVerts {
			lx, ly := float64(m.Vertices[2*vi]), float64(m.Vertices[2*vi+1])
			wx := float32(slotBindAff.a*lx + slotBindAff.c*ly + slotBindAff.tx)
			wy := float32(slotBindAff.b*lx + slotBindAff.d*ly + slotBindAff.ty)
			pt := math2d.Vec2{X: wx, Y: wy}
			raw := make([]skeletal.MeshWeight, len(segs))
			for j, seg := range segs {
				d := float64(rigPointToSegmentDist(pt, seg.a, seg.b))
				raw[j] = skeletal.MeshWeight{
					Bone:   seg.name,
					Weight: float32(1.0 / (d*d + idwEps)),
				}
			}
			m.Weights[vi] = normalizeMeshWeights(raw, slotBone)
		}

		if st.meshBoundBones == nil {
			st.meshBoundBones = make(map[string][]string)
		}
		st.meshBoundBones[rigMeshKey(rSkin, rSlot)] = slices.Clone(candidates)
		sd.Skins[rSkin][rSlot] = att
		return nil
	})
}

// RigWeightStrokeActive reports whether an interactive bone-weight paint or smooth stroke is active.
func (e *Editor) RigWeightStrokeActive() bool {
	return e.RigOpen() && e.rig.weightStroke.active
}

// BeginRigWeightStroke begins a coalesced interactive bone-weight paint or smooth brush stroke.
// Empty skin, slot, or bone names default to the active skin, selected slot, and active weight bone.
func (e *Editor) BeginRigWeightStroke(skin, slot, bone string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	if !e.RigOpen() {
		return ErrNoRig
	}
	e.CancelRigDrag()
	if e.rig.weightStroke.active {
		e.CancelRigWeightStroke()
	}
	e.stopRigLoop()

	rSkin, rSlot, _, _, err := lookupMeshForEdit(e.rig.data, e.rig, skin, slot)
	if err != nil {
		return err
	}
	brush := e.RigWeightBrush()
	if bone == "" {
		bone = e.RigWeightBone()
	}
	if brush.Mode != RigBrushSmoothWeight {
		if bone == "" || findRigBone(e.rig.data, bone) < 0 {
			return fmt.Errorf("editor: unknown weight target bone %q", bone)
		}
	} else if bone != "" && findRigBone(e.rig.data, bone) < 0 {
		return fmt.Errorf("editor: unknown weight target bone %q", bone)
	}

	e.rig.weightStroke = rigWeightStrokeState{
		active:    true,
		skinName:  rSkin,
		slotName:  rSlot,
		boneName:  bone,
		brush:     brush,
		startSnap: e.rig.snapshot(),
	}
	e.Status = brush.Mode.String()
	e.notify()
	return nil
}

// PaintRigWeightAt applies one brush dab at rig canvas coordinates (canvasX, canvasY) during an active stroke.
// Returns true if any vertex weight changed.
func (e *Editor) PaintRigWeightAt(canvasX, canvasY float32) bool {
	if !e.RigWeightStrokeActive() || !isFiniteFloat32(canvasX) || !isFiniteFloat32(canvasY) {
		return false
	}
	ws := &e.rig.weightStroke
	ws.cursor = math2d.Vec2{X: canvasX, Y: canvasY}
	ws.hasCursor = true

	rSkin, rSlot, att, si, err := lookupMeshForEdit(e.rig.data, e.rig, ws.skinName, ws.slotName)
	if err != nil || e.rig.skel == nil {
		return false
	}
	deformed, _, ok := e.rig.skel.DeformedMesh(rSlot, nil)
	if !ok || len(deformed) != len(att.Mesh.Vertices) {
		return false
	}
	wx, wy := e.RigCanvasToWorld(canvasX, canvasY)
	brush := ws.brush
	radius := float64(brush.Radius)
	strength := float64(brush.Strength)
	if radius <= 0 || strength <= 0 {
		return false
	}
	m := att.Mesh
	nVerts := len(m.Vertices) / 2
	slotBone := e.rig.data.Slots[si].Bone
	changed := false

	switch brush.Mode {
	case RigBrushSmoothWeight:
		adj := buildMeshVertexAdjacency(nVerts, m.Triangles)
		snapshotWeights := make([][]skeletal.MeshWeight, nVerts)
		for i := range nVerts {
			snapshotWeights[i] = slices.Clone(m.Weights[i])
		}
		for vi := range nVerts {
			neighbors := adj[vi]
			if len(neighbors) == 0 {
				continue
			}
			dist := math.Hypot(float64(deformed[2*vi]-wx), float64(deformed[2*vi+1]-wy))
			if dist > radius {
				continue
			}
			t := 1.0 - dist/radius
			falloff := t * t * (3.0 - 2.0*t)
			alpha := min(max(falloff*strength, 0), 1)
			if alpha <= 0 {
				continue
			}
			avg := make(map[string]float64)
			invN := 1.0 / float64(len(neighbors))
			for _, nb := range neighbors {
				for _, bw := range snapshotWeights[nb] {
					avg[bw.Bone] += float64(bw.Weight) * invN
				}
			}
			cur := make(map[string]float64, len(snapshotWeights[vi]))
			for _, bw := range snapshotWeights[vi] {
				cur[bw.Bone] += float64(bw.Weight)
			}
			bones := make(map[string]struct{}, len(cur)+len(avg))
			for bn := range cur {
				bones[bn] = struct{}{}
			}
			for bn := range avg {
				bones[bn] = struct{}{}
			}
			blended := make([]skeletal.MeshWeight, 0, len(bones))
			for bn := range bones {
				v := cur[bn]*(1.0-alpha) + avg[bn]*alpha
				if v > 0 {
					blended = append(blended, skeletal.MeshWeight{Bone: bn, Weight: float32(v)})
				}
			}
			next := normalizeMeshWeights(blended, slotBone)
			if !meshWeightsEqual(m.Weights[vi], next) {
				m.Weights[vi] = next
				changed = true
			}
		}

	default:
		subtract := brush.Mode == RigBrushSubtractWeight || brush.Subtract
		targetBone := ws.boneName
		if targetBone == "" || findRigBone(e.rig.data, targetBone) < 0 {
			return false
		}
		fallbackBone := slotBone
		if fallbackBone == targetBone {
			// Pick another bone if available so subtracting the slot bone shifts influence cleanly.
			if bi := findRigBone(e.rig.data, targetBone); bi >= 0 && e.rig.data.Bones[bi].Parent != "" {
				fallbackBone = e.rig.data.Bones[bi].Parent
			} else {
				for _, b := range e.rig.data.Bones {
					if b.Name != targetBone {
						fallbackBone = b.Name
						break
					}
				}
			}
		}
		for vi := range nVerts {
			dist := math.Hypot(float64(deformed[2*vi]-wx), float64(deformed[2*vi+1]-wy))
			if dist > radius {
				continue
			}
			t := 1.0 - dist/radius
			falloff := t * t * (3.0 - 2.0*t)
			alpha := min(max(falloff*strength, 0), 1)
			if alpha <= 0 {
				continue
			}
			cur := 0.0
			otherSum := 0.0
			for _, bw := range m.Weights[vi] {
				if bw.Bone == targetBone {
					cur += float64(bw.Weight)
				} else {
					otherSum += float64(bw.Weight)
				}
			}
			var targetW float64
			if subtract {
				if cur <= 0 {
					continue
				}
				targetW = max(0.0, cur-alpha)
			} else {
				if cur >= 1.0-1e-6 {
					continue
				}
				targetW = min(1.0, cur+alpha)
			}
			rem := 1.0 - targetW
			raw := make([]skeletal.MeshWeight, 0, len(m.Weights[vi])+1)
			if targetW > 1e-6 {
				raw = append(raw, skeletal.MeshWeight{Bone: targetBone, Weight: float32(targetW)})
			}
			if rem > 1e-6 {
				if otherSum > 1e-6 {
					scale := rem / otherSum
					for _, bw := range m.Weights[vi] {
						if bw.Bone != targetBone && bw.Weight > 0 {
							raw = append(raw, skeletal.MeshWeight{Bone: bw.Bone, Weight: float32(float64(bw.Weight) * scale)})
						}
					}
				} else if fallbackBone != targetBone {
					raw = append(raw, skeletal.MeshWeight{Bone: fallbackBone, Weight: float32(rem)})
				} else {
					raw = []skeletal.MeshWeight{{Bone: targetBone, Weight: 1}}
				}
			}
			next := normalizeMeshWeights(raw, fallbackBone)
			if !meshWeightsEqual(m.Weights[vi], next) {
				m.Weights[vi] = next
				changed = true
			}
		}
		if changed && !subtract {
			if e.rig.meshBoundBones == nil {
				e.rig.meshBoundBones = make(map[string][]string)
			}
			key := rigMeshKey(rSkin, rSlot)
			if !slices.Contains(e.rig.meshBoundBones[key], targetBone) {
				e.rig.meshBoundBones[key] = append(e.rig.meshBoundBones[key], targetBone)
				slices.Sort(e.rig.meshBoundBones[key])
			}
		}
	}

	if changed {
		e.rig.data.Skins[rSkin][rSlot] = att
		e.rig.dirty = true
		e.rebuildRigPreview()
	}
	e.notify()
	return changed
}

// EndRigWeightStroke finishes the active weight brush stroke and commits a single coalesced undo command
// if any vertex weights changed. If no weights changed, it restores the pre-stroke state and pushes zero undo entries.
func (e *Editor) EndRigWeightStroke() bool {
	if !e.RigWeightStrokeActive() {
		return false
	}
	st := e.rig.weightStroke
	e.rig.weightStroke = rigWeightStrokeState{}
	before := st.startSnap
	after := e.rig.snapshot()
	after.dirty = true

	beforeBytes, errB := skeletal.Encode(before.data)
	afterBytes, errA := skeletal.Encode(after.data)
	if errA != nil || (errB == nil && string(beforeBytes) == string(afterBytes)) {
		e.applyRigState(before, "Ready")
		e.notify()
		return false
	}

	label := st.brush.Mode.String() + " " + st.slotName
	if st.boneName != "" && st.brush.Mode != RigBrushSmoothWeight {
		label += " (" + st.boneName + ")"
	}
	e.applyRigState(before, label)
	e.History.Execute(&swapRigCmd{
		ed:     e,
		label:  label,
		before: before,
		after:  after,
	})
	return true
}

// CancelRigWeightStroke aborts the active weight brush stroke and restores the pre-stroke snapshot without recording history.
func (e *Editor) CancelRigWeightStroke() bool {
	if !e.RigWeightStrokeActive() {
		return false
	}
	st := e.rig.weightStroke
	e.rig.weightStroke = rigWeightStrokeState{}
	if st.startSnap != nil {
		e.applyRigState(st.startSnap, "Cancelled "+st.brush.Mode.String())
		e.notify()
	}
	return true
}

// --- FFD Deform Keyframing ---

// KeyRigSlotDeform records or updates a SlotTimeline.Deform keyframe on slot at time at in anim as an undoable command.
// Passing nil or empty offsets records a zero-deformation keyframe; otherwise offsets must hold one finite x/y pair per mesh vertex.
func (e *Editor) KeyRigSlotDeform(anim, slot string, at time.Duration, offsets []float32, curve skeletal.CurveType, bezier [4]float32) error {
	if err := checkRigTime(at); err != nil {
		return err
	}
	if err := checkRigCurve(curve, bezier); err != nil {
		return err
	}
	for i, v := range offsets {
		if !isFiniteFloat32(v) {
			return fmt.Errorf("editor: deform offset %d must be finite", i)
		}
	}
	return e.editRig("Key "+slot+" deform", func(sd *skeletal.SkeletonData, _ *rigState) error {
		a, ok := sd.Animations[anim]
		if !ok || a == nil {
			return fmt.Errorf("editor: unknown animation %q", anim)
		}
		if findRigSlot(sd, slot) < 0 {
			return fmt.Errorf("editor: unknown slot %q", slot)
		}
		if a.Slots == nil {
			a.Slots = make(map[string]skeletal.SlotTimeline)
		}
		var cleaned []float32
		if len(offsets) > 0 {
			cleaned = make([]float32, len(offsets))
			for i, v := range offsets {
				cleaned[i] = cleanZero32(v)
			}
		}
		tl := a.Slots[slot]
		tl.Deform = upsertDeformKey(tl.Deform, skeletal.DeformKeyframe{
			Time:    at,
			Offsets: cleaned,
			Curve:   curve,
			Bezier:  bezier,
		})
		a.Slots[slot] = tl
		if at > a.Duration {
			a.Duration = at
		}
		return nil
	})
}

// ClearRigDeformKeyframe deletes the SlotTimeline.Deform keyframe on slot at exact timestamp at in anim as an undoable command.
func (e *Editor) ClearRigDeformKeyframe(anim, slot string, at time.Duration) error {
	return e.editRig("Clear "+slot+" deform key", func(sd *skeletal.SkeletonData, _ *rigState) error {
		a, ok := sd.Animations[anim]
		if !ok || a == nil {
			return fmt.Errorf("editor: unknown animation %q", anim)
		}
		tl, ok := a.Slots[slot]
		if !ok || len(tl.Deform) == 0 {
			return fmt.Errorf("editor: animation %q slot %q has no deform keyframes", anim, slot)
		}
		idx, found := slices.BinarySearchFunc(tl.Deform, at, func(k skeletal.DeformKeyframe, t time.Duration) int {
			if k.Time < t {
				return -1
			}
			if k.Time > t {
				return 1
			}
			return 0
		})
		if !found {
			return fmt.Errorf("editor: animation %q slot %q has no deform keyframe at %v", anim, slot, at)
		}
		tl.Deform = slices.Delete(tl.Deform, idx, idx+1)
		if len(tl.Attachment) == 0 && len(tl.Alpha) == 0 && len(tl.Color) == 0 && len(tl.Deform) == 0 {
			delete(a.Slots, slot)
			if len(a.Slots) == 0 {
				a.Slots = nil
			}
		} else {
			a.Slots[slot] = tl
		}
		return nil
	})
}

// ResetRigDeformVertices resets FFD deform offsets at time at in anim for indices (or all vertices when indices is empty),
// recording a single undoable command.
func (e *Editor) ResetRigDeformVertices(anim, slot string, at time.Duration, indices []int) error {
	if err := checkRigTime(at); err != nil {
		return err
	}
	return e.editRig("Reset "+slot+" deform", func(sd *skeletal.SkeletonData, st *rigState) error {
		a, ok := sd.Animations[anim]
		if !ok || a == nil {
			return fmt.Errorf("editor: unknown animation %q", anim)
		}
		_, rSlot, att, _, err := lookupMeshForEdit(sd, st, "", slot)
		if err != nil {
			return err
		}
		nVerts := len(att.Mesh.Vertices) / 2
		if a.Slots == nil {
			a.Slots = make(map[string]skeletal.SlotTimeline)
		}
		tl := a.Slots[rSlot]
		curve, bezier := deformKeyCurveAt(tl.Deform, at)

		if len(indices) == 0 {
			tl.Deform = upsertDeformKey(tl.Deform, skeletal.DeformKeyframe{
				Time:    at,
				Offsets: nil,
				Curve:   curve,
				Bezier:  bezier,
			})
		} else {
			for _, idx := range indices {
				if idx < 0 || idx >= nVerts {
					return fmt.Errorf("editor: mesh vertex %d out of range [0, %d)", idx, nVerts)
				}
			}
			offs := sampleRigDeformOffsets(tl.Deform, at, len(att.Mesh.Vertices))
			for _, idx := range indices {
				offs[2*idx] = 0
				offs[2*idx+1] = 0
			}
			allZero := true
			for _, v := range offs {
				if v != 0 {
					allZero = false
					break
				}
			}
			if allZero {
				offs = nil
			}
			tl.Deform = upsertDeformKey(tl.Deform, skeletal.DeformKeyframe{
				Time:    at,
				Offsets: offs,
				Curve:   curve,
				Bezier:  bezier,
			})
		}
		a.Slots[rSlot] = tl
		if at > a.Duration {
			a.Duration = at
		}
		return nil
	})
}

func upsertDeformKey(keys []skeletal.DeformKeyframe, k skeletal.DeformKeyframe) []skeletal.DeformKeyframe {
	idx, found := slices.BinarySearchFunc(keys, k.Time, func(a skeletal.DeformKeyframe, t time.Duration) int {
		if a.Time < t {
			return -1
		}
		if a.Time > t {
			return 1
		}
		return 0
	})
	if found {
		keys[idx] = k
		return keys
	}
	return slices.Insert(keys, idx, k)
}

func deformKeyCurveAt(keys []skeletal.DeformKeyframe, at time.Duration) (skeletal.CurveType, [4]float32) {
	for _, k := range keys {
		if k.Time == at {
			return k.Curve, k.Bezier
		}
	}
	return skeletal.CurveLinear, [4]float32{}
}

// sampleRigDeformOffsets evaluates keys at t matching pkg/skeletal's sampleDeform interpolation.
func sampleRigDeformOffsets(keys []skeletal.DeformKeyframe, t time.Duration, nFloats int) []float32 {
	out := make([]float32, nFloats)
	n := len(keys)
	if n == 0 || nFloats == 0 {
		return out
	}
	if t <= keys[0].Time {
		copy(out, keys[0].Offsets)
		return out
	}
	if t >= keys[n-1].Time {
		copy(out, keys[n-1].Offsets)
		return out
	}
	i := sort.Search(n, func(j int) bool { return keys[j].Time > t }) - 1
	k0, k1 := keys[i], keys[i+1]
	span := k1.Time - k0.Time
	if span <= 0 {
		copy(out, k1.Offsets)
		return out
	}
	u := float32(t-k0.Time) / float32(span)
	p := evalRigCurve(k0.Curve, k0.Bezier, u)
	for j := range out {
		var a, b float32
		if j < len(k0.Offsets) {
			a = k0.Offsets[j]
		}
		if j < len(k1.Offsets) {
			b = k1.Offsets[j]
		}
		out[j] = cleanZero32(a + (b-a)*p)
	}
	return out
}

func evalRigCurve(ct skeletal.CurveType, bz [4]float32, u float32) float32 {
	switch ct {
	case skeletal.CurveStepped:
		return 0
	case skeletal.CurveBezier:
		return evalRigBezier(bz[0], bz[1], bz[2], bz[3], u)
	default:
		return u
	}
}

func evalRigBezier(cx1, cy1, cx2, cy2, x float32) float32 {
	if x <= 0 {
		return 0
	}
	if x >= 1 {
		return 1
	}
	ax := float64(3*cx1 - 3*cx2 + 1)
	bx := float64(3*cx2 - 6*cx1)
	cx := float64(3 * cx1)
	target := float64(x)
	lo, hi := 0.0, 1.0
	u := target
	for range 12 {
		xu := ((ax*u+bx)*u + cx) * u
		err := xu - target
		if math.Abs(err) < 1e-7 {
			break
		}
		if err < 0 {
			lo = u
		} else {
			hi = u
		}
		d := (3*ax*u+2*bx)*u + cx
		if math.Abs(d) > 1e-7 {
			next := u - err/d
			if next > lo && next < hi {
				u = next
				continue
			}
		}
		u = 0.5 * (lo + hi)
	}
	ay := float64(3*cy1 - 3*cy2 + 1)
	by := float64(3*cy2 - 6*cy1)
	cy := float64(3 * cy1)
	return float32(((ay*u+by)*u + cy) * u)
}

// --- Weight Normalization & Adjacency Helpers ---

func normalizeMeshWeights(ws []skeletal.MeshWeight, fallbackBone string) []skeletal.MeshWeight {
	accum := make(map[string]float64, len(ws))
	for _, w := range ws {
		if w.Bone == "" || !isFiniteFloat32(w.Weight) || w.Weight <= 0 {
			continue
		}
		accum[w.Bone] += float64(w.Weight)
	}
	type pair struct {
		bone string
		w    float64
	}
	list := make([]pair, 0, len(accum))
	for bn, v := range accum {
		if v > 0 {
			list = append(list, pair{bone: bn, w: v})
		}
	}
	if len(list) == 0 {
		return []skeletal.MeshWeight{{Bone: fallbackBone, Weight: 1}}
	}
	// Deterministic sort: descending weight, ascending bone name on tie.
	slices.SortFunc(list, func(a, b pair) int {
		if a.w > b.w {
			return -1
		}
		if a.w < b.w {
			return 1
		}
		if a.bone < b.bone {
			return -1
		}
		if a.bone > b.bone {
			return 1
		}
		return 0
	})
	if len(list) > RigMeshMaxWeights {
		list = list[:RigMeshMaxWeights]
	}
	total := 0.0
	for _, p := range list {
		total += p.w
	}
	if total <= 0 {
		return []skeletal.MeshWeight{{Bone: fallbackBone, Weight: 1}}
	}
	// Prune negligible weights based on their normalized ratio (always keeping the strongest bone)
	// so valid small positive inputs (such as distant IDW weights) normalize cleanly while extreme
	// ratios never emit Weight: 0 ghost entries.
	kept := make([]pair, 0, len(list))
	keptTotal := 0.0
	for i, p := range list {
		if i > 0 && p.w/total <= 1e-6 {
			continue
		}
		kept = append(kept, p)
		keptTotal += p.w
	}
	if len(kept) == 0 || keptTotal <= 0 {
		return []skeletal.MeshWeight{{Bone: fallbackBone, Weight: 1}}
	}
	out := make([]skeletal.MeshWeight, 0, len(kept))
	var sum32 float32
	for _, p := range kept {
		w := cleanZero32(float32(p.w / keptTotal))
		if w <= 0 && len(out) > 0 {
			continue
		}
		out = append(out, skeletal.MeshWeight{Bone: p.bone, Weight: w})
		sum32 += w
	}
	if len(out) == 0 {
		return []skeletal.MeshWeight{{Bone: fallbackBone, Weight: 1}}
	}
	if out[0].Weight <= 0 {
		out[0].Weight = 1
		out = out[:1]
	} else if diff := 1.0 - sum32; diff != 0 {
		out[0].Weight = cleanZero32(out[0].Weight + diff)
	}
	return out
}

func meshWeightsEqual(a, b []skeletal.MeshWeight) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Bone != b[i].Bone || math.Abs(float64(a[i].Weight-b[i].Weight)) > 1e-6 {
			return false
		}
	}
	return true
}

func meshVertexBoneWeight(m *skeletal.MeshAttachment, vi int, bone string) float32 {
	if m == nil || bone == "" || vi < 0 || vi >= len(m.Weights) {
		return 0
	}
	var sum float32
	for _, w := range m.Weights[vi] {
		if w.Bone == bone {
			sum += w.Weight
		}
	}
	return min(max(sum, 0), 1)
}

func blendTwoWeights(wa, wb []skeletal.MeshWeight, fa, fb float32, fallbackBone string) []skeletal.MeshWeight {
	raw := make([]skeletal.MeshWeight, 0, len(wa)+len(wb))
	for _, w := range wa {
		raw = append(raw, skeletal.MeshWeight{Bone: w.Bone, Weight: w.Weight * fa})
	}
	for _, w := range wb {
		raw = append(raw, skeletal.MeshWeight{Bone: w.Bone, Weight: w.Weight * fb})
	}
	return normalizeMeshWeights(raw, fallbackBone)
}

func blendTriangleWeights(w0, w1, w2 []skeletal.MeshWeight, b0, b1, b2 float32, fallbackBone string) []skeletal.MeshWeight {
	raw := make([]skeletal.MeshWeight, 0, len(w0)+len(w1)+len(w2))
	for _, w := range w0 {
		if b0 > 0 {
			raw = append(raw, skeletal.MeshWeight{Bone: w.Bone, Weight: w.Weight * b0})
		}
	}
	for _, w := range w1 {
		if b1 > 0 {
			raw = append(raw, skeletal.MeshWeight{Bone: w.Bone, Weight: w.Weight * b1})
		}
	}
	for _, w := range w2 {
		if b2 > 0 {
			raw = append(raw, skeletal.MeshWeight{Bone: w.Bone, Weight: w.Weight * b2})
		}
	}
	return normalizeMeshWeights(raw, fallbackBone)
}

func buildMeshVertexAdjacency(nVerts int, tris []uint16) [][]int {
	adj := make([][]int, nVerts)
	add := func(u, v int) {
		if u == v || u < 0 || u >= nVerts || v < 0 || v >= nVerts {
			return
		}
		if !slices.Contains(adj[u], v) {
			adj[u] = append(adj[u], v)
		}
	}
	for i := 0; i+2 < len(tris); i += 3 {
		a, b, c := int(tris[i]), int(tris[i+1]), int(tris[i+2])
		add(a, b)
		add(b, a)
		add(b, c)
		add(c, b)
		add(c, a)
		add(a, c)
	}
	for i := range adj {
		slices.Sort(adj[i])
	}
	return adj
}

// --- Affine / Skinning Math for Exact Mesh & FFD Dragging ---

type rigAffine2D struct {
	a, b, c, d, tx, ty float64
}

func rigAffineFromBone(bt skeletal.BoneTransform) rigAffine2D {
	if bt.Rotation == 0 {
		return rigAffine2D{
			a:  float64(bt.ScaleX),
			d:  float64(bt.ScaleY),
			tx: float64(bt.X),
			ty: float64(bt.Y),
		}
	}
	sn, cs := math.Sincos(float64(bt.Rotation))
	return rigAffine2D{
		a:  cs * float64(bt.ScaleX),
		b:  sn * float64(bt.ScaleX),
		c:  -sn * float64(bt.ScaleY),
		d:  cs * float64(bt.ScaleY),
		tx: float64(bt.X),
		ty: float64(bt.Y),
	}
}

func rigInvertAffine(m rigAffine2D) (rigAffine2D, bool) {
	det := m.a*m.d - m.b*m.c
	if math.IsNaN(det) || math.IsInf(det, 0) || math.Abs(det) < 1e-9 {
		return rigAffine2D{}, false
	}
	invDet := 1.0 / det
	ia := m.d * invDet
	ib := -m.b * invDet
	ic := -m.c * invDet
	id := m.a * invDet
	return rigAffine2D{
		a:  ia,
		b:  ib,
		c:  ic,
		d:  id,
		tx: -(ia*m.tx + ic*m.ty),
		ty: -(ib*m.tx + id*m.ty),
	}, true
}

func rigMulAffine(p, q rigAffine2D) rigAffine2D {
	return rigAffine2D{
		a:  p.a*q.a + p.c*q.b,
		b:  p.b*q.a + p.d*q.b,
		c:  p.a*q.c + p.c*q.d,
		d:  p.b*q.c + p.d*q.d,
		tx: p.a*q.tx + p.c*q.ty + p.tx,
		ty: p.b*q.tx + p.d*q.ty + p.ty,
	}
}

// computeRigBindBones computes each bone's bind-pose world transform matching skeletal.SkeletonData.compile.
func computeRigBindBones(sd *skeletal.SkeletonData) map[string]skeletal.BoneTransform {
	out := make(map[string]skeletal.BoneTransform, len(sd.Bones))
	if sd == nil {
		return out
	}
	byName := make(map[string]skeletal.BoneData, len(sd.Bones))
	for _, b := range sd.Bones {
		byName[b.Name] = b
	}
	visiting := make(map[string]bool, len(sd.Bones))
	var eval func(name string) skeletal.BoneTransform
	eval = func(name string) skeletal.BoneTransform {
		if wb, ok := out[name]; ok {
			return wb
		}
		if visiting[name] {
			return skeletal.BoneTransform{ScaleX: 1, ScaleY: 1}
		}
		b, ok := byName[name]
		if !ok {
			return skeletal.BoneTransform{ScaleX: 1, ScaleY: 1}
		}
		visiting[name] = true
		parent := skeletal.BoneTransform{ScaleX: 1, ScaleY: 1}
		if b.Parent != "" {
			parent = eval(b.Parent)
		}
		wb := composeBoneLocal(parent, b.X, b.Y, b.Rotation, b.ScaleX, b.ScaleY)
		out[name] = wb
		return wb
	}
	for _, b := range sd.Bones {
		eval(b.Name)
	}
	return out
}

// computeRigVertexInvLinear computes the inverse 2x2 linear Jacobian [ia, ic, ib, id] mapping world
// displacement (dwx, dwy) to exact attachment-space displacement (dlx, dly) for vertex vi.
func computeRigVertexInvLinear(sd *skeletal.SkeletonData, skel *skeletal.Skeleton, slotName string, att skeletal.Attachment, vi int) ([4]float64, bool) {
	if sd == nil || skel == nil || att.Mesh == nil || vi < 0 || vi >= len(att.Mesh.Weights) {
		return [4]float64{}, false
	}
	si := findRigSlot(sd, slotName)
	if si < 0 {
		return [4]float64{}, false
	}
	bindBones := computeRigBindBones(sd)
	slotBind := composeBoneLocal(bindBones[sd.Slots[si].Bone], att.X, att.Y, att.Rotation, att.ScaleX, att.ScaleY)
	bindSlotAff := rigAffineFromBone(slotBind)

	var blended rigAffine2D
	for _, w := range att.Mesh.Weights[vi] {
		wb, ok := skel.WorldBone(w.Bone)
		if !ok {
			return [4]float64{}, false
		}
		bindInv, ok := rigInvertAffine(rigAffineFromBone(bindBones[w.Bone]))
		if !ok {
			return [4]float64{}, false
		}
		skin := rigMulAffine(rigAffineFromBone(wb), bindInv)
		fw := float64(w.Weight)
		blended.a += fw * skin.a
		blended.b += fw * skin.b
		blended.c += fw * skin.c
		blended.d += fw * skin.d
		blended.tx += fw * skin.tx
		blended.ty += fw * skin.ty
	}
	total := rigMulAffine(blended, bindSlotAff)
	inv, ok := rigInvertAffine(total)
	if !ok {
		return [4]float64{}, false
	}
	return [4]float64{inv.a, inv.c, inv.b, inv.d}, true
}

// --- 2D Geometry & Deterministic Delaunay Triangulation ---

func triSignedArea2(ax, ay, bx, by, cx, cy float64) float64 {
	return (bx-ax)*(cy-ay) - (by-ay)*(cx-ax)
}

func canonicalTriKey(a, b, c uint16) [3]uint16 {
	k := [3]uint16{a, b, c}
	if k[0] > k[1] {
		k[0], k[1] = k[1], k[0]
	}
	if k[1] > k[2] {
		k[1], k[2] = k[2], k[1]
	}
	if k[0] > k[1] {
		k[0], k[1] = k[1], k[0]
	}
	return k
}

func meshHasEdge(tris []uint16, a, b uint16) bool {
	for i := 0; i+2 < len(tris); i += 3 {
		v0, v1, v2 := tris[i], tris[i+1], tris[i+2]
		if (v0 == a && v1 == b) || (v1 == a && v0 == b) ||
			(v1 == a && v2 == b) || (v2 == a && v1 == b) ||
			(v2 == a && v0 == b) || (v0 == a && v2 == b) {
			return true
		}
	}
	return false
}

func splitTrianglesOnEdge(tris []uint16, a, b, mid uint16) []uint16 {
	out := make([]uint16, 0, len(tris)+6)
	for i := 0; i+2 < len(tris); i += 3 {
		v0, v1, v2 := tris[i], tris[i+1], tris[i+2]
		switch {
		case (v0 == a && v1 == b) || (v0 == b && v1 == a):
			out = append(out, v0, mid, v2, mid, v1, v2)
		case (v1 == a && v2 == b) || (v1 == b && v2 == a):
			out = append(out, v0, v1, mid, v0, mid, v2)
		case (v2 == a && v0 == b) || (v2 == b && v0 == a):
			out = append(out, v0, v1, mid, mid, v1, v2)
		default:
			out = append(out, v0, v1, v2)
		}
	}
	return out
}

func findContainingMeshTriangle(verts []float32, tris []uint16, x, y float32) (triIdx int, b0, b1, b2 float32, ok bool) {
	px, py := float64(x), float64(y)
	const eps = -1e-4
	for t := 0; t+2 < len(tris); t += 3 {
		i0, i1, i2 := int(tris[t]), int(tris[t+1]), int(tris[t+2])
		ax, ay := float64(verts[2*i0]), float64(verts[2*i0+1])
		bx, by := float64(verts[2*i1]), float64(verts[2*i1+1])
		cx, cy := float64(verts[2*i2]), float64(verts[2*i2+1])
		area := triSignedArea2(ax, ay, bx, by, cx, cy)
		if math.Abs(area) < 1e-8 {
			continue
		}
		w0 := triSignedArea2(px, py, bx, by, cx, cy) / area
		w1 := triSignedArea2(ax, ay, px, py, cx, cy) / area
		w2 := 1.0 - w0 - w1
		if w0 >= eps && w1 >= eps && w2 >= eps {
			w0 = max(w0, 0)
			w1 = max(w1, 0)
			w2 = max(w2, 0)
			s := w0 + w1 + w2
			return t / 3, float32(w0 / s), float32(w1 / s), float32(w2 / s), true
		}
	}
	return -1, 0, 0, 0, false
}

func extrapolateMeshVertexAttributes(m *skeletal.MeshAttachment, x, y float32, fallbackBone string) (u, v float32, weights []skeletal.MeshWeight) {
	nVerts := len(m.Vertices) / 2
	if nVerts == 0 {
		return 0, 0, []skeletal.MeshWeight{{Bone: fallbackBone, Weight: 1}}
	}
	// Find nearest vertex for weights.
	bestIdx := 0
	bestD2 := math.Inf(1)
	minX, maxX := float64(m.Vertices[0]), float64(m.Vertices[0])
	minY, maxY := float64(m.Vertices[1]), float64(m.Vertices[1])
	minU, maxU := float64(m.UVs[0]), float64(m.UVs[0])
	minV, maxV := float64(m.UVs[1]), float64(m.UVs[1])
	for i := range nVerts {
		vx, vy := float64(m.Vertices[2*i]), float64(m.Vertices[2*i+1])
		vu, vv := float64(m.UVs[2*i]), float64(m.UVs[2*i+1])
		d2 := (vx-float64(x))*(vx-float64(x)) + (vy-float64(y))*(vy-float64(y))
		if d2 < bestD2 {
			bestD2 = d2
			bestIdx = i
		}
		minX, maxX = min(minX, vx), max(maxX, vx)
		minY, maxY = min(minY, vy), max(maxY, vy)
		minU, maxU = min(minU, vu), max(maxU, vu)
		minV, maxV = min(minV, vv), max(maxV, vv)
	}
	uVal := float64(m.UVs[2*bestIdx])
	vVal := float64(m.UVs[2*bestIdx+1])
	if maxX > minX+1e-6 {
		uVal = minU + (float64(x)-minX)/(maxX-minX)*(maxU-minU)
	}
	if maxY > minY+1e-6 {
		vVal = minV + (float64(y)-minY)/(maxY-minY)*(maxV-minV)
	}
	u = cleanZero32(float32(min(max(uVal, 0), 1)))
	v = cleanZero32(float32(min(max(vVal, 0), 1)))
	weights = normalizeMeshWeights(m.Weights[bestIdx], fallbackBone)
	return u, v, weights
}

type rigMeshDirEdge struct{ a, b uint16 }

// buildClosedHoleRing chains directed edges (a -> b) from a removed vertex's star into a single closed ring.
func buildClosedHoleRing(edges []rigMeshDirEdge) ([]uint16, bool) {
	if len(edges) < 3 {
		return nil, false
	}
	nextMap := make(map[uint16]uint16, len(edges))
	for _, e := range edges {
		if _, dup := nextMap[e.a]; dup {
			return nil, false
		}
		nextMap[e.a] = e.b
	}
	start := edges[0].a
	ring := make([]uint16, 0, len(edges))
	visited := make(map[uint16]bool, len(edges))
	cur := start
	for i := range len(edges) {
		if visited[cur] {
			return nil, false
		}
		visited[cur] = true
		ring = append(ring, cur)
		nx, ok := nextMap[cur]
		if !ok {
			return nil, false
		}
		cur = nx
		if cur == start && i < len(edges)-1 {
			return nil, false
		}
	}
	if cur != start {
		return nil, false
	}
	return ring, true
}

// earClipRingIndices triangulates a simple closed ring of vertex indices into CW (Y-down) triangles.
func earClipRingIndices(verts []float32, ring []uint16) []uint16 {
	n := len(ring)
	if n < 3 {
		return nil
	}
	work := slices.Clone(ring)
	// Ensure CW winding in Y-down space (positive signed area).
	area2 := 0.0
	for i := range work {
		a, b := work[i], work[(i+1)%len(work)]
		area2 += float64(verts[2*a])*float64(verts[2*b+1]) - float64(verts[2*b])*float64(verts[2*a+1])
	}
	if area2 < 0 {
		slices.Reverse(work)
	}
	out := make([]uint16, 0, (n-2)*3)
	pointInTri := func(px, py, ax, ay, bx, by, cx, cy float64) bool {
		return triSignedArea2(ax, ay, bx, by, px, py) >= -1e-7 &&
			triSignedArea2(bx, by, cx, cy, px, py) >= -1e-7 &&
			triSignedArea2(cx, cy, ax, ay, px, py) >= -1e-7
	}
	for len(work) > 3 {
		clipped := false
		m := len(work)
		for i := range m {
			prev := work[(i+m-1)%m]
			curr := work[i]
			next := work[(i+1)%m]
			ax, ay := float64(verts[2*prev]), float64(verts[2*prev+1])
			bx, by := float64(verts[2*curr]), float64(verts[2*curr+1])
			cx, cy := float64(verts[2*next]), float64(verts[2*next+1])
			if triSignedArea2(ax, ay, bx, by, cx, cy) <= 1e-7 {
				continue
			}
			empty := true
			for j := range m {
				v := work[j]
				if v == prev || v == curr || v == next {
					continue
				}
				if pointInTri(float64(verts[2*v]), float64(verts[2*v+1]), ax, ay, bx, by, cx, cy) {
					empty = false
					break
				}
			}
			if empty {
				out = append(out, prev, curr, next)
				work = slices.Delete(work, i, i+1)
				clipped = true
				break
			}
		}
		if !clipped {
			// Fallback: clip largest-area ear to guarantee termination.
			best := 0
			bestArea := math.Inf(-1)
			m := len(work)
			for i := range m {
				prev, curr, next := work[(i+m-1)%m], work[i], work[(i+1)%m]
				a := triSignedArea2(
					float64(verts[2*prev]), float64(verts[2*prev+1]),
					float64(verts[2*curr]), float64(verts[2*curr+1]),
					float64(verts[2*next]), float64(verts[2*next+1]),
				)
				if a > bestArea {
					bestArea = a
					best = i
				}
			}
			prev, curr, next := work[(best+m-1)%m], work[best], work[(best+1)%m]
			if math.Abs(bestArea) > 1e-7 {
				if bestArea < 0 {
					out = append(out, prev, next, curr)
				} else {
					out = append(out, prev, curr, next)
				}
			}
			work = slices.Delete(work, best, best+1)
		}
	}
	if len(work) == 3 {
		a := triSignedArea2(
			float64(verts[2*work[0]]), float64(verts[2*work[0]+1]),
			float64(verts[2*work[1]]), float64(verts[2*work[1]+1]),
			float64(verts[2*work[2]]), float64(verts[2*work[2]+1]),
		)
		if math.Abs(a) > 1e-7 {
			if a < 0 {
				out = append(out, work[0], work[2], work[1])
			} else {
				out = append(out, work[0], work[1], work[2])
			}
		}
	}
	return out
}

// delaunayTriangulate2D runs a deterministic Bowyer-Watson 2D Delaunay triangulation over flat x/y pairs,
// returning non-degenerate CW-oriented (in Y-down coordinates) triangle index triples.
func delaunayTriangulate2D(verts []float32) []uint16 {
	n := len(verts) / 2
	if n < 3 {
		return nil
	}
	type pt struct{ x, y float64 }
	pts := make([]pt, n+3)
	minX, maxX := float64(verts[0]), float64(verts[0])
	minY, maxY := float64(verts[1]), float64(verts[1])
	for i := range n {
		x, y := float64(verts[2*i]), float64(verts[2*i+1])
		minX, maxX = min(minX, x), max(maxX, x)
		minY, maxY = min(minY, y), max(maxY, y)
	}
	span := max(maxX-minX, maxY-minY)
	if span < 1e-6 {
		return nil
	}
	cx := 0.5 * (minX + maxX)
	cy := 0.5 * (minY + maxY)
	invSpan := 2.0 / span
	for i := range n {
		pts[i] = pt{
			x: (float64(verts[2*i]) - cx) * invSpan,
			y: (float64(verts[2*i+1]) - cy) * invSpan,
		}
	}

	// Super-triangle strictly containing [-1, 1]^2 with wide margin for thin high-aspect-ratio sprites,
	// oriented CW in Y-down (area2 > 0).
	spanX := maxX - minX
	spanY := maxY - minY
	minAxis := min(spanX, spanY)
	superScale := 500.0
	if minAxis > 1e-6 {
		aspect := span / minAxis
		if aspect*4.0 > superScale {
			superScale = min(aspect*4.0, 2000.0)
		}
	}
	s0, s1, s2 := n, n+1, n+2
	pts[s0] = pt{x: -superScale, y: -superScale}
	pts[s1] = pt{x: 3 * superScale, y: -superScale}
	pts[s2] = pt{x: -superScale, y: 3 * superScale}

	type dTri struct{ a, b, c int }
	tris := []dTri{{a: s0, b: s1, c: s2}}

	inCircumcircle := func(t dTri, p pt) bool {
		a, b, c := pts[t.a], pts[t.b], pts[t.c]
		ax, ay := a.x-p.x, a.y-p.y
		bx, by := b.x-p.x, b.y-p.y
		cx, cy := c.x-p.x, c.y-p.y
		det := (ax*ax+ay*ay)*(bx*cy-by*cx) -
			(bx*bx+by*by)*(ax*cy-ay*cx) +
			(cx*cx+cy*cy)*(ax*by-ay*bx)
		if det > 1e-10 {
			return true
		}
		// Fallback: always include a triangle if p lies strictly inside or on its boundary.
		if triSignedArea2(a.x, a.y, b.x, b.y, p.x, p.y) >= -1e-9 &&
			triSignedArea2(b.x, b.y, c.x, c.y, p.x, p.y) >= -1e-9 &&
			triSignedArea2(c.x, c.y, a.x, a.y, p.x, p.y) >= -1e-9 {
			return true
		}
		return false
	}

	type dEdge struct{ a, b int }
	for pi := range n {
		p := pts[pi]
		bad := make([]bool, len(tris))
		badCount := 0
		for ti, t := range tris {
			if inCircumcircle(t, p) {
				bad[ti] = true
				badCount++
			}
		}
		if badCount == 0 {
			continue
		}
		// Count undirected edges across bad triangles; boundary edges appear exactly once.
		edgeCount := make(map[dEdge]int, badCount*3)
		var orderedEdges []dEdge
		addBadEdge := func(u, v int) {
			key := dEdge{u, v}
			if key.a > key.b {
				key.a, key.b = key.b, key.a
			}
			edgeCount[key]++
			orderedEdges = append(orderedEdges, dEdge{u, v})
		}
		kept := make([]dTri, 0, len(tris)-badCount+badCount*2)
		for ti, t := range tris {
			if bad[ti] {
				addBadEdge(t.a, t.b)
				addBadEdge(t.b, t.c)
				addBadEdge(t.c, t.a)
			} else {
				kept = append(kept, t)
			}
		}
		for _, e := range orderedEdges {
			key := e
			if key.a > key.b {
				key.a, key.b = key.b, key.a
			}
			if edgeCount[key] != 1 {
				continue
			}
			a, b, c := e.a, e.b, pi
			area := triSignedArea2(pts[a].x, pts[a].y, pts[b].x, pts[b].y, pts[c].x, pts[c].y)
			if area < 0 {
				a, b = b, a
				area = -area
			}
			if area > 1e-11 {
				kept = append(kept, dTri{a: a, b: b, c: c})
			}
		}
		tris = kept
	}

	out := make([]uint16, 0, len(tris)*3)
	seen := make(map[[3]uint16]bool, len(tris))
	for _, t := range tris {
		if t.a >= n || t.b >= n || t.c >= n {
			continue
		}
		a, b, c := t.a, t.b, t.c
		area := triSignedArea2(
			float64(verts[2*a]), float64(verts[2*a+1]),
			float64(verts[2*b]), float64(verts[2*b+1]),
			float64(verts[2*c]), float64(verts[2*c+1]),
		)
		if math.Abs(area) <= 1e-6 {
			continue
		}
		if area < 0 {
			b, c = c, b
		}
		u0, u1, u2 := uint16(a), uint16(b), uint16(c)
		k := canonicalTriKey(u0, u1, u2)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, u0, u1, u2)
	}
	return out
}
