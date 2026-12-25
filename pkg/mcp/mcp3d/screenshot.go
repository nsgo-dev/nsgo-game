//go:build !release

package mcp3d

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d/physics3ddebug"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	maxScreenshotDim       = 8192
	maxScreenshotPixels    = 4096 * 4096
	maxWireframeMeshEdges  = 24000
	defaultScreenshotBG    = core.Color(0x0D1322FF)
	boundsOverlayColor     = core.Color(0x00E5FFFF)
	frustumOverlayColor    = core.Color(0xFACC15FF)
	gridOverlayColor       = core.Color(0xFFFFFF40)
	wireframeMeshColor     = core.Color(0x94A3B8FF)
	triggerColliderColor   = core.Color(0xF472B6FF)
	staticColliderFallback = core.Color(0x22C55EFF)
)

var schemaScreenshot = json.RawMessage(`{
	"type": "object",
	"additionalProperties": false,
	"properties": {
		"width": {"type": "integer", "minimum": 1, "maximum": 8192},
		"height": {"type": "integer", "minimum": 1, "maximum": 8192},
		"format": {"type": "string", "enum": ["png"]},
		"path": {"type": "string", "description": "Optional relative .png path written confined inside ScreenshotDir via os.Root."},
		"bounds": {"type": "boolean", "description": "Draw world-space node AABB wireframes."},
		"colliders": {"type": "boolean", "description": "Draw physics3d collider wireframes."},
		"physics": {"type": "boolean", "description": "Alias for colliders."},
		"frusta": {"type": "boolean", "description": "Draw camera frustum wireframes."},
		"cameras": {"type": "boolean", "description": "Alias for frusta."},
		"grid": {"type": "boolean", "description": "Draw XZ reference grid at y=0."},
		"axes": {"type": "boolean", "description": "Draw world origin RGB axes."},
		"wireframe": {"type": "boolean", "description": "Draw mesh wireframes from scenemodel/scene3d (default true when CaptureFrame is nil)."},
		"overlays": {
			"type": "object",
			"additionalProperties": false,
			"properties": {
				"bounds": {"type": "boolean"},
				"colliders": {"type": "boolean"},
				"physics": {"type": "boolean"},
				"frusta": {"type": "boolean"},
				"cameras": {"type": "boolean"},
				"grid": {"type": "boolean"},
				"axes": {"type": "boolean"},
				"wireframe": {"type": "boolean"}
			}
		}
	}
}`)

type softwarePreview struct {
	renderer  *scenemodel.Renderer
	device    *gpu.SoftwareRenderer
	built     *scenemodel.Built
	signature uint64
	width     int
	height    int
}

func (p *softwarePreview) close() {
	if p == nil {
		return
	}
	if p.renderer != nil {
		_ = p.renderer.Close()
	}
	if p.device != nil {
		p.device.Close()
	}
}

func builtSignature(built *scenemodel.Built) uint64 {
	if built == nil {
		return 0
	}
	h := fnv.New64a()
	write := func(v float32) { _, _ = h.Write([]byte(fmt.Sprintf("%08x", math.Float32bits(v)))) }
	writeString := func(v string) { _, _ = h.Write([]byte(v)); _, _ = h.Write([]byte{0}) }
	for _, d := range built.Drawables {
		if d == nil {
			continue
		}
		for _, p := range d.Parts {
			write(p.Material.BaseColor.X)
			write(p.Material.BaseColor.Y)
			write(p.Material.BaseColor.Z)
			write(p.Material.BaseColor.W)
			write(p.Material.Metallic)
			write(p.Material.Roughness)
		}
	}
	write(built.Environment.Ambient.Color.X)
	write(built.Environment.Ambient.Color.Y)
	write(built.Environment.Ambient.Color.Z)
	write(built.Environment.Ambient.Intensity)
	for _, l := range built.Lights {
		if l == nil {
			continue
		}
		writeString(l.Doc.Color)
		if l.Doc.Temperature != nil {
			write(*l.Doc.Temperature)
		} else {
			write(float32(0))
		}
		write(l.Doc.EffectiveIntensity())
		write(l.Doc.Range)
		write(l.Doc.Size[0])
		write(l.Doc.Size[1])
		writeString(string(l.Doc.Shape))
	}
	return h.Sum64()
}

func (b *binding) renderSoftware(built *scenemodel.Built, cam *scene3d.Camera, width, height int, background core.Color) (*image.RGBA, error) {
	if built == nil {
		return nil, errors.New("mcp3d: software preview requires a built scene")
	}
	signature := builtSignature(built)
	if b.software == nil || b.software.built != built || b.software.signature != signature {
		if b.software != nil {
			b.software.close()
		}
		sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
		r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "mcp3d-screenshot"})
		if err != nil {
			sr.Close()
			return nil, fmt.Errorf("create software renderer: %w", err)
		}
		b.software = &softwarePreview{renderer: r, device: sr, built: built, signature: signature, width: width, height: height}
	} else if b.software.width != width || b.software.height != height {
		b.software.device.Resize(width, height)
		b.software.width, b.software.height = width, height
	}
	p := b.software
	camCopy := *cam
	camCopy.SetViewport(float32(width), float32(height))
	p.renderer.SetViewport(float32(width), float32(height))
	if _, err := p.renderer.PrepareScene(&camCopy); err != nil {
		return nil, fmt.Errorf("prepare software scene: %w", err)
	}
	enc := p.device.Device().BeginEncoder()
	p.renderer.RecordShadows(enc)
	if err := p.renderer.RecordTransmissionBackground(enc, p.renderer.ClearColor(background), nil); err != nil {
		return nil, fmt.Errorf("transmission background: %w", err)
	}
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label: "mcp3d-screenshot",
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: p.renderer.ClearColor(background),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	if pass == nil {
		return nil, errors.New("software renderer returned a nil render pass")
	}
	p.renderer.DrawSky(pass)
	p.renderer.Draw(pass)
	pass.End()
	p.device.Device().Submit(enc.Finish())
	p.device.WaitIdle()
	if err := p.device.LastError(); err != nil {
		return nil, fmt.Errorf("software renderer: %w", err)
	}
	src := p.device.Image()
	img := image.NewRGBA(src.Bounds())
	copy(img.Pix, src.Pix)
	return img, nil
}

type screenshotArgs struct {
	Width     *int                `json:"width"`
	Height    *int                `json:"height"`
	Format    string              `json:"format"`
	Path      string              `json:"path"`
	Bounds    bool                `json:"bounds"`
	Colliders bool                `json:"colliders"`
	Physics   bool                `json:"physics"`
	Frusta    bool                `json:"frusta"`
	Cameras   bool                `json:"cameras"`
	Grid      bool                `json:"grid"`
	Axes      bool                `json:"axes"`
	Wireframe *bool               `json:"wireframe"`
	Overlays  *ScreenshotOverlays `json:"overlays"`
}

func (a screenshotArgs) resolvedOverlays(hasCapture bool) ScreenshotOverlays {
	ov := ScreenshotOverlays{
		Bounds:    a.Bounds,
		Colliders: a.Colliders || a.Physics,
		Frusta:    a.Frusta || a.Cameras,
		Grid:      a.Grid,
		Axes:      a.Axes,
		Wireframe: a.Wireframe,
	}
	if a.Overlays != nil {
		ov.Bounds = ov.Bounds || a.Overlays.Bounds
		ov.Colliders = ov.Colliders || a.Overlays.Colliders || a.Overlays.Physics
		ov.Frusta = ov.Frusta || a.Overlays.Frusta || a.Overlays.Cameras
		ov.Grid = ov.Grid || a.Overlays.Grid
		ov.Axes = ov.Axes || a.Overlays.Axes
		if ov.Wireframe == nil && a.Overlays.Wireframe != nil {
			ov.Wireframe = a.Overlays.Wireframe
		}
	}
	if ov.Wireframe == nil {
		def := !hasCapture
		ov.Wireframe = &def
	}
	return ov
}

func (b *binding) handleScreenshot(ctx context.Context, raw json.RawMessage) (any, error) {
	args, err := decodeArgs[screenshotArgs](raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ToolScreenshot, err)
	}
	if args.Format != "" && args.Format != "png" {
		return nil, fmt.Errorf("%s: unsupported format %q (only \"png\" is supported)", ToolScreenshot, args.Format)
	}
	if (args.Width != nil) != (args.Height != nil) {
		return nil, fmt.Errorf("%s: width and height must be supplied together", ToolScreenshot)
	}

	var outDir, relOutPath string
	if args.Path != "" {
		outDir = b.cfg.ScreenshotDir
		if outDir == "" && b.bridge != nil {
			outDir = b.bridge.ScreenshotDir()
		}
		if outDir == "" {
			return nil, fmt.Errorf("%s: writing to path requires ScreenshotDir to be configured", ToolScreenshot)
		}
		cleaned, err := sanitizeScreenshotPath(args.Path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", ToolScreenshot, err)
		}
		relOutPath = cleaned
	}

	cam := b.activeCamera()
	if cam == nil && b.cfg.CaptureFrame == nil {
		return nil, fmt.Errorf("%s: no 3D camera or CaptureFrame hook configured", ToolScreenshot)
	}
	var safeCam scene3d.Camera
	if cam != nil {
		var err error
		safeCam, err = sanitizeCamera(cam)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", ToolScreenshot, err)
		}
	}

	var w, h int
	if args.Width != nil && args.Height != nil {
		w, h = *args.Width, *args.Height
	} else {
		vw, vh := b.viewSize()
		w = max(1, int(math.Round(float64(vw))))
		h = max(1, int(math.Round(float64(vh))))
	}
	if err := checkScreenshotDims(w, h); err != nil {
		return nil, fmt.Errorf("%s: %w", ToolScreenshot, err)
	}

	built := b.activeBuilt()
	// Keep the existing default overlay contract: without a CaptureFrame the wireframe overlay is on by default, including over the shaded software preview; callers pass "wireframe": false for a clean shaded frame.
	ov := args.resolvedOverlays(b.cfg.CaptureFrame != nil)

	var baseImg *image.RGBA
	source := "wireframe"
	if b.cfg.CaptureFrame != nil {
		captured, err := b.cfg.CaptureFrame(ctx, w, h)
		if err != nil {
			return nil, fmt.Errorf("%s: capture frame: %w", ToolScreenshot, err)
		}
		if captured == nil || captured.Bounds().Empty() {
			return nil, fmt.Errorf("%s: CaptureFrame returned an empty image", ToolScreenshot)
		}
		w = captured.Bounds().Dx()
		h = captured.Bounds().Dy()
		if err := checkScreenshotDims(w, h); err != nil {
			return nil, fmt.Errorf("%s: %w", ToolScreenshot, err)
		}
		baseImg = image.NewRGBA(image.Rect(0, 0, w, h))
		source = "capture"
		draw.Draw(baseImg, baseImg.Bounds(), captured, captured.Bounds().Min, draw.Src)
	}

	bg := b.cfg.ScreenshotBackground
	if bg == 0 {
		bg = defaultScreenshotBG
	}
	if baseImg == nil && built != nil {
		// cam is non-nil here: without a CaptureFrame a nil camera returned an error above. Render through the sanitized copy so the shaded frame and the overlays share one projection.
		baseImg, err = b.renderSoftware(built, &safeCam, w, h, bg)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", ToolScreenshot, err)
		}
		source = "software"
	}

	var (
		dd    render3d.DebugDraw
		drawn ScreenshotOverlaysDrawn
	)
	dd.DefaultWidth = 1.5

	if cam != nil {
		renderCam := safeCam
		renderCam.SetViewport(float32(w), float32(h))

		sc := b.activeScene()
		if sc != nil {
			sc.UpdateTransforms()
		}
		built := b.activeBuilt()

		if ov.Grid {
			dd.Grid(math3d.Vec3{}, 10, 20, gridOverlayColor)
			drawn.Grid++
		}
		if ov.Axes {
			dd.Axes(math3d.Vec3{}, 1.5)
			drawn.Axes++
		}
		if ov.Wireframe != nil && *ov.Wireframe {
			drawn.Meshes = appendWireframeMeshes(&dd, sc, built)
		}
		if ov.Bounds {
			drawn.Bounds = b.appendBoundsOverlay(&dd, sc, b.cfg.Provider)
		}
		if ov.Colliders {
			drawn.Colliders = appendCollidersOverlay(&dd, b.activePhysics())
		}
		if ov.Frusta {
			drawn.Frusta = appendFrustaOverlay(&dd, &renderCam, built, b.cfg.ExtraCameras)
		}

		drawn.Lines = len(dd.Lines())
		var overlayDrawing core.Drawing
		viewport := core.Bounds{
			Size: core.Size{Width: core.Points(w), Height: core.Points(h)},
		}
		dd.Flush(&overlayDrawing, renderCam.ViewProj(), viewport)

		if baseImg != nil {
			if drawn.Lines > 0 {
				ovImg, err := mcp.RenderRGBA(&overlayDrawing, w, h, core.Transparent)
				if err != nil {
					return nil, fmt.Errorf("%s: rasterize overlays: %w", ToolScreenshot, err)
				}
				draw.Draw(baseImg, baseImg.Bounds(), ovImg, image.Point{}, draw.Over)
			}
		} else {
			var err error
			baseImg, err = mcp.RenderRGBA(&overlayDrawing, w, h, bg)
			if err != nil {
				return nil, fmt.Errorf("%s: render wireframe frame: %w", ToolScreenshot, err)
			}
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, baseImg); err != nil {
		return nil, fmt.Errorf("%s: encode png: %w", ToolScreenshot, err)
	}
	pngBytes := buf.Bytes()

	res := ScreenshotResult{
		Width:         w,
		Height:        h,
		Format:        "png",
		Bytes:         len(pngBytes),
		OverlaysDrawn: drawn,
		Source:        source,
	}

	if relOutPath != "" {
		if err := writeConfinedPNG(outDir, relOutPath, pngBytes); err != nil {
			return nil, fmt.Errorf("%s: %w", ToolScreenshot, err)
		}
		res.Path = relOutPath
	} else {
		res.PNGBase64 = base64.StdEncoding.EncodeToString(pngBytes)
	}
	return res, nil
}

func appendWireframeMeshes(dd *render3d.DebugDraw, sc *scene3d.Scene, built *scenemodel.Built) int {
	drawn := 0
	edgesBudget := maxWireframeMeshEdges
	drawDrawable := func(d *scenemodel.Drawable) {
		if d == nil || d.Node == nil || !d.Node.Visible || !d.Node.Enabled || d.LODLevel() > 0 || edgesBudget <= 0 {
			return
		}
		worldMat := d.Node.WorldMatrix()
		for _, part := range d.Parts {
			if edgesBudget <= 0 {
				return
			}
			col := wireframeMeshColor
			if part.Material.BaseColor.W > 0 {
				r := clampByte(part.Material.BaseColor.X * 255)
				g := clampByte(part.Material.BaseColor.Y * 255)
				b := clampByte(part.Material.BaseColor.Z * 255)
				if int(r)+int(g)+int(b) > 60 {
					col = core.RGB(uint32(r)<<16 | uint32(g)<<8 | uint32(b))
				}
			}
			emitted := emitMeshEdges(dd, part.Mesh, worldMat, col, edgesBudget)
			if emitted > 0 {
				edgesBudget -= emitted
				drawn++
			}
		}
	}

	if built != nil && len(built.Drawables) > 0 {
		for _, d := range built.Drawables {
			drawDrawable(d)
		}
		return drawn
	}
	if sc != nil {
		sc.Walk(func(n *scene3d.Node) bool {
			if !n.Visible || !n.Enabled {
				return false
			}
			if d, ok := scene3d.AttachmentAs[*scenemodel.Drawable](n, scenemodel.AttachmentKey); ok && d != nil {
				drawDrawable(d)
			} else if mc, ok := n.Collider.(*scene3d.MeshCollider); ok && mc != nil && edgesBudget > 0 {
				mesh := render3d.Mesh{Positions: mc.Triangles}
				if emitted := emitMeshEdges(dd, mesh, n.WorldMatrix(), wireframeMeshColor, edgesBudget); emitted > 0 {
					edgesBudget -= emitted
					drawn++
				}
			}
			return edgesBudget > 0
		})
	}
	return drawn
}

func emitMeshEdges(dd *render3d.DebugDraw, mesh render3d.Mesh, worldMat math3d.Mat4, col core.Color, budget int) int {
	if len(mesh.Positions) < 3 || budget <= 0 {
		return 0
	}
	type edgeKey struct{ a, b uint32 }
	seen := make(map[edgeKey]struct{})
	emitted := 0
	addEdge := func(i0, i1 uint32) bool {
		if emitted >= budget || int(i0) >= len(mesh.Positions) || int(i1) >= len(mesh.Positions) {
			return false
		}
		if i0 > i1 {
			i0, i1 = i1, i0
		}
		k := edgeKey{a: i0, b: i1}
		if _, dup := seen[k]; dup {
			return true
		}
		seen[k] = struct{}{}
		p0 := worldMat.TransformPoint(mesh.Positions[i0])
		p1 := worldMat.TransformPoint(mesh.Positions[i1])
		if !isFiniteVec3(p0) || !isFiniteVec3(p1) {
			return true
		}
		dd.LineWidth(p0, p1, col, 1.0)
		emitted++
		return emitted < budget
	}

	if len(mesh.Indices) >= 3 {
		for i := 0; i+2 < len(mesh.Indices); i += 3 {
			i0, i1, i2 := mesh.Indices[i], mesh.Indices[i+1], mesh.Indices[i+2]
			if !addEdge(i0, i1) || !addEdge(i1, i2) || !addEdge(i2, i0) {
				break
			}
		}
		return emitted
	}
	for i := uint32(0); int(i+2) < len(mesh.Positions); i += 3 {
		if !addEdge(i, i+1) || !addEdge(i+1, i+2) || !addEdge(i+2, i) {
			break
		}
	}
	return emitted
}

func (b *binding) appendBoundsOverlay(dd *render3d.DebugDraw, sc *scene3d.Scene, prov Provider) int {
	count := 0
	if sc != nil {
		sc.Walk(func(n *scene3d.Node) bool {
			if !n.Visible || !n.Enabled {
				return false
			}
			wb := n.WorldBounds()
			if validAABB(wb) {
				dd.AABB(wb, boundsOverlayColor)
				count++
			}
			return true
		})
	} else if prov != nil {
		for _, n := range prov.Nodes() {
			box := math3d.AABB{
				Min: math3d.Vec3{X: n.BoundsMin.X, Y: n.BoundsMin.Y, Z: n.BoundsMin.Z},
				Max: math3d.Vec3{X: n.BoundsMax.X, Y: n.BoundsMax.Y, Z: n.BoundsMax.Z},
			}
			if validAABB(box) {
				dd.AABB(box, boundsOverlayColor)
				count++
			}
		}
	}
	for _, name := range b.sortedGridMapNames() {
		gm := b.cfg.GridMaps[name]
		if gm == nil {
			continue
		}
		box := gm.Bounds()
		if validAABB(box) {
			dd.AABB(box, boundsOverlayColor)
			count++
		}
	}
	return count
}

func appendCollidersOverlay(dd *render3d.DebugDraw, pw *physics3d.World) int {
	if pw == nil {
		return 0
	}
	style := physics3ddebug.DefaultDebugStyle()
	count := 0
	for _, body := range pw.Bodies() {
		if body == nil {
			continue
		}
		if appendShapeWireframe(dd, body.WorldShape(), body.IsTrigger, style) {
			count++
		}
	}
	return count
}

func appendShapeWireframe(dd *render3d.DebugDraw, s physics3d.Shape, isTrigger bool, style physics3ddebug.DebugStyle) bool {
	pickColor := func(c core.Color) core.Color {
		if isTrigger {
			return triggerColliderColor
		}
		if c == 0 {
			return staticColliderFallback
		}
		return c
	}
	switch s.Kind {
	case physics3d.ShapeBox:
		if !isFiniteFloat32(s.Box.HalfExtents.X) || !isFiniteFloat32(s.Box.HalfExtents.Y) || !isFiniteFloat32(s.Box.HalfExtents.Z) ||
			!isFiniteFloat32(s.Box.Center.X) || !isFiniteFloat32(s.Box.Center.Y) || !isFiniteFloat32(s.Box.Center.Z) ||
			(s.Box.HalfExtents.X <= 0 && s.Box.HalfExtents.Y <= 0 && s.Box.HalfExtents.Z <= 0) {
			return false
		}
		col := pickColor(style.BoxColor)
		edges := physics3d.BoxEdges(physics3d.Box{HalfExtents: s.Box.HalfExtents})
		rot := s.Rot
		hasRot := rot != (physics3d.Quat{}) && rot != physics3d.QuatIdentity()
		for _, e := range edges {
			a, b := e[0], e[1]
			if hasRot {
				a = rot.RotateVec(a)
				b = rot.RotateVec(b)
			}
			a = a.Add(s.Box.Center)
			b = b.Add(s.Box.Center)
			dd.Line(
				math3d.Vec3{X: a.X, Y: a.Y, Z: a.Z},
				math3d.Vec3{X: b.X, Y: b.Y, Z: b.Z},
				col,
			)
		}
		return true
	case physics3d.ShapeSphere:
		if !isFiniteFloat32(s.Sphere.Radius) || s.Sphere.Radius <= 0 ||
			!isFiniteFloat32(s.Sphere.Center.X) || !isFiniteFloat32(s.Sphere.Center.Y) || !isFiniteFloat32(s.Sphere.Center.Z) {
			return false
		}
		col := pickColor(style.SphereColor)
		for _, e := range physics3d.SphereEdges(s.Sphere, style.SphereSegments) {
			dd.Line(
				math3d.Vec3{X: e[0].X, Y: e[0].Y, Z: e[0].Z},
				math3d.Vec3{X: e[1].X, Y: e[1].Y, Z: e[1].Z},
				col,
			)
		}
		return true
	case physics3d.ShapeCapsule:
		if !isFiniteFloat32(s.Capsule.Radius) || s.Capsule.Radius <= 0 ||
			!isFiniteFloat32(s.Capsule.A.X) || !isFiniteFloat32(s.Capsule.A.Y) || !isFiniteFloat32(s.Capsule.A.Z) ||
			!isFiniteFloat32(s.Capsule.B.X) || !isFiniteFloat32(s.Capsule.B.Y) || !isFiniteFloat32(s.Capsule.B.Z) {
			return false
		}
		col := pickColor(style.CapsuleColor)
		for _, e := range physics3d.CapsuleEdges(s.Capsule, style.SphereSegments) {
			dd.Line(
				math3d.Vec3{X: e[0].X, Y: e[0].Y, Z: e[0].Z},
				math3d.Vec3{X: e[1].X, Y: e[1].Y, Z: e[1].Z},
				col,
			)
		}
		return true
	case physics3d.ShapeCompound:
		drew := false
		for _, ch := range s.Children {
			if appendShapeWireframe(dd, ch.Shape, isTrigger || ch.Trigger, style) {
				drew = true
			}
		}
		return drew
	default:
		col := pickColor(style.HullColor)
		if s.Kind == physics3d.ShapeCylinder {
			col = pickColor(style.CylinderColor)
		}
		b := s.Bounds()
		if b.HalfExtents.X <= 0 && b.HalfExtents.Y <= 0 && b.HalfExtents.Z <= 0 {
			return false
		}
		mn, mx := b.Min(), b.Max()
		box := math3d.AABB{
			Min: math3d.Vec3{X: mn.X, Y: mn.Y, Z: mn.Z},
			Max: math3d.Vec3{X: mx.X, Y: mx.Y, Z: mx.Z},
		}
		if !validAABB(box) {
			return false
		}
		dd.AABB(box, col)
		return true
	}
}

func appendFrustaOverlay(dd *render3d.DebugDraw, active *scene3d.Camera, built *scenemodel.Built, extraFn func() []*scene3d.Camera) int {
	count := 0
	drawCam := func(c *scene3d.Camera) {
		safe, err := sanitizeCamera(c)
		if err != nil {
			return
		}
		invVP, ok := safe.ViewProj().Inverse()
		if !ok {
			return
		}
		dd.Frustum(invVP, frustumOverlayColor)
		count++
	}
	if extraFn != nil {
		for _, c := range extraFn() {
			drawCam(c)
		}
	}
	if built != nil {
		aspect := float32(16.0 / 9.0)
		if active != nil && active.Projection.Aspect > 0 {
			aspect = active.Projection.Aspect
		}
		for _, bc := range built.Cameras {
			if bc == nil {
				continue
			}
			drawCam(bc.SceneCamera(aspect))
		}
	}
	if count == 0 && active != nil {
		// Draw a slightly inset near-to-mid frustum indicator for the active camera so enabling frusta always produces visible feedback even in single-camera scenes.
		preview := *active
		if preview.Projection.Near <= 0 {
			preview.Projection.Near = 0.1
		}
		preview.Projection.Near += 0.25
		if preview.Projection.Far <= preview.Projection.Near {
			preview.Projection.Far = preview.Projection.Near + 10
		}
		drawCam(&preview)
	}
	return count
}

func checkScreenshotDims(w, h int) error {
	if w <= 0 || h <= 0 {
		return fmt.Errorf("screenshot dimensions %dx%d must be positive", w, h)
	}
	if w > maxScreenshotDim || h > maxScreenshotDim {
		return fmt.Errorf("screenshot dimensions %dx%d exceed maximum side %d", w, h, maxScreenshotDim)
	}
	if int64(w)*int64(h) > maxScreenshotPixels {
		return fmt.Errorf("screenshot dimensions %dx%d exceed maximum pixel budget %d", w, h, maxScreenshotPixels)
	}
	return nil
}

func sanitizeScreenshotPath(p string) (string, error) {
	if p == "" {
		return "", errors.New("empty screenshot path")
	}
	if strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("invalid screenshot path %q: contains NUL byte", p)
	}
	if strings.ContainsAny(p, "\\:") {
		return "", fmt.Errorf("invalid screenshot path %q: must be a relative slash-separated path", p)
	}
	if strings.HasPrefix(p, "/") || filepath.IsAbs(p) {
		return "", fmt.Errorf("path %q must be relative to ScreenshotDir", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", fmt.Errorf("path %q escapes ScreenshotDir", p)
		}
	}
	cleaned := path.Clean(p)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("path %q escapes ScreenshotDir", p)
	}
	if !filepath.IsLocal(filepath.FromSlash(cleaned)) {
		return "", fmt.Errorf("path %q escapes ScreenshotDir", p)
	}
	if !strings.EqualFold(path.Ext(cleaned), ".png") {
		return "", fmt.Errorf("path %q must end with .png", p)
	}
	return cleaned, nil
}

func writeConfinedPNG(rootDir, relSlash string, data []byte) error {
	if rootDir == "" {
		return errors.New("writing to path requires ScreenshotDir to be configured")
	}
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		return fmt.Errorf("create ScreenshotDir: %w", err)
	}
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return fmt.Errorf("open ScreenshotDir: %w", err)
	}
	defer root.Close()
	relOS := filepath.FromSlash(relSlash)
	if dir := filepath.Dir(relOS); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create output directory: %w", err)
		}
	}
	f, err := root.OpenFile(relOS, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("write png: %w", err)
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil {
		return fmt.Errorf("write png: %w", werr)
	}
	if cerr != nil {
		return fmt.Errorf("close png: %w", cerr)
	}
	return nil
}

func clampByte(v float32) uint8 {
	if math.IsNaN(float64(v)) || v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v)
}
