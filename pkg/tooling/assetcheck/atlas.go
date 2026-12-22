package assetcheck

import (
	"cmp"
	"io/fs"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// atlasInfo is a sprite atlas JSON file found in the walk.
type atlasInfo struct {
	path string
	data []byte
	tree *jsonValue
	// frames are the atlas's frame names, set once it loaded with sprite.LoadAtlas; nil when it did not, so that references into it are not checked against frames it may not have.
	frames map[string]bool
	// slices are the atlas's nine-slice names from sprite.Atlas.Slices, set once it loaded with sprite.LoadAtlas.
	slices map[string]bool
	// scale is meta.scale (1 when omitted), and loaded reports whether sprite.LoadAtlas succeeded.
	scale  float64
	loaded bool
}

// sniffAtlas reads the JSON file at p and records it as an atlas when it has top-level frames and meta objects, as TexturePacker and Aseprite exports do. Any other JSON file, valid or not, is kept aside as a non-atlas, which is reported only when a scene names it as an atlas, since a project holds JSON files of other kinds that are none of the check's business.
func (c *checker) sniffAtlas(p string) {
	data, err := fs.ReadFile(c.fsys, p)
	if err != nil {
		c.nonAtlases = append(c.nonAtlases, nonAtlas{path: p, err: &jsonError{msg: unwrapPathError(err).Error()}})
		return
	}
	tree, err := parseJSON(data)
	if err != nil {
		c.nonAtlases = append(c.nonAtlases, nonAtlas{path: p, err: err.(*jsonError)})
		return
	}
	// The test is project.IsAtlasJSON, which project.Resolver tells atlases by too; the tree is kept for the lines problems point at.
	if !project.IsAtlasJSON(data) {
		c.nonAtlases = append(c.nonAtlases, nonAtlas{path: p})
		return
	}
	c.atlasPaths = append(c.atlasPaths, p)
	c.atlases[p] = &atlasInfo{path: p, data: data, tree: tree}
}

// nonAtlas is a JSON file found in the walk that is not an atlas.
type nonAtlas struct {
	path string
	// err is why the file does not read or parse, or nil when it parsed but lacks an atlas's top-level frames and meta objects.
	err *jsonError
}

// checkAtlas checks an atlas's image reference, that its frames lie inside the image, and that it loads.
func (c *checker) checkAtlas(a *atlasInfo) {
	c.report.Atlases++
	var img *imageInfo
	if ref, line := a.tree.field("meta").str("image"); ref != "" {
		img = c.imageRef(a.path, line, path.Dir(a.path), ref, "meta.image")
	}
	if img != nil && img.sized {
		for _, f := range atlasFrames(a.tree) {
			r := f.value.field("frame")
			x, okX := r.field("x").number()
			y, okY := r.field("y").number()
			w, okW := r.field("w").number()
			h, okH := r.field("h").number()
			if !okX || !okY || !okW || !okH {
				continue // sprite.LoadAtlas reports a malformed rectangle.
			}
			if f.value.field("rotated").isTrue() {
				// A rotated frame's w and h are its upright size; the image holds it turned a quarter turn, h wide and w high.
				if x < 0 || y < 0 || x+h > float64(img.width) || y+w > float64(img.height) {
					c.problem(a.path, r.line, "rotated frame %q at (%g, %g) stored %gx%g lies outside its %dx%d image", f.name, x, y, h, w, img.width, img.height)
				}
				continue
			}
			if x < 0 || y < 0 || x+w > float64(img.width) || y+h > float64(img.height) {
				c.problem(a.path, r.line, "frame %q at (%g, %g) size %gx%g lies outside its %dx%d image", f.name, x, y, w, h, img.width, img.height)
			}
		}
	}
	loaded, err := sprite.LoadAtlas(core.ImageSource{URI: a.path}, a.data)
	if err != nil {
		c.problem(a.path, 0, "%v", err)
		return
	}
	a.loaded = true
	a.scale = atlasMetaScale(a.tree)
	a.frames = make(map[string]bool, len(loaded.Frames))
	for name := range loaded.Frames {
		a.frames[name] = true
	}
	if len(loaded.Slices) > 0 {
		a.slices = make(map[string]bool, len(loaded.Slices))
		for name := range loaded.Slices {
			a.slices[name] = true
		}
	}
}

func atlasMetaScale(tree *jsonValue) float64 {
	sc := tree.field("meta").field("scale")
	if n, ok := sc.number(); ok {
		return n
	}
	if s, _ := tree.field("meta").str("scale"); s != "" {
		if n, err := strconv.ParseFloat(s, 64); err == nil {
			return n
		}
	}
	return 1
}

// checkAtlasVariants verifies that reduced-scale atlas variants (name@<s>x.json,
// 0 < s < 1) carry a matching meta.scale, match the frame names of their base
// atlas (or sibling variants declared in game.yaml), and that multi-scale atlas
// targets in game.yaml have all declared variants present once any variant is
// built.
func (c *checker) checkAtlasVariants(gameYAMLs []string) {
	// Track declared multi-scale atlas bases so multi-page names group accurately.
	type dirBase struct {
		dir, base string
	}
	declaredBases := make(map[dirBase]bool)
	type declaredTarget struct {
		gameYAML string
		outDir   string
		resDir   string
		name     string
		scales   []float64
	}
	var declared []declaredTarget
	for _, p := range gameYAMLs {
		data, err := fs.ReadFile(c.fsys, p)
		if err != nil {
			continue
		}
		pf, err := project.Parse(data)
		if err != nil || pf.Assets == nil {
			continue
		}
		projRoot := path.Dir(p)
		for _, at := range pf.Assets.Atlases {
			scales := at.NormalizedScales()
			if len(scales) <= 1 {
				continue
			}
			outDir := joinProjectDir(projRoot, at.Out)
			resDir := joinProjectDir(projRoot, redirectAtlasDir(at.Out, "resources"))
			declaredBases[dirBase{dir: outDir, base: at.Name}] = true
			declaredBases[dirBase{dir: resDir, base: at.Name}] = true
			declared = append(declared, declaredTarget{
				gameYAML: p,
				outDir:   outDir,
				resDir:   resDir,
				name:     at.Name,
				scales:   scales,
			})
		}
	}

	// Detect multi-page atlas bases (those with a -0 page at any scale).
	hasPageZero := make(map[dirBase]bool)
	for _, p := range c.atlasPaths {
		dir := path.Dir(p)
		stem, _, _ := splitAtlasScale(strings.TrimSuffix(path.Base(p), path.Ext(p)))
		if base, ok := strings.CutSuffix(stem, "-0"); ok && base != "" {
			hasPageZero[dirBase{dir: dir, base: base}] = true
		}
	}

	// Group discovered atlases by (dir, base) -> scale -> pages.
	grouped := make(map[dirBase]map[float64][]*atlasInfo)
	for _, p := range c.atlasPaths {
		a := c.atlases[p]
		dir := path.Dir(p)
		stemNoScale, scale, reduced := splitAtlasScale(strings.TrimSuffix(path.Base(p), path.Ext(p)))
		if reduced && a.loaded && math.Abs(a.scale-scale) > 1e-4 {
			line := a.tree.field("meta").field("scale").line
			c.problem(a.path, line, "atlas variant %q has meta.scale %g, want %g", path.Base(a.path), a.scale, scale)
		}
		base := stemNoScale
		if stripped, ok := stripPageDigits(stemNoScale); ok {
			cand := dirBase{dir: dir, base: stripped}
			if hasPageZero[cand] || declaredBases[cand] {
				base = stripped
			}
		}
		key := dirBase{dir: dir, base: base}
		if grouped[key] == nil {
			grouped[key] = make(map[float64][]*atlasInfo)
		}
		grouped[key][scale] = append(grouped[key][scale], a)
	}

	// Compare reduced-scale variants against their 1x base atlas whenever both exist.
	for _, byScale := range grouped {
		basePages := byScale[1]
		if len(basePages) == 0 {
			continue
		}
		baseFrames, ok := unionAtlasFrames(basePages)
		if !ok {
			continue
		}
		var scales []float64
		for s := range byScale {
			if s > 0 && s < 1 {
				scales = append(scales, s)
			}
		}
		slices.SortFunc(scales, func(a, b float64) int { return cmp.Compare(b, a) })
		for _, s := range scales {
			c.compareVariantFrames(basePages[0].path, baseFrames, byScale[s])
		}
	}

	// Verify declared multi-scale atlas targets in game.yaml.
	for _, dt := range declared {
		outDir := dt.outDir
		byScale := grouped[dirBase{dir: outDir, base: dt.name}]
		if !anyScalePresent(byScale, dt.scales) && dt.resDir != outDir {
			if resByScale := grouped[dirBase{dir: dt.resDir, base: dt.name}]; anyScalePresent(resByScale, dt.scales) {
				outDir = dt.resDir
				byScale = resByScale
			}
		}
		if !anyScalePresent(byScale, dt.scales) {
			continue // Not built yet.
		}
		var refPages []*atlasInfo
		var refFrames map[string]bool
		for _, s := range dt.scales {
			pages := byScale[s]
			if len(pages) == 0 {
				wantFile := dt.name + project.AtlasScaleSuffix(s) + ".json"
				c.problem(dt.gameYAML, 0, "atlas %q in %s is missing scale %s variant (%s); rerun game assets", dt.name, outDir, project.FormatAtlasScale(s), wantFile)
				continue
			}
			if refPages == nil {
				if frames, ok := unionAtlasFrames(pages); ok {
					refPages = pages
					refFrames = frames
				}
				continue
			}
			c.compareVariantFrames(refPages[0].path, refFrames, pages)
		}
	}
}

func (c *checker) compareVariantFrames(refPath string, refFrames map[string]bool, variantPages []*atlasInfo) {
	varFrames, ok := unionAtlasFrames(variantPages)
	if !ok {
		return
	}
	var missing, extra []string
	for name := range refFrames {
		if !varFrames[name] {
			missing = append(missing, name)
		}
	}
	for name := range varFrames {
		if !refFrames[name] {
			extra = append(extra, name)
		}
	}
	slices.Sort(missing)
	slices.Sort(extra)
	target := variantPages[0].path
	if len(missing) > 0 {
		c.problem(target, 0, "atlas variant is missing frames present in %s: %s", path.Base(refPath), strings.Join(missing, ", "))
	}
	if len(extra) > 0 {
		c.problem(target, 0, "atlas variant has extra frames absent from %s: %s", path.Base(refPath), strings.Join(extra, ", "))
	}
}

func unionAtlasFrames(pages []*atlasInfo) (map[string]bool, bool) {
	out := make(map[string]bool)
	for _, p := range pages {
		if !p.loaded {
			return nil, false
		}
		for name := range p.frames {
			out[name] = true
		}
	}
	return out, true
}

func anyScalePresent(byScale map[float64][]*atlasInfo, scales []float64) bool {
	for _, s := range scales {
		if len(byScale[s]) > 0 {
			return true
		}
	}
	return false
}

func splitAtlasScale(stem string) (base string, scale float64, reduced bool) {
	at := strings.LastIndexByte(stem, '@')
	if at > 0 && strings.HasSuffix(stem, "x") {
		if s, err := strconv.ParseFloat(stem[at+1:len(stem)-1], 64); err == nil && s > 0 && s < 1 {
			return stem[:at], s, true
		}
	}
	return stem, 1, false
}

func stripPageDigits(stem string) (string, bool) {
	dash := strings.LastIndexByte(stem, '-')
	if dash <= 0 || dash == len(stem)-1 {
		return "", false
	}
	for _, ch := range stem[dash+1:] {
		if ch < '0' || ch > '9' {
			return "", false
		}
	}
	return stem[:dash], true
}

func joinProjectDir(projRoot, rel string) string {
	rel = path.Clean(rel)
	if projRoot == "." || projRoot == "" {
		return rel
	}
	return path.Join(projRoot, rel)
}

func redirectAtlasDir(p, dir string) string {
	p = path.Clean(p)
	if p == dir || strings.HasPrefix(p, dir+"/") {
		return p
	}
	if p == "assets" {
		return dir
	}
	if rest, ok := strings.CutPrefix(p, "assets/"); ok {
		return path.Join(dir, rest)
	}
	return path.Join(dir, p)
}

// namedFrame is one frame entry of an atlas's JSON.
type namedFrame struct {
	name  string
	value *jsonValue
}

// atlasFrames returns the frame entries of an atlas's JSON, from the hash form keyed by name or the array form naming each in filename. The hash form's names come back in no particular order, which does not matter once the problems are sorted.
func atlasFrames(tree *jsonValue) []namedFrame {
	frames := tree.field("frames")
	var out []namedFrame
	if frames.kind == jsonObject {
		for name, v := range frames.fields {
			out = append(out, namedFrame{name: name, value: v})
		}
		return out
	}
	for _, v := range frames.items {
		name, _ := v.str("filename")
		out = append(out, namedFrame{name: name, value: v})
	}
	return out
}

// findAtlas returns the atlas a scene at scene, in project root, names name, or records a problem at line and returns nil. The name is found as project.NearestAtlases finds it among the project's atlases, the rule project.Resolver shares: the path without .json of an atlas file in the same project, from the project root or as its base name, and among several matches the one nearest the scene, by the directories walked up from the scene and down to the atlas.
func (c *checker) findAtlas(scene string, line int, root, name, what string) *atlasInfo {
	var inRoot []string
	for _, p := range c.atlasPaths {
		if c.projectRoot(path.Dir(p)) == root {
			inRoot = append(inRoot, rootRel(root, p))
		}
	}
	best := project.NearestAtlases(inRoot, path.Dir(rootRel(root, scene)), name)
	for i, p := range best {
		best[i] = path.Join(root, p)
	}
	switch len(best) {
	case 0:
		c.atlasNotFound(scene, line, root, name, what)
		return nil
	case 1:
		return c.atlases[best[0]]
	default:
		c.problem(scene, line, "%s %q is ambiguous: %s all match; name it by its path", what, name, strings.Join(best, ", "))
		return nil
	}
}

// rootRel returns p, a path in the checked directory, as a path from root, a project root in it ("." for the checked directory itself) that holds p.
func rootRel(root, p string) string {
	if root == "." {
		return p
	}
	return strings.TrimPrefix(p, root+"/")
}

// atlasNamed reports whether the JSON file at p is in project root and is named name there, as project.AtlasNamed matches it, the rule findAtlas finds atlases by through project.NearestAtlases.
func (c *checker) atlasNamed(p, root, name string) bool {
	if c.projectRoot(path.Dir(p)) != root {
		return false // another project's file
	}
	return project.AtlasNamed(rootRel(root, p), name)
}

// atlasNotFound records that no atlas in project root is named name. When JSON files of that name exist but are not atlases, it says so and reports a file that does not parse against the file itself, so that a corrupt export is not mistaken for a missing one.
func (c *checker) atlasNotFound(scene string, line int, root, name, what string) {
	var named []string
	for _, f := range c.nonAtlases {
		if !c.atlasNamed(f.path, root, name) {
			continue
		}
		named = append(named, f.path)
		if f.err != nil {
			c.problem(f.path, f.err.line, "%s", f.err.msg)
		} else {
			c.problem(f.path, 0, "not an atlas: want top-level frames and meta objects, as TexturePacker and Aseprite write them")
		}
	}
	if len(named) > 0 {
		c.problem(scene, line, "%s %q: %s is not a usable atlas", what, name, strings.Join(named, ", "))
		return
	}
	where := "the checked directory"
	if root != "." {
		where = root
	}
	c.problem(scene, line, "%s %q not found: no atlas JSON named %s.json in %s", what, name, path.Base(name), where)
}
