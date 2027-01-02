package scenemodel

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	defaultUSDZGenerator    = "nsgo-dev/game scenemodel"
	defaultUSDZRootPrim     = "Scene"
	defaultUSDZTimeCodesSec = 24.0
	defaultUSDZJPEGQuality  = 92
	usdzZipAlignment        = 64
	usdzZipExtraID          = 0x1986 // Pixar/Apple USDZ alignment extra field ID
)

// USDZTextureFormat controls how [ExportUSDZ] encodes embedded texture images
// inside the USDZ archive.
type USDZTextureFormat int

const (
	// USDZTexturePNG encodes every texture as a lossless PNG (the default).
	USDZTexturePNG USDZTextureFormat = iota
	// USDZTextureJPEG encodes opaque color/normal/emissive textures as JPEG
	// (using USDZExportOptions.JPEGQuality) and keeps textures that require an
	// alpha channel as PNG.
	USDZTextureJPEG
)

// USDZExportOptions configures [ExportUSDZ] and [EncodeUSDZ].
type USDZExportOptions struct {
	// IncludeHidden includes nodes whose EffectiveVisible() or EffectiveEnabled()
	// is false (including hidden layers). When false (the default), hidden and
	// disabled subtrees are skipped, matching [ExportGLB].
	IncludeHidden bool
	// Flatten bakes each exported drawable node's world transform into a
	// single-level list of prims under the root Xform instead of preserving the
	// scene3d parent-child hierarchy. Returns an error wrapping
	// scene3d.ErrNotDecomposable if an exported node has a sheared world matrix.
	Flatten bool
	// Report, when non-nil, is populated with counts of exported entities and a
	// deterministic list of omitted scene features.
	Report *ExportReport
	// Animations holds optional sampled transform clips (GLBPathTranslation, GLBPathRotation, GLBPathScale) written as USD timeSamples on the targeted prims at each channel's own Times or its clip's. USD timeSamples interpolate linearly, so a channel with STEP or CUBICSPLINE interpolation is left out and recorded as "animation_channel". Cannot be combined with Flatten.
	Animations []GLBAnimation
	// Generator overrides the stage doc metadata string when non-empty
	// (defaults to "nsgo-dev/game scenemodel").
	Generator string
	// RootPrimName overrides the root Xform and defaultPrim name (defaults to
	// "Scene", sanitized to a valid USD identifier).
	RootPrimName string
	// TimeCodesPerSecond sets the USD stage timeCodesPerSecond when Animations
	// are exported (0 defaults to 24).
	TimeCodesPerSecond float64
	// TextureFormat selects PNG (default) or JPEG for embedded opaque textures.
	TextureFormat USDZTextureFormat
	// JPEGQuality sets the JPEG quality in [1, 100] when TextureFormat is
	// USDZTextureJPEG (0 defaults to 92).
	JPEGQuality int
}

// ExportUSDZ writes the built scene b to w as a deterministic, uncompressed (Store, method 0), 64-byte-aligned USDZ archive suitable for Apple AR Quick Look, RealityKit, and OpenUSD tools. The first entry is the root OpenUSD ASCII (.usda) layer followed by deduplicated embedded PNG/JPEG textures under textures/. An instanced drawable (Drawable.Instances) is written as one copy of its parts per instance, each under an Xform holding the instance's transform.
func ExportUSDZ(b *Built, w io.Writer, opts USDZExportOptions) error {
	if b == nil {
		return errors.New("scenemodel: nil Built")
	}
	if w == nil {
		return errors.New("scenemodel: nil writer")
	}
	if err := b.checkNotDropped(); err != nil {
		return err
	}
	return newUSDZExporter(b, opts).export(w)
}

// EncodeUSDZ encodes b into a deterministic, uncompressed, 64-byte-aligned USDZ
// archive and returns the raw bytes.
func EncodeUSDZ(b *Built, opts USDZExportOptions) ([]byte, error) {
	if b == nil {
		return nil, errors.New("scenemodel: nil Built")
	}
	var buf bytes.Buffer
	if err := newUSDZExporter(b, opts).export(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// --- USDZ Internal Structures ---

type usdzTextureEntry struct {
	path string // e.g. "textures/tex_000.png"
	data []byte
}

type usdzAnimData struct {
	hasTranslate bool
	tTimes       []float64
	tVals        []math3d.Vec3
	hasRotate    bool
	rTimes       []float64
	rVals        []math3d.Quat
	hasScale     bool
	sTimes       []float64
	sVals        []math3d.Vec3
}

type usdzExporter struct {
	built *Built
	opts  USDZExportOptions

	rootPrim string
	tps      float64

	drawableByNode map[*scene3d.Node]*Drawable
	requiredNodes  map[*scene3d.Node]bool
	requiredAncs   map[*scene3d.Node]bool
	animatedNodes  map[*scene3d.Node]bool
	animatedNames  map[string]bool
	nodeAnim       map[*scene3d.Node]*usdzAnimData
	hasAnyAnim     bool
	minTimeCode    float64
	maxTimeCode    float64

	matCache      map[exportMaterialKey]string // material -> full USD path (/Scene/Materials/...)
	matOrder      []exportMaterialKey
	matNames      map[string]bool
	matUSDA       map[exportMaterialKey]string
	texPtrCache   map[*Texture]string
	texHashCache  map[[32]byte]string
	texEntries    []usdzTextureEntry
	exportedNodes map[*scene3d.Node]bool

	report ExportReport
}

func newUSDZExporter(b *Built, opts USDZExportOptions) *usdzExporter {
	drawableByNode := make(map[*scene3d.Node]*Drawable, len(b.Drawables))
	for _, d := range b.Drawables {
		if d != nil && d.Node != nil && d.LODLevel() == 0 {
			drawableByNode[d.Node] = d
		}
	}
	rootPrim := sanitizeUSDIdent(cmp.Or(opts.RootPrimName, defaultUSDZRootPrim), defaultUSDZRootPrim)
	tps := opts.TimeCodesPerSecond
	if tps == 0 {
		tps = defaultUSDZTimeCodesSec
	}
	return &usdzExporter{
		built:          b,
		opts:           opts,
		rootPrim:       rootPrim,
		tps:            tps,
		drawableByNode: drawableByNode,
		requiredNodes:  make(map[*scene3d.Node]bool),
		requiredAncs:   make(map[*scene3d.Node]bool),
		animatedNodes:  make(map[*scene3d.Node]bool),
		animatedNames:  make(map[string]bool),
		nodeAnim:       make(map[*scene3d.Node]*usdzAnimData),
		matCache:       make(map[exportMaterialKey]string),
		matNames:       make(map[string]bool),
		matUSDA:        make(map[exportMaterialKey]string),
		texPtrCache:    make(map[*Texture]string),
		texHashCache:   make(map[[32]byte]string),
		exportedNodes:  make(map[*scene3d.Node]bool),
	}
}

func (e *usdzExporter) export(w io.Writer) error {
	if e.opts.Report != nil {
		*e.opts.Report = ExportReport{}
	}
	if e.opts.Flatten && len(e.opts.Animations) > 0 {
		return errors.New("scenemodel: USDZExportOptions.Animations cannot be combined with Flatten")
	}
	if math.IsNaN(e.tps) || math.IsInf(e.tps, 0) || e.tps <= 0 {
		return fmt.Errorf("scenemodel: USDZExportOptions.TimeCodesPerSecond %v must be finite and positive", e.tps)
	}
	switch e.opts.TextureFormat {
	case USDZTexturePNG, USDZTextureJPEG:
	default:
		return fmt.Errorf("scenemodel: unknown USDZExportOptions.TextureFormat %d", e.opts.TextureFormat)
	}
	if e.opts.JPEGQuality < 0 || e.opts.JPEGQuality > 100 {
		return fmt.Errorf("scenemodel: USDZExportOptions.JPEGQuality %d must be in [0, 100]", e.opts.JPEGQuality)
	}

	roots := e.orderedExportRoots()
	if err := e.prepareAnimations(&roots); err != nil {
		return err
	}

	for _, d := range e.built.Drawables {
		if d.LODLevel() > 0 && e.nodeIncluded(d.Node) {
			e.addSkip("lod", d.Object, coarserLODSkip(d))
		}
	}

	var geomBuf strings.Builder
	rootUsed := map[string]bool{"Materials": true}
	if e.opts.Flatten {
		for _, r := range roots {
			if err := e.visitFlattened(&geomBuf, r, rootUsed); err != nil {
				return err
			}
		}
	} else {
		for _, r := range roots {
			if err := e.visitHierarchical(&geomBuf, r, 1, rootUsed); err != nil {
				return err
			}
		}
	}

	var usda strings.Builder
	usda.WriteString("#usda 1.0\n(\n")
	fmt.Fprintf(&usda, "    defaultPrim = %q\n", e.rootPrim)
	fmt.Fprintf(&usda, "    doc = %s\n", escapeUSDAString(cmp.Or(e.opts.Generator, defaultUSDZGenerator)))
	usda.WriteString("    metersPerUnit = 1\n")
	if e.hasAnyAnim {
		fmt.Fprintf(&usda, "    startTimeCode = %s\n", formatUSDFloat64(e.minTimeCode))
		fmt.Fprintf(&usda, "    endTimeCode = %s\n", formatUSDFloat64(e.maxTimeCode))
		fmt.Fprintf(&usda, "    timeCodesPerSecond = %s\n", formatUSDFloat64(e.tps))
	}
	usda.WriteString("    upAxis = \"Y\"\n)\n\n")

	fmt.Fprintf(&usda, "def Xform %q\n{\n", e.rootPrim)
	if len(e.matOrder) > 0 {
		usda.WriteString("    def Scope \"Materials\"\n    {\n")
		for _, matID := range e.matOrder {
			usda.WriteString(e.matUSDA[matID])
		}
		usda.WriteString("    }\n")
	}
	usda.WriteString(geomBuf.String())
	usda.WriteString("}\n")

	e.recordSkippedSceneObjects()
	e.report.Materials = len(e.matOrder)
	e.report.Textures = len(e.texEntries)

	entries := make([]usdzZipEntry, 0, 1+len(e.texEntries))
	entries = append(entries, usdzZipEntry{
		name: "scene.usda",
		data: []byte(usda.String()),
	})
	for _, te := range e.texEntries {
		entries = append(entries, usdzZipEntry{
			name: te.path,
			data: te.data,
		})
	}

	if err := writeUSDZAlignedZip(w, entries); err != nil {
		return fmt.Errorf("scenemodel: write USDZ: %w", err)
	}
	if e.opts.Report != nil {
		*e.opts.Report = e.report
	}
	return nil
}

func (e *usdzExporter) nodeIncluded(n *scene3d.Node) bool {
	if n == nil {
		return false
	}
	if e.opts.IncludeHidden {
		return true
	}
	return n.EffectiveVisible() && n.EffectiveEnabled()
}

func (e *usdzExporter) orderedExportRoots() []*scene3d.Node {
	if len(e.built.Layers) > 0 {
		layers := orderedMapNodes(e.built.Layers)
		var roots []*scene3d.Node
		for _, ln := range layers {
			if !e.nodeIncluded(ln) {
				continue
			}
			if e.drawableByNode[ln] == nil && isIdentityTransform(ln.Local) {
				roots = append(roots, ln.Children()...)
			} else {
				roots = append(roots, ln)
			}
		}
		return roots
	}
	if len(e.built.Objects) > 0 {
		inObjects := make(map[*scene3d.Node]bool, len(e.built.Objects))
		for _, n := range e.built.Objects {
			if n != nil {
				inObjects[n] = true
			}
		}
		topObjects := make(map[string]*scene3d.Node)
		for id, n := range e.built.Objects {
			if n != nil && !hasAncestorIn(n, inObjects) {
				topObjects[id] = n
			}
		}
		return orderedMapNodes(topObjects)
	}
	inDrawables := make(map[*scene3d.Node]bool, len(e.built.Drawables))
	for _, d := range e.built.Drawables {
		if d != nil && d.Node != nil {
			inDrawables[d.Node] = true
		}
	}
	seen := make(map[*scene3d.Node]bool, len(e.built.Drawables))
	var roots []*scene3d.Node
	for _, d := range e.built.Drawables {
		if d != nil && d.Node != nil && !seen[d.Node] && !hasAncestorIn(d.Node, inDrawables) {
			seen[d.Node] = true
			roots = append(roots, d.Node)
		}
	}
	return roots
}

func (e *usdzExporter) prepareAnimations(roots *[]*scene3d.Node) error {
	if len(e.opts.Animations) == 0 {
		return nil
	}
	// Map node names in deterministic order for NodeName resolution.
	byName := make(map[string]*scene3d.Node)
	for _, id := range slices.Sorted(maps.Keys(e.built.Objects)) {
		if n := e.built.Objects[id]; n != nil {
			byName[id] = n
		}
	}
	var walkNames func(n *scene3d.Node)
	walkNames = func(n *scene3d.Node) {
		if n == nil {
			return
		}
		if n.Name != "" {
			if _, exists := byName[n.Name]; !exists {
				byName[n.Name] = n
			}
		}
		for _, c := range n.Children() {
			walkNames(c)
		}
	}
	for _, r := range *roots {
		walkNames(r)
	}

	var required []*scene3d.Node
	exportedAnims := 0
	for ai := range e.opts.Animations {
		anim := &e.opts.Animations[ai]
		e.report.Skipped = append(e.report.Skipped, anim.Skipped...)
		if len(anim.Channels) == 0 {
			continue
		}
		if err := validateGLBAnimationTimes(ai, anim); err != nil {
			return err
		}
		wroteAny := false
		for ci := range anim.Channels {
			ch := &anim.Channels[ci]
			if err := validateGLBChannel(ai, anim, ci, ch); err != nil {
				return err
			}
			target := ch.Node
			if target == nil && ch.NodeName != "" {
				target = byName[ch.NodeName]
			}
			if target == nil {
				return fmt.Errorf("scenemodel: animation %d (%q) channel %d targets unknown node %q", ai, anim.Name, ci, ch.NodeName)
			}
			if !e.nodeIncluded(target) {
				e.addSkip("animation_channel", target.Name, fmt.Sprintf("animation %q %s channel targets a hidden or disabled node", anim.Name, ch.Path))
				continue
			}
			if ch.Path == GLBPathWeights {
				e.addSkip("animation_channel", target.Name, "morph target weight channels are not exported to USDZ")
				continue
			}
			if ch.Interpolation != "" && ch.Interpolation != gltf.InterpolationLinear {
				e.addSkip("animation_channel", target.Name, fmt.Sprintf("animation %q %s channel has %s interpolation, which USD timeSamples cannot hold", anim.Name, ch.Path, ch.Interpolation))
				continue
			}
			times := glbKeyTimes(anim, ch.Times)
			timeCodes := make([]float64, len(times))
			for i, ts := range times {
				timeCodes[i] = float64(ts) * e.tps
			}
			ad := e.nodeAnim[target]
			if ad == nil {
				ad = &usdzAnimData{}
				e.nodeAnim[target] = ad
			}
			switch ch.Path {
			case GLBPathTranslation:
				if ad.hasTranslate {
					e.addSkip("animation_channel", target.Name, fmt.Sprintf("animation %q %s channel conflicts with an earlier clip on the same node", anim.Name, ch.Path))
					continue
				}
				ad.hasTranslate = true
				ad.tTimes = timeCodes
				ad.tVals = ch.Translations
			case GLBPathRotation:
				if ad.hasRotate {
					e.addSkip("animation_channel", target.Name, fmt.Sprintf("animation %q %s channel conflicts with an earlier clip on the same node", anim.Name, ch.Path))
					continue
				}
				ad.hasRotate = true
				ad.rTimes = timeCodes
				ad.rVals = ch.Rotations
			case GLBPathScale:
				if ad.hasScale {
					e.addSkip("animation_channel", target.Name, fmt.Sprintf("animation %q %s channel conflicts with an earlier clip on the same node", anim.Name, ch.Path))
					continue
				}
				ad.hasScale = true
				ad.sTimes = timeCodes
				ad.sVals = ch.Scales
			}
			e.animatedNodes[target] = true
			if !e.requiredNodes[target] {
				e.requiredNodes[target] = true
				required = append(required, target)
			}
			if !e.hasAnyAnim {
				e.hasAnyAnim = true
				e.minTimeCode = timeCodes[0]
				e.maxTimeCode = timeCodes[len(timeCodes)-1]
			} else {
				e.minTimeCode = min(e.minTimeCode, timeCodes[0])
				e.maxTimeCode = max(e.maxTimeCode, timeCodes[len(timeCodes)-1])
			}
			wroteAny = true
		}
		if wroteAny {
			exportedAnims++
		}
	}
	e.report.Animations = exportedAnims

	// Ensure ancestors of animated nodes are marked required so they are exported,
	// and attach any detached animated hierarchy as an extra export root (matching ExportGLB).
	isLayerNode := make(map[*scene3d.Node]bool, len(e.built.Layers))
	for _, ln := range e.built.Layers {
		if ln != nil {
			isLayerNode[ln] = true
		}
	}
	rootSet := make(map[*scene3d.Node]bool, len(*roots))
	rootAncestors := make(map[*scene3d.Node]bool)
	recordRoot := func(r *scene3d.Node) {
		rootSet[r] = true
		for p := r.Parent(); p != nil; p = p.Parent() {
			rootAncestors[p] = true
		}
	}
	for _, r := range *roots {
		if r != nil {
			recordRoot(r)
		}
	}
	for _, n := range required {
		path := []*scene3d.Node{n}
		cur := n
		for {
			if rootSet[cur] {
				for _, anc := range path[1:] {
					e.requiredAncs[anc] = true
				}
				break
			}
			p := cur.Parent()
			if p == nil || rootAncestors[p] {
				addRoot := cur
				markEnd := len(path)
				if isLayerNode[cur] && e.drawableByNode[cur] == nil && isIdentityTransform(cur.Local) && len(path) >= 2 {
					addRoot = path[len(path)-2]
					markEnd = len(path) - 1
				}
				if !rootSet[addRoot] {
					*roots = append(*roots, addRoot)
					recordRoot(addRoot)
				}
				for _, anc := range path[1:markEnd] {
					e.requiredAncs[anc] = true
				}
				break
			}
			path = append(path, p)
			cur = p
		}
	}
	return nil
}

func (e *usdzExporter) subtreeNeeded(n *scene3d.Node) bool {
	if n == nil || !e.nodeIncluded(n) {
		return false
	}
	if e.requiredNodes[n] || e.requiredAncs[n] {
		return true
	}
	if d := e.drawableByNode[n]; d != nil && len(d.Parts) > 0 {
		return true
	}
	for _, c := range n.Children() {
		if e.subtreeNeeded(c) {
			return true
		}
	}
	return false
}

func (e *usdzExporter) visitHierarchical(w *strings.Builder, n *scene3d.Node, indent int, siblingNames map[string]bool) error {
	if !e.subtreeNeeded(n) {
		return nil
	}
	var drawable *Drawable
	if d := e.drawableByNode[n]; d != nil && len(d.Parts) > 0 {
		drawable = d
	}

	rawName := n.Name
	if rawName == "" && drawable != nil {
		rawName = drawable.Object
	}
	primName := uniqueUSDChildName(rawName, "Node", siblingNames)

	e.exportedNodes[n] = true
	e.report.Nodes++
	pad := strings.Repeat("    ", indent)

	// Single-part drawable: emit directly as def Mesh (UsdGeomMesh is Xformable
	// and can host children), preserving 1-to-1 node count on round-trip.
	if drawable != nil && len(drawable.Parts) == 1 && drawable.Instances == nil {
		p := &drawable.Parts[0]
		matPath, err := e.exportMaterial(drawable.Node, p)
		if err != nil {
			return fmt.Errorf("scenemodel: object %q part 0: %w", drawable.Object, err)
		}
		fmt.Fprintf(w, "%sdef Mesh %q (\n%s    prepend apiSchemas = [\"MaterialBindingAPI\"]\n%s)\n%s{\n", pad, primName, pad, pad, pad)
		if err := e.writeTransformOps(w, n.Local, e.nodeAnim[n], indent+1, primName); err != nil {
			return err
		}
		if err := e.writeMeshGeometry(w, p, matPath, indent+1); err != nil {
			return fmt.Errorf("scenemodel: object %q part 0: %w", drawable.Object, err)
		}
		e.report.Meshes++
		childNames := map[string]bool{}
		for _, c := range n.Children() {
			if err := e.visitHierarchical(w, c, indent+1, childNames); err != nil {
				return err
			}
		}
		fmt.Fprintf(w, "%s}\n", pad)
		return nil
	}

	// Transform-only Xform or multi-part drawable.
	fmt.Fprintf(w, "%sdef Xform %q\n%s{\n", pad, primName, pad)
	if err := e.writeTransformOps(w, n.Local, e.nodeAnim[n], indent+1, primName); err != nil {
		return err
	}
	childNames := map[string]bool{}
	if drawable != nil && drawable.Instances != nil {
		if err := e.writeInstanceParts(w, drawable, primName, indent+1, childNames); err != nil {
			return err
		}
	} else if drawable != nil {
		for pi := range drawable.Parts {
			p := &drawable.Parts[pi]
			matPath, err := e.exportMaterial(drawable.Node, p)
			if err != nil {
				return fmt.Errorf("scenemodel: object %q part %d: %w", drawable.Object, pi, err)
			}
			partName := uniqueUSDChildName(fmt.Sprintf("%s_Part_%d", primName, pi), "Part", childNames)
			cpad := strings.Repeat("    ", indent+1)
			fmt.Fprintf(w, "%sdef Mesh %q (\n%s    prepend apiSchemas = [\"MaterialBindingAPI\"]\n%s)\n%s{\n", cpad, partName, cpad, cpad, cpad)
			if err := e.writeMeshGeometry(w, p, matPath, indent+2); err != nil {
				return fmt.Errorf("scenemodel: object %q part %d: %w", drawable.Object, pi, err)
			}
			fmt.Fprintf(w, "%s}\n", cpad)
			e.report.Meshes++
		}
	}
	for _, c := range n.Children() {
		if err := e.visitHierarchical(w, c, indent+1, childNames); err != nil {
			return err
		}
	}
	fmt.Fprintf(w, "%s}\n", pad)
	return nil
}

func (e *usdzExporter) visitFlattened(w *strings.Builder, n *scene3d.Node, rootNames map[string]bool) error {
	if n == nil || !e.nodeIncluded(n) {
		return nil
	}
	if d := e.drawableByNode[n]; d != nil && len(d.Parts) > 0 {
		world, err := flattenedWorldTransform(n)
		if err != nil {
			return err
		}
		rawName := cmp.Or(n.Name, d.Object)
		primName := uniqueUSDChildName(rawName, "Node", rootNames)
		e.report.Nodes++
		pad := "    "
		if len(d.Parts) == 1 && d.Instances == nil {
			p := &d.Parts[0]
			matPath, err := e.exportMaterial(d.Node, p)
			if err != nil {
				return fmt.Errorf("scenemodel: object %q part 0: %w", d.Object, err)
			}
			fmt.Fprintf(w, "%sdef Mesh %q (\n%s    prepend apiSchemas = [\"MaterialBindingAPI\"]\n%s)\n%s{\n", pad, primName, pad, pad, pad)
			if err := e.writeTransformOps(w, world, nil, 2, primName); err != nil {
				return err
			}
			if err := e.writeMeshGeometry(w, p, matPath, 2); err != nil {
				return fmt.Errorf("scenemodel: object %q part 0: %w", d.Object, err)
			}
			fmt.Fprintf(w, "%s}\n", pad)
			e.report.Meshes++
		} else {
			fmt.Fprintf(w, "%sdef Xform %q\n%s{\n", pad, primName, pad)
			if err := e.writeTransformOps(w, world, nil, 2, primName); err != nil {
				return err
			}
			childNames := map[string]bool{}
			parts := d.Parts
			if d.Instances != nil {
				if err := e.writeInstanceParts(w, d, primName, 2, childNames); err != nil {
					return err
				}
				parts = nil
			}
			for pi := range parts {
				p := &parts[pi]
				matPath, err := e.exportMaterial(d.Node, p)
				if err != nil {
					return fmt.Errorf("scenemodel: object %q part %d: %w", d.Object, pi, err)
				}
				partName := uniqueUSDChildName(fmt.Sprintf("%s_Part_%d", primName, pi), "Part", childNames)
				fmt.Fprintf(w, "        def Mesh %q (\n            prepend apiSchemas = [\"MaterialBindingAPI\"]\n        )\n        {\n", partName)
				if err := e.writeMeshGeometry(w, p, matPath, 3); err != nil {
					return fmt.Errorf("scenemodel: object %q part %d: %w", d.Object, pi, err)
				}
				w.WriteString("        }\n")
				e.report.Meshes++
			}
			fmt.Fprintf(w, "%s}\n", pad)
		}
	}
	for _, c := range n.Children() {
		if err := e.visitFlattened(w, c, rootNames); err != nil {
			return err
		}
	}
	return nil
}

// writeInstanceParts writes the parts of d, an instanced drawable (Drawable.Instances), once per instance, each copy under an Xform prim named <primName>_Instance_<i> that holds the instance's transform in the space of d's node, so the stage shows every copy Renderer draws. Instance attributes such as _COLOR have no USD counterpart here and are recorded in the report as skipped "custom_attribute" entries.
func (e *usdzExporter) writeInstanceParts(w *strings.Builder, d *Drawable, primName string, indent int, names map[string]bool) error {
	pad := strings.Repeat("    ", indent)
	cpad := strings.Repeat("    ", indent+1)
	for ii, t := range d.Instances.Transforms {
		instName := uniqueUSDChildName(fmt.Sprintf("%s_Instance_%d", primName, ii), "Instance", names)
		fmt.Fprintf(w, "%sdef Xform %q\n%s{\n", pad, instName, pad)
		if err := e.writeTransformOps(w, t, nil, indent+1, instName); err != nil {
			return err
		}
		partNames := map[string]bool{}
		for pi := range d.Parts {
			p := &d.Parts[pi]
			matPath, err := e.exportMaterial(d.Node, p)
			if err != nil {
				return fmt.Errorf("scenemodel: object %q part %d: %w", d.Object, pi, err)
			}
			partName := uniqueUSDChildName(fmt.Sprintf("%s_Part_%d", instName, pi), "Part", partNames)
			fmt.Fprintf(w, "%sdef Mesh %q (\n%s    prepend apiSchemas = [\"MaterialBindingAPI\"]\n%s)\n%s{\n", cpad, partName, cpad, cpad, cpad)
			if err := e.writeMeshGeometry(w, p, matPath, indent+2); err != nil {
				return fmt.Errorf("scenemodel: object %q part %d: %w", d.Object, pi, err)
			}
			fmt.Fprintf(w, "%s}\n", cpad)
			e.report.Meshes++
		}
		fmt.Fprintf(w, "%s}\n", pad)
	}
	for _, name := range slices.Sorted(maps.Keys(d.Instances.Custom)) {
		e.addSkip("custom_attribute", d.Object, "instance attribute "+name+" is not exported to USDZ")
	}
	return nil
}

func (e *usdzExporter) writeTransformOps(w *strings.Builder, t math3d.Transform, anim *usdzAnimData, indent int, name string) error {
	if err := validateFiniteVec3(t.Pos, "position"); err != nil {
		return fmt.Errorf("scenemodel: node %q %w", name, err)
	}
	if err := validateFiniteVec3(t.Scale, "scale"); err != nil {
		return fmt.Errorf("scenemodel: node %q %w", name, err)
	}
	if !isFinite(t.Rot.X) || !isFinite(t.Rot.Y) || !isFinite(t.Rot.Z) || !isFinite(t.Rot.W) {
		return fmt.Errorf("scenemodel: node %q rotation is not finite", name)
	}
	rot := normalizeExportQuat(t.Rot)
	pos := math3d.Vec3{X: cleanFloat32(t.Pos.X), Y: cleanFloat32(t.Pos.Y), Z: cleanFloat32(t.Pos.Z)}
	q := math3d.Quat{X: cleanFloat32(rot.X), Y: cleanFloat32(rot.Y), Z: cleanFloat32(rot.Z), W: cleanFloat32(rot.W)}
	scale := math3d.Vec3{X: cleanFloat32(t.Scale.X), Y: cleanFloat32(t.Scale.Y), Z: cleanFloat32(t.Scale.Z)}

	pad := strings.Repeat("    ", indent)
	var ops []string

	if anim != nil && anim.hasTranslate {
		fmt.Fprintf(w, "%sdouble3 xformOp:translate.timeSamples = {\n", pad)
		for i, tc := range anim.tTimes {
			v := anim.tVals[i]
			fmt.Fprintf(w, "%s    %s: (%s, %s, %s),\n", pad, formatUSDFloat64(tc),
				formatUSDFloat32(v.X), formatUSDFloat32(v.Y), formatUSDFloat32(v.Z))
		}
		fmt.Fprintf(w, "%s}\n", pad)
		ops = append(ops, `"xformOp:translate"`)
	} else if pos != (math3d.Vec3{}) {
		fmt.Fprintf(w, "%sdouble3 xformOp:translate = (%s, %s, %s)\n", pad,
			formatUSDFloat32(pos.X), formatUSDFloat32(pos.Y), formatUSDFloat32(pos.Z))
		ops = append(ops, `"xformOp:translate"`)
	}

	if anim != nil && anim.hasRotate {
		fmt.Fprintf(w, "%squatf xformOp:orient.timeSamples = {\n", pad)
		for i, tc := range anim.rTimes {
			rq := unitQuatPreserveSign(anim.rVals[i])
			// USD quatf order is (w, x, y, z) = (real, i, j, k).
			fmt.Fprintf(w, "%s    %s: (%s, %s, %s, %s),\n", pad, formatUSDFloat64(tc),
				formatUSDFloat32(rq.W), formatUSDFloat32(rq.X), formatUSDFloat32(rq.Y), formatUSDFloat32(rq.Z))
		}
		fmt.Fprintf(w, "%s}\n", pad)
		ops = append(ops, `"xformOp:orient"`)
	} else if q != math3d.QuatIdentity() && q != (math3d.Quat{W: -1}) {
		// USD quatf order is (w, x, y, z).
		fmt.Fprintf(w, "%squatf xformOp:orient = (%s, %s, %s, %s)\n", pad,
			formatUSDFloat32(q.W), formatUSDFloat32(q.X), formatUSDFloat32(q.Y), formatUSDFloat32(q.Z))
		ops = append(ops, `"xformOp:orient"`)
	}

	if anim != nil && anim.hasScale {
		fmt.Fprintf(w, "%sfloat3 xformOp:scale.timeSamples = {\n", pad)
		for i, tc := range anim.sTimes {
			v := anim.sVals[i]
			fmt.Fprintf(w, "%s    %s: (%s, %s, %s),\n", pad, formatUSDFloat64(tc),
				formatUSDFloat32(v.X), formatUSDFloat32(v.Y), formatUSDFloat32(v.Z))
		}
		fmt.Fprintf(w, "%s}\n", pad)
		ops = append(ops, `"xformOp:scale"`)
	} else if scale != math3d.Vec3One() {
		fmt.Fprintf(w, "%sfloat3 xformOp:scale = (%s, %s, %s)\n", pad,
			formatUSDFloat32(scale.X), formatUSDFloat32(scale.Y), formatUSDFloat32(scale.Z))
		ops = append(ops, `"xformOp:scale"`)
	}

	if len(ops) > 0 {
		fmt.Fprintf(w, "%suniform token[] xformOpOrder = [%s]\n", pad, strings.Join(ops, ", "))
	}
	return nil
}

func (e *usdzExporter) writeMeshGeometry(w *strings.Builder, p *Part, matPath string, indent int) error {
	m := p.Mesh
	if err := m.Validate(); err != nil {
		return err
	}
	n := len(m.Positions)
	if n == 0 {
		return errors.New("mesh has no vertices")
	}
	pad := strings.Repeat("    ", indent)

	// Extent (bounding box)
	lo, hi := m.Positions[0], m.Positions[0]
	for _, pt := range m.Positions[1:] {
		lo.X, lo.Y, lo.Z = min(lo.X, pt.X), min(lo.Y, pt.Y), min(lo.Z, pt.Z)
		hi.X, hi.Y, hi.Z = max(hi.X, pt.X), max(hi.Y, pt.Y), max(hi.Z, pt.Z)
	}
	fmt.Fprintf(w, "%sfloat3[] extent = [(%s, %s, %s), (%s, %s, %s)]\n", pad,
		formatUSDFloat32(lo.X), formatUSDFloat32(lo.Y), formatUSDFloat32(lo.Z),
		formatUSDFloat32(hi.X), formatUSDFloat32(hi.Y), formatUSDFloat32(hi.Z))

	// Indices (triangle list)
	numIdx := len(m.Indices)
	if numIdx == 0 {
		numIdx = n
	}
	numTris := numIdx / 3
	fmt.Fprintf(w, "%sint[] faceVertexCounts = [", pad)
	for i := range numTris {
		if i > 0 {
			w.WriteString(", ")
		}
		w.WriteByte('3')
	}
	w.WriteString("]\n")

	fmt.Fprintf(w, "%sint[] faceVertexIndices = [", pad)
	for i := range numTris * 3 {
		if i > 0 {
			w.WriteString(", ")
		}
		idx := uint32(i)
		if len(m.Indices) > 0 {
			idx = m.Indices[i]
		}
		w.WriteString(strconv.FormatUint(uint64(idx), 10))
	}
	w.WriteString("]\n")

	// Points
	fmt.Fprintf(w, "%spoint3f[] points = [", pad)
	for i, pt := range m.Positions {
		if i > 0 {
			w.WriteString(", ")
		}
		fmt.Fprintf(w, "(%s, %s, %s)", formatUSDFloat32(pt.X), formatUSDFloat32(pt.Y), formatUSDFloat32(pt.Z))
	}
	w.WriteString("]\n")

	// Normals
	if len(m.Normals) == n {
		fmt.Fprintf(w, "%snormal3f[] normals = [", pad)
		for i, nrm := range m.Normals {
			nrm = normalizeExportVec3(nrm, math3d.Vec3{Y: 1})
			if i > 0 {
				w.WriteString(", ")
			}
			fmt.Fprintf(w, "(%s, %s, %s)", formatUSDFloat32(nrm.X), formatUSDFloat32(nrm.Y), formatUSDFloat32(nrm.Z))
		}
		w.WriteString("] (\n")
		fmt.Fprintf(w, "%s    interpolation = \"vertex\"\n%s)\n", pad, pad)
	}

	// Primary UVs (primvars:st), flipping V from glTF top-left to USD bottom-left.
	if len(m.UVs) == n {
		fmt.Fprintf(w, "%stexCoord2f[] primvars:st = [", pad)
		for i, uv := range m.UVs {
			if i > 0 {
				w.WriteString(", ")
			}
			fmt.Fprintf(w, "(%s, %s)", formatUSDFloat32(uv.X), formatUSDFloat32(1-uv.Y))
		}
		w.WriteString("] (\n")
		fmt.Fprintf(w, "%s    interpolation = \"vertex\"\n%s)\n", pad, pad)
	}

	// Optional second UV set (primvars:st1)
	if len(m.UVs) == n && len(m.UV2s) == n {
		fmt.Fprintf(w, "%stexCoord2f[] primvars:st1 = [", pad)
		for i, uv := range m.UV2s {
			if i > 0 {
				w.WriteString(", ")
			}
			fmt.Fprintf(w, "(%s, %s)", formatUSDFloat32(uv.X), formatUSDFloat32(1-uv.Y))
		}
		w.WriteString("] (\n")
		fmt.Fprintf(w, "%s    interpolation = \"vertex\"\n%s)\n", pad, pad)
	}

	// Optional vertex colors
	if cols, err := partColor0(p); err != nil {
		return err
	} else if len(cols) == n {
		fmt.Fprintf(w, "%scolor3f[] primvars:displayColor = [", pad)
		for i, c := range cols {
			if i > 0 {
				w.WriteString(", ")
			}
			fmt.Fprintf(w, "(%s, %s, %s)", formatUSDFloat32(c.X), formatUSDFloat32(c.Y), formatUSDFloat32(c.Z))
		}
		w.WriteString("] (\n")
		fmt.Fprintf(w, "%s    interpolation = \"vertex\"\n%s)\n", pad, pad)
	}

	if p.Material.DoubleSided {
		fmt.Fprintf(w, "%suniform bool doubleSided = 1\n", pad)
	}
	fmt.Fprintf(w, "%suniform token subdivisionScheme = \"none\"\n", pad)
	if matPath != "" {
		fmt.Fprintf(w, "%srel material:binding = <%s>\n", pad, matPath)
	}
	return nil
}

// --- Material & Texture Export ---

func (e *usdzExporter) exportMaterial(n *scene3d.Node, p *Part) (string, error) {
	m, rawName, key := colored(n, p.MaterialID, p.Material, p.MaterialExportName())
	if path, ok := e.matCache[key]; ok {
		return path, nil
	}
	if err := validateExportMaterial(m, rawName); err != nil {
		return "", err
	}
	matName := uniqueUSDChildName(rawName, fmt.Sprintf("Material_%d", p.MaterialID), e.matNames)
	matPath := fmt.Sprintf("/%s/Materials/%s", e.rootPrim, matName)

	uvNorm := m.UVTransform.Normalized()
	uvRot := cleanFloat32(m.UVRotation)
	hasUVXfm := uvNorm != render3d.IdentityUVTransform() || uvRot != 0

	var shaders strings.Builder
	usedST := false
	stSource := fmt.Sprintf("%s/PrimvarReader_st.outputs:result", matPath)
	if hasUVXfm {
		stSource = fmt.Sprintf("%s/UVTransform.outputs:result", matPath)
	}

	addUVTex := func(shaderName string, tex *Texture, colorSpace string, needAlpha bool, scale *[4]float32, bias *[4]float32) (string, error) {
		assetPath, err := e.exportTextureAsset(tex, needAlpha)
		if err != nil {
			return "", err
		}
		usedST = true
		wrapS := usdWrapToken(tex.Sampler.AddressU)
		wrapT := usdWrapToken(tex.Sampler.AddressV)
		fmt.Fprintf(&shaders, "\n            def Shader %q\n            {\n", shaderName)
		shaders.WriteString("                uniform token info:id = \"UsdUVTexture\"\n")
		fmt.Fprintf(&shaders, "                asset inputs:file = @%s@\n", assetPath)
		fmt.Fprintf(&shaders, "                token inputs:sourceColorSpace = %q\n", colorSpace)
		fmt.Fprintf(&shaders, "                float2 inputs:st.connect = <%s>\n", stSource)
		fmt.Fprintf(&shaders, "                token inputs:wrapS = %q\n", wrapS)
		fmt.Fprintf(&shaders, "                token inputs:wrapT = %q\n", wrapT)
		if scale != nil {
			fmt.Fprintf(&shaders, "                float4 inputs:scale = (%s, %s, %s, %s)\n",
				formatUSDFloat32(scale[0]), formatUSDFloat32(scale[1]), formatUSDFloat32(scale[2]), formatUSDFloat32(scale[3]))
		}
		if bias != nil {
			fmt.Fprintf(&shaders, "                float4 inputs:bias = (%s, %s, %s, %s)\n",
				formatUSDFloat32(bias[0]), formatUSDFloat32(bias[1]), formatUSDFloat32(bias[2]), formatUSDFloat32(bias[3]))
		}
		shaders.WriteString("                float3 outputs:rgb\n")
		shaders.WriteString("                float outputs:r\n")
		shaders.WriteString("                float outputs:g\n")
		shaders.WriteString("                float outputs:b\n")
		shaders.WriteString("                float outputs:a\n")
		shaders.WriteString("            }\n")
		return fmt.Sprintf("%s/%s", matPath, shaderName), nil
	}

	var surf strings.Builder
	fmt.Fprintf(&surf, "        def Material %q\n        {\n", matName)
	fmt.Fprintf(&surf, "            token outputs:surface.connect = <%s/PreviewSurface.outputs:surface>\n\n", matPath)
	surf.WriteString("            def Shader \"PreviewSurface\"\n            {\n")
	surf.WriteString("                uniform token info:id = \"UsdPreviewSurface\"\n")

	// Diffuse color & opacity
	needBaseAlpha := m.AlphaMode == render3d.AlphaMask || m.AlphaMode == render3d.AlphaBlend
	if hasTextureData(m.BaseColorTexture) {
		var sc *[4]float32
		bc := [4]float32{cleanFloat32(m.BaseColor.X), cleanFloat32(m.BaseColor.Y), cleanFloat32(m.BaseColor.Z), cleanFloat32(m.BaseColor.W)}
		if bc != [4]float32{1, 1, 1, 1} {
			sc = &bc
		}
		shPath, err := addUVTex("DiffuseTexture", m.BaseColorTexture, "sRGB", needBaseAlpha, sc, nil)
		if err != nil {
			return "", fmt.Errorf("material %q base color texture: %w", rawName, err)
		}
		fmt.Fprintf(&surf, "                color3f inputs:diffuseColor.connect = <%s.outputs:rgb>\n", shPath)
		if needBaseAlpha {
			fmt.Fprintf(&surf, "                float inputs:opacity.connect = <%s.outputs:a>\n", shPath)
		} else {
			surf.WriteString("                float inputs:opacity = 1\n")
		}
	} else {
		fmt.Fprintf(&surf, "                color3f inputs:diffuseColor = (%s, %s, %s)\n",
			formatUSDFloat32(m.BaseColor.X), formatUSDFloat32(m.BaseColor.Y), formatUSDFloat32(m.BaseColor.Z))
		if needBaseAlpha {
			fmt.Fprintf(&surf, "                float inputs:opacity = %s\n", formatUSDFloat32(m.BaseColor.W))
		} else {
			surf.WriteString("                float inputs:opacity = 1\n")
		}
	}
	if m.AlphaMode == render3d.AlphaMask {
		fmt.Fprintf(&surf, "                float inputs:opacityThreshold = %s\n", formatUSDFloat32(m.AlphaCutoff))
	}

	// Metallic & Roughness
	if hasTextureData(m.MetallicRoughnessTexture) {
		if m.Metallic > 0 {
			var sc *[4]float32
			if cleanFloat32(m.Metallic) != 1 {
				v := [4]float32{1, 1, cleanFloat32(m.Metallic), 1}
				sc = &v
			}
			shPath, err := addUVTex("MetallicTexture", m.MetallicRoughnessTexture, "raw", true, sc, nil)
			if err != nil {
				return "", fmt.Errorf("material %q metallic texture: %w", rawName, err)
			}
			fmt.Fprintf(&surf, "                float inputs:metallic.connect = <%s.outputs:b>\n", shPath)
		} else {
			surf.WriteString("                float inputs:metallic = 0\n")
		}
		var rsc *[4]float32
		if cleanFloat32(m.Roughness) != 1 {
			v := [4]float32{1, cleanFloat32(m.Roughness), 1, 1}
			rsc = &v
		}
		rPath, err := addUVTex("RoughnessTexture", m.MetallicRoughnessTexture, "raw", true, rsc, nil)
		if err != nil {
			return "", fmt.Errorf("material %q roughness texture: %w", rawName, err)
		}
		fmt.Fprintf(&surf, "                float inputs:roughness.connect = <%s.outputs:g>\n", rPath)
	} else {
		fmt.Fprintf(&surf, "                float inputs:metallic = %s\n", formatUSDFloat32(m.Metallic))
		if hasTextureData(m.RoughnessTexture) {
			var rsc *[4]float32
			if cleanFloat32(m.Roughness) != 1 {
				v := [4]float32{cleanFloat32(m.Roughness), 1, 1, 1}
				rsc = &v
			}
			rPath, err := addUVTex("RoughnessTexture", m.RoughnessTexture, "raw", true, rsc, nil)
			if err != nil {
				return "", fmt.Errorf("material %q roughness texture: %w", rawName, err)
			}
			fmt.Fprintf(&surf, "                float inputs:roughness.connect = <%s.outputs:r>\n", rPath)
		} else {
			fmt.Fprintf(&surf, "                float inputs:roughness = %s\n", formatUSDFloat32(m.Roughness))
		}
	}

	// Normal map (USD tangent-space normal maps require scale=(2*s,2*s,2,1), bias=(-s,-s,-1,0))
	if hasTextureData(m.NormalTexture) {
		ns := cleanFloat32(m.NormalScale)
		if ns == 0 {
			ns = 1
		}
		sc := [4]float32{2 * ns, 2 * ns, 2, 1}
		bi := [4]float32{-ns, -ns, -1, 0}
		nPath, err := addUVTex("NormalTexture", m.NormalTexture, "raw", false, &sc, &bi)
		if err != nil {
			return "", fmt.Errorf("material %q normal texture: %w", rawName, err)
		}
		fmt.Fprintf(&surf, "                normal3f inputs:normal.connect = <%s.outputs:rgb>\n", nPath)
	}

	// Occlusion map: glTF mixes 1 + st*(R - 1) = st*R + (1 - st), so USD needs both scale and bias.
	if hasTextureData(m.OcclusionTexture) {
		var osc, obi *[4]float32
		if st := cleanFloat32(m.OcclusionStrength); st != 0 && st != 1 {
			sv := [4]float32{st, 1, 1, 1}
			bv := [4]float32{cleanFloat32(1 - st), 0, 0, 0}
			osc = &sv
			obi = &bv
		}
		oPath, err := addUVTex("OcclusionTexture", m.OcclusionTexture, "raw", true, osc, obi)
		if err != nil {
			return "", fmt.Errorf("material %q occlusion texture: %w", rawName, err)
		}
		fmt.Fprintf(&surf, "                float inputs:occlusion.connect = <%s.outputs:r>\n", oPath)
	}

	// Emissive
	em := [3]float32{cleanFloat32(m.Emissive.X), cleanFloat32(m.Emissive.Y), cleanFloat32(m.Emissive.Z)}
	if hasTextureData(m.EmissiveTexture) {
		var esc *[4]float32
		if em != [3]float32{1, 1, 1} {
			v := [4]float32{em[0], em[1], em[2], 1}
			esc = &v
		}
		emPath, err := addUVTex("EmissiveTexture", m.EmissiveTexture, "sRGB", false, esc, nil)
		if err != nil {
			return "", fmt.Errorf("material %q emissive texture: %w", rawName, err)
		}
		fmt.Fprintf(&surf, "                color3f inputs:emissiveColor.connect = <%s.outputs:rgb>\n", emPath)
	} else if em != [3]float32{0, 0, 0} {
		fmt.Fprintf(&surf, "                color3f inputs:emissiveColor = (%s, %s, %s)\n",
			formatUSDFloat32(em[0]), formatUSDFloat32(em[1]), formatUSDFloat32(em[2]))
	}

	// Clearcoat
	if m.Clearcoat > 0 {
		fmt.Fprintf(&surf, "                float inputs:clearcoat = %s\n", formatUSDFloat32(m.Clearcoat))
		fmt.Fprintf(&surf, "                float inputs:clearcoatRoughness = %s\n", formatUSDFloat32(m.ClearcoatRoughness))
	}

	// IOR
	if ior := m.EffectiveIOR(); ior != render3d.DefaultMaterialIOR {
		fmt.Fprintf(&surf, "                float inputs:ior = %s\n", formatUSDFloat32(ior))
	}

	surf.WriteString("                token outputs:surface\n")
	surf.WriteString("            }\n")

	if usedST {
		stVar := "st"
		if m.UVTexCoord == 1 {
			stVar = "st1"
		}
		surf.WriteString("\n            def Shader \"PrimvarReader_st\"\n            {\n")
		surf.WriteString("                uniform token info:id = \"UsdPrimvarReader_float2\"\n")
		fmt.Fprintf(&surf, "                token inputs:varname = %q\n", stVar)
		surf.WriteString("                float2 outputs:result\n")
		surf.WriteString("            }\n")
		if hasUVXfm {
			su, sv := cleanFloat32(uvNorm.Scale[0]), cleanFloat32(uvNorm.Scale[1])
			ou, ov := cleanFloat32(uvNorm.Offset[0]), cleanFloat32(uvNorm.Offset[1])
			// Conjugate glTF top-left KHR_texture_transform into USD bottom-left UsdTransform2d:
			// tu = ou + sv*sin(r), tv = 1 - ov - sv*cos(r).
			sinR, cosR := math.Sincos(float64(uvRot))
			tu := cleanFloat32(float32(float64(ou) + float64(sv)*sinR))
			tv := cleanFloat32(float32(1.0 - float64(ov) - float64(sv)*cosR))
			rotDeg := cleanFloat32(float32(float64(uvRot) * 180.0 / math.Pi))
			surf.WriteString("\n            def Shader \"UVTransform\"\n            {\n")
			surf.WriteString("                uniform token info:id = \"UsdTransform2d\"\n")
			fmt.Fprintf(&surf, "                float2 inputs:in.connect = <%s/PrimvarReader_st.outputs:result>\n", matPath)
			fmt.Fprintf(&surf, "                float inputs:rotation = %s\n", formatUSDFloat32(rotDeg))
			fmt.Fprintf(&surf, "                float2 inputs:scale = (%s, %s)\n", formatUSDFloat32(su), formatUSDFloat32(sv))
			fmt.Fprintf(&surf, "                float2 inputs:translation = (%s, %s)\n", formatUSDFloat32(tu), formatUSDFloat32(tv))
			surf.WriteString("                float2 outputs:result\n")
			surf.WriteString("            }\n")
		}
		surf.WriteString(shaders.String())
	}
	surf.WriteString("        }\n")

	if m.Shader != nil {
		e.addSkip("shader_material", rawName, m.Shader.Path)
	}
	if m.ShaderGraph != nil {
		e.addSkip("shader_graph_material", rawName, m.ShaderGraph.Path)
	}

	e.matCache[key] = matPath
	e.matOrder = append(e.matOrder, key)
	e.matUSDA[key] = surf.String()
	return matPath, nil
}

func hasTextureData(tex *Texture) bool {
	return tex != nil && (tex.Image != nil || (tex.KTX2 != nil && len(tex.KTX2.Bytes) > 0))
}

func (e *usdzExporter) exportTextureAsset(tex *Texture, needAlpha bool) (string, error) {
	useJPEG := e.opts.TextureFormat == USDZTextureJPEG && !needAlpha
	if !useJPEG {
		if path, ok := e.texPtrCache[tex]; ok {
			return path, nil
		}
	}

	var img image.Image
	if tex.Image != nil {
		img = tex.Image
	} else if tex.KTX2 != nil {
		dec, err := ktx2.DecodeRGBA(tex.KTX2.Bytes, 0)
		if err != nil {
			return "", fmt.Errorf("decode KTX2 texture: %w", err)
		}
		img = dec
	} else {
		return "", errors.New("empty texture")
	}

	pb, err := render3d.PixelBufferFromImageRGBA8(img)
	if err != nil {
		return "", err
	}
	nrgba := &image.NRGBA{
		Pix:    pb.Pixels,
		Stride: pb.Stride,
		Rect:   image.Rect(0, 0, pb.Width, pb.Height),
	}

	var buf bytes.Buffer
	ext := ".png"
	if useJPEG {
		q := e.opts.JPEGQuality
		if q == 0 {
			q = defaultUSDZJPEGQuality
		}
		if err := jpeg.Encode(&buf, nrgba, &jpeg.Options{Quality: q}); err != nil {
			return "", fmt.Errorf("encode JPEG texture: %w", err)
		}
		ext = ".jpg"
	} else {
		enc := png.Encoder{CompressionLevel: png.DefaultCompression}
		if err := enc.Encode(&buf, nrgba); err != nil {
			return "", fmt.Errorf("encode PNG texture: %w", err)
		}
	}
	encoded := buf.Bytes()
	sum := sha256.Sum256(encoded)
	if path, ok := e.texHashCache[sum]; ok {
		if !useJPEG {
			e.texPtrCache[tex] = path
		}
		return path, nil
	}

	path := fmt.Sprintf("textures/tex_%03d%s", len(e.texEntries), ext)
	e.texEntries = append(e.texEntries, usdzTextureEntry{
		path: path,
		data: encoded,
	})
	e.texHashCache[sum] = path
	if !useJPEG {
		e.texPtrCache[tex] = path
	}
	return path, nil
}

func usdWrapToken(mode gpu.AddressMode) string {
	switch mode {
	case gpu.AddressClampToEdge:
		return "clamp"
	case gpu.AddressMirrorRepeat:
		return "mirror"
	default:
		return "repeat"
	}
}

func (e *usdzExporter) recordSkippedSceneObjects() {
	for _, c := range e.built.Cameras {
		if c != nil && (c.Node == nil || e.nodeIncluded(c.Node)) {
			e.addSkip("camera", c.Object, "cameras are not exported to USDZ")
		}
	}
	for _, l := range e.built.Lights {
		if l != nil && (l.Node == nil || e.nodeIncluded(l.Node)) {
			e.addSkip("light", l.Object, "lights are not exported to USDZ")
		}
	}
	for _, tr := range e.built.TerrainList {
		if tr != nil && (tr.Node == nil || e.nodeIncluded(tr.Node)) {
			e.addSkip("terrain", tr.Object, "terrains are not exported to USDZ")
		}
	}
	for _, d := range e.built.Decals {
		if d != nil && (d.Node == nil || e.nodeIncluded(d.Node)) {
			e.addSkip("decal", d.Object, "decals are not exported to USDZ")
		}
	}
	for _, fv := range e.built.FogVolumes {
		if fv != nil && (fv.Node == nil || e.nodeIncluded(fv.Node)) {
			e.addSkip("fog_volume", fv.Object, "fog volumes are not exported to USDZ")
		}
	}
	for _, em := range e.built.Emitters3D {
		if em != nil && (em.Node == nil || e.nodeIncluded(em.Node)) {
			e.addSkip("particles3d", em.Object, "3D particle emitters are not exported to USDZ")
		}
	}
	for _, rp := range e.built.ReflectionProbes {
		if rp != nil && (rp.Node == nil || e.nodeIncluded(rp.Node)) {
			e.addSkip("reflection_probe", rp.Object, "reflection probes are not exported to USDZ")
		}
	}
	for _, lp := range e.built.LightProbeGrids {
		if lp != nil && (lp.Node == nil || e.nodeIncluded(lp.Node)) {
			e.addSkip("light_probe_grid", lp.Object, "light probe grids are not exported to USDZ")
		}
	}
}

func (e *usdzExporter) addSkip(kind, target, detail string) {
	e.report.Skipped = append(e.report.Skipped, ExportSkipped{
		Kind:   kind,
		Target: target,
		Detail: detail,
	})
}

// --- Identifier & Float Formatting Helpers ---

func sanitizeUSDIdent(name, fallback string) string {
	s := strings.TrimSpace(name)
	if s == "" {
		return fallback
	}
	var b strings.Builder
	b.Grow(len(s) + 1)
	for i := range len(s) {
		c := s[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && isDigit {
			b.WriteByte('_')
		}
		if isAlpha || isDigit {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return fallback
	}
	return out
}

func uniqueUSDChildName(raw, fallback string, used map[string]bool) string {
	base := sanitizeUSDIdent(raw, fallback)
	name := base
	for i := 1; used[name]; i++ {
		name = fmt.Sprintf("%s_%d", base, i)
	}
	used[name] = true
	return name
}

func escapeUSDAString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if c < 0x20 || c == 0x7f {
				fmt.Fprintf(&b, `\x%02x`, c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func formatUSDFloat32(v float32) string {
	v = cleanFloat32(v)
	return strconv.FormatFloat(float64(v), 'g', -1, 32)
}

func formatUSDFloat64(v float64) string {
	if v == 0 {
		v = 0
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

// --- Deterministic 64-byte-aligned Uncompressed (Store) ZIP Writer ---

type usdzZipEntry struct {
	name string
	data []byte
}

// writeUSDZAlignedZip writes entries as an uncompressed (method 0, Store) ZIP
// archive with no data descriptors, fixed timestamps, and a 0x1986 ZIP extra
// field on each local file header so every entry's payload starts at an archive
// byte offset divisible by 64, as required by the Apple/Pixar USDZ spec for mmap.
func writeUSDZAlignedZip(w io.Writer, entries []usdzZipEntry) error {
	if len(entries) >= math.MaxUint16 {
		return fmt.Errorf("too many USDZ entries (%d)", len(entries))
	}

	const (
		localFileHeaderSig = 0x04034b50
		centralDirSig      = 0x02014b50
		eocdSig            = 0x06054b50
		zipVersion20       = 20
		fixedDOSTime       = 0x0000 // 00:00:00
		fixedDOSDate       = 0x0021 // 1980-01-01
	)

	type cdRecord struct {
		name        string
		crc         uint32
		size        uint32
		localOffset uint32
	}

	records := make([]cdRecord, 0, len(entries))
	var offset uint64

	var buf bytes.Buffer
	for _, ent := range entries {
		if len(ent.name) > math.MaxUint16 {
			return fmt.Errorf("USDZ entry name too long: %q", ent.name)
		}
		if uint64(len(ent.data)) > math.MaxUint32 {
			return fmt.Errorf("USDZ entry %q exceeds 4 GiB ZIP limit", ent.name)
		}
		if offset > math.MaxUint32 {
			return errors.New("USDZ archive exceeds 4 GiB ZIP32 offset limit")
		}

		// Compute 64-byte alignment padding for the entry's data payload.
		// Data begins immediately after: 30-byte local header + name + extra.
		base := offset + 30 + uint64(len(ent.name))
		rem := base % usdzZipAlignment
		var extra []byte
		if rem != 0 {
			need := usdzZipAlignment - rem
			// A valid ZIP extra field needs at least 4 bytes (2-byte ID + 2-byte length).
			if need < 4 {
				need += usdzZipAlignment
			}
			extra = make([]byte, need)
			binary.LittleEndian.PutUint16(extra[0:2], usdzZipExtraID)
			binary.LittleEndian.PutUint16(extra[2:4], uint16(need-4))
		}

		crc := crc32.ChecksumIEEE(ent.data)
		size := uint32(len(ent.data))
		records = append(records, cdRecord{
			name:        ent.name,
			crc:         crc,
			size:        size,
			localOffset: uint32(offset),
		})

		var lh [30]byte
		binary.LittleEndian.PutUint32(lh[0:4], localFileHeaderSig)
		binary.LittleEndian.PutUint16(lh[4:6], zipVersion20)
		binary.LittleEndian.PutUint16(lh[6:8], 0)  // flags: no data descriptor
		binary.LittleEndian.PutUint16(lh[8:10], 0) // method: 0 (Store)
		binary.LittleEndian.PutUint16(lh[10:12], fixedDOSTime)
		binary.LittleEndian.PutUint16(lh[12:14], fixedDOSDate)
		binary.LittleEndian.PutUint32(lh[14:18], crc)
		binary.LittleEndian.PutUint32(lh[18:22], size)
		binary.LittleEndian.PutUint32(lh[22:26], size)
		binary.LittleEndian.PutUint16(lh[26:28], uint16(len(ent.name)))
		binary.LittleEndian.PutUint16(lh[28:30], uint16(len(extra)))

		buf.Write(lh[:])
		buf.WriteString(ent.name)
		buf.Write(extra)
		buf.Write(ent.data)
		offset += 30 + uint64(len(ent.name)) + uint64(len(extra)) + uint64(len(ent.data))
	}

	if offset > math.MaxUint32 {
		return errors.New("USDZ archive exceeds 4 GiB ZIP32 limit")
	}
	cdStart := uint32(offset)
	var cdBuf bytes.Buffer
	for _, rec := range records {
		var ch [46]byte
		binary.LittleEndian.PutUint32(ch[0:4], centralDirSig)
		binary.LittleEndian.PutUint16(ch[4:6], zipVersion20)
		binary.LittleEndian.PutUint16(ch[6:8], zipVersion20)
		binary.LittleEndian.PutUint16(ch[8:10], 0)  // flags
		binary.LittleEndian.PutUint16(ch[10:12], 0) // method: 0 (Store)
		binary.LittleEndian.PutUint16(ch[12:14], fixedDOSTime)
		binary.LittleEndian.PutUint16(ch[14:16], fixedDOSDate)
		binary.LittleEndian.PutUint32(ch[16:20], rec.crc)
		binary.LittleEndian.PutUint32(ch[20:24], rec.size)
		binary.LittleEndian.PutUint32(ch[24:28], rec.size)
		binary.LittleEndian.PutUint16(ch[28:30], uint16(len(rec.name)))
		binary.LittleEndian.PutUint16(ch[30:32], 0) // extra len
		binary.LittleEndian.PutUint16(ch[32:34], 0) // comment len
		binary.LittleEndian.PutUint16(ch[34:36], 0) // disk number
		binary.LittleEndian.PutUint16(ch[36:38], 0) // internal attrs
		binary.LittleEndian.PutUint32(ch[38:42], 0) // external attrs
		binary.LittleEndian.PutUint32(ch[42:46], rec.localOffset)

		cdBuf.Write(ch[:])
		cdBuf.WriteString(rec.name)
	}
	if uint64(cdBuf.Len()) > math.MaxUint32 {
		return errors.New("USDZ central directory exceeds ZIP32 limit")
	}
	buf.Write(cdBuf.Bytes())

	var eocd [22]byte
	binary.LittleEndian.PutUint32(eocd[0:4], eocdSig)
	binary.LittleEndian.PutUint16(eocd[4:6], 0)
	binary.LittleEndian.PutUint16(eocd[6:8], 0)
	binary.LittleEndian.PutUint16(eocd[8:10], uint16(len(records)))
	binary.LittleEndian.PutUint16(eocd[10:12], uint16(len(records)))
	binary.LittleEndian.PutUint32(eocd[12:16], uint32(cdBuf.Len()))
	binary.LittleEndian.PutUint32(eocd[16:20], cdStart)
	binary.LittleEndian.PutUint16(eocd[20:22], 0)
	buf.Write(eocd[:])

	out := buf.Bytes()
	n, err := w.Write(out)
	if err != nil {
		return err
	}
	if n != len(out) {
		return io.ErrShortWrite
	}
	return nil
}
