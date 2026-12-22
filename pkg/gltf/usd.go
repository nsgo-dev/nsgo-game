package gltf

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"io/fs"
	"math"
	pathpkg "path"
	"sort"
	"strings"
)

const (
	maxUSDFileBytes         = 128 << 20 // 128 MiB input limit
	maxUSDZipEntries        = 4096
	maxUSDEntryBytes        = 64 << 20
	maxUSDTotalUncompressed = 128 << 20
	maxUSDDecodedBytes      = DefaultMaxDecodedBytes / 2
	maxUSDPrimDepth         = 64
	maxUSDPrims             = 100_000
	maxUSDProperties        = 500_000
	maxUSDArrayElems        = 16_000_000
	maxUSDVertices          = 4_000_000
	maxUSDTriangles         = 16_000_000
	maxUSDTimeSamples       = 1_000_000
	maxUSDSubLayerDepth     = 8
	maxUSDSubLayers         = 64
	maxUSDConnDepth         = 16
	maxUSDParseDepth        = 128
	maxUSDStringBytes       = 4 << 20
	maxUSDNodes             = 250_000
)

// LoadUSD decodes a USDZ (.usdz), OpenUSD ASCII (.usda), or OpenUSD binary
// Crate (.usdc) asset from r into a validated glTF Document. The format is
// detected from the leading magic bytes (ZIP, PXR-USDC, or #usda).
func LoadUSD(r io.Reader) (*Document, error) {
	if r == nil {
		return nil, errors.New("gltf: nil USD reader")
	}
	data, err := readBoundedReader(r, maxUSDFileBytes)
	if err != nil {
		return nil, fmt.Errorf("gltf: read USD: %w", err)
	}
	return importUSD(data, nil, "", usdFormatAuto)
}

// LoadUSDBytes decodes a USDZ, USDA, or USDC asset from data into a validated
// glTF Document.
func LoadUSDBytes(data []byte) (*Document, error) {
	if len(data) > maxUSDFileBytes {
		return nil, fmt.Errorf("gltf: USD exceeds %d byte limit", maxUSDFileBytes)
	}
	return importUSD(data, nil, "", usdFormatAuto)
}

// LoadUSDFS reads and decodes a .usdz, .usda, .usdc, or .usd file at path from
// fsys into a validated glTF Document, resolving embedded USDZ entries or
// relative external textures and sublayers safely through fsys.
func LoadUSDFS(fsys fs.FS, path string) (*Document, error) {
	if fsys == nil {
		return nil, errors.New("gltf: nil fs.FS")
	}
	cleanPath := pathpkg.Clean(path)
	data, err := readBoundedFS(fsys, cleanPath, maxUSDFileBytes)
	if err != nil {
		return nil, fmt.Errorf("gltf: read USD %s: %w", path, err)
	}
	return importUSD(data, fsys, path, usdFormatAuto)
}

// LoadUSDZ decodes a USDZ (.usdz) archive from r into a validated glTF Document.
func LoadUSDZ(r io.Reader) (*Document, error) {
	if r == nil {
		return nil, errors.New("gltf: nil USDZ reader")
	}
	data, err := readBoundedReader(r, maxUSDFileBytes)
	if err != nil {
		return nil, fmt.Errorf("gltf: read USDZ: %w", err)
	}
	return importUSD(data, nil, "", usdFormatUSDZ)
}

// LoadUSDZBytes decodes a USDZ (.usdz) archive from data into a validated glTF Document.
func LoadUSDZBytes(data []byte) (*Document, error) {
	if len(data) > maxUSDFileBytes {
		return nil, fmt.Errorf("gltf: USDZ exceeds %d byte limit", maxUSDFileBytes)
	}
	return importUSD(data, nil, "", usdFormatUSDZ)
}

// LoadUSDZFS reads and decodes a USDZ (.usdz) archive at path from fsys into a
// validated glTF Document.
func LoadUSDZFS(fsys fs.FS, path string) (*Document, error) {
	if fsys == nil {
		return nil, errors.New("gltf: nil fs.FS")
	}
	cleanPath := pathpkg.Clean(path)
	data, err := readBoundedFS(fsys, cleanPath, maxUSDFileBytes)
	if err != nil {
		return nil, fmt.Errorf("gltf: read USDZ %s: %w", path, err)
	}
	return importUSD(data, fsys, path, usdFormatUSDZ)
}

// LoadUSDA decodes an OpenUSD ASCII (.usda) layer from r into a validated glTF Document.
func LoadUSDA(r io.Reader) (*Document, error) {
	if r == nil {
		return nil, errors.New("gltf: nil USDA reader")
	}
	data, err := readBoundedReader(r, maxUSDFileBytes)
	if err != nil {
		return nil, fmt.Errorf("gltf: read USDA: %w", err)
	}
	return importUSD(data, nil, "", usdFormatUSDA)
}

// LoadUSDABytes decodes an OpenUSD ASCII (.usda) layer from data into a
// validated glTF Document.
func LoadUSDABytes(data []byte) (*Document, error) {
	if len(data) > maxUSDFileBytes {
		return nil, fmt.Errorf("gltf: USDA exceeds %d byte limit", maxUSDFileBytes)
	}
	return importUSD(data, nil, "", usdFormatUSDA)
}

// LoadUSDAFS reads and decodes an OpenUSD ASCII (.usda) file at path from fsys
// into a validated glTF Document, resolving relative external textures and
// sublayers safely via fsys.
func LoadUSDAFS(fsys fs.FS, path string) (*Document, error) {
	if fsys == nil {
		return nil, errors.New("gltf: nil fs.FS")
	}
	cleanPath := pathpkg.Clean(path)
	data, err := readBoundedFS(fsys, cleanPath, maxUSDFileBytes)
	if err != nil {
		return nil, fmt.Errorf("gltf: read USDA %s: %w", path, err)
	}
	return importUSD(data, fsys, path, usdFormatUSDA)
}

// LoadUSDC decodes an OpenUSD binary Crate (.usdc) layer from r into a
// validated glTF Document.
func LoadUSDC(r io.Reader) (*Document, error) {
	if r == nil {
		return nil, errors.New("gltf: nil USDC reader")
	}
	data, err := readBoundedReader(r, maxUSDFileBytes)
	if err != nil {
		return nil, fmt.Errorf("gltf: read USDC: %w", err)
	}
	return importUSD(data, nil, "", usdFormatUSDC)
}

// LoadUSDCBytes decodes an OpenUSD binary Crate (.usdc) layer from data into a
// validated glTF Document.
func LoadUSDCBytes(data []byte) (*Document, error) {
	if len(data) > maxUSDFileBytes {
		return nil, fmt.Errorf("gltf: USDC exceeds %d byte limit", maxUSDFileBytes)
	}
	return importUSD(data, nil, "", usdFormatUSDC)
}

// LoadUSDCFS reads and decodes an OpenUSD binary Crate (.usdc) file at path from
// fsys into a validated glTF Document, resolving relative external textures and
// sublayers safely via fsys.
func LoadUSDCFS(fsys fs.FS, path string) (*Document, error) {
	if fsys == nil {
		return nil, errors.New("gltf: nil fs.FS")
	}
	cleanPath := pathpkg.Clean(path)
	data, err := readBoundedFS(fsys, cleanPath, maxUSDFileBytes)
	if err != nil {
		return nil, fmt.Errorf("gltf: read USDC %s: %w", path, err)
	}
	return importUSD(data, fsys, path, usdFormatUSDC)
}

func readBoundedReader(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("input exceeds %d byte limit", limit)
	}
	return data, nil
}

type usdFormat int

const (
	usdFormatAuto usdFormat = iota
	usdFormatUSDZ
	usdFormatUSDA
	usdFormatUSDC
)

func usdErrPrefix(path string) string {
	if path == "" {
		return "gltf: parse USD"
	}
	return fmt.Sprintf("gltf: parse USD %s", path)
}

// --- USD Intermediate Representation ---

type usdValueKind uint8

const (
	usdValNone usdValueKind = iota
	usdValBool
	usdValInt
	usdValFloat
	usdValString
	usdValAsset
	usdValPath
	usdValVec2
	usdValVec3
	usdValVec4
	usdValQuat // stored as (w, x, y, z) matching USD semantic order
	usdValMat4 // 16 float64 in USD row-major order (= glTF column-major order)
	usdValInts
	usdValFloats
	usdValVec2s
	usdValVec3s
	usdValVec4s
	usdValQuats
	usdValStrings
	usdValPaths
	usdValAssets
	usdValDict
)

type usdValue struct {
	kind    usdValueKind
	b       bool
	i       int64
	f       float64
	s       string
	v2      [2]float64
	v3      [3]float64
	v4      [4]float64
	m4      [16]float64
	ints    []int64
	floats  []float64
	vec2s   [][2]float64
	vec3s   [][3]float64
	vec4s   [][4]float64
	strings []string
	dict    map[string]usdValue
}

func (v usdValue) asFloat64() (float64, bool) {
	switch v.kind {
	case usdValFloat:
		return v.f, true
	case usdValInt:
		return float64(v.i), true
	case usdValBool:
		if v.b {
			return 1, true
		}
		return 0, true
	default:
		return 0, false
	}
}

func (v usdValue) asVec3() ([3]float64, bool) {
	switch v.kind {
	case usdValVec3:
		return v.v3, true
	case usdValVec4:
		return [3]float64{v.v4[0], v.v4[1], v.v4[2]}, true
	case usdValFloat:
		return [3]float64{v.f, v.f, v.f}, true
	case usdValInt:
		f := float64(v.i)
		return [3]float64{f, f, f}, true
	default:
		return [3]float64{}, false
	}
}

func (v usdValue) asVec4() ([4]float64, bool) {
	switch v.kind {
	case usdValVec4, usdValQuat:
		return v.v4, true
	case usdValVec3:
		return [4]float64{v.v3[0], v.v3[1], v.v3[2], 1}, true
	default:
		return [4]float64{}, false
	}
}

func (v usdValue) asVec2() ([2]float64, bool) {
	switch v.kind {
	case usdValVec2:
		return v.v2, true
	default:
		return [2]float64{}, false
	}
}

func (v usdValue) asString() (string, bool) {
	switch v.kind {
	case usdValString, usdValAsset, usdValPath:
		return v.s, true
	default:
		return "", false
	}
}

func (v usdValue) asStrings() []string {
	switch v.kind {
	case usdValStrings, usdValPaths, usdValAssets:
		return v.strings
	case usdValString, usdValPath, usdValAsset:
		if v.s != "" {
			return []string{v.s}
		}
	}
	return nil
}

func (v usdValue) asBool() (bool, bool) {
	switch v.kind {
	case usdValBool:
		return v.b, true
	case usdValInt:
		return v.i != 0, true
	default:
		return false, false
	}
}

type usdTimeSample struct {
	time  float64
	value usdValue
}

type usdProp struct {
	name        string
	typeName    string
	isRel       bool
	hasValue    bool
	value       usdValue
	meta        map[string]usdValue
	connections []string
	targets     []string
	timeSamples []usdTimeSample
}

func (p *usdProp) interpolation() string {
	if p == nil || p.meta == nil {
		return ""
	}
	if v, ok := p.meta["interpolation"]; ok {
		if s, ok := v.asString(); ok {
			return s
		}
	}
	return ""
}

type usdPrim struct {
	name      string
	path      string
	specifier string // "def", "over", "class"
	typeName  string
	meta      map[string]usdValue
	props     map[string]*usdProp
	propOrder []string
	children  []*usdPrim
	childMap  map[string]*usdPrim
}

func newUSDPrim(name, path string) *usdPrim {
	return &usdPrim{
		name:     name,
		path:     path,
		meta:     map[string]usdValue{},
		props:    map[string]*usdProp{},
		childMap: map[string]*usdPrim{},
	}
}

func (p *usdPrim) ensureChild(name string, primCount *int) (*usdPrim, error) {
	if c, ok := p.childMap[name]; ok {
		return c, nil
	}
	if primCount != nil {
		*primCount++
		if *primCount > maxUSDPrims {
			return nil, fmt.Errorf("prim count exceeds limit %d", maxUSDPrims)
		}
	}
	childPath := "/" + name
	if p.path != "/" && p.path != "" {
		childPath = p.path + "/" + name
	}
	c := newUSDPrim(name, childPath)
	p.childMap[name] = c
	p.children = append(p.children, c)
	return c, nil
}

func (p *usdPrim) ensureProp(name string, propCount *int) (*usdProp, error) {
	if prop, ok := p.props[name]; ok {
		return prop, nil
	}
	if propCount != nil {
		*propCount++
		if *propCount > maxUSDProperties {
			return nil, fmt.Errorf("property count exceeds limit %d", maxUSDProperties)
		}
	}
	prop := &usdProp{
		name: name,
		meta: map[string]usdValue{},
	}
	p.props[name] = prop
	p.propOrder = append(p.propOrder, name)
	return prop, nil
}

func (p *usdPrim) isActive() bool {
	if v, ok := p.meta["active"]; ok {
		if b, ok := v.asBool(); ok {
			return b
		}
	}
	return true
}

type usdLayer struct {
	meta map[string]usdValue
	root *usdPrim
}

func newUSDLayer() *usdLayer {
	return &usdLayer{
		meta: map[string]usdValue{},
		root: newUSDPrim("", "/"),
	}
}

func (l *usdLayer) findPrim(primPath string) *usdPrim {
	primPath = strings.TrimSpace(primPath)
	if primPath == "" || primPath == "/" {
		return l.root
	}
	// Strip property part if present (e.g. /Scene/Mat/Shader.outputs:surface)
	if dot := strings.IndexByte(primPath, '.'); dot >= 0 {
		primPath = primPath[:dot]
	}
	primPath = strings.TrimPrefix(primPath, "/")
	if primPath == "" {
		return l.root
	}
	cur := l.root
	for _, seg := range strings.Split(primPath, "/") {
		if seg == "" {
			continue
		}
		next, ok := cur.childMap[seg]
		if !ok {
			return nil
		}
		cur = next
	}
	return cur
}

// --- USDZ Archive & Asset Resolution ---

type usdAssetResolver struct {
	zipExact          map[string]*zip.File
	zipLower          map[string]*zip.File
	totalUncompressed uint64
	fsys              fs.FS
	baseDir           string
	isZip             bool
}

func openUSDZArchive(data []byte) (*usdAssetResolver, string, []byte, error) {
	if len(data) == 0 {
		return nil, "", nil, errors.New("empty USDZ archive")
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, "", nil, fmt.Errorf("invalid USDZ ZIP container: %w", err)
	}
	if len(zr.File) == 0 {
		return nil, "", nil, errors.New("empty USDZ ZIP container")
	}
	if len(zr.File) > maxUSDZipEntries {
		return nil, "", nil, fmt.Errorf("USDZ ZIP entry count %d exceeds limit %d", len(zr.File), maxUSDZipEntries)
	}

	res := &usdAssetResolver{
		zipExact: make(map[string]*zip.File, len(zr.File)),
		zipLower: make(map[string]*zip.File, len(zr.File)),
		isZip:    true,
	}

	var rootEntry string
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/") {
			continue
		}
		norm, ok := normalizeUSDAssetPath(f.Name)
		if !ok {
			return nil, "", nil, fmt.Errorf("invalid USDZ entry path %q", f.Name)
		}
		res.zipExact[norm] = f
		res.zipLower[strings.ToLower(norm)] = f
		if rootEntry == "" && isUSDLayerExt(norm) {
			rootEntry = norm
		}
	}
	if rootEntry == "" {
		return nil, "", nil, errors.New("USDZ archive contains no .usda, .usdc, or .usd root layer")
	}
	rootBytes, err := res.readAsset("", rootEntry)
	if err != nil {
		return nil, "", nil, fmt.Errorf("read USDZ root layer %q: %w", rootEntry, err)
	}
	return res, rootEntry, rootBytes, nil
}

func isUSDLayerExt(name string) bool {
	switch strings.ToLower(pathpkg.Ext(name)) {
	case ".usd", ".usda", ".usdc":
		return true
	default:
		return false
	}
}

// normalizeUSDAssetPath validates and normalizes a relative USD asset path,
// rejecting absolute paths, drive prefixes, and parent-directory traversal.
func normalizeUSDAssetPath(raw string) (string, bool) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", false
	}
	if strings.ContainsRune(p, '\x00') || strings.Contains(p, `\`) || strings.Contains(p, ":") {
		return "", false
	}
	if strings.HasPrefix(p, "/") {
		return "", false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", false
		}
	}
	clean := pathpkg.Clean(p)
	if clean == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", false
	}
	return clean, true
}

func resolveRelativeUSDPath(fromLayer, assetRef string) (string, bool) {
	ref := strings.TrimSpace(assetRef)
	if ref == "" || strings.ContainsRune(ref, '\x00') || strings.Contains(ref, `\`) || strings.Contains(ref, ":") {
		return "", false
	}
	if strings.HasPrefix(ref, "/") {
		return "", false
	}
	baseDir := ""
	if fromLayer != "" {
		d := pathpkg.Dir(fromLayer)
		if d != "." && d != "/" {
			baseDir = d
		}
	}
	joined := ref
	if baseDir != "" {
		joined = baseDir + "/" + ref
	}
	clean := pathpkg.Clean(joined)
	if clean == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", false
	}
	return clean, true
}

func (r *usdAssetResolver) readAsset(fromLayer, ref string) ([]byte, error) {
	if r == nil {
		return nil, fmt.Errorf("cannot resolve external asset %q without USDZ archive or fs.FS", ref)
	}
	resolved, ok := resolveRelativeUSDPath(fromLayer, ref)
	if !ok {
		return nil, fmt.Errorf("invalid or escaping asset path %q", ref)
	}
	if r.isZip {
		f, found := r.zipExact[resolved]
		if !found {
			f, found = r.zipLower[strings.ToLower(resolved)]
		}
		if !found {
			// Also try top-level relative path if fromLayer had a directory.
			if norm, ok2 := normalizeUSDAssetPath(ref); ok2 && norm != resolved {
				if f2, ok3 := r.zipExact[norm]; ok3 {
					f, found = f2, true
					resolved = norm
				} else if f2, ok3 := r.zipLower[strings.ToLower(norm)]; ok3 {
					f, found = f2, true
					resolved = norm
				}
			}
		}
		if !found {
			return nil, fmt.Errorf("asset %q not found in USDZ archive", ref)
		}
		if f.UncompressedSize64 > maxUSDEntryBytes {
			return nil, fmt.Errorf("USDZ entry %q uncompressed size %d exceeds %d byte limit", resolved, f.UncompressedSize64, maxUSDEntryBytes)
		}
		if r.totalUncompressed >= maxUSDTotalUncompressed {
			return nil, fmt.Errorf("USDZ cumulative uncompressed size exceeds %d byte limit", maxUSDTotalUncompressed)
		}
		remaining := maxUSDTotalUncompressed - r.totalUncompressed
		limit := uint64(maxUSDEntryBytes)
		if remaining < limit {
			limit = remaining
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("open USDZ entry %q: %w", resolved, err)
		}
		defer rc.Close()
		raw, err := io.ReadAll(io.LimitReader(rc, int64(limit)+1))
		if err != nil {
			return nil, fmt.Errorf("read USDZ entry %q: %w", resolved, err)
		}
		if uint64(len(raw)) > limit {
			return nil, fmt.Errorf("USDZ entry %q exceeds uncompressed size limit", resolved)
		}
		r.totalUncompressed += uint64(len(raw))
		return raw, nil
	}
	if r.fsys == nil {
		return nil, fmt.Errorf("cannot resolve external asset %q without fs.FS", ref)
	}
	full := resolved
	if r.baseDir != "" && r.baseDir != "." {
		full = pathpkg.Clean(r.baseDir + "/" + resolved)
	}
	if full == "." || full == ".." || strings.HasPrefix(full, "../") || !fs.ValidPath(full) {
		return nil, fmt.Errorf("asset path %q escapes filesystem root", ref)
	}
	if r.totalUncompressed >= maxUSDTotalUncompressed {
		return nil, fmt.Errorf("USD cumulative asset size exceeds %d byte limit", maxUSDTotalUncompressed)
	}
	remaining := maxUSDTotalUncompressed - r.totalUncompressed
	limit := uint64(maxUSDEntryBytes)
	if remaining < limit {
		limit = remaining
	}
	raw, err := readBoundedFS(r.fsys, full, limit)
	if err != nil {
		return nil, err
	}
	r.totalUncompressed += uint64(len(raw))
	return raw, nil
}

// --- Top-Level USD Import Pipeline ---

func detectUSDFormat(data []byte) usdFormat {
	if len(data) >= 4 && data[0] == 'P' && data[1] == 'K' && (data[2] == 0x03 || data[2] == 0x05 || data[2] == 0x07) && (data[3] == 0x04 || data[3] == 0x06 || data[3] == 0x08) {
		return usdFormatUSDZ
	}
	if len(data) >= 8 && string(data[:8]) == "PXR-USDC" {
		return usdFormatUSDC
	}
	return usdFormatUSDA
}

func importUSD(data []byte, fsys fs.FS, path string, format usdFormat) (*Document, error) {
	prefix := usdErrPrefix(path)
	if len(data) == 0 {
		return nil, fmt.Errorf("%s: empty input", prefix)
	}
	if format == usdFormatAuto {
		format = detectUSDFormat(data)
	}

	var resolver *usdAssetResolver
	var rootLayerPath string
	var layerData []byte

	switch format {
	case usdFormatUSDZ:
		var err error
		resolver, rootLayerPath, layerData, err = openUSDZArchive(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", prefix, err)
		}
	case usdFormatUSDA, usdFormatUSDC:
		if fsys != nil {
			baseDir := pathpkg.Dir(pathpkg.Clean(path))
			if baseDir == "." {
				baseDir = ""
			}
			resolver = &usdAssetResolver{
				fsys:    fsys,
				baseDir: baseDir,
			}
		}
		layerData = data
	}

	layerFormat := format
	if format == usdFormatUSDZ {
		layerFormat = detectUSDFormat(layerData)
		if layerFormat == usdFormatUSDZ {
			return nil, fmt.Errorf("%s: nested USDZ archive as root layer is not supported", prefix)
		}
	}

	layer, err := parseUSDLayerBytes(layerData, layerFormat)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", prefix, err)
	}

	// Compose optional relative subLayers (weakest-to-strongest, root layer wins).
	activeLayers := map[string]bool{}
	if rootLayerPath != "" {
		activeLayers[rootLayerPath] = true
	} else if path != "" {
		if base := pathpkg.Base(pathpkg.Clean(path)); base != "" && base != "." && base != "/" {
			activeLayers[base] = true
		}
	}
	subLayerCount := 0
	if err := composeUSDSubLayers(layer, resolver, rootLayerPath, 0, activeLayers, &subLayerCount); err != nil {
		return nil, fmt.Errorf("%s: %w", prefix, err)
	}

	doc, err := buildUSDGLTFDocument(layer, resolver, rootLayerPath)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", prefix, err)
	}
	return doc, nil
}

func parseUSDLayerBytes(data []byte, format usdFormat) (*usdLayer, error) {
	if format == usdFormatAuto {
		format = detectUSDFormat(data)
	}
	switch format {
	case usdFormatUSDC:
		return parseUSDC(data)
	case usdFormatUSDA:
		return parseUSDA(data)
	default:
		return nil, errors.New("unsupported USD layer format")
	}
}

func composeUSDSubLayers(strong *usdLayer, resolver *usdAssetResolver, fromLayer string, depth int, active map[string]bool, totalLoaded *int) error {
	if resolver == nil {
		return nil
	}
	subVal, ok := strong.meta["subLayers"]
	if !ok {
		return nil
	}
	subPaths := subVal.asStrings()
	if len(subPaths) == 0 {
		return nil
	}
	if depth >= maxUSDSubLayerDepth {
		return fmt.Errorf("subLayer nesting exceeds depth limit %d", maxUSDSubLayerDepth)
	}
	primCount := countUSDPrims(strong.root)
	propCount := countUSDProps(strong.root)
	for _, subRef := range subPaths {
		if subRef == "" {
			continue
		}
		resolvedSub, ok := resolveRelativeUSDPath(fromLayer, subRef)
		if !ok {
			return fmt.Errorf("subLayer %q: invalid or escaping asset path", subRef)
		}
		if active[resolvedSub] {
			return fmt.Errorf("subLayer cycle detected at %q", resolvedSub)
		}
		*totalLoaded++
		if *totalLoaded > maxUSDSubLayers {
			return fmt.Errorf("subLayer count exceeds limit %d", maxUSDSubLayers)
		}
		subBytes, err := resolver.readAsset(fromLayer, subRef)
		if err != nil {
			return fmt.Errorf("subLayer %q: %w", subRef, err)
		}
		subFmt := detectUSDFormat(subBytes)
		if subFmt == usdFormatUSDZ {
			return fmt.Errorf("subLayer %q: nested USDZ sublayer is not supported", subRef)
		}
		subLayer, err := parseUSDLayerBytes(subBytes, subFmt)
		if err != nil {
			return fmt.Errorf("subLayer %q: %w", subRef, err)
		}
		// Rebase relative asset paths authored in this sublayer before merging nested sublayers
		// so subdirectory textures resolve accurately once merged into the root layer.
		rebaseUSDPrimAssets(subLayer.root, resolvedSub, 0)
		active[resolvedSub] = true
		err = composeUSDSubLayers(subLayer, resolver, resolvedSub, depth+1, active, totalLoaded)
		delete(active, resolvedSub)
		if err != nil {
			return err
		}
		if err := mergeWeakUSDLayer(strong, subLayer, &primCount, &propCount, 0); err != nil {
			return err
		}
	}
	return nil
}

func rebaseUSDPrimAssets(p *usdPrim, layerPath string, depth int) {
	if p == nil || depth > maxUSDPrimDepth {
		return
	}
	subDir := pathpkg.Dir(layerPath)
	if subDir == "." || subDir == "" || subDir == "/" {
		return
	}
	for _, prop := range p.props {
		if !prop.hasValue {
			continue
		}
		switch prop.value.kind {
		case usdValAsset:
			if resolved, ok := resolveRelativeUSDPath(layerPath, prop.value.s); ok {
				prop.value.s = resolved
			}
		case usdValAssets:
			for i, s := range prop.value.strings {
				if resolved, ok := resolveRelativeUSDPath(layerPath, s); ok {
					prop.value.strings[i] = resolved
				}
			}
		}
	}
	for _, c := range p.children {
		rebaseUSDPrimAssets(c, layerPath, depth+1)
	}
}

func countUSDPrims(p *usdPrim) int {
	n := 1
	for _, c := range p.children {
		n += countUSDPrims(c)
	}
	return n
}

func countUSDProps(p *usdPrim) int {
	n := len(p.props)
	for _, c := range p.children {
		n += countUSDProps(c)
	}
	return n
}

func mergeWeakUSDLayer(strong, weak *usdLayer, primCount, propCount *int, depth int) error {
	for k, v := range weak.meta {
		if _, exists := strong.meta[k]; !exists {
			strong.meta[k] = v
		}
	}
	return mergeWeakUSDPrim(strong.root, weak.root, primCount, propCount, depth)
}

func mergeWeakUSDPrim(strong, weak *usdPrim, primCount, propCount *int, depth int) error {
	if depth > maxUSDPrimDepth {
		return fmt.Errorf("prim hierarchy exceeds depth limit %d", maxUSDPrimDepth)
	}
	if strong.typeName == "" && weak.typeName != "" {
		strong.typeName = weak.typeName
	}
	if strong.specifier == "" && weak.specifier != "" {
		strong.specifier = weak.specifier
	}
	for k, v := range weak.meta {
		if _, exists := strong.meta[k]; !exists {
			strong.meta[k] = v
		}
	}
	for _, name := range weak.propOrder {
		wp := weak.props[name]
		sp, exists := strong.props[name]
		if !exists {
			var err error
			sp, err = strong.ensureProp(name, propCount)
			if err != nil {
				return err
			}
			*sp = *wp
			continue
		}
		if !sp.hasValue && wp.hasValue {
			sp.hasValue = true
			sp.value = wp.value
		}
		if len(sp.connections) == 0 && len(wp.connections) > 0 {
			sp.connections = wp.connections
		}
		if len(sp.targets) == 0 && len(wp.targets) > 0 {
			sp.targets = wp.targets
		}
		if len(sp.timeSamples) == 0 && len(wp.timeSamples) > 0 {
			sp.timeSamples = wp.timeSamples
		}
		for mk, mv := range wp.meta {
			if _, ok := sp.meta[mk]; !ok {
				sp.meta[mk] = mv
			}
		}
	}
	for _, wc := range weak.children {
		sc, err := strong.ensureChild(wc.name, primCount)
		if err != nil {
			return err
		}
		if err := mergeWeakUSDPrim(sc, wc, primCount, propCount, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// --- Coordinate System & Transform Evaluation ---

type usdCoordSystem struct {
	zUp        bool
	meterScale float64
}

func buildUSDCoordSystem(layer *usdLayer) (usdCoordSystem, error) {
	cs := usdCoordSystem{meterScale: 1.0}
	if v, ok := layer.meta["upAxis"]; ok {
		if s, ok := v.asString(); ok {
			switch strings.ToUpper(strings.TrimSpace(s)) {
			case "", "Y":
				cs.zUp = false
			case "Z":
				cs.zUp = true
			default:
				return cs, fmt.Errorf("unsupported upAxis %q", s)
			}
		}
	}
	if v, ok := layer.meta["metersPerUnit"]; ok {
		if f, ok := v.asFloat64(); ok {
			if math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 || math.IsInf(1.0/f, 0) {
				return cs, fmt.Errorf("invalid metersPerUnit %v", f)
			}
			cs.meterScale = f
		}
	}
	return cs, nil
}

func (cs usdCoordSystem) convertPoint(p [3]float64) ([3]float32, error) {
	for i := range 3 {
		if math.IsNaN(p[i]) || math.IsInf(p[i], 0) {
			return [3]float32{}, fmt.Errorf("non-finite coordinate %v", p[i])
		}
	}
	x, y, z := p[0]*cs.meterScale, p[1]*cs.meterScale, p[2]*cs.meterScale
	if cs.zUp {
		// Rotate -90 degrees around +X: (x, y, z)_Zup -> (x, z, -y)_Yup
		y, z = z, -y
	}
	fx, fy, fz := float32(x), float32(y), float32(z)
	if !finite32(fx) || !finite32(fy) || !finite32(fz) {
		return [3]float32{}, errors.New("scaled coordinate overflows float32")
	}
	return [3]float32{canonZero32(fx), canonZero32(fy), canonZero32(fz)}, nil
}

func (cs usdCoordSystem) convertNormal(n [3]float64) ([3]float32, error) {
	for i := range 3 {
		if math.IsNaN(n[i]) || math.IsInf(n[i], 0) {
			return [3]float32{}, fmt.Errorf("non-finite normal %v", n[i])
		}
	}
	x, y, z := n[0], n[1], n[2]
	if cs.zUp {
		y, z = z, -y
	}
	l := math.Sqrt(x*x + y*y + z*z)
	if l > 1e-12 {
		x, y, z = x/l, y/l, z/l
	} else {
		x, y, z = 0, 1, 0
	}
	return [3]float32{canonZero32(float32(x)), canonZero32(float32(y)), canonZero32(float32(z))}, nil
}

func (cs usdCoordSystem) convertTranslation(t [3]float64) ([3]float64, error) {
	for i := range 3 {
		if math.IsNaN(t[i]) || math.IsInf(t[i], 0) {
			return [3]float64{}, fmt.Errorf("non-finite translation %v", t[i])
		}
	}
	x, y, z := t[0]*cs.meterScale, t[1]*cs.meterScale, t[2]*cs.meterScale
	if cs.zUp {
		y, z = z, -y
	}
	if !finite32(float32(x)) || !finite32(float32(y)) || !finite32(float32(z)) {
		return [3]float64{}, errors.New("translation overflows float32")
	}
	return [3]float64{x, y, z}, nil
}

func (cs usdCoordSystem) convertScale(s [3]float64) ([3]float64, error) {
	for i := range 3 {
		if math.IsNaN(s[i]) || math.IsInf(s[i], 0) {
			return [3]float64{}, fmt.Errorf("non-finite scale %v", s[i])
		}
	}
	out := s
	if cs.zUp {
		// Conjugating diagonal scale by Rx(-90) swaps Y and Z axes.
		out = [3]float64{s[0], s[2], s[1]}
	}
	if !finite32(float32(out[0])) || !finite32(float32(out[1])) || !finite32(float32(out[2])) {
		return [3]float64{}, errors.New("scale overflows float32")
	}
	return out, nil
}

// convertQuat converts a USD quaternion (w, x, y, z) to a glTF quaternion
// (x, y, z, w) in the converted coordinate system.
func (cs usdCoordSystem) convertQuat(qUSD [4]float64) ([4]float64, error) {
	for i := range 4 {
		if math.IsNaN(qUSD[i]) || math.IsInf(qUSD[i], 0) {
			return [4]float64{}, fmt.Errorf("non-finite quaternion %v", qUSD[i])
		}
	}
	w, x, y, z := qUSD[0], qUSD[1], qUSD[2], qUSD[3]
	l := math.Sqrt(w*w + x*x + y*y + z*z)
	if l < 1e-12 {
		return [4]float64{0, 0, 0, 1}, nil
	}
	w, x, y, z = w/l, x/l, y/l, z/l
	if cs.zUp {
		// Conjugating rotation axis (x, y, z) by Rx(-90): (x, y, z) -> (x, z, -y)
		return [4]float64{x, z, -y, w}, nil
	}
	return [4]float64{x, y, z, w}, nil
}

// conjugateMat4 conjugates a local transform matrix M (in USD units and upAxis)
// into glTF Y-up meters: C * M * C^-1 where C = S(meterScale) * R_up.
func (cs usdCoordSystem) conjugateMat4(m mat4f64) (mat4f64, error) {
	for i := range 16 {
		if math.IsNaN(m[i]) || math.IsInf(m[i], 0) {
			return mat4f64{}, fmt.Errorf("non-finite matrix element %d", i)
		}
	}
	if !cs.zUp && cs.meterScale == 1.0 {
		return m, nil
	}
	// Rotation C_rot = Rx(-90): col0=(1,0,0), col1=(0,0,-1), col2=(0,1,0)
	// Inverse C_rot^-1 = Rx(+90): col0=(1,0,0), col1=(0,0,1), col2=(0,-1,0)
	c := mat4f64Identity()
	cInv := mat4f64Identity()
	if cs.zUp {
		c = mat4f64{
			1, 0, 0, 0,
			0, 0, -1, 0,
			0, 1, 0, 0,
			0, 0, 0, 1,
		}
		cInv = mat4f64{
			1, 0, 0, 0,
			0, 0, 1, 0,
			0, -1, 0, 0,
			0, 0, 0, 1,
		}
	}
	if cs.meterScale != 1.0 {
		s := mat4f64Scale([3]float64{cs.meterScale, cs.meterScale, cs.meterScale})
		sInv := mat4f64Scale([3]float64{1.0 / cs.meterScale, 1.0 / cs.meterScale, 1.0 / cs.meterScale})
		c = s.mul(c)
		cInv = cInv.mul(sInv)
	}
	return c.mul(m).mul(cInv), nil
}

func canonZero32(v float32) float32 {
	if v == 0 {
		return 0
	}
	return v
}

func usdRotAxisMat4(axis int, deg float64) mat4f64 {
	rad := deg * math.Pi / 180.0
	s, c := math.Sincos(rad)
	switch axis {
	case 0: // X
		return mat4f64{
			1, 0, 0, 0,
			0, c, s, 0,
			0, -s, c, 0,
			0, 0, 0, 1,
		}
	case 1: // Y
		return mat4f64{
			c, 0, -s, 0,
			0, 1, 0, 0,
			s, 0, c, 0,
			0, 0, 0, 1,
		}
	default: // Z
		return mat4f64{
			c, s, 0, 0,
			-s, c, 0, 0,
			0, 0, 1, 0,
			0, 0, 0, 1,
		}
	}
}

// usdQuatToMat4 converts a USD quaternion (w, x, y, z) to a column-major mat4f64.
func usdQuatToMat4(q [4]float64) (mat4f64, error) {
	for i := range 4 {
		if math.IsNaN(q[i]) || math.IsInf(q[i], 0) {
			return mat4f64{}, fmt.Errorf("non-finite quaternion component %v", q[i])
		}
	}
	w, x, y, z := q[0], q[1], q[2], q[3]
	l := math.Sqrt(w*w + x*x + y*y + z*z)
	if l < 1e-12 {
		return mat4f64Identity(), nil
	}
	w, x, y, z = w/l, x/l, y/l, z/l
	xx, yy, zz := x*x, y*y, z*z
	xy, xz, yz := x*y, x*z, y*z
	wx, wy, wz := w*x, w*y, w*z
	return mat4f64{
		1 - 2*(yy+zz), 2 * (xy + wz), 2 * (xz - wy), 0,
		2 * (xy - wz), 1 - 2*(xx+zz), 2 * (yz + wx), 0,
		2 * (xz + wy), 2 * (yz - wx), 1 - 2*(xx+yy), 0,
		0, 0, 0, 1,
	}, nil
}

// mat4ToGlTFQuat extracts a unit quaternion (x, y, z, w) from a column-major
// 3x3 rotation matrix embedded in m.
func mat4RotToQuatXYZW(m mat4f64) [4]float64 {
	m00, m10, m20 := m[0], m[1], m[2]
	m01, m11, m21 := m[4], m[5], m[6]
	m02, m12, m22 := m[8], m[9], m[10]
	trace := m00 + m11 + m22
	var x, y, z, w float64
	switch {
	case trace > 0:
		s := math.Sqrt(trace+1.0) * 2
		w = 0.25 * s
		x = (m21 - m12) / s
		y = (m02 - m20) / s
		z = (m10 - m01) / s
	case m00 > m11 && m00 > m22:
		s := math.Sqrt(1.0+m00-m11-m22) * 2
		w = (m21 - m12) / s
		x = 0.25 * s
		y = (m01 + m10) / s
		z = (m02 + m20) / s
	case m11 > m22:
		s := math.Sqrt(1.0+m11-m00-m22) * 2
		w = (m02 - m20) / s
		x = (m01 + m10) / s
		y = 0.25 * s
		z = (m12 + m21) / s
	default:
		s := math.Sqrt(1.0+m22-m00-m11) * 2
		w = (m10 - m01) / s
		x = (m02 + m20) / s
		y = (m12 + m21) / s
		z = 0.25 * s
	}
	l := math.Sqrt(x*x + y*y + z*z + w*w)
	if l < 1e-12 {
		return [4]float64{0, 0, 0, 1}
	}
	return [4]float64{x / l, y / l, z / l, w / l}
}

func decomposeMat4TRS(m mat4f64) (t [3]float64, r [4]float64, s [3]float64, ok bool) {
	t = [3]float64{m[12], m[13], m[14]}
	sx := math.Sqrt(m[0]*m[0] + m[1]*m[1] + m[2]*m[2])
	sy := math.Sqrt(m[4]*m[4] + m[5]*m[5] + m[6]*m[6])
	sz := math.Sqrt(m[8]*m[8] + m[9]*m[9] + m[10]*m[10])
	if sx < 1e-12 || sy < 1e-12 || sz < 1e-12 {
		return t, [4]float64{0, 0, 0, 1}, [3]float64{sx, sy, sz}, false
	}
	if m.det3() < 0 {
		sx = -sx
	}
	rot := mat4f64{
		m[0] / sx, m[1] / sx, m[2] / sx, 0,
		m[4] / sy, m[5] / sy, m[6] / sy, 0,
		m[8] / sz, m[9] / sz, m[10] / sz, 0,
		0, 0, 0, 1,
	}
	// Check approximate orthogonality (no shear).
	dot01 := rot[0]*rot[4] + rot[1]*rot[5] + rot[2]*rot[6]
	dot02 := rot[0]*rot[8] + rot[1]*rot[9] + rot[2]*rot[10]
	dot12 := rot[4]*rot[8] + rot[5]*rot[9] + rot[6]*rot[10]
	if math.Abs(dot01) > 1e-3 || math.Abs(dot02) > 1e-3 || math.Abs(dot12) > 1e-3 {
		return t, [4]float64{0, 0, 0, 1}, [3]float64{sx, sy, sz}, false
	}
	return t, mat4RotToQuatXYZW(rot), [3]float64{sx, sy, sz}, true
}

func evalUSDXformOpMatrix(opName string, val usdValue) (mat4f64, error) {
	invert := false
	if strings.HasPrefix(opName, "!invert!") {
		invert = true
		opName = strings.TrimPrefix(opName, "!invert!")
	}
	// Strip suffix after second colon: e.g. xformOp:translate:pivot -> xformOp:translate
	baseOp := opName
	if strings.HasPrefix(baseOp, "xformOp:") {
		rest := baseOp[len("xformOp:"):]
		if idx := strings.IndexByte(rest, ':'); idx >= 0 {
			baseOp = "xformOp:" + rest[:idx]
		}
	}

	var m mat4f64
	switch baseOp {
	case "xformOp:translate":
		v, ok := val.asVec3()
		if !ok {
			return mat4f64Identity(), nil
		}
		for i := range 3 {
			if math.IsNaN(v[i]) || math.IsInf(v[i], 0) {
				return mat4f64{}, fmt.Errorf("%s has non-finite value", opName)
			}
		}
		m = mat4f64Translation(v)
	case "xformOp:scale":
		v, ok := val.asVec3()
		if !ok {
			return mat4f64Identity(), nil
		}
		for i := range 3 {
			if math.IsNaN(v[i]) || math.IsInf(v[i], 0) {
				return mat4f64{}, fmt.Errorf("%s has non-finite value", opName)
			}
		}
		m = mat4f64Scale(v)
	case "xformOp:orient":
		q, ok := val.asVec4()
		if !ok {
			return mat4f64Identity(), nil
		}
		var err error
		m, err = usdQuatToMat4(q)
		if err != nil {
			return mat4f64{}, fmt.Errorf("%s: %w", opName, err)
		}
	case "xformOp:rotateX":
		deg, ok := val.asFloat64()
		if !ok {
			return mat4f64Identity(), nil
		}
		if math.IsNaN(deg) || math.IsInf(deg, 0) {
			return mat4f64{}, fmt.Errorf("%s has non-finite angle", opName)
		}
		m = usdRotAxisMat4(0, deg)
	case "xformOp:rotateY":
		deg, ok := val.asFloat64()
		if !ok {
			return mat4f64Identity(), nil
		}
		if math.IsNaN(deg) || math.IsInf(deg, 0) {
			return mat4f64{}, fmt.Errorf("%s has non-finite angle", opName)
		}
		m = usdRotAxisMat4(1, deg)
	case "xformOp:rotateZ":
		deg, ok := val.asFloat64()
		if !ok {
			return mat4f64Identity(), nil
		}
		if math.IsNaN(deg) || math.IsInf(deg, 0) {
			return mat4f64{}, fmt.Errorf("%s has non-finite angle", opName)
		}
		m = usdRotAxisMat4(2, deg)
	case "xformOp:rotateXYZ", "xformOp:rotateXZY", "xformOp:rotateYXZ",
		"xformOp:rotateYZX", "xformOp:rotateZXY", "xformOp:rotateZYX":
		v, ok := val.asVec3()
		if !ok {
			return mat4f64Identity(), nil
		}
		for i := range 3 {
			if math.IsNaN(v[i]) || math.IsInf(v[i], 0) {
				return mat4f64{}, fmt.Errorf("%s has non-finite angle", opName)
			}
		}
		order := baseOp[len("xformOp:rotate"):]
		// In USD, rotateABC applies A first, then B, then C to row vectors:
		// v' = v * R_A * R_B * R_C  <=>  column vector: R_C * R_B * R_A * v.
		m = mat4f64Identity()
		for i := len(order) - 1; i >= 0; i-- {
			var axis int
			switch order[i] {
			case 'X':
				axis = 0
			case 'Y':
				axis = 1
			case 'Z':
				axis = 2
			}
			m = m.mul(usdRotAxisMat4(axis, v[axis]))
		}
	case "xformOp:transform":
		if val.kind != usdValMat4 {
			return mat4f64Identity(), nil
		}
		for i := range 16 {
			if math.IsNaN(val.m4[i]) || math.IsInf(val.m4[i], 0) {
				return mat4f64{}, fmt.Errorf("%s has non-finite element", opName)
			}
		}
		m = mat4f64(val.m4)
	default:
		return mat4f64Identity(), nil
	}

	if invert {
		inv, ok := m.inverse()
		if !ok {
			return mat4f64{}, fmt.Errorf("%s is singular and cannot be inverted", opName)
		}
		return inv, nil
	}
	return m, nil
}

func primXformOpOrder(p *usdPrim) []string {
	if prop, ok := p.props["xformOpOrder"]; ok && prop.hasValue {
		return prop.value.asStrings()
	}
	// Fallback if xformOpOrder is omitted: collect standard ops in T, R, S order.
	var ops []string
	for _, name := range []string{
		"xformOp:transform",
		"xformOp:translate",
		"xformOp:orient",
		"xformOp:rotateXYZ",
		"xformOp:rotateXZY",
		"xformOp:rotateYXZ",
		"xformOp:rotateYZX",
		"xformOp:rotateZXY",
		"xformOp:rotateZYX",
		"xformOp:rotateX",
		"xformOp:rotateY",
		"xformOp:rotateZ",
		"xformOp:scale",
	} {
		if prop, ok := p.props[name]; ok && (prop.hasValue || len(prop.timeSamples) > 0) {
			ops = append(ops, name)
		}
	}
	return ops
}

func sampleUSDPropAt(prop *usdProp, t float64, useTime bool) (usdValue, bool) {
	if prop == nil {
		return usdValue{}, false
	}
	if !useTime || len(prop.timeSamples) == 0 {
		if prop.hasValue {
			return prop.value, true
		}
		if len(prop.timeSamples) > 0 {
			return prop.timeSamples[0].value, true
		}
		return usdValue{}, false
	}
	ts := prop.timeSamples
	if t <= ts[0].time || len(ts) == 1 {
		return ts[0].value, true
	}
	if t >= ts[len(ts)-1].time {
		return ts[len(ts)-1].value, true
	}
	idx := sort.Search(len(ts), func(i int) bool { return ts[i].time >= t })
	if idx < len(ts) && ts[idx].time == t {
		return ts[idx].value, true
	}
	a, b := ts[idx-1], ts[idx]
	dt := b.time - a.time
	if dt <= 0 {
		return a.value, true
	}
	alpha := (t - a.time) / dt
	return lerpUSDValue(a.value, b.value, alpha), true
}

func lerpUSDValue(a, b usdValue, alpha float64) usdValue {
	if a.kind != b.kind {
		return a
	}
	switch a.kind {
	case usdValFloat:
		return usdValue{kind: usdValFloat, f: a.f + (b.f-a.f)*alpha}
	case usdValVec3:
		return usdValue{kind: usdValVec3, v3: [3]float64{
			a.v3[0] + (b.v3[0]-a.v3[0])*alpha,
			a.v3[1] + (b.v3[1]-a.v3[1])*alpha,
			a.v3[2] + (b.v3[2]-a.v3[2])*alpha,
		}}
	case usdValQuat, usdValVec4:
		// Nlerp with shortest-path sign flip.
		qa, qb := a.v4, b.v4
		dot := qa[0]*qb[0] + qa[1]*qb[1] + qa[2]*qb[2] + qa[3]*qb[3]
		if dot < 0 {
			qb = [4]float64{-qb[0], -qb[1], -qb[2], -qb[3]}
		}
		res := [4]float64{
			qa[0] + (qb[0]-qa[0])*alpha,
			qa[1] + (qb[1]-qa[1])*alpha,
			qa[2] + (qb[2]-qa[2])*alpha,
			qa[3] + (qb[3]-qa[3])*alpha,
		}
		l := math.Sqrt(res[0]*res[0] + res[1]*res[1] + res[2]*res[2] + res[3]*res[3])
		if l > 1e-12 {
			res[0], res[1], res[2], res[3] = res[0]/l, res[1]/l, res[2]/l, res[3]/l
		}
		return usdValue{kind: a.kind, v4: res}
	case usdValMat4:
		var out [16]float64
		for i := range 16 {
			out[i] = a.m4[i] + (b.m4[i]-a.m4[i])*alpha
		}
		return usdValue{kind: usdValMat4, m4: out}
	default:
		return a
	}
}

func isSimpleTRSOrder(ops []string) bool {
	if len(ops) == 0 || len(ops) > 3 {
		return false
	}
	rank := -1
	for _, op := range ops {
		var r int
		switch op {
		case "xformOp:translate":
			r = 0
		case "xformOp:orient":
			r = 1
		case "xformOp:scale":
			r = 2
		default:
			return false
		}
		if r <= rank {
			return false
		}
		rank = r
	}
	return true
}

func primHasXformTimeSamples(p *usdPrim, ops []string) bool {
	for _, op := range ops {
		propName := strings.TrimPrefix(op, "!invert!")
		if prop, ok := p.props[propName]; ok && len(prop.timeSamples) > 0 {
			return true
		}
	}
	return false
}

// --- USD -> glTF Document Builder ---

type usdAnimTrack struct {
	nodeIdx int
	path    string // "translation", "rotation", "scale"
	times   []float32
	values  []float32
	stride  int
}

type usdGLTFBuilder struct {
	layer      *usdLayer
	resolver   *usdAssetResolver
	fromLayer  string
	cs         usdCoordSystem
	tps        float64 // timeCodesPerSecond
	bin        []byte
	views      []map[string]any
	accessors  []map[string]any
	samplers   []map[string]any
	images     []map[string]any
	textures   []map[string]any
	materials  []map[string]any
	meshes     []map[string]any
	nodes      []map[string]any
	animTracks []usdAnimTrack

	samplerCache  map[[2]int]int
	imageCache    map[string]int
	texCache      map[[2]int]int
	matCache      map[string]int
	decodedBytes  uint64
	totalVerts    int
	totalTris     int
	usesClearcoat bool
	usesIOR       bool
	usesEmissiveS bool
	usesTexXform  bool
	usesTexWebP   bool
}

func (b *usdGLTFBuilder) chargeBytes(n uint64) error {
	if n > maxUSDDecodedBytes || b.decodedBytes > maxUSDDecodedBytes-n {
		return fmt.Errorf("decoded USD geometry/texture data exceeds %d byte limit", maxUSDDecodedBytes)
	}
	b.decodedBytes += n
	return nil
}

func (b *usdGLTFBuilder) addBufferView(data []byte, target int) int {
	for len(b.bin)%4 != 0 {
		b.bin = append(b.bin, 0)
	}
	off := len(b.bin)
	b.bin = append(b.bin, data...)
	bv := map[string]any{
		"buffer":     0,
		"byteOffset": off,
		"byteLength": len(data),
	}
	if target != 0 {
		bv["target"] = target
	}
	idx := len(b.views)
	b.views = append(b.views, bv)
	return idx
}

func (b *usdGLTFBuilder) addAccessor(data []byte, count int, typ string, compType int, target int) int {
	bv := b.addBufferView(data, target)
	acc := map[string]any{
		"bufferView":    bv,
		"componentType": compType,
		"count":         count,
		"type":          typ,
	}
	idx := len(b.accessors)
	b.accessors = append(b.accessors, acc)
	return idx
}

func (b *usdGLTFBuilder) addSampler(wrapS, wrapT int) int {
	key := [2]int{wrapS, wrapT}
	if idx, ok := b.samplerCache[key]; ok {
		return idx
	}
	idx := len(b.samplers)
	b.samplers = append(b.samplers, map[string]any{
		"magFilter": int(FilterLinear),
		"minFilter": int(FilterLinearMipmapLinear),
		"wrapS":     wrapS,
		"wrapT":     wrapT,
	})
	b.samplerCache[key] = idx
	return idx
}

func (b *usdGLTFBuilder) addRawImage(data []byte, mime, cacheKey string) (int, error) {
	if cacheKey != "" {
		if idx, ok := b.imageCache[cacheKey]; ok {
			return idx, nil
		}
	}
	if err := b.chargeBytes(uint64(len(data))); err != nil {
		return -1, err
	}
	if mime == "image/webp" {
		b.usesTexWebP = true
	}
	bv := b.addBufferView(data, 0)
	idx := len(b.images)
	b.images = append(b.images, map[string]any{
		"bufferView": bv,
		"mimeType":   mime,
	})
	if cacheKey != "" {
		b.imageCache[cacheKey] = idx
	}
	return idx, nil
}

func (b *usdGLTFBuilder) addTexture(imgIdx, wrapS, wrapT int) int {
	sampIdx := b.addSampler(wrapS, wrapT)
	key := [2]int{imgIdx, sampIdx}
	if idx, ok := b.texCache[key]; ok {
		return idx
	}
	idx := len(b.textures)
	tex := map[string]any{"sampler": sampIdx}
	if imgIdx >= 0 && imgIdx < len(b.images) && b.images[imgIdx]["mimeType"] == "image/webp" {
		tex["extensions"] = map[string]any{
			ExtTextureWebP: map[string]any{"source": imgIdx},
		}
	} else {
		tex["source"] = imgIdx
	}
	b.textures = append(b.textures, tex)
	b.texCache[key] = idx
	return idx
}

func detectImageMIME(assetPath string, data []byte) string {
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return "image/png"
	}
	if len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff {
		return "image/jpeg"
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp"
	}
	switch strings.ToLower(pathpkg.Ext(assetPath)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	default:
		return ""
	}
}

func (b *usdGLTFBuilder) loadImageAsset(assetRef string) ([]byte, string, error) {
	raw, err := b.resolver.readAsset(b.fromLayer, assetRef)
	if err != nil {
		return nil, "", err
	}
	mime := detectImageMIME(assetRef, raw)
	if mime == "" {
		return nil, "", fmt.Errorf("unsupported texture image format %q", assetRef)
	}
	// Validate header dimensions bounded against DefaultMaxDecodedBytes.
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, "", fmt.Errorf("invalid texture image %q: %w", assetRef, err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || uint64(cfg.Width)*uint64(cfg.Height)*4 > DefaultMaxDecodedBytes {
		return nil, "", fmt.Errorf("texture image %q dimensions %dx%d exceed limit", assetRef, cfg.Width, cfg.Height)
	}
	return raw, mime, nil
}

// --- UsdPreviewSurface Material Resolution ---

type usdTexInfo struct {
	assetPath string
	channel   string // "rgb", "r", "g", "b", "a"
	wrapS     int
	wrapT     int
	texCoord  int
	scale     [4]float64
	hasScale  bool
	bias      [4]float64
	hasBias   bool
	uvScale   [2]float64
	uvOffset  [2]float64
	uvRotDeg  float64
	hasUVXfm  bool
}

func usdWrapMode(s string) int {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "clamp":
		return int(WrapClampToEdge)
	case "mirror":
		return int(WrapMirroredRepeat)
	default:
		return int(WrapRepeat)
	}
}

func (b *usdGLTFBuilder) resolveConnectedShader(connPath string) (*usdPrim, string) {
	connPath = strings.TrimSpace(connPath)
	if connPath == "" {
		return nil, ""
	}
	var primPath, propName string
	if dot := strings.IndexByte(connPath, '.'); dot >= 0 {
		primPath = connPath[:dot]
		propName = connPath[dot+1:]
	} else {
		primPath = connPath
	}
	return b.layer.findPrim(primPath), propName
}

func (b *usdGLTFBuilder) resolveUVTexture(connPath string) (*usdTexInfo, error) {
	return b.resolveUVTextureVisited(connPath, map[string]bool{}, 0)
}

func (b *usdGLTFBuilder) resolveUVTextureVisited(connPath string, visited map[string]bool, depth int) (*usdTexInfo, error) {
	if depth > maxUSDConnDepth {
		return nil, fmt.Errorf("shader connection chain exceeds depth limit %d at %q", maxUSDConnDepth, connPath)
	}
	key := strings.TrimSpace(connPath)
	if key == "" {
		return nil, nil
	}
	if visited[key] {
		return nil, fmt.Errorf("cyclic shader connection detected at %q", key)
	}
	visited[key] = true

	shader, outProp := b.resolveConnectedShader(key)
	if shader == nil {
		return nil, nil
	}
	// Follow passthrough connections (e.g. Material interface input -> Shader)
	if shader.typeName != "Shader" {
		if p, ok := shader.props[outProp]; ok && len(p.connections) > 0 {
			return b.resolveUVTextureVisited(p.connections[0], visited, depth+1)
		}
		return nil, nil
	}
	idProp := shader.props["info:id"]
	if idProp == nil {
		return nil, nil
	}
	id, _ := idProp.value.asString()
	if id != "UsdUVTexture" {
		return nil, nil
	}
	fileProp := shader.props["inputs:file"]
	if fileProp == nil || !fileProp.hasValue {
		return nil, nil
	}
	assetPath, ok := fileProp.value.asString()
	if !ok || assetPath == "" {
		return nil, nil
	}
	channel := strings.TrimPrefix(outProp, "outputs:")
	if channel == "" {
		channel = "rgb"
	}
	info := &usdTexInfo{
		assetPath: assetPath,
		channel:   channel,
		wrapS:     int(WrapRepeat),
		wrapT:     int(WrapRepeat),
		scale:     [4]float64{1, 1, 1, 1},
		uvScale:   [2]float64{1, 1},
	}
	if p := shader.props["inputs:wrapS"]; p != nil && p.hasValue {
		if s, ok := p.value.asString(); ok {
			info.wrapS = usdWrapMode(s)
		}
	}
	if p := shader.props["inputs:wrapT"]; p != nil && p.hasValue {
		if s, ok := p.value.asString(); ok {
			info.wrapT = usdWrapMode(s)
		}
	}
	if p := shader.props["inputs:scale"]; p != nil && p.hasValue {
		if v, ok := p.value.asVec4(); ok {
			info.scale = v
			info.hasScale = true
		}
	}
	if p := shader.props["inputs:bias"]; p != nil && p.hasValue {
		if v, ok := p.value.asVec4(); ok {
			info.bias = v
			info.hasBias = true
		}
	}
	// Follow inputs:st.connect to optional UsdTransform2d and UsdPrimvarReader_float2.
	if stProp := shader.props["inputs:st"]; stProp != nil && len(stProp.connections) > 0 {
		stConn := stProp.connections[0]
		if xfmPrim, _ := b.resolveConnectedShader(stConn); xfmPrim != nil {
			if xid := xfmPrim.props["info:id"]; xid != nil {
				if xidStr, _ := xid.value.asString(); xidStr == "UsdTransform2d" {
					if sp := xfmPrim.props["inputs:scale"]; sp != nil && sp.hasValue {
						if v, ok := sp.value.asVec2(); ok {
							info.uvScale = v
							info.hasUVXfm = true
						}
					}
					if tp := xfmPrim.props["inputs:translation"]; tp != nil && tp.hasValue {
						if v, ok := tp.value.asVec2(); ok {
							info.uvOffset = v
							info.hasUVXfm = true
						}
					}
					if rp := xfmPrim.props["inputs:rotation"]; rp != nil && rp.hasValue {
						if f, ok := rp.value.asFloat64(); ok {
							info.uvRotDeg = f
							info.hasUVXfm = true
						}
					}
					if inProp := xfmPrim.props["inputs:in"]; inProp != nil && len(inProp.connections) > 0 {
						stConn = inProp.connections[0]
					} else {
						stConn = ""
					}
				}
			}
		}
		if stConn != "" {
			varname, err := b.resolvePrimvarReaderVarname(stConn, map[string]bool{}, 0)
			if err != nil {
				return nil, err
			}
			info.texCoord = usdUVVarnameTexCoord(varname)
		}
	}
	return info, nil
}

func (b *usdGLTFBuilder) resolvePrimvarReaderVarname(connPath string, visited map[string]bool, depth int) (string, error) {
	if depth > maxUSDConnDepth {
		return "", fmt.Errorf("primvar reader connection chain exceeds depth limit %d at %q", maxUSDConnDepth, connPath)
	}
	key := strings.TrimSpace(connPath)
	if key == "" {
		return "", nil
	}
	if visited[key] {
		return "", fmt.Errorf("cyclic shader connection detected at %q", key)
	}
	visited[key] = true

	prim, propName := b.resolveConnectedShader(key)
	if prim == nil {
		return "", nil
	}
	if prim.typeName != "Shader" {
		if p, ok := prim.props[propName]; ok && len(p.connections) > 0 {
			return b.resolvePrimvarReaderVarname(p.connections[0], visited, depth+1)
		}
		return "", nil
	}
	idProp := prim.props["info:id"]
	if idProp == nil {
		return "", nil
	}
	idStr, _ := idProp.value.asString()
	if idStr != "UsdPrimvarReader_float2" {
		return "", nil
	}
	vn := prim.props["inputs:varname"]
	if vn == nil {
		return "", nil
	}
	if vn.hasValue {
		if s, ok := vn.value.asString(); ok {
			return s, nil
		}
	}
	if len(vn.connections) > 0 {
		// Resolve Material-level interface string/token inputs (e.g. inputs:frame:stPrimvarName).
		if pPrim, pProp := b.resolveConnectedShader(vn.connections[0]); pPrim != nil {
			if pp := pPrim.props[pProp]; pp != nil && pp.hasValue {
				if s, ok := pp.value.asString(); ok {
					return s, nil
				}
			}
		}
	}
	return "", nil
}

func usdUVVarnameTexCoord(varname string) int {
	switch strings.TrimPrefix(strings.TrimSpace(varname), "primvars:") {
	case "st1", "UVMap1", "map2":
		return 1
	default:
		return 0
	}
}

func (b *usdGLTFBuilder) buildTexInfoMap(texIdx int, info *usdTexInfo) map[string]any {
	out := map[string]any{"index": texIdx}
	if info != nil && info.texCoord > 0 {
		out["texCoord"] = info.texCoord
	}
	if info != nil && info.hasUVXfm {
		su, sv := info.uvScale[0], info.uvScale[1]
		tu, tv := info.uvOffset[0], info.uvOffset[1]
		// Convert USD bottom-left UsdTransform2d to glTF top-left KHR_texture_transform:
		// v_gltf = 1 - v_usd => ou = tu - sv*sin(theta), ov = 1 - tv - sv*cos(theta).
		theta := info.uvRotDeg * math.Pi / 180.0
		s, c := math.Sincos(theta)
		ou := tu - sv*s
		ov := 1.0 - tv - sv*c
		gltfOff := [2]float32{canonZero32(float32(ou)), canonZero32(float32(ov))}
		gltfScale := [2]float32{canonZero32(float32(su)), canonZero32(float32(sv))}
		rotRad := canonZero32(float32(theta))
		tt := map[string]any{}
		if gltfOff != [2]float32{0, 0} {
			tt["offset"] = gltfOff[:]
		}
		if gltfScale != [2]float32{1, 1} {
			tt["scale"] = gltfScale[:]
		}
		if rotRad != 0 {
			tt["rotation"] = rotRad
		}
		if len(tt) > 0 {
			b.usesTexXform = true
			out["extensions"] = map[string]any{extTextureTransform: tt}
		}
	}
	return out
}

func extractImageChannel(img image.Image, ch string) ([]uint8, int, int) {
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	out := make([]uint8, w*h)
	for y := range h {
		for x := range w {
			c := color.NRGBAModel.Convert(img.At(bounds.Min.X+x, bounds.Min.Y+y)).(color.NRGBA)
			var val uint8
			switch ch {
			case "r", "x":
				val = c.R
			case "g", "y":
				val = c.G
			case "b", "z":
				val = c.B
			case "a", "w":
				val = c.A
			default:
				val = color.GrayModel.Convert(c).(color.Gray).Y
			}
			out[y*w+x] = val
		}
	}
	return out, w, h
}

func (b *usdGLTFBuilder) packMetallicRoughnessTexture(metalTex, roughTex *usdTexInfo, metalFactor, roughFactor float32) (int, *usdTexInfo, error) {
	// Fast path: both point to the same image with glTF-native channels (G=roughness, B=metallic).
	if metalTex != nil && roughTex != nil && metalTex.assetPath == roughTex.assetPath &&
		metalTex.channel == "b" && roughTex.channel == "g" {
		raw, mime, err := b.loadImageAsset(metalTex.assetPath)
		if err != nil {
			return -1, nil, err
		}
		imgIdx, err := b.addRawImage(raw, mime, "raw:"+metalTex.assetPath)
		if err != nil {
			return -1, nil, err
		}
		return b.addTexture(imgIdx, metalTex.wrapS, metalTex.wrapT), metalTex, nil
	}
	// Fast path: single texture already in the glTF channel AND the unconnected scalar factor is 0
	// (otherwise the other channel's texel data would corrupt the scalar roughness/metallic factor).
	if metalTex != nil && roughTex == nil && metalTex.channel == "b" && roughFactor == 0 {
		raw, mime, err := b.loadImageAsset(metalTex.assetPath)
		if err != nil {
			return -1, nil, err
		}
		imgIdx, err := b.addRawImage(raw, mime, "raw:"+metalTex.assetPath)
		if err != nil {
			return -1, nil, err
		}
		return b.addTexture(imgIdx, metalTex.wrapS, metalTex.wrapT), metalTex, nil
	}
	if roughTex != nil && metalTex == nil && roughTex.channel == "g" && metalFactor == 0 {
		raw, mime, err := b.loadImageAsset(roughTex.assetPath)
		if err != nil {
			return -1, nil, err
		}
		imgIdx, err := b.addRawImage(raw, mime, "raw:"+roughTex.assetPath)
		if err != nil {
			return -1, nil, err
		}
		return b.addTexture(imgIdx, roughTex.wrapS, roughTex.wrapT), roughTex, nil
	}

	active := roughTex
	if active == nil {
		active = metalTex
	}
	var mKey, rKey string
	if metalTex != nil {
		mKey = metalTex.assetPath + "#" + metalTex.channel
	}
	if roughTex != nil {
		rKey = roughTex.assetPath + "#" + roughTex.channel
	}
	cacheKey := "mr:" + mKey + "|" + rKey
	if imgIdx, ok := b.imageCache[cacheKey]; ok {
		return b.addTexture(imgIdx, active.wrapS, active.wrapT), active, nil
	}

	var roughCh, metalCh []uint8
	var w, h int
	if roughTex != nil {
		raw, _, err := b.loadImageAsset(roughTex.assetPath)
		if err != nil {
			return -1, nil, err
		}
		img, err := decodeBoundedMTLImage(raw, "")
		if err != nil {
			return -1, nil, fmt.Errorf("decode roughness texture %q: %w", roughTex.assetPath, err)
		}
		roughCh, w, h = extractImageChannel(img, roughTex.channel)
	}
	if metalTex != nil {
		raw, _, err := b.loadImageAsset(metalTex.assetPath)
		if err != nil {
			return -1, nil, err
		}
		img, err := decodeBoundedMTLImage(raw, "")
		if err != nil {
			return -1, nil, fmt.Errorf("decode metallic texture %q: %w", metalTex.assetPath, err)
		}
		mc, mw, mh := extractImageChannel(img, metalTex.channel)
		if w == 0 {
			w, h = mw, mh
			metalCh = mc
		} else if mw == w && mh == h {
			metalCh = mc
		} else {
			// Resample metallic channel with nearest-neighbor to match roughness size.
			metalCh = make([]uint8, w*h)
			for y := range h {
				sy := y * mh / h
				for x := range w {
					sx := x * mw / w
					metalCh[y*w+x] = mc[sy*mw+sx]
				}
			}
		}
	}
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range w * h {
		g := uint8(255)
		if roughCh != nil {
			g = roughCh[i]
		}
		bl := uint8(255)
		if metalCh != nil {
			bl = metalCh[i]
		}
		out.Pix[i*4+0] = 255
		out.Pix[i*4+1] = g
		out.Pix[i*4+2] = bl
		out.Pix[i*4+3] = 255
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return -1, nil, fmt.Errorf("encode packed metallic-roughness PNG: %w", err)
	}
	imgIdx, err := b.addRawImage(buf.Bytes(), "image/png", cacheKey)
	if err != nil {
		return -1, nil, err
	}
	return b.addTexture(imgIdx, active.wrapS, active.wrapT), active, nil
}

func (b *usdGLTFBuilder) packBaseColorOpacityTexture(diffTex, opTex *usdTexInfo) (int, *usdTexInfo, error) {
	if opTex == nil {
		raw, mime, err := b.loadImageAsset(diffTex.assetPath)
		if err != nil {
			return -1, nil, err
		}
		imgIdx, err := b.addRawImage(raw, mime, "raw:"+diffTex.assetPath)
		if err != nil {
			return -1, nil, err
		}
		return b.addTexture(imgIdx, diffTex.wrapS, diffTex.wrapT), diffTex, nil
	}
	// Fast path: opacity uses alpha channel of the exact same diffuse image.
	if diffTex != nil && diffTex.assetPath == opTex.assetPath && opTex.channel == "a" {
		raw, mime, err := b.loadImageAsset(diffTex.assetPath)
		if err != nil {
			return -1, nil, err
		}
		imgIdx, err := b.addRawImage(raw, mime, "raw:"+diffTex.assetPath)
		if err != nil {
			return -1, nil, err
		}
		return b.addTexture(imgIdx, diffTex.wrapS, diffTex.wrapT), diffTex, nil
	}

	active := diffTex
	if active == nil {
		active = opTex
	}
	cacheKey := fmt.Sprintf("bcop:%v:%v", diffTex, opTex)
	if imgIdx, ok := b.imageCache[cacheKey]; ok {
		return b.addTexture(imgIdx, active.wrapS, active.wrapT), active, nil
	}

	opRaw, _, err := b.loadImageAsset(opTex.assetPath)
	if err != nil {
		return -1, nil, err
	}
	opImg, err := decodeBoundedMTLImage(opRaw, "")
	if err != nil {
		return -1, nil, fmt.Errorf("decode opacity texture %q: %w", opTex.assetPath, err)
	}
	opCh, ow, oh := extractImageChannel(opImg, opTex.channel)

	var diffImg image.Image
	w, h := ow, oh
	if diffTex != nil {
		dRaw, _, err := b.loadImageAsset(diffTex.assetPath)
		if err != nil {
			return -1, nil, err
		}
		diffImg, err = decodeBoundedMTLImage(dRaw, "")
		if err != nil {
			return -1, nil, fmt.Errorf("decode diffuse texture %q: %w", diffTex.assetPath, err)
		}
		w, h = diffImg.Bounds().Dx(), diffImg.Bounds().Dy()
	}

	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		oy := y * oh / h
		for x := range w {
			ox := x * ow / w
			a := opCh[oy*ow+ox]
			if diffImg == nil {
				out.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: a})
			} else {
				db := diffImg.Bounds()
				c := color.NRGBAModel.Convert(diffImg.At(db.Min.X+x, db.Min.Y+y)).(color.NRGBA)
				out.SetNRGBA(x, y, color.NRGBA{R: c.R, G: c.G, B: c.B, A: a})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return -1, nil, fmt.Errorf("encode baseColor+opacity PNG: %w", err)
	}
	imgIdx, err := b.addRawImage(buf.Bytes(), "image/png", cacheKey)
	if err != nil {
		return -1, nil, err
	}
	return b.addTexture(imgIdx, active.wrapS, active.wrapT), active, nil
}

func (b *usdGLTFBuilder) buildMaterial(matPath string, doubleSided bool) (int, error) {
	cacheKey := matPath
	if doubleSided {
		cacheKey += "|ds"
	}
	if idx, ok := b.matCache[cacheKey]; ok {
		return idx, nil
	}
	matPrim := b.layer.findPrim(matPath)
	if matPrim == nil {
		return -1, nil
	}

	// Find UsdPreviewSurface shader via outputs:surface.connect or direct child Shader.
	var surface *usdPrim
	if sp := matPrim.props["outputs:surface"]; sp != nil && len(sp.connections) > 0 {
		surface, _ = b.resolveConnectedShader(sp.connections[0])
	}
	if surface == nil {
		for _, c := range matPrim.children {
			if c.typeName == "Shader" {
				if id := c.props["info:id"]; id != nil {
					if s, _ := id.value.asString(); s == "UsdPreviewSurface" {
						surface = c
						break
					}
				}
			}
		}
	}
	if surface == nil {
		return -1, nil
	}

	// UsdPreviewSurface defaults.
	diffuse := [3]float32{0.18, 0.18, 0.18}
	opacity := float32(1.0)
	opacityThreshold := float32(0.0)
	metallic := float32(0.0)
	roughness := float32(0.5)
	emissive := [3]float32{0, 0, 0}
	clearcoat := float32(0.0)
	clearcoatRoughness := float32(0.01)
	ior := float32(1.5)
	hasClearcoat := false
	hasIOR := false

	var diffTex, opTex, metalTex, roughTex, normTex, occTex, emTex *usdTexInfo

	readScalar := func(propName string) (float32, bool, *usdTexInfo, error) {
		p := surface.props[propName]
		if p == nil {
			return 0, false, nil, nil
		}
		if len(p.connections) > 0 {
			ti, err := b.resolveUVTexture(p.connections[0])
			if err != nil {
				return 0, false, nil, err
			}
			if ti != nil {
				return 0, false, ti, nil
			}
		}
		if p.hasValue {
			if f, ok := p.value.asFloat64(); ok && !math.IsNaN(f) && !math.IsInf(f, 0) && finite32(float32(f)) {
				return float32(f), true, nil, nil
			}
		}
		return 0, false, nil, nil
	}
	readColor := func(propName string) ([3]float32, bool, *usdTexInfo, error) {
		p := surface.props[propName]
		if p == nil {
			return [3]float32{}, false, nil, nil
		}
		if len(p.connections) > 0 {
			ti, err := b.resolveUVTexture(p.connections[0])
			if err != nil {
				return [3]float32{}, false, nil, err
			}
			if ti != nil {
				return [3]float32{}, false, ti, nil
			}
		}
		if p.hasValue {
			if v, ok := p.value.asVec3(); ok {
				if !math.IsNaN(v[0]) && !math.IsNaN(v[1]) && !math.IsNaN(v[2]) &&
					!math.IsInf(v[0], 0) && !math.IsInf(v[1], 0) && !math.IsInf(v[2], 0) &&
					finite32(float32(v[0])) && finite32(float32(v[1])) && finite32(float32(v[2])) {
					return [3]float32{float32(v[0]), float32(v[1]), float32(v[2])}, true, nil, nil
				}
			}
		}
		return [3]float32{}, false, nil, nil
	}

	if c, ok, ti, err := readColor("inputs:diffuseColor"); err != nil {
		return -1, fmt.Errorf("material %q diffuseColor: %w", matPrim.name, err)
	} else if ti != nil {
		diffTex = ti
		diffuse = [3]float32{1, 1, 1}
		if ti.hasScale {
			diffuse = [3]float32{clamp01(float32(ti.scale[0])), clamp01(float32(ti.scale[1])), clamp01(float32(ti.scale[2]))}
		}
	} else if ok {
		diffuse = [3]float32{clamp01(c[0]), clamp01(c[1]), clamp01(c[2])}
	}

	if v, ok, ti, err := readScalar("inputs:opacity"); err != nil {
		return -1, fmt.Errorf("material %q opacity: %w", matPrim.name, err)
	} else if ti != nil {
		opTex = ti
		opacity = 1.0
		if ti.hasScale {
			chIdx := channelIndex(ti.channel)
			opacity = clamp01(float32(ti.scale[chIdx]))
		}
	} else if ok {
		opacity = clamp01(v)
	}

	if v, ok, _, err := readScalar("inputs:opacityThreshold"); err != nil {
		return -1, fmt.Errorf("material %q opacityThreshold: %w", matPrim.name, err)
	} else if ok {
		opacityThreshold = clamp01(v)
	}

	if v, ok, ti, err := readScalar("inputs:metallic"); err != nil {
		return -1, fmt.Errorf("material %q metallic: %w", matPrim.name, err)
	} else if ti != nil {
		metalTex = ti
		metallic = 1.0
		if ti.hasScale {
			metallic = clamp01(float32(ti.scale[channelIndex(ti.channel)]))
		}
	} else if ok {
		metallic = clamp01(v)
	}

	if v, ok, ti, err := readScalar("inputs:roughness"); err != nil {
		return -1, fmt.Errorf("material %q roughness: %w", matPrim.name, err)
	} else if ti != nil {
		roughTex = ti
		roughness = 1.0
		if ti.hasScale {
			roughness = clamp01(float32(ti.scale[channelIndex(ti.channel)]))
		}
	} else if ok {
		roughness = clamp01(v)
	}

	if _, _, ti, err := readColor("inputs:normal"); err != nil {
		return -1, fmt.Errorf("material %q normal: %w", matPrim.name, err)
	} else if ti != nil {
		normTex = ti
	}
	if _, _, ti, err := readScalar("inputs:occlusion"); err != nil {
		return -1, fmt.Errorf("material %q occlusion: %w", matPrim.name, err)
	} else if ti != nil {
		occTex = ti
	}
	if c, ok, ti, err := readColor("inputs:emissiveColor"); err != nil {
		return -1, fmt.Errorf("material %q emissiveColor: %w", matPrim.name, err)
	} else if ti != nil {
		emTex = ti
		emissive = [3]float32{1, 1, 1}
		if ti.hasScale {
			emissive = [3]float32{max(float32(ti.scale[0]), 0), max(float32(ti.scale[1]), 0), max(float32(ti.scale[2]), 0)}
		}
	} else if ok {
		emissive = [3]float32{max(c[0], 0), max(c[1], 0), max(c[2], 0)}
	}

	if v, ok, _, err := readScalar("inputs:clearcoat"); err != nil {
		return -1, fmt.Errorf("material %q clearcoat: %w", matPrim.name, err)
	} else if ok && v > 0 {
		clearcoat = clamp01(v)
		hasClearcoat = true
	}
	if v, ok, _, err := readScalar("inputs:clearcoatRoughness"); err != nil {
		return -1, fmt.Errorf("material %q clearcoatRoughness: %w", matPrim.name, err)
	} else if ok {
		clearcoatRoughness = clamp01(v)
	}
	if v, ok, _, err := readScalar("inputs:ior"); err != nil {
		return -1, fmt.Errorf("material %q ior: %w", matPrim.name, err)
	} else if ok && v >= 1.0 && math.Abs(float64(v-1.5)) > 1e-4 {
		ior = v
		hasIOR = true
	}

	pbr := map[string]any{
		"baseColorFactor": []float32{diffuse[0], diffuse[1], diffuse[2], opacity},
		"metallicFactor":  metallic,
		"roughnessFactor": roughness,
	}

	if diffTex != nil || opTex != nil {
		texIdx, active, err := b.packBaseColorOpacityTexture(diffTex, opTex)
		if err != nil {
			return -1, fmt.Errorf("material %q baseColor/opacity texture: %w", matPrim.name, err)
		}
		pbr["baseColorTexture"] = b.buildTexInfoMap(texIdx, active)
	}

	if metalTex != nil || roughTex != nil {
		texIdx, active, err := b.packMetallicRoughnessTexture(metalTex, roughTex, metallic, roughness)
		if err != nil {
			return -1, fmt.Errorf("material %q metallic/roughness texture: %w", matPrim.name, err)
		}
		pbr["metallicRoughnessTexture"] = b.buildTexInfoMap(texIdx, active)
	}

	gm := map[string]any{
		"name":                 matPrim.name,
		"pbrMetallicRoughness": pbr,
	}

	if normTex != nil {
		raw, mime, err := b.loadImageAsset(normTex.assetPath)
		if err != nil {
			return -1, fmt.Errorf("material %q normal texture: %w", matPrim.name, err)
		}
		imgIdx, err := b.addRawImage(raw, mime, "raw:"+normTex.assetPath)
		if err != nil {
			return -1, err
		}
		texIdx := b.addTexture(imgIdx, normTex.wrapS, normTex.wrapT)
		nInfo := b.buildTexInfoMap(texIdx, normTex)
		// UsdPreviewSurface normal maps use scale=(2*s, 2*s, 2, 1), bias=(-s, -s, -1, 0).
		if normTex.hasScale && (normTex.hasBias || math.Abs(normTex.scale[2]-2.0) < 1e-3) &&
			normTex.scale[0] > 0 && math.Abs(normTex.scale[0]-2.0) > 1e-3 {
			nInfo["scale"] = float32(normTex.scale[0] * 0.5)
		}
		gm["normalTexture"] = nInfo
	}

	if occTex != nil {
		raw, mime, err := b.loadImageAsset(occTex.assetPath)
		if err != nil {
			return -1, fmt.Errorf("material %q occlusion texture: %w", matPrim.name, err)
		}
		imgIdx, err := b.addRawImage(raw, mime, "raw:"+occTex.assetPath)
		if err != nil {
			return -1, err
		}
		texIdx := b.addTexture(imgIdx, occTex.wrapS, occTex.wrapT)
		oInfo := b.buildTexInfoMap(texIdx, occTex)
		if occTex.hasScale {
			st := clamp01(float32(occTex.scale[channelIndex(occTex.channel)]))
			if math.Abs(float64(st-1.0)) > 1e-4 {
				oInfo["strength"] = st
			}
		}
		gm["occlusionTexture"] = oInfo
	}

	exts := map[string]any{}
	if emTex != nil {
		raw, mime, err := b.loadImageAsset(emTex.assetPath)
		if err != nil {
			return -1, fmt.Errorf("material %q emissive texture: %w", matPrim.name, err)
		}
		imgIdx, err := b.addRawImage(raw, mime, "raw:"+emTex.assetPath)
		if err != nil {
			return -1, err
		}
		texIdx := b.addTexture(imgIdx, emTex.wrapS, emTex.wrapT)
		gm["emissiveTexture"] = b.buildTexInfoMap(texIdx, emTex)
	}
	if emissive != [3]float32{0, 0, 0} || emTex != nil {
		maxC := max(emissive[0], max(emissive[1], emissive[2]))
		if maxC > 1.0 {
			gm["emissiveFactor"] = []float32{emissive[0] / maxC, emissive[1] / maxC, emissive[2] / maxC}
			exts["KHR_materials_emissive_strength"] = map[string]any{"emissiveStrength": maxC}
			b.usesEmissiveS = true
		} else {
			gm["emissiveFactor"] = []float32{emissive[0], emissive[1], emissive[2]}
		}
	}

	if opacityThreshold > 0 {
		gm["alphaMode"] = "MASK"
		gm["alphaCutoff"] = opacityThreshold
	} else if opacity < 1.0 || opTex != nil {
		gm["alphaMode"] = "BLEND"
	}
	if doubleSided {
		gm["doubleSided"] = true
	}

	if hasClearcoat {
		exts[extMaterialsClearcoat] = map[string]any{
			"clearcoatFactor":          clearcoat,
			"clearcoatRoughnessFactor": clearcoatRoughness,
		}
		b.usesClearcoat = true
	}
	if hasIOR {
		exts["KHR_materials_ior"] = map[string]any{"ior": ior}
		b.usesIOR = true
	}
	if len(exts) > 0 {
		gm["extensions"] = exts
	}

	idx := len(b.materials)
	b.materials = append(b.materials, gm)
	b.matCache[cacheKey] = idx
	return idx, nil
}

func channelIndex(ch string) int {
	switch ch {
	case "r", "x":
		return 0
	case "g", "y":
		return 1
	case "b", "z":
		return 2
	case "a", "w":
		return 3
	default:
		return 0
	}
}

// --- Mesh Conversion ---

type usdAttrAccessor struct {
	interp  string
	indices []int64
}

func resolveUSDAttrIndex(interp string, idxOverride []int64, vertIdx, faceIdx, fvIdx, arrLen int) int {
	if arrLen == 0 {
		return -1
	}
	var raw int
	switch interp {
	case "constant":
		raw = 0
	case "uniform":
		raw = faceIdx
	case "faceVarying":
		raw = fvIdx
	case "vertex", "varying", "":
		raw = vertIdx
	default:
		raw = vertIdx
	}
	if len(idxOverride) > 0 {
		if raw < 0 || raw >= len(idxOverride) {
			return -1
		}
		v := idxOverride[raw]
		if v < 0 || v >= int64(arrLen) {
			return -1
		}
		return int(v)
	}
	if raw < 0 || raw >= arrLen {
		return -1
	}
	return raw
}

func findUSDUVProp(p *usdPrim, setIndex int) (*usdProp, *usdProp) {
	var names []string
	if setIndex == 0 {
		names = []string{"primvars:st", "primvars:st0", "primvars:UVMap", "primvars:map1", "primvars:texCoord", "st"}
	} else {
		names = []string{"primvars:st1", "primvars:UVMap1", "primvars:map2"}
	}
	for _, name := range names {
		if prop, ok := p.props[name]; ok && prop.hasValue && len(prop.value.vec2s) > 0 {
			idxProp := p.props[name+":indices"]
			return prop, idxProp
		}
	}
	return nil, nil
}

func (b *usdGLTFBuilder) buildMesh(p *usdPrim, inheritedMatPath string) (int, error) {
	ptsProp := p.props["points"]
	fvcProp := p.props["faceVertexCounts"]
	fviProp := p.props["faceVertexIndices"]
	if ptsProp == nil || !ptsProp.hasValue || len(ptsProp.value.vec3s) == 0 ||
		fvcProp == nil || !fvcProp.hasValue || len(fvcProp.value.ints) == 0 ||
		fviProp == nil || !fviProp.hasValue || len(fviProp.value.ints) == 0 {
		return -1, nil
	}

	rawPts := ptsProp.value.vec3s
	if len(rawPts) > maxUSDVertices {
		return -1, fmt.Errorf("mesh %q points count %d exceeds limit %d", p.path, len(rawPts), maxUSDVertices)
	}
	pts := make([][3]float32, len(rawPts))
	for i, pt := range rawPts {
		cp, err := b.cs.convertPoint(pt)
		if err != nil {
			return -1, fmt.Errorf("mesh %q point %d: %w", p.path, i, err)
		}
		pts[i] = cp
	}

	// Normals (normals or primvars:normals)
	var rawNormals [][3]float64
	var normInterp string
	var normIndices []int64
	if np := p.props["normals"]; np != nil && np.hasValue && len(np.value.vec3s) > 0 {
		rawNormals = np.value.vec3s
		normInterp = np.interpolation()
		if normInterp == "" {
			if len(rawNormals) == len(fviProp.value.ints) && len(rawNormals) != len(pts) {
				normInterp = "faceVarying"
			} else if len(rawNormals) == len(fvcProp.value.ints) && len(rawNormals) != len(pts) {
				normInterp = "uniform"
			} else {
				normInterp = "vertex"
			}
		}
	} else if np := p.props["primvars:normals"]; np != nil && np.hasValue && len(np.value.vec3s) > 0 {
		rawNormals = np.value.vec3s
		normInterp = np.interpolation()
		if ip := p.props["primvars:normals:indices"]; ip != nil && ip.hasValue {
			normIndices = ip.value.ints
		}
		if normInterp == "" {
			if len(normIndices) == len(fviProp.value.ints) || (len(rawNormals) == len(fviProp.value.ints) && len(rawNormals) != len(pts)) {
				normInterp = "faceVarying"
			} else if len(rawNormals) == len(fvcProp.value.ints) && len(rawNormals) != len(pts) {
				normInterp = "uniform"
			} else {
				normInterp = "vertex"
			}
		}
	}
	var convNormals [][3]float32
	if len(rawNormals) > 0 {
		convNormals = make([][3]float32, len(rawNormals))
		for i, n := range rawNormals {
			cn, err := b.cs.convertNormal(n)
			if err != nil {
				return -1, fmt.Errorf("mesh %q normal %d: %w", p.path, i, err)
			}
			convNormals[i] = cn
		}
	}

	// UVs (primvars:st / st -> TEXCOORD_0, primvars:st1 -> TEXCOORD_1)
	var uv0 [][2]float32
	var uv0Interp string
	var uv0Indices []int64
	if up, uip := findUSDUVProp(p, 0); up != nil {
		uv0 = make([][2]float32, len(up.value.vec2s))
		for i, uv := range up.value.vec2s {
			u32, v32 := float32(uv[0]), float32(1.0-uv[1])
			if math.IsNaN(uv[0]) || math.IsNaN(uv[1]) || math.IsInf(uv[0], 0) || math.IsInf(uv[1], 0) || !finite32(u32) || !finite32(v32) {
				return -1, fmt.Errorf("mesh %q UV %d is not finite", p.path, i)
			}
			// Flip V from USD bottom-left to glTF top-left.
			uv0[i] = [2]float32{canonZero32(u32), canonZero32(v32)}
		}
		uv0Interp = up.interpolation()
		if uip != nil && uip.hasValue {
			uv0Indices = uip.value.ints
		}
		if uv0Interp == "" {
			if len(uv0Indices) == len(fviProp.value.ints) || (len(uv0) == len(fviProp.value.ints) && len(uv0) != len(pts)) {
				uv0Interp = "faceVarying"
			} else if len(uv0) == len(fvcProp.value.ints) && len(uv0) != len(pts) {
				uv0Interp = "uniform"
			} else {
				uv0Interp = "vertex"
			}
		}
	}

	var uv1 [][2]float32
	var uv1Interp string
	var uv1Indices []int64
	if len(uv0) > 0 {
		if up, uip := findUSDUVProp(p, 1); up != nil {
			uv1 = make([][2]float32, len(up.value.vec2s))
			for i, uv := range up.value.vec2s {
				u32, v32 := float32(uv[0]), float32(1.0-uv[1])
				if math.IsNaN(uv[0]) || math.IsNaN(uv[1]) || math.IsInf(uv[0], 0) || math.IsInf(uv[1], 0) || !finite32(u32) || !finite32(v32) {
					return -1, fmt.Errorf("mesh %q UV1 %d is not finite", p.path, i)
				}
				uv1[i] = [2]float32{canonZero32(u32), canonZero32(v32)}
			}
			uv1Interp = up.interpolation()
			if uip != nil && uip.hasValue {
				uv1Indices = uip.value.ints
			}
			if uv1Interp == "" {
				if len(uv1Indices) == len(fviProp.value.ints) || (len(uv1) == len(fviProp.value.ints) && len(uv1) != len(pts)) {
					uv1Interp = "faceVarying"
				} else if len(uv1) == len(fvcProp.value.ints) && len(uv1) != len(pts) {
					uv1Interp = "uniform"
				} else {
					uv1Interp = "vertex"
				}
			}
		}
	}

	// Optional vertex colors (primvars:displayColor)
	var vcolors [][3]float32
	var colInterp string
	var colIndices []int64
	if cp := p.props["primvars:displayColor"]; cp != nil && cp.hasValue && len(cp.value.vec3s) > 0 {
		colInterp = cp.interpolation()
		if ip := p.props["primvars:displayColor:indices"]; ip != nil && ip.hasValue {
			colIndices = ip.value.ints
		}
		// Only emit COLOR_0 when there is per-vertex/faceVarying/uniform data or when no material is bound.
		if colInterp != "constant" || (inheritedMatPath == "" && primMaterialBinding(p) == "") {
			vcolors = make([][3]float32, len(cp.value.vec3s))
			for i, c := range cp.value.vec3s {
				if math.IsNaN(c[0]) || math.IsNaN(c[1]) || math.IsNaN(c[2]) ||
					math.IsInf(c[0], 0) || math.IsInf(c[1], 0) || math.IsInf(c[2], 0) {
					return -1, fmt.Errorf("mesh %q displayColor %d is not finite", p.path, i)
				}
				vcolors[i] = [3]float32{clamp01(float32(c[0])), clamp01(float32(c[1])), clamp01(float32(c[2]))}
			}
		}
	}

	// Orientation (leftHanded flips triangle winding).
	flipWinding := false
	if op := p.props["orientation"]; op != nil && op.hasValue {
		if s, ok := op.value.asString(); ok && s == "leftHanded" {
			flipWinding = true
		}
	}

	doubleSided := false
	if dsp := p.props["doubleSided"]; dsp != nil && dsp.hasValue {
		if ds, ok := dsp.value.asBool(); ok {
			doubleSided = ds
		}
	}

	matPath := primMaterialBinding(p)
	if matPath == "" {
		matPath = inheritedMatPath
	}

	// Check for GeomSubset children with per-face material bindings.
	fvc := fvcProp.value.ints
	fvi := fviProp.value.ints
	numFaces := len(fvc)

	type faceGroup struct {
		matPath string
		faces   []int
	}
	var groups []faceGroup
	assigned := make([]bool, numFaces)
	hasSubsets := false
	for _, child := range p.children {
		if child.typeName != "GeomSubset" || !child.isActive() {
			continue
		}
		if et := child.props["elementType"]; et != nil && et.hasValue {
			if s, ok := et.value.asString(); ok && s != "face" {
				continue
			}
		}
		idxProp := child.props["indices"]
		if idxProp == nil || !idxProp.hasValue || len(idxProp.value.ints) == 0 {
			continue
		}
		subMat := primMaterialBinding(child)
		if subMat == "" {
			subMat = matPath
		}
		var faces []int
		for _, fi := range idxProp.value.ints {
			if fi < 0 || fi >= int64(numFaces) {
				return -1, fmt.Errorf("mesh %q GeomSubset %q face index %d out of range [0, %d)", p.path, child.name, fi, numFaces)
			}
			if !assigned[fi] {
				assigned[fi] = true
				faces = append(faces, int(fi))
			}
		}
		if len(faces) > 0 {
			hasSubsets = true
			groups = append(groups, faceGroup{matPath: subMat, faces: faces})
		}
	}
	if hasSubsets {
		var rest []int
		for fi := range numFaces {
			if !assigned[fi] {
				rest = append(rest, fi)
			}
		}
		if len(rest) > 0 {
			groups = append(groups, faceGroup{matPath: matPath, faces: rest})
		}
	} else {
		all := make([]int, numFaces)
		for fi := range numFaces {
			all[fi] = fi
		}
		groups = []faceGroup{{matPath: matPath, faces: all}}
	}

	// Precompute face start offsets into faceVertexIndices.
	faceStarts := make([]int, numFaces)
	cursor := 0
	for fi, c := range fvc {
		if c < 3 || c > 65536 {
			return -1, fmt.Errorf("mesh %q face %d has invalid vertex count %d", p.path, fi, c)
		}
		if cursor+int(c) > len(fvi) {
			return -1, fmt.Errorf("mesh %q faceVertexIndices truncated at face %d", p.path, fi)
		}
		faceStarts[fi] = cursor
		cursor += int(c)
	}

	type vertKey struct {
		pos  int
		norm int
		uv0  int
		uv1  int
		col  int
	}

	var prims []map[string]any
	for _, grp := range groups {
		matIdx := -1
		if grp.matPath != "" {
			var err error
			matIdx, err = b.buildMaterial(grp.matPath, doubleSided)
			if err != nil {
				return -1, err
			}
		} else if doubleSided {
			// Create a minimal double-sided default material.
			dsKey := "__default_doubleSided__"
			if idx, ok := b.matCache[dsKey]; ok {
				matIdx = idx
			} else {
				matIdx = len(b.materials)
				b.materials = append(b.materials, map[string]any{
					"doubleSided": true,
					"pbrMetallicRoughness": map[string]any{
						"baseColorFactor": []float32{1, 1, 1, 1},
						"metallicFactor":  float32(0),
						"roughnessFactor": float32(0.5),
					},
				})
				b.matCache[dsKey] = matIdx
			}
		}

		needFlatNormals := len(convNormals) == 0
		var outPos [][3]float32
		var outNorm [][3]float32
		var outUV0 [][2]float32
		var outUV1 [][2]float32
		var outCol [][4]float32
		var outIdx []uint32
		vertMap := map[vertKey]uint32{}

		appendVert := func(pos, norm [3]float32, u0, u1 [2]float32, col [4]float32) (uint32, error) {
			b.totalVerts++
			if b.totalVerts > maxUSDVertices {
				return 0, fmt.Errorf("total vertex count exceeds limit %d", maxUSDVertices)
			}
			strideBytes := uint64(24) // pos + norm
			if len(uv0) > 0 {
				strideBytes += 8
			}
			if len(uv1) > 0 {
				strideBytes += 8
			}
			if len(vcolors) > 0 {
				strideBytes += 16
			}
			if err := b.chargeBytes(strideBytes); err != nil {
				return 0, err
			}
			idx := uint32(len(outPos))
			outPos = append(outPos, pos)
			outNorm = append(outNorm, norm)
			if len(uv0) > 0 {
				outUV0 = append(outUV0, u0)
			}
			if len(uv1) > 0 {
				outUV1 = append(outUV1, u1)
			}
			if len(vcolors) > 0 {
				outCol = append(outCol, col)
			}
			return idx, nil
		}

		makeCorner := func(fi, fv int) (vertKey, error) {
			rawVI := fvi[fv]
			if rawVI < 0 || rawVI >= int64(len(pts)) {
				return vertKey{}, fmt.Errorf("mesh %q face %d references out-of-range point %d (of %d)", p.path, fi, rawVI, len(pts))
			}
			vi := int(rawVI)
			ni := -1
			if len(convNormals) > 0 {
				ni = resolveUSDAttrIndex(normInterp, normIndices, vi, fi, fv, len(convNormals))
			}
			u0i := -1
			if len(uv0) > 0 {
				u0i = resolveUSDAttrIndex(uv0Interp, uv0Indices, vi, fi, fv, len(uv0))
			}
			u1i := -1
			if len(uv1) > 0 {
				u1i = resolveUSDAttrIndex(uv1Interp, uv1Indices, vi, fi, fv, len(uv1))
			}
			ci := -1
			if len(vcolors) > 0 {
				ci = resolveUSDAttrIndex(colInterp, colIndices, vi, fi, fv, len(vcolors))
			}
			return vertKey{pos: vi, norm: ni, uv0: u0i, uv1: u1i, col: ci}, nil
		}

		cornerAttrs := func(k vertKey) ([3]float32, [3]float32, [2]float32, [2]float32, [4]float32) {
			pos := pts[k.pos]
			norm := [3]float32{0, 1, 0}
			if k.norm >= 0 {
				norm = convNormals[k.norm]
			}
			var u0, u1 [2]float32
			if k.uv0 >= 0 {
				u0 = uv0[k.uv0]
			}
			if k.uv1 >= 0 {
				u1 = uv1[k.uv1]
			}
			col := [4]float32{1, 1, 1, 1}
			if k.col >= 0 {
				c := vcolors[k.col]
				col = [4]float32{c[0], c[1], c[2], 1}
			}
			return pos, norm, u0, u1, col
		}

		emitTri := func(k0, k1, k2 vertKey) error {
			if flipWinding {
				k1, k2 = k2, k1
			}
			b.totalTris++
			if b.totalTris > maxUSDTriangles {
				return fmt.Errorf("total triangle count exceeds limit %d", maxUSDTriangles)
			}
			if err := b.chargeBytes(12); err != nil {
				return err
			}
			if needFlatNormals {
				p0, _, u00, u10, c0 := cornerAttrs(k0)
				p1, _, u01, u11, c1 := cornerAttrs(k1)
				p2, _, u02, u12, c2 := cornerAttrs(k2)
				fn := faceNormal(p0, p1, p2)
				i0, err := appendVert(p0, fn, u00, u10, c0)
				if err != nil {
					return err
				}
				i1, err := appendVert(p1, fn, u01, u11, c1)
				if err != nil {
					return err
				}
				i2, err := appendVert(p2, fn, u02, u12, c2)
				if err != nil {
					return err
				}
				outIdx = append(outIdx, i0, i1, i2)
				return nil
			}
			for _, k := range [3]vertKey{k0, k1, k2} {
				if idx, ok := vertMap[k]; ok {
					outIdx = append(outIdx, idx)
					continue
				}
				pos, norm, u0, u1, col := cornerAttrs(k)
				idx, err := appendVert(pos, norm, u0, u1, col)
				if err != nil {
					return err
				}
				vertMap[k] = idx
				outIdx = append(outIdx, idx)
			}
			return nil
		}

		var corners []vertKey
		for _, fi := range grp.faces {
			vc := int(fvc[fi])
			start := faceStarts[fi]
			corners = corners[:0]
			for k := range vc {
				ck, err := makeCorner(fi, start+k)
				if err != nil {
					return -1, err
				}
				corners = append(corners, ck)
			}
			if vc == 3 {
				if err := emitTri(corners[0], corners[1], corners[2]); err != nil {
					return -1, err
				}
				continue
			}
			polyPts := make([][3]float64, vc)
			for k, ck := range corners {
				pt := pts[ck.pos]
				polyPts[k] = [3]float64{float64(pt[0]), float64(pt[1]), float64(pt[2])}
			}
			tris := triangulatePolygon(polyPts)
			for _, tri := range tris {
				if err := emitTri(corners[tri[0]], corners[tri[1]], corners[tri[2]]); err != nil {
					return -1, err
				}
			}
		}

		if len(outPos) == 0 || len(outIdx) == 0 {
			continue
		}

		const arrayBuffer, elementArrayBuffer, floatComp, uint32Comp = 34962, 34963, 5126, 5125
		posBytes := make([]byte, 0, len(outPos)*12)
		lo, hi := outPos[0], outPos[0]
		for _, pt := range outPos {
			for k := range 3 {
				lo[k], hi[k] = min(lo[k], pt[k]), max(hi[k], pt[k])
				posBytes = binary.LittleEndian.AppendUint32(posBytes, math.Float32bits(pt[k]))
			}
		}
		posAcc := b.addAccessor(posBytes, len(outPos), "VEC3", floatComp, arrayBuffer)
		b.accessors[posAcc]["min"] = lo[:]
		b.accessors[posAcc]["max"] = hi[:]

		attrs := map[string]any{"POSITION": posAcc}
		nBytes := make([]byte, 0, len(outNorm)*12)
		for _, n := range outNorm {
			for k := range 3 {
				nBytes = binary.LittleEndian.AppendUint32(nBytes, math.Float32bits(n[k]))
			}
		}
		attrs["NORMAL"] = b.addAccessor(nBytes, len(outNorm), "VEC3", floatComp, arrayBuffer)

		if len(outUV0) > 0 {
			uBytes := make([]byte, 0, len(outUV0)*8)
			for _, u := range outUV0 {
				uBytes = binary.LittleEndian.AppendUint32(uBytes, math.Float32bits(u[0]))
				uBytes = binary.LittleEndian.AppendUint32(uBytes, math.Float32bits(u[1]))
			}
			attrs["TEXCOORD_0"] = b.addAccessor(uBytes, len(outUV0), "VEC2", floatComp, arrayBuffer)
		}
		if len(outUV1) > 0 {
			uBytes := make([]byte, 0, len(outUV1)*8)
			for _, u := range outUV1 {
				uBytes = binary.LittleEndian.AppendUint32(uBytes, math.Float32bits(u[0]))
				uBytes = binary.LittleEndian.AppendUint32(uBytes, math.Float32bits(u[1]))
			}
			attrs["TEXCOORD_1"] = b.addAccessor(uBytes, len(outUV1), "VEC2", floatComp, arrayBuffer)
		}
		if len(outCol) > 0 {
			cBytes := make([]byte, 0, len(outCol)*16)
			for _, c := range outCol {
				for k := range 4 {
					cBytes = binary.LittleEndian.AppendUint32(cBytes, math.Float32bits(c[k]))
				}
			}
			attrs["COLOR_0"] = b.addAccessor(cBytes, len(outCol), "VEC4", floatComp, arrayBuffer)
		}

		idxBytes := make([]byte, 0, len(outIdx)*4)
		for _, id := range outIdx {
			idxBytes = binary.LittleEndian.AppendUint32(idxBytes, id)
		}
		idxAcc := b.addAccessor(idxBytes, len(outIdx), "SCALAR", uint32Comp, elementArrayBuffer)

		prim := map[string]any{
			"attributes": attrs,
			"indices":    idxAcc,
			"mode":       int(ModeTriangles),
		}
		if matIdx >= 0 {
			prim["material"] = matIdx
		}
		prims = append(prims, prim)
	}

	if len(prims) == 0 {
		return -1, nil
	}
	meshIdx := len(b.meshes)
	b.meshes = append(b.meshes, map[string]any{
		"name":       p.name,
		"primitives": prims,
	})
	return meshIdx, nil
}

func primMaterialBinding(p *usdPrim) string {
	for _, key := range []string{"material:binding", "material:binding:preview", "material:binding:full"} {
		if prop, ok := p.props[key]; ok {
			if len(prop.targets) > 0 {
				return prop.targets[0]
			}
			if prop.hasValue {
				if s, ok := prop.value.asString(); ok && s != "" {
					return s
				}
				if ss := prop.value.asStrings(); len(ss) > 0 {
					return ss[0]
				}
			}
		}
	}
	return ""
}

// --- Prim Traversal & Animation Extraction ---

func (b *usdGLTFBuilder) shouldSkipPrim(p *usdPrim) bool {
	if !p.isActive() || p.specifier == "class" {
		return true
	}
	switch p.typeName {
	case "Material", "Shader", "GeomSubset", "NodeGraph":
		return true
	}
	if vp := p.props["visibility"]; vp != nil && vp.hasValue {
		if s, ok := vp.value.asString(); ok && s == "invisible" {
			return true
		}
	}
	return false
}

func (b *usdGLTFBuilder) buildPrimNode(p *usdPrim, inheritedMat string, depth int) (int, bool, error) {
	if depth > maxUSDPrimDepth {
		return -1, false, fmt.Errorf("prim hierarchy exceeds depth limit %d", maxUSDPrimDepth)
	}
	if b.shouldSkipPrim(p) {
		return -1, false, nil
	}
	if len(b.nodes) >= maxUSDNodes {
		return -1, false, fmt.Errorf("node count exceeds limit %d", maxUSDNodes)
	}

	matPath := primMaterialBinding(p)
	if matPath == "" {
		matPath = inheritedMat
	}

	ops := primXformOpOrder(p)
	hasAnim := primHasXformTimeSamples(p, ops)

	nodeObj := map[string]any{}
	if p.name != "" {
		nodeObj["name"] = p.name
	}

	// Evaluate default/rest transform.
	if err := b.applyPrimTransform(p, ops, hasAnim, nodeObj); err != nil {
		return -1, false, fmt.Errorf("prim %q transform: %w", p.path, err)
	}

	meshIdx := -1
	if p.typeName == "Mesh" {
		var err error
		meshIdx, err = b.buildMesh(p, matPath)
		if err != nil {
			return -1, false, err
		}
		if meshIdx >= 0 {
			nodeObj["mesh"] = meshIdx
		}
	}

	// Reserve node index before recursing children.
	nodeIdx := len(b.nodes)
	b.nodes = append(b.nodes, nodeObj)

	var childIndices []int
	for _, child := range p.children {
		ci, ok, err := b.buildPrimNode(child, matPath, depth+1)
		if err != nil {
			return -1, false, err
		}
		if ok {
			childIndices = append(childIndices, ci)
		}
	}

	// Prune empty non-mesh, non-animated Scope/Material-holder containers.
	if meshIdx < 0 && len(childIndices) == 0 && !hasAnim {
		// Keep empty Xforms only if they have an explicit non-identity transform?
		// Still drop pure material/scope containers that have no geometry or children.
		if p.typeName == "Scope" || p.typeName == "" || (p.name == "Materials" || p.name == "Looks") {
			b.nodes = b.nodes[:nodeIdx]
			return -1, false, nil
		}
	}

	if len(childIndices) > 0 {
		b.nodes[nodeIdx]["children"] = childIndices
	}

	if hasAnim {
		if err := b.collectPrimAnimations(p, ops, nodeIdx); err != nil {
			return -1, false, fmt.Errorf("prim %q animation: %w", p.path, err)
		}
	}

	return nodeIdx, true, nil
}

func (b *usdGLTFBuilder) applyPrimTransform(p *usdPrim, ops []string, hasAnim bool, nodeObj map[string]any) error {
	if len(ops) == 0 {
		return nil
	}
	if isSimpleTRSOrder(ops) {
		for _, op := range ops {
			prop := p.props[op]
			val, ok := sampleUSDPropAt(prop, 0, false)
			if !ok {
				continue
			}
			switch op {
			case "xformOp:translate":
				v, ok := val.asVec3()
				if !ok {
					continue
				}
				ct, err := b.cs.convertTranslation(v)
				if err != nil {
					return err
				}
				t32 := [3]float32{canonZero32(float32(ct[0])), canonZero32(float32(ct[1])), canonZero32(float32(ct[2]))}
				if t32 != [3]float32{0, 0, 0} {
					nodeObj["translation"] = t32[:]
				}
			case "xformOp:orient":
				q, ok := val.asVec4()
				if !ok {
					continue
				}
				cq, err := b.cs.convertQuat(q)
				if err != nil {
					return err
				}
				q32 := [4]float32{canonZero32(float32(cq[0])), canonZero32(float32(cq[1])), canonZero32(float32(cq[2])), canonZero32(float32(cq[3]))}
				if q32 != [4]float32{0, 0, 0, 1} && q32 != [4]float32{0, 0, 0, -1} {
					nodeObj["rotation"] = q32[:]
				}
			case "xformOp:scale":
				s, ok := val.asVec3()
				if !ok {
					continue
				}
				cs, err := b.cs.convertScale(s)
				if err != nil {
					return err
				}
				s32 := [3]float32{canonZero32(float32(cs[0])), canonZero32(float32(cs[1])), canonZero32(float32(cs[2]))}
				if s32 != [3]float32{1, 1, 1} {
					nodeObj["scale"] = s32[:]
				}
			}
		}
		return nil
	}

	// Compound ops: compose left-to-right in column-vector notation.
	m := mat4f64Identity()
	for _, op := range ops {
		propName := strings.TrimPrefix(op, "!invert!")
		prop := p.props[propName]
		val, ok := sampleUSDPropAt(prop, 0, false)
		if !ok {
			continue
		}
		om, err := evalUSDXformOpMatrix(op, val)
		if err != nil {
			return err
		}
		m = m.mul(om)
	}
	conj, err := b.cs.conjugateMat4(m)
	if err != nil {
		return err
	}
	if isMat4f64Identity(conj) {
		return nil
	}
	// Animated glTF nodes MUST use TRS rather than matrix.
	if t, r, s, ok := decomposeMat4TRS(conj); ok || hasAnim {
		t32 := [3]float32{canonZero32(float32(t[0])), canonZero32(float32(t[1])), canonZero32(float32(t[2]))}
		r32 := [4]float32{canonZero32(float32(r[0])), canonZero32(float32(r[1])), canonZero32(float32(r[2])), canonZero32(float32(r[3]))}
		s32 := [3]float32{canonZero32(float32(s[0])), canonZero32(float32(s[1])), canonZero32(float32(s[2]))}
		if !finite32(t32[0]) || !finite32(t32[1]) || !finite32(t32[2]) ||
			!finite32(r32[0]) || !finite32(r32[1]) || !finite32(r32[2]) || !finite32(r32[3]) ||
			!finite32(s32[0]) || !finite32(s32[1]) || !finite32(s32[2]) {
			return errors.New("decomposed transform overflows float32")
		}
		if t32 != [3]float32{0, 0, 0} {
			nodeObj["translation"] = t32[:]
		}
		if r32 != [4]float32{0, 0, 0, 1} && r32 != [4]float32{0, 0, 0, -1} {
			nodeObj["rotation"] = r32[:]
		}
		if s32 != [3]float32{1, 1, 1} {
			nodeObj["scale"] = s32[:]
		}
		return nil
	}
	m32, err := conj.toMat4()
	if err != nil {
		return err
	}
	nodeObj["matrix"] = m32[:]
	return nil
}

func (b *usdGLTFBuilder) collectPrimAnimations(p *usdPrim, ops []string, nodeIdx int) error {
	if isSimpleTRSOrder(ops) {
		for _, op := range ops {
			prop := p.props[op]
			if prop == nil || len(prop.timeSamples) == 0 {
				continue
			}
			times := make([]float32, len(prop.timeSamples))
			for i, ts := range prop.timeSamples {
				if math.IsNaN(ts.time) || math.IsInf(ts.time, 0) {
					return fmt.Errorf("%s timeSample %d has non-finite time", op, i)
				}
				t32 := float32(ts.time / b.tps)
				if !finite32(t32) {
					return fmt.Errorf("%s timeSample %d time overflows float32", op, i)
				}
				times[i] = t32
			}
			switch op {
			case "xformOp:translate":
				vals := make([]float32, 0, len(prop.timeSamples)*3)
				for _, ts := range prop.timeSamples {
					v, ok := ts.value.asVec3()
					if !ok {
						return fmt.Errorf("%s timeSample has non-vec3 value", op)
					}
					ct, err := b.cs.convertTranslation(v)
					if err != nil {
						return err
					}
					vals = append(vals, canonZero32(float32(ct[0])), canonZero32(float32(ct[1])), canonZero32(float32(ct[2])))
				}
				b.animTracks = append(b.animTracks, usdAnimTrack{
					nodeIdx: nodeIdx, path: "translation", times: times, values: vals, stride: 3,
				})
			case "xformOp:orient":
				vals := make([]float32, 0, len(prop.timeSamples)*4)
				var prev [4]float64
				for i, ts := range prop.timeSamples {
					q, ok := ts.value.asVec4()
					if !ok {
						return fmt.Errorf("%s timeSample has non-quat value", op)
					}
					cq, err := b.cs.convertQuat(q)
					if err != nil {
						return err
					}
					if i > 0 && prev[0]*cq[0]+prev[1]*cq[1]+prev[2]*cq[2]+prev[3]*cq[3] < 0 {
						cq = [4]float64{-cq[0], -cq[1], -cq[2], -cq[3]}
					}
					prev = cq
					vals = append(vals, canonZero32(float32(cq[0])), canonZero32(float32(cq[1])), canonZero32(float32(cq[2])), canonZero32(float32(cq[3])))
				}
				b.animTracks = append(b.animTracks, usdAnimTrack{
					nodeIdx: nodeIdx, path: "rotation", times: times, values: vals, stride: 4,
				})
			case "xformOp:scale":
				vals := make([]float32, 0, len(prop.timeSamples)*3)
				for _, ts := range prop.timeSamples {
					s, ok := ts.value.asVec3()
					if !ok {
						return fmt.Errorf("%s timeSample has non-vec3 value", op)
					}
					cs, err := b.cs.convertScale(s)
					if err != nil {
						return err
					}
					vals = append(vals, canonZero32(float32(cs[0])), canonZero32(float32(cs[1])), canonZero32(float32(cs[2])))
				}
				b.animTracks = append(b.animTracks, usdAnimTrack{
					nodeIdx: nodeIdx, path: "scale", times: times, values: vals, stride: 3,
				})
			}
		}
		return nil
	}

	// Compound / Euler / matrix timeSamples: sample union of all keyframe times.
	timeSet := map[float64]struct{}{}
	for _, op := range ops {
		prop := p.props[strings.TrimPrefix(op, "!invert!")]
		if prop == nil {
			continue
		}
		for _, ts := range prop.timeSamples {
			if math.IsNaN(ts.time) || math.IsInf(ts.time, 0) {
				return fmt.Errorf("%s has non-finite timeSample time", op)
			}
			timeSet[ts.time] = struct{}{}
		}
	}
	if len(timeSet) == 0 {
		return nil
	}
	keyTimes := make([]float64, 0, len(timeSet))
	for tc := range timeSet {
		keyTimes = append(keyTimes, tc)
	}
	sort.Float64s(keyTimes)

	times := make([]float32, len(keyTimes))
	tVals := make([]float32, 0, len(keyTimes)*3)
	rVals := make([]float32, 0, len(keyTimes)*4)
	sVals := make([]float32, 0, len(keyTimes)*3)
	var prevQ [4]float64
	for i, tc := range keyTimes {
		t32 := float32(tc / b.tps)
		if !finite32(t32) {
			return fmt.Errorf("compound animation timeSample %d overflows float32", i)
		}
		times[i] = t32
		m := mat4f64Identity()
		for _, op := range ops {
			prop := p.props[strings.TrimPrefix(op, "!invert!")]
			val, ok := sampleUSDPropAt(prop, tc, true)
			if !ok {
				continue
			}
			om, err := evalUSDXformOpMatrix(op, val)
			if err != nil {
				return err
			}
			m = m.mul(om)
		}
		conj, err := b.cs.conjugateMat4(m)
		if err != nil {
			return err
		}
		t, r, s, _ := decomposeMat4TRS(conj)
		if i > 0 && prevQ[0]*r[0]+prevQ[1]*r[1]+prevQ[2]*r[2]+prevQ[3]*r[3] < 0 {
			r = [4]float64{-r[0], -r[1], -r[2], -r[3]}
		}
		prevQ = r
		tx, ty, tz := canonZero32(float32(t[0])), canonZero32(float32(t[1])), canonZero32(float32(t[2]))
		rx, ry, rz, rw := canonZero32(float32(r[0])), canonZero32(float32(r[1])), canonZero32(float32(r[2])), canonZero32(float32(r[3]))
		sx, sy, sz := canonZero32(float32(s[0])), canonZero32(float32(s[1])), canonZero32(float32(s[2]))
		if !finite32(tx) || !finite32(ty) || !finite32(tz) ||
			!finite32(rx) || !finite32(ry) || !finite32(rz) || !finite32(rw) ||
			!finite32(sx) || !finite32(sy) || !finite32(sz) {
			return fmt.Errorf("compound animation sample %d overflows float32", i)
		}
		tVals = append(tVals, tx, ty, tz)
		rVals = append(rVals, rx, ry, rz, rw)
		sVals = append(sVals, sx, sy, sz)
	}
	b.animTracks = append(b.animTracks,
		usdAnimTrack{nodeIdx: nodeIdx, path: "translation", times: times, values: tVals, stride: 3},
		usdAnimTrack{nodeIdx: nodeIdx, path: "rotation", times: times, values: rVals, stride: 4},
		usdAnimTrack{nodeIdx: nodeIdx, path: "scale", times: times, values: sVals, stride: 3},
	)
	return nil
}

func (b *usdGLTFBuilder) encodeAnimations() []map[string]any {
	if len(b.animTracks) == 0 {
		return nil
	}
	// Shift negative timeCodes so all glTF timestamps are >= 0.
	minT := float32(0)
	for _, tr := range b.animTracks {
		if len(tr.times) > 0 && tr.times[0] < minT {
			minT = tr.times[0]
		}
	}
	const floatComp = 5126
	var channels []map[string]any
	var samplers []map[string]any
	for _, tr := range b.animTracks {
		if len(tr.times) == 0 {
			continue
		}
		// Deduplicate/ensure strictly increasing timestamps for glTF validation.
		tBytes := make([]byte, 0, len(tr.times)*4)
		vBytes := make([]byte, 0, len(tr.values)*4)
		count := 0
		var lo, hi float32
		for i, t := range tr.times {
			t -= minT
			if count > 0 && t <= hi {
				continue
			}
			if count == 0 {
				lo = t
			}
			hi = t
			tBytes = binary.LittleEndian.AppendUint32(tBytes, math.Float32bits(canonZero32(t)))
			base := i * tr.stride
			for k := range tr.stride {
				vBytes = binary.LittleEndian.AppendUint32(vBytes, math.Float32bits(tr.values[base+k]))
			}
			count++
		}
		if count == 0 {
			continue
		}
		inAcc := b.addAccessor(tBytes, count, "SCALAR", floatComp, 0)
		b.accessors[inAcc]["min"] = []float32{lo}
		b.accessors[inAcc]["max"] = []float32{hi}
		outType := "VEC3"
		if tr.stride == 4 {
			outType = "VEC4"
		}
		outAcc := b.addAccessor(vBytes, count, outType, floatComp, 0)
		sampIdx := len(samplers)
		samplers = append(samplers, map[string]any{
			"input":         inAcc,
			"interpolation": "LINEAR",
			"output":        outAcc,
		})
		channels = append(channels, map[string]any{
			"sampler": sampIdx,
			"target": map[string]any{
				"node": tr.nodeIdx,
				"path": tr.path,
			},
		})
	}
	if len(channels) == 0 {
		return nil
	}
	return []map[string]any{{
		"name":     "USDAnimation",
		"channels": channels,
		"samplers": samplers,
	}}
}

func buildUSDGLTFDocument(layer *usdLayer, resolver *usdAssetResolver, fromLayer string) (*Document, error) {
	cs, err := buildUSDCoordSystem(layer)
	if err != nil {
		return nil, err
	}
	tps := 24.0
	if v, ok := layer.meta["timeCodesPerSecond"]; ok {
		if f, ok := v.asFloat64(); ok && !math.IsNaN(f) && !math.IsInf(f, 0) && f > 0 {
			tps = f
		}
	} else if v, ok := layer.meta["framesPerSecond"]; ok {
		if f, ok := v.asFloat64(); ok && !math.IsNaN(f) && !math.IsInf(f, 0) && f > 0 {
			tps = f
		}
	}

	b := &usdGLTFBuilder{
		layer:        layer,
		resolver:     resolver,
		fromLayer:    fromLayer,
		cs:           cs,
		tps:          tps,
		samplerCache: map[[2]int]int{},
		imageCache:   map[string]int{},
		texCache:     map[[2]int]int{},
		matCache:     map[string]int{},
	}

	var sceneRoots []int
	for _, top := range layer.root.children {
		idx, ok, err := b.buildPrimNode(top, "", 0)
		if err != nil {
			return nil, err
		}
		if ok {
			sceneRoots = append(sceneRoots, idx)
		}
	}

	if len(b.meshes) == 0 {
		return nil, errors.New("USD stage contains no mesh geometry")
	}

	anims := b.encodeAnimations()
	root := map[string]any{
		"asset":       map[string]any{"version": "2.0", "generator": "nsgo-dev/game USD importer"},
		"scene":       0,
		"scenes":      []any{map[string]any{"nodes": sceneRoots}},
		"nodes":       b.nodes,
		"meshes":      b.meshes,
		"accessors":   b.accessors,
		"bufferViews": b.views,
		"buffers":     []any{map[string]any{"byteLength": len(b.bin)}},
	}
	if len(b.materials) > 0 {
		root["materials"] = b.materials
	}
	if len(b.samplers) > 0 {
		root["samplers"] = b.samplers
	}
	if len(b.images) > 0 {
		root["images"] = b.images
		root["textures"] = b.textures
	}
	if len(anims) > 0 {
		root["animations"] = anims
	}

	var extUsed, extReq []string
	if b.usesClearcoat {
		extUsed = append(extUsed, extMaterialsClearcoat)
	}
	if b.usesIOR {
		extUsed = append(extUsed, "KHR_materials_ior")
	}
	if b.usesEmissiveS {
		extUsed = append(extUsed, "KHR_materials_emissive_strength")
	}
	if b.usesTexXform {
		extUsed = append(extUsed, extTextureTransform)
	}
	if b.usesTexWebP {
		extUsed = append(extUsed, ExtTextureWebP)
		extReq = append(extReq, ExtTextureWebP)
	}
	if len(extUsed) > 0 {
		sort.Strings(extUsed)
		root["extensionsUsed"] = extUsed
	}
	if len(extReq) > 0 {
		sort.Strings(extReq)
		root["extensionsRequired"] = extReq
	}

	jsonBytes, err := json.Marshal(root)
	if err != nil {
		return nil, err
	}
	glb := packGLB(jsonBytes, b.bin)
	doc, err := Load(glb, nil)
	if err != nil {
		return nil, err
	}
	return doc, nil
}
