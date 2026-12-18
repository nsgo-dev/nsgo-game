package editor

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"path"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	maxGeneratedModelBytes        = 32 << 20 // 32 MiB
	maxGeneratedModelTriangles    = 2_000_000
	maxGeneratedModelImages       = 64
	maxGeneratedAnimationFrames   = 1024
	defaultBriefMaxModelTriangles = 10000
	defaultBriefMaxModelTextures  = 4
	defaultBriefMaxModelTexDim    = 1024
	defaultBriefMaxModelBounds    = 10.0
	defaultBriefTileSize          = 16
	defaultAnimationFPS           = 8
)

// ErrAssetPickPersonOnly is returned when an agent attempts to pick or commit a generated asset into the project.
var ErrAssetPickPersonOnly = errors.New("editor: picking generated assets is person-only and cannot be called by an agent")

// GeneratedAssetFile describes one validated secondary file written alongside a candidate's primary output on Pick (such as a normal map, roughness map, .material.yaml draft, sprite atlas JSON, or .tileset.yaml draft).
type GeneratedAssetFile struct {
	// Path is the clean project-relative slash path written on Pick.
	Path string
	// MimeType identifies the file format (for example "image/png", "application/yaml", "application/json").
	MimeType string
	// Data holds the strictly validated or deterministically encoded file bytes.
	Data []byte
}

func cloneGeneratedAssetFiles(in []GeneratedAssetFile) []GeneratedAssetFile {
	if len(in) == 0 {
		return nil
	}
	out := make([]GeneratedAssetFile, len(in))
	for i, f := range in {
		out[i] = GeneratedAssetFile{
			Path:     f.Path,
			MimeType: f.MimeType,
			Data:     slices.Clone(f.Data),
		}
	}
	return out
}

func assetTargetStem(target string) string {
	lower := strings.ToLower(target)
	for _, suf := range []string{".material.yaml", ".material.yml", ".tileset.yaml", ".tileset.yml"} {
		if strings.HasSuffix(lower, suf) {
			return target[:len(target)-len(suf)]
		}
	}
	if ext := path.Ext(target); ext != "" {
		return strings.TrimSuffix(target, ext)
	}
	return target
}

func sanitizeIdentifierSlug(name, fallback string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		} else if r == ' ' || r == '.' {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_-")
	if out == "" {
		return fallback
	}
	return out
}

// --- Textures (albedo PNG + optional normal/roughness maps + .material.yaml draft) ---

type decodedTextureResult struct {
	albedo     *decodedImageInfo
	extraFiles []GeneratedAssetFile
	hasNormal  bool
	hasRough   bool
	totalBytes int64
}

func decodeUntrustedTextureCandidate(target string, rawCand mcpGeneratorWireCandidate) (*decodedTextureResult, error) {
	albedo, err := decodeUntrustedImage(rawCand.Data)
	if err != nil {
		return nil, fmt.Errorf("albedo image: %w", err)
	}
	total := int64(albedo.width)*int64(albedo.height)*4 + int64(len(albedo.cleanPNG))
	stem := assetTargetStem(target)
	if stem == "" || strings.HasSuffix(stem, "/") {
		return nil, fmt.Errorf("invalid texture target path %q", target)
	}
	var extra []GeneratedAssetFile
	var normalPath, roughPath string

	if len(rawCand.NormalMap) > 0 {
		normImg, normErr := decodeUntrustedImage(rawCand.NormalMap)
		if normErr != nil {
			return nil, fmt.Errorf("normal map: %w", normErr)
		}
		total += int64(normImg.width)*int64(normImg.height)*4 + int64(len(normImg.cleanPNG))
		normalPath = stem + "_normal.png"
		extra = append(extra, GeneratedAssetFile{
			Path:     normalPath,
			MimeType: "image/png",
			Data:     normImg.cleanPNG,
		})
	}
	if len(rawCand.RoughnessMap) > 0 {
		roughImg, roughErr := decodeUntrustedImage(rawCand.RoughnessMap)
		if roughErr != nil {
			return nil, fmt.Errorf("roughness map: %w", roughErr)
		}
		total += int64(roughImg.width)*int64(roughImg.height)*4 + int64(len(roughImg.cleanPNG))
		roughPath = stem + "_roughness.png"
		extra = append(extra, GeneratedAssetFile{
			Path:     roughPath,
			MimeType: "image/png",
			Data:     roughImg.cleanPNG,
		})
	}

	repeat := true
	mat := &resource.Material{
		Header:  resource.NewHeader(resource.KindMaterial),
		Name:    path.Base(stem),
		Texture: target,
		Repeat:  &repeat,
	}
	if normalPath != "" {
		mat.NormalMap = &resource.TextureMap{Texture: normalPath}
	}
	if roughPath != "" {
		mat.RoughnessMap = roughPath
	}
	matBytes, err := resource.Encode(mat)
	if err != nil {
		return nil, fmt.Errorf("encode material draft: %w", err)
	}
	total += int64(len(matBytes))
	extra = append(extra, GeneratedAssetFile{
		Path:     stem + ".material.yaml",
		MimeType: "application/yaml",
		Data:     matBytes,
	})
	return &decodedTextureResult{
		albedo:     albedo,
		extraFiles: extra,
		hasNormal:  normalPath != "",
		hasRough:   roughPath != "",
		totalBytes: total,
	}, nil
}

// --- 3D Models (glTF 2.0 binary validated strictly in memory with pkg/gltf) ---

type decodedModelResult struct {
	cleanBytes    []byte
	doc           *gltf.Document
	triangles     int
	vertices      int
	textures      int
	maxTextureDim int
	bounds        math3d.AABB
	animations    []string
	previewRGBA   *image.RGBA
	totalBytes    int64
}

func isGLBPayload(raw []byte) bool {
	return len(raw) >= 12 && string(raw[0:4]) == "glTF"
}

func decodeUntrustedModelCandidate(raw []byte, requireAnimations bool) (*decodedModelResult, error) {
	if len(raw) == 0 {
		return nil, errors.New("empty model payload")
	}
	if len(raw) > maxGeneratedModelBytes {
		return nil, fmt.Errorf("model payload %d bytes exceeds limit %d", len(raw), maxGeneratedModelBytes)
	}
	if !isGLBPayload(raw) {
		return nil, errors.New("not a valid glTF 2.0 binary (.glb) payload")
	}
	ver := binary.LittleEndian.Uint32(raw[4:8])
	if ver != 2 {
		return nil, fmt.Errorf("unsupported GLB version %d (want 2)", ver)
	}
	// Passing nil readFile ensures pkg/gltf decodes strictly in memory and refuses any external URI.
	doc, err := gltf.Load(raw, nil)
	if err != nil {
		return nil, fmt.Errorf("invalid glTF 2.0 binary: %w", err)
	}
	if len(doc.Meshes) == 0 {
		return nil, errors.New("glTF model contains no meshes")
	}

	info := buildModelPreviewInfo("", doc, nil, 1.0)
	totalTris := 0
	totalVerts := 0
	for _, m := range info.Meshes {
		totalTris += m.Triangles
		totalVerts += m.Vertices
	}
	if totalTris <= 0 {
		return nil, errors.New("glTF model contains no triangles")
	}
	if totalTris > maxGeneratedModelTriangles {
		return nil, fmt.Errorf("glTF model triangle count %d exceeds hard safety limit %d", totalTris, maxGeneratedModelTriangles)
	}
	for mi := range doc.Meshes {
		for pi := range doc.Meshes[mi].Primitives {
			for vi, pos := range doc.Meshes[mi].Primitives[pi].Positions {
				if !isFiniteVec3(pos) {
					return nil, fmt.Errorf("glTF mesh %d primitive %d vertex %d has non-finite position", mi, pi, vi)
				}
			}
		}
	}
	bounds := info.Bounds
	if bounds.Empty() {
		for i := range doc.Meshes {
			for pi := range doc.Meshes[i].Primitives {
				pb := primitiveBounds(&doc.Meshes[i].Primitives[pi])
				if !pb.Empty() {
					bounds = bounds.Union(pb)
				}
			}
		}
	}
	if bounds.Empty() || !isFiniteVec3(bounds.Min) || !isFiniteVec3(bounds.Max) {
		return nil, errors.New("glTF model has empty or non-finite bounds")
	}

	if len(doc.Images) > maxGeneratedModelImages {
		return nil, fmt.Errorf("glTF model embeds %d images, exceeding limit %d", len(doc.Images), maxGeneratedModelImages)
	}
	maxTexDim := 0
	var totalTexPixels int64
	for i := range doc.Images {
		if doc.Images[i].URI != "" && !strings.HasPrefix(doc.Images[i].URI, "data:") {
			return nil, fmt.Errorf("glTF image %d references external URI %q; generated GLB models must embed all images", i, doc.Images[i].URI)
		}
		imgBytes, imgErr := doc.ImageBytes(i)
		if imgErr != nil {
			return nil, fmt.Errorf("glTF embedded image %d: %w", i, imgErr)
		}
		if len(imgBytes) == 0 {
			return nil, fmt.Errorf("glTF embedded image %d has no data", i)
		}
		if len(imgBytes) > maxGeneratedImageBytes {
			return nil, fmt.Errorf("glTF embedded image %d exceeds %d bytes", i, maxGeneratedImageBytes)
		}
		cfg, _, decErr := image.DecodeConfig(bytes.NewReader(imgBytes))
		if decErr != nil {
			return nil, fmt.Errorf("glTF embedded image %d is not a valid raster image: %w", i, decErr)
		}
		if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxGeneratedImageDim || cfg.Height > maxGeneratedImageDim {
			return nil, fmt.Errorf("glTF embedded image %d dimensions %dx%d out of safe bounds", i, cfg.Width, cfg.Height)
		}
		totalTexPixels += int64(cfg.Width) * int64(cfg.Height) * 4
		if totalTexPixels > maxGeneratedTotalDecodedBytes {
			return nil, fmt.Errorf("glTF embedded textures decoded memory (%d bytes) exceeds limit %d", totalTexPixels, maxGeneratedTotalDecodedBytes)
		}
		if cfg.Width > maxTexDim {
			maxTexDim = cfg.Width
		}
		if cfg.Height > maxTexDim {
			maxTexDim = cfg.Height
		}
	}

	var animNames []string
	for i, anim := range doc.Animations {
		if len(anim.Channels) == 0 {
			return nil, fmt.Errorf("glTF animation %d has no channels", i)
		}
		name := strings.TrimSpace(anim.Name)
		if name == "" {
			name = fmt.Sprintf("clip_%d", i+1)
		}
		animNames = append(animNames, name)
	}
	if requireAnimations && len(animNames) == 0 {
		return nil, errors.New("glTF animation candidate contains no animation clips")
	}

	preview := renderModelCandidateThumbnail(doc, bounds, 192, 192)
	totalBytes := int64(len(raw)) + int64(preview.Bounds().Dx()*preview.Bounds().Dy()*4)
	return &decodedModelResult{
		cleanBytes:    slices.Clone(raw),
		doc:           doc,
		triangles:     totalTris,
		vertices:      totalVerts,
		textures:      len(doc.Images),
		maxTextureDim: maxTexDim,
		bounds:        bounds,
		animations:    animNames,
		previewRGBA:   preview,
		totalBytes:    totalBytes,
	}, nil
}

// renderModelCandidateThumbnail software-rasterizes an isometric lit preview of doc into an RGBA image so 3D model candidates preview crisply in Generated Assets cards and MCP thumbnails without requiring a GPU context.
func renderModelCandidateThumbnail(doc *gltf.Document, bounds math3d.AABB, w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	if doc == nil || bounds.Empty() || w <= 0 || h <= 0 {
		return img
	}
	type tri3D struct {
		a, b, c math3d.Vec3
		col     color.RGBA
	}
	center := bounds.Center()
	size := bounds.Size()
	extent := max(size.X, max(size.Y, size.Z))
	if extent < 1e-4 {
		extent = 1
	}
	inv := float32(1.45 / float64(extent))

	const maxRenderTris = 600
	var tris []tri3D
	for mi := range doc.Meshes {
		mesh := &doc.Meshes[mi]
		for pi := range mesh.Primitives {
			prim := &mesh.Primitives[pi]
			if len(prim.Positions) < 3 {
				continue
			}
			base := color.RGBA{R: 0x8A, G: 0xB4, B: 0xE8, A: 0xFF}
			if prim.Material >= 0 && prim.Material < len(doc.Materials) {
				bc := doc.Materials[prim.Material].BaseColorFactor
				if bc.X+bc.Y+bc.Z > 0.04 {
					base = color.RGBA{
						R: uint8(min(255, max(0, int(math.Round(float64(bc.X)*255))))),
						G: uint8(min(255, max(0, int(math.Round(float64(bc.Y)*255))))),
						B: uint8(min(255, max(0, int(math.Round(float64(bc.Z)*255))))),
						A: 0xFF,
					}
				}
			}
			indexed := len(prim.Indices) >= 3
			triCount := len(prim.Positions) / 3
			if indexed {
				triCount = len(prim.Indices) / 3
			}
			step := 1
			if triCount > maxRenderTris {
				step = (triCount + maxRenderTris - 1) / maxRenderTris
			}
			for t := 0; t < triCount; t += step {
				var p0, p1, p2 math3d.Vec3
				if indexed {
					i0, i1, i2 := prim.Indices[t*3], prim.Indices[t*3+1], prim.Indices[t*3+2]
					if int(i0) >= len(prim.Positions) || int(i1) >= len(prim.Positions) || int(i2) >= len(prim.Positions) {
						continue
					}
					p0, p1, p2 = prim.Positions[i0], prim.Positions[i1], prim.Positions[i2]
				} else {
					p0, p1, p2 = prim.Positions[t*3], prim.Positions[t*3+1], prim.Positions[t*3+2]
				}
				if !isFiniteVec3(p0) || !isFiniteVec3(p1) || !isFiniteVec3(p2) {
					continue
				}
				tris = append(tris, tri3D{
					a:   p0.Sub(center).Scale(inv),
					b:   p1.Sub(center).Scale(inv),
					c:   p2.Sub(center).Scale(inv),
					col: base,
				})
			}
		}
	}
	if len(tris) == 0 {
		return img
	}

	yaw := math.Pi / 4
	pitch := 0.52
	cy, sy := math.Cos(yaw), math.Sin(yaw)
	cp, sp := math.Cos(pitch), math.Sin(pitch)
	right := math3d.Vec3{X: float32(cy), Y: 0, Z: float32(-sy)}
	fwd := math3d.Vec3{X: float32(sy * cp), Y: float32(sp), Z: float32(cy * cp)}
	up := fwd.Cross(right).Norm()
	light := math3d.Vec3{X: 0.45, Y: 0.82, Z: 0.36}.Norm()

	scale := float32(min(w, h)) * 0.42
	cx, cyPt := float32(w)*0.5, float32(h)*0.5

	zbuf := make([]float32, w*h)
	for i := range zbuf {
		zbuf[i] = -1e9
	}

	project := func(v math3d.Vec3) (x, y, z float32) {
		return cx + v.Dot(right)*scale, cyPt - v.Dot(up)*scale, v.Dot(fwd)
	}
	edge := func(ax, ay, bx, by, px, py float32) float32 {
		return (px-ax)*(by-ay) - (py-ay)*(bx-ax)
	}

	for _, t := range tris {
		n := t.b.Sub(t.a).Cross(t.c.Sub(t.a)).Norm()
		shade := 0.42 + 0.58*math.Abs(float64(n.Dot(light)))
		if math.IsNaN(shade) || math.IsInf(shade, 0) {
			shade = 0.6
		}
		shaded := color.RGBA{
			R: uint8(min(255, max(0, int(math.Round(float64(t.col.R)*shade))))),
			G: uint8(min(255, max(0, int(math.Round(float64(t.col.G)*shade))))),
			B: uint8(min(255, max(0, int(math.Round(float64(t.col.B)*shade))))),
			A: 0xFF,
		}
		x0, y0, z0 := project(t.a)
		x1, y1, z1 := project(t.b)
		x2, y2, z2 := project(t.c)
		area := edge(x0, y0, x1, y1, x2, y2)
		if math.IsNaN(float64(area)) || math.IsInf(float64(area), 0) || math.Abs(float64(area)) < 1e-4 {
			continue
		}
		if area < 0 {
			x1, y1, z1, x2, y2, z2 = x2, y2, z2, x1, y1, z1
			area = -area
		}
		minX := max(0, int(math.Floor(float64(min(x0, min(x1, x2))))))
		maxX := min(w-1, int(math.Ceil(float64(max(x0, max(x1, x2))))))
		minY := max(0, int(math.Floor(float64(min(y0, min(y1, y2))))))
		maxY := min(h-1, int(math.Ceil(float64(max(y0, max(y1, y2))))))
		for py := minY; py <= maxY; py++ {
			fy := float32(py) + 0.5
			for px := minX; px <= maxX; px++ {
				fx := float32(px) + 0.5
				w0 := edge(x1, y1, x2, y2, fx, fy)
				w1 := edge(x2, y2, x0, y0, fx, fy)
				w2 := edge(x0, y0, x1, y1, fx, fy)
				if w0 < 0 || w1 < 0 || w2 < 0 {
					continue
				}
				z := (w0*z0 + w1*z1 + w2*z2) / area
				idx := py*w + px
				if z > zbuf[idx] {
					zbuf[idx] = z
					img.SetRGBA(px, py, shaded)
				}
			}
		}
	}
	return img
}

// --- Animation (sprite strip sliced into an atlas OR glTF animation clips) ---

type decodedSpriteAnimResult struct {
	img        *decodedImageInfo
	frameW     int
	frameH     int
	frameCount int
	fps        int
	clipName   string
	atlasFile  GeneratedAssetFile
	totalBytes int64
}

func decodeUntrustedSpriteStripAnimation(target string, rawCand mcpGeneratorWireCandidate, brief AssetStyleBrief) (*decodedSpriteAnimResult, error) {
	if strings.EqualFold(path.Ext(target), ".json") {
		return nil, fmt.Errorf("animation sprite strip target %q must name an image file, not the atlas .json", target)
	}
	stem := assetTargetStem(target)
	if stem == "" || strings.HasSuffix(stem, "/") {
		return nil, fmt.Errorf("invalid animation target path %q", target)
	}
	imgRes, err := decodeUntrustedImage(rawCand.Data)
	if err != nil {
		return nil, fmt.Errorf("sprite strip image: %w", err)
	}
	fw, fh, fc := rawCand.FrameWidth, rawCand.FrameHeight, rawCand.FrameCount
	if fw <= 0 && fh <= 0 {
		switch {
		case fc >= 2 && imgRes.width%fc == 0:
			fw = imgRes.width / fc
			fh = imgRes.height
		case imgRes.width > imgRes.height && imgRes.width%imgRes.height == 0:
			fw = imgRes.height
			fh = imgRes.height
			fc = imgRes.width / fw
		case brief.PixelGrid > 0 && imgRes.width >= brief.PixelGrid*2 && imgRes.width%brief.PixelGrid == 0 && imgRes.height%brief.PixelGrid == 0:
			fw = brief.PixelGrid
			fh = imgRes.height
			fc = imgRes.width / fw
		}
	} else {
		if fw <= 0 {
			fw = fh
		}
		if fh <= 0 {
			fh = fw
		}
		if fc <= 0 && fw > 0 && fh > 0 && imgRes.width%fw == 0 && imgRes.height%fh == 0 {
			fc = (imgRes.width / fw) * (imgRes.height / fh)
		}
	}
	if fw <= 0 || fh <= 0 {
		return nil, fmt.Errorf("cannot slice %dx%d sprite strip into uniform frames (pass frameWidth/frameHeight or a horizontal strip)", imgRes.width, imgRes.height)
	}
	if imgRes.width%fw != 0 || imgRes.height%fh != 0 {
		return nil, fmt.Errorf("sprite strip %dx%d is not evenly divisible by frame size %dx%d", imgRes.width, imgRes.height, fw, fh)
	}
	cols := imgRes.width / fw
	rows := imgRes.height / fh
	maxFrames := cols * rows
	if fc <= 0 {
		fc = maxFrames
	}
	if fc < 2 {
		return nil, fmt.Errorf("animation sprite strip must have at least 2 frames (got %d)", fc)
	}
	if fc > maxFrames {
		return nil, fmt.Errorf("frameCount %d exceeds %dx%d grid capacity (%d)", fc, cols, rows, maxFrames)
	}
	if fc > maxGeneratedAnimationFrames {
		return nil, fmt.Errorf("animation sprite strip frameCount %d exceeds safety limit %d", fc, maxGeneratedAnimationFrames)
	}
	fps := rawCand.FPS
	if fps <= 0 {
		fps = defaultAnimationFPS
	}
	clipName := sanitizeIdentifierSlug(rawCand.ClipName, sanitizeIdentifierSlug(path.Base(stem), "clip"))
	durMs := max(1, int(math.Round(1000.0/float64(fps))))

	type rectJSON struct {
		X int `json:"x"`
		Y int `json:"y"`
		W int `json:"w"`
		H int `json:"h"`
	}
	type sizeJSON struct {
		W int `json:"w"`
		H int `json:"h"`
	}
	type frameEntry struct {
		Filename         string   `json:"filename"`
		Frame            rectJSON `json:"frame"`
		Rotated          bool     `json:"rotated"`
		Trimmed          bool     `json:"trimmed"`
		SpriteSourceSize rectJSON `json:"spriteSourceSize"`
		SourceSize       sizeJSON `json:"sourceSize"`
		Duration         int      `json:"duration"`
	}
	type frameTag struct {
		Name      string `json:"name"`
		From      int    `json:"from"`
		To        int    `json:"to"`
		Direction string `json:"direction"`
	}
	type atlasDoc struct {
		Frames []frameEntry `json:"frames"`
		Meta   struct {
			Image     string     `json:"image"`
			Scale     string     `json:"scale"`
			Size      sizeJSON   `json:"size"`
			FrameTags []frameTag `json:"frameTags"`
		} `json:"meta"`
	}
	doc := atlasDoc{Frames: make([]frameEntry, fc)}
	for i := 0; i < fc; i++ {
		fx := (i % cols) * fw
		fy := (i / cols) * fh
		doc.Frames[i] = frameEntry{
			Filename:         fmt.Sprintf("%s_%02d", clipName, i),
			Frame:            rectJSON{X: fx, Y: fy, W: fw, H: fh},
			SpriteSourceSize: rectJSON{X: 0, Y: 0, W: fw, H: fh},
			SourceSize:       sizeJSON{W: fw, H: fh},
			Duration:         durMs,
		}
	}
	doc.Meta.Image = path.Base(target)
	doc.Meta.Scale = "1"
	doc.Meta.Size = sizeJSON{W: imgRes.width, H: imgRes.height}
	doc.Meta.FrameTags = []frameTag{{
		Name:      clipName,
		From:      0,
		To:        fc - 1,
		Direction: "forward",
	}}
	atlasBytes, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode sprite strip atlas: %w", err)
	}
	atlasBytes = append(atlasBytes, '\n')
	if _, err := sprite.LoadAtlas(core.ImageSource{Pixels: imgRes.rgba}, atlasBytes); err != nil {
		return nil, fmt.Errorf("validate sprite strip atlas: %w", err)
	}
	total := int64(imgRes.width)*int64(imgRes.height)*4 + int64(len(imgRes.cleanPNG)) + int64(len(atlasBytes))
	return &decodedSpriteAnimResult{
		img:        imgRes,
		frameW:     fw,
		frameH:     fh,
		frameCount: fc,
		fps:        fps,
		clipName:   clipName,
		atlasFile: GeneratedAssetFile{
			Path:     stem + ".json",
			MimeType: "application/json",
			Data:     atlasBytes,
		},
		totalBytes: total,
	}, nil
}

// --- Tilesets (tileset PNG + deterministic .tileset.yaml draft with terrain rules) ---

type decodedTilesResult struct {
	img         *decodedImageInfo
	tileW       int
	tileH       int
	cols        int
	tileCount   int
	terrainName string
	terrainMode string
	tilesetFile GeneratedAssetFile
	totalBytes  int64
}

func decodeUntrustedTilesCandidate(target string, rawCand mcpGeneratorWireCandidate, brief AssetStyleBrief) (*decodedTilesResult, error) {
	imgRes, err := decodeUntrustedImage(rawCand.Data)
	if err != nil {
		return nil, fmt.Errorf("tileset image: %w", err)
	}
	tw, th := rawCand.TileWidth, rawCand.TileHeight
	if tw <= 0 {
		if brief.TileSize > 0 {
			tw = brief.TileSize
		} else if brief.PixelGrid > 0 {
			tw = brief.PixelGrid
		} else {
			tw = defaultBriefTileSize
		}
	}
	if th <= 0 {
		th = tw
	}
	if imgRes.width < tw || imgRes.height < th || imgRes.width%tw != 0 || imgRes.height%th != 0 {
		return nil, fmt.Errorf("tileset image %dx%d is not evenly divisible by %dx%d tiles", imgRes.width, imgRes.height, tw, th)
	}
	cols := imgRes.width / tw
	rows := imgRes.height / th
	tileCount := cols * rows
	if tileCount <= 0 {
		return nil, errors.New("tileset image holds zero tiles")
	}

	stem := assetTargetStem(target)
	if stem == "" || strings.HasSuffix(stem, "/") {
		return nil, fmt.Errorf("invalid tileset target path %q", target)
	}
	terrainName := sanitizeIdentifierSlug(rawCand.TerrainName, sanitizeIdentifierSlug(path.Base(stem), "terrain"))
	mode := strings.ToLower(strings.TrimSpace(rawCand.TerrainMode))
	if mode == "" {
		mode = "cardinal"
	}
	if mode != "cardinal" && mode != "blob" {
		return nil, fmt.Errorf("invalid tileset terrain mode %q (want cardinal or blob)", mode)
	}

	doc := &tilemap.TilesetDoc{
		Version:    tilemap.TilesetFormatVersion,
		Name:       path.Base(stem),
		TileWidth:  tw,
		TileHeight: th,
		Image:      target,
		Columns:    cols,
		TileCount:  tileCount,
		Terrains: []tilemap.TerrainDoc{{
			Name: terrainName,
			Mode: mode,
		}},
		Tiles: buildDefaultTerrainTiles(terrainName, mode, tileCount),
	}
	yamlBytes, err := tilemap.EncodeTileset(doc)
	if err != nil {
		return nil, fmt.Errorf("encode tileset draft: %w", err)
	}
	if _, err := tilemap.ParseTileset(yamlBytes); err != nil {
		return nil, fmt.Errorf("validate tileset draft: %w", err)
	}
	total := int64(imgRes.width)*int64(imgRes.height)*4 + int64(len(imgRes.cleanPNG)) + int64(len(yamlBytes))
	return &decodedTilesResult{
		img:         imgRes,
		tileW:       tw,
		tileH:       th,
		cols:        cols,
		tileCount:   tileCount,
		terrainName: terrainName,
		terrainMode: mode,
		tilesetFile: GeneratedAssetFile{
			Path:     stem + ".tileset.yaml",
			MimeType: "application/yaml",
			Data:     yamlBytes,
		},
		totalBytes: total,
	}, nil
}

// buildDefaultTerrainTiles generates deterministic, schema-valid autotile neighbor rules for up to 16 cardinal combinations (or valid blob combinations).
func buildDefaultTerrainTiles(terrainName, _ string, tileCount int) []tilemap.TileDoc {
	limit := min(tileCount, 16)
	tiles := make([]tilemap.TileDoc, 0, limit)
	for mask := 0; mask < limit; mask++ {
		var neighbors []string
		if mask&1 != 0 {
			neighbors = append(neighbors, "north")
		}
		if mask&2 != 0 {
			neighbors = append(neighbors, "east")
		}
		if mask&4 != 0 {
			neighbors = append(neighbors, "south")
		}
		if mask&8 != 0 {
			neighbors = append(neighbors, "west")
		}
		tiles = append(tiles, tilemap.TileDoc{
			ID:        mask,
			Terrain:   terrainName,
			Neighbors: neighbors,
		})
	}
	return tiles
}

// --- Style evaluators for models, animations, and tiles ---

func evaluateModelCandidate(cand *GeneratedCandidate, req *AssetGenerationRequest, brief AssetStyleBrief) {
	var checks []AssetStyleCheck

	// 1. Bounds check
	size := math3d.Vec3{
		X: cand.ModelBoundsMax[0] - cand.ModelBoundsMin[0],
		Y: cand.ModelBoundsMax[1] - cand.ModelBoundsMin[1],
		Z: cand.ModelBoundsMax[2] - cand.ModelBoundsMin[2],
	}
	maxExtent := float64(max(size.X, max(size.Y, size.Z)))
	maxBounds := brief.MaxModelBounds
	if maxBounds <= 0 {
		maxBounds = defaultBriefMaxModelBounds
	}
	boundsPass := maxExtent > 0 && maxExtent <= maxBounds
	boundsSummary := fmt.Sprintf("%.2f × %.2f × %.2f m", size.X, size.Y, size.Z)
	boundsDetail := fmt.Sprintf("%.2f × %.2f × %.2f m (brief max %.1f m)", size.X, size.Y, size.Z, maxBounds)
	if !boundsPass {
		boundsSummary = fmt.Sprintf("Extent %.2f m exceeds %.1f m", maxExtent, maxBounds)
	}
	checks = append(checks, AssetStyleCheck{
		Pass:    boundsPass,
		Title:   "Bounds",
		Summary: boundsSummary,
		Detail:  boundsDetail,
	})

	// 2. Triangle budget check
	maxTris := brief.MaxModelTriangles
	if maxTris <= 0 {
		maxTris = defaultBriefMaxModelTriangles
	}
	triPass := cand.ModelTriangles > 0 && cand.ModelTriangles <= maxTris
	triSummary := fmt.Sprintf("%d triangles", cand.ModelTriangles)
	triDetail := fmt.Sprintf("%d triangles, %d vertices (budget %d)", cand.ModelTriangles, cand.ModelVertices, maxTris)
	if !triPass {
		triSummary = fmt.Sprintf("%d tris, budget is %d", cand.ModelTriangles, maxTris)
	}
	checks = append(checks, AssetStyleCheck{
		Pass:    triPass,
		Title:   "Triangle budget",
		Summary: triSummary,
		Detail:  triDetail,
	})

	// 3. Texture budget check
	maxTex := brief.MaxModelTextures
	if maxTex <= 0 {
		maxTex = defaultBriefMaxModelTextures
	}
	maxTexDim := brief.MaxModelTextureDim
	if maxTexDim <= 0 {
		maxTexDim = defaultBriefMaxModelTexDim
	}
	texPass := cand.ModelTextures <= maxTex && cand.ModelMaxTextureDim <= maxTexDim
	texSummary := fmt.Sprintf("%d texture(s)", cand.ModelTextures)
	if cand.ModelMaxTextureDim > 0 {
		texSummary = fmt.Sprintf("%d tex · max %d px", cand.ModelTextures, cand.ModelMaxTextureDim)
	}
	texDetail := fmt.Sprintf("%d embedded texture(s), max %d px (budget %d tex, %d px)", cand.ModelTextures, cand.ModelMaxTextureDim, maxTex, maxTexDim)
	if !texPass {
		texSummary = fmt.Sprintf("Exceeds texture budget (%d / %d px)", maxTex, maxTexDim)
	}
	checks = append(checks, AssetStyleCheck{
		Pass:    texPass,
		Title:   "Texture budget",
		Summary: texSummary,
		Detail:  texDetail,
	})

	// 4. Animation clips check when this is a glTF animation or animated model
	if req.Kind == AssetGenAnimation || len(cand.ModelAnimations) > 0 {
		clipPass := len(cand.ModelAnimations) > 0
		clipSummary := fmt.Sprintf("%d clip(s)", len(cand.ModelAnimations))
		clipDetail := strings.Join(cand.ModelAnimations, ", ")
		if clipDetail == "" {
			clipDetail = "no glTF animation clips"
		}
		checks = append(checks, AssetStyleCheck{
			Pass:    clipPass,
			Title:   "Animation clips",
			Summary: clipSummary,
			Detail:  clipDetail,
		})
	}

	cand.Checks = checks
}

func evaluateAnimationCandidate(cand *GeneratedCandidate, req *AssetGenerationRequest, brief AssetStyleBrief, bg AssetPreviewBackground) {
	if cand.ModelDoc != nil {
		evaluateModelCandidate(cand, req, brief)
		return
	}
	evaluateImageCandidate(cand, req, brief, bg)
	frameCheck := AssetStyleCheck{
		Pass:    cand.AnimFrameCount >= 2 && cand.AnimFrameWidth > 0 && cand.AnimFrameHeight > 0,
		Title:   "Sprite strip atlas",
		Summary: fmt.Sprintf("%d frames · %d×%d @ %d fps", cand.AnimFrameCount, cand.AnimFrameWidth, cand.AnimFrameHeight, cand.AnimFPS),
		Detail:  fmt.Sprintf("clip %q sliced into %d frames (%d × %d px) with atlas JSON", cand.AnimClipName, cand.AnimFrameCount, cand.AnimFrameWidth, cand.AnimFrameHeight),
	}
	cand.Checks = append([]AssetStyleCheck{frameCheck}, cand.Checks...)
}

func evaluateTilesCandidate(cand *GeneratedCandidate, req *AssetGenerationRequest, brief AssetStyleBrief, bg AssetPreviewBackground) {
	evaluateImageCandidate(cand, req, brief, bg)
	gridPass := cand.TileWidth > 0 && cand.TileHeight > 0 && cand.TileCount > 0 && cand.Width%cand.TileWidth == 0 && cand.Height%cand.TileHeight == 0
	terrainLabel := strings.Join(cand.TerrainNames, ", ")
	if terrainLabel == "" {
		terrainLabel = "terrain"
	}
	tileChecks := []AssetStyleCheck{
		{
			Pass:    gridPass,
			Title:   "Tile grid",
			Summary: fmt.Sprintf("%d tiles · %d×%d px", cand.TileCount, cand.TileWidth, cand.TileHeight),
			Detail:  fmt.Sprintf("%d columns × %d rows of %d × %d px tiles", cand.TileColumns, cand.TileCount/max(1, cand.TileColumns), cand.TileWidth, cand.TileHeight),
		},
		{
			Pass:    len(cand.ExtraFiles) > 0,
			Title:   "Tileset draft",
			Summary: fmt.Sprintf("Terrain %q ready", terrainLabel),
			Detail:  fmt.Sprintf(".tileset.yaml draft with %q autotile terrain rules", terrainLabel),
		},
	}
	cand.Checks = append(tileChecks, cand.Checks...)
}

// --- Agent Recommendation (person-only Pick boundary) ---

// RecommendGeneratedCandidate marks candidateID in requestID as recommended with reason so the Generated Assets card highlights it for the person.
// It NEVER writes files or picks the candidate; Pick remains strictly person-only.
func (e *Editor) RecommendGeneratedCandidate(requestID, candidateID, reason string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	reason = sanitizeSingleLineMeta(reason)
	if reason == "" {
		return errors.New("editor: recommendation reason is required")
	}
	if runes := []rune(reason); len(runes) > 500 {
		reason = string(runes[:500])
	}
	e.assetGen.mu.Lock()
	var matchedReq *AssetGenerationRequest
	for _, r := range e.assetGen.requests {
		if r.ID == requestID || r.TargetPath == requestID {
			matchedReq = r
			break
		}
	}
	if matchedReq == nil {
		e.assetGen.mu.Unlock()
		return fmt.Errorf("editor: generated asset request %q not found", requestID)
	}
	found := false
	for i := range matchedReq.Candidates {
		if matchedReq.Candidates[i].ID == candidateID {
			found = true
			break
		}
	}
	if !found {
		e.assetGen.mu.Unlock()
		return fmt.Errorf("editor: candidate %q not found in request %q", candidateID, requestID)
	}
	for i := range matchedReq.Candidates {
		if matchedReq.Candidates[i].ID == candidateID {
			matchedReq.Candidates[i].Recommended = true
			matchedReq.Candidates[i].RecommendationReason = reason
		} else {
			matchedReq.Candidates[i].Recommended = false
			matchedReq.Candidates[i].RecommendationReason = ""
		}
	}
	matchedReq.SelectedCandidateID = candidateID
	matchedReq.LastNote = fmt.Sprintf("Recommended %s: %s", candidateID, reason)
	e.assetGen.rev++
	e.assetGen.mu.Unlock()
	e.notify()
	return nil
}

// --- Model Viewer Integration for In-Memory 3D Candidates ---

// PreviewGeneratedModelCandidate loads an in-memory 3D model or animated glTF candidate directly into the editor's model preview viewer without writing any file to disk.
func (e *Editor) PreviewGeneratedModelCandidate(requestID, candidateID string) (ModelPreviewInfo, error) {
	if e == nil {
		return ModelPreviewInfo{}, errors.New("editor: nil editor")
	}
	req, cand, err := e.lookupRequestCandidate(requestID, candidateID)
	if err != nil {
		return ModelPreviewInfo{}, err
	}
	doc := cand.ModelDoc
	if doc == nil && isGLBPayload(cand.CleanBytes) {
		doc, err = gltf.Load(cand.CleanBytes, nil)
		if err != nil {
			return ModelPreviewInfo{}, fmt.Errorf("editor: decode 3D candidate %s: %w", candidateID, err)
		}
	}
	if doc == nil {
		return ModelPreviewInfo{}, fmt.Errorf("editor: candidate %s of %s is not a 3D glTF model", candidateID, req.TargetPath)
	}
	player, err := anim3d.NewPlayer(doc)
	if err != nil {
		return ModelPreviewInfo{}, err
	}
	p := &e.modelPreview
	e.stopModelPreviewLoop()
	if p.renderer != nil {
		_ = p.renderer.Close()
		p.renderer = nil
	}
	p.rendered = nil
	p.renderErr = nil
	player.SetLoop(p.loop)
	label := fmt.Sprintf("generated:%s#%s", req.TargetPath, cand.ID)
	info := buildModelPreviewInfo(label, doc, player, 1.0)
	scene, scaleRoot, sceneNodes, built, deformParts, err := buildModelPreviewScene(doc, player, 1.0)
	if err != nil {
		return ModelPreviewInfo{}, err
	}
	p.path = label
	p.projectPath = e.ProjectPath
	p.loadRev++
	p.loadErr = nil
	p.doc = doc
	p.info = info
	p.player = player
	p.scale = 1.0
	p.scene = scene
	p.scaleRoot = scaleRoot
	p.sceneNodes = sceneNodes
	p.built = built
	p.deformParts = deformParts
	p.hasDeform = len(deformParts) > 0
	p.radius = modelBoundsRadius(info.ScaledBounds)
	if len(doc.Animations) > 0 {
		p.animIndex = 0
		p.animTime = 0
	} else {
		p.animIndex = -1
		p.animTime = 0
		p.playing = false
	}
	p.camera = frameModelPreviewCamera(info.ScaledBounds)
	p.camInit = true
	p.camPath = label
	p.poseRev++
	p.deformRev = p.poseRev
	p.renderRev++
	e.Status = fmt.Sprintf("Previewing 3D candidate %s (%d triangles)", cand.ID, cand.ModelTriangles)
	e.notify()
	return cloneModelPreviewInfo(info), nil
}
