package thumbcache

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

// RendererVersion is mixed into every cache content hash so renderer improvements
// automatically invalidate stale cached PNGs on disk.
const RendererVersion = "thumbcache.v1"

// computeContentHash computes a deterministic SHA-256 content key covering the
// renderer version, target size, asset kind, normalized path, primary file bytes,
// and all project-confined dependency file bytes.
func computeContentHash(rootDir string, req Request, size int) (hashHex string, primary []byte, deps []string, err error) {
	h := sha256.New()
	writePart := func(tag string, b []byte) {
		_, _ = h.Write([]byte(tag))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(strconv.Itoa(len(b))))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write(b)
		_, _ = h.Write([]byte{0})
	}

	writePart("ver", []byte(RendererVersion))
	writePart("size", []byte(strconv.Itoa(size)))
	writePart("kind", []byte(req.Kind))

	if req.Mesh != "" {
		writePart("mesh", []byte(req.Mesh))
		return hex.EncodeToString(h.Sum(nil)), nil, nil, nil
	}

	cleanRel, err := NormalizePath(req.Path)
	if err != nil {
		return "", nil, nil, err
	}
	writePart("path", []byte(cleanRel))

	maxBytes := maxBytesForKind(req.Kind)
	primary, err = readConfinedFileLimited(rootDir, cleanRel, maxBytes)
	if err != nil {
		return "", nil, nil, err
	}
	writePart("primary", primary)

	deps = collectDependencies(rootDir, cleanRel, req.Kind, primary)
	for _, dep := range deps {
		writePart("dep-path", []byte(dep))
		depBytes, derr := readConfinedFileLimited(rootDir, dep, maxModelFileBytes)
		if derr != nil {
			writePart("dep-err", []byte("unavailable"))
			continue
		}
		writePart("dep-data", depBytes)
	}

	return hex.EncodeToString(h.Sum(nil)), primary, deps, nil
}

func maxBytesForKind(k Kind) int64 {
	switch k {
	case KindModel:
		return maxModelFileBytes
	case KindMaterial, KindParticles2D, KindParticles3D, KindPrefab:
		return maxYAMLFileBytes
	default:
		return maxImageFileBytes
	}
}

// collectDependencies extracts sorted, deduplicated project-relative dependency paths
// for an asset so modifying any referenced texture, buffer, material, or nested prefab
// invalidates only affected cache entries.
func collectDependencies(rootDir, rel string, kind Kind, data []byte) []string {
	seen := map[string]bool{rel: true}
	var out []string
	add := func(candidate string) {
		if len(out) >= maxDependencyFiles {
			return
		}
		clean, err := NormalizePath(candidate)
		if err != nil || seen[clean] {
			return
		}
		seen[clean] = true
		out = append(out, clean)
	}

	switch kind {
	case KindMaterial:
		collectMaterialDeps(data, add)
	case KindModel:
		collectModelDeps(rootDir, rel, data, add)
	case KindPrefab:
		collectPrefabDeps(rootDir, data, 0, seen, add)
	case KindParticles2D, KindParticles3D:
		collectParticleDeps(data, add)
	}

	slices.Sort(out)
	return out
}

func collectMaterialDeps(data []byte, add func(string)) {
	mat, err := resource.ParseAs[*resource.Material](data)
	if err != nil || mat == nil {
		return
	}
	if mat.Texture != "" {
		add(mat.Texture)
	}
	if mat.Shader != "" {
		add(mat.Shader)
	}
	if mat.ORMMap != "" {
		add(mat.ORMMap)
	}
	if mat.MetallicMap != "" {
		add(mat.MetallicMap)
	}
	if mat.RoughnessMap != "" {
		add(mat.RoughnessMap)
	}
	if mat.NormalMap != nil && mat.NormalMap.Texture != "" {
		add(mat.NormalMap.Texture)
	}
	if mat.EmissiveMap != nil && mat.EmissiveMap.Texture != "" {
		add(mat.EmissiveMap.Texture)
	}
	if mat.HeightMap != nil && mat.HeightMap.Texture != "" {
		add(mat.HeightMap.Texture)
	}
	if mat.Displacement != nil && mat.Displacement.Texture != "" {
		add(mat.Displacement.Texture)
	}
	if mat.Toon.FaceShadow != nil && mat.Toon.FaceShadow.Texture != "" {
		add(mat.Toon.FaceShadow.Texture)
	}
	if mat.Toon.Ramp != "" {
		add(mat.Toon.Ramp)
	}
	layerMaps := []*resource.TextureMap{mat.ClearcoatMap, mat.ClearcoatRoughnessMap, mat.TransmissionMap}
	if mat.Sheen != nil {
		layerMaps = append(layerMaps, mat.Sheen.ColorMap, mat.Sheen.RoughnessMap)
	}
	for _, tm := range layerMaps {
		if tm != nil && tm.Texture != "" {
			add(tm.Texture)
		}
	}
	if mat.Outline != nil && mat.Outline.WidthMap.Texture != "" {
		add(mat.Outline.WidthMap.Texture)
	}
	if mat.TintMask != nil && mat.TintMask.Texture != "" {
		add(mat.TintMask.Texture)
	}
	for _, tex := range mat.Params.Textures {
		if tex.Path != "" {
			add(tex.Path)
		}
	}
}

func collectModelDeps(rootDir, rel string, data []byte, add func(string)) {
	dir := path.Dir(rel)
	if dir == "." {
		dir = ""
	}
	ext := strings.ToLower(path.Ext(rel))
	switch ext {
	case ".gltf":
		var doc struct {
			Buffers []struct {
				URI string `json:"uri"`
			} `json:"buffers"`
			Images []struct {
				URI string `json:"uri"`
			} `json:"images"`
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			return
		}
		resolveURI := func(raw string) {
			raw = strings.TrimSpace(raw)
			if raw == "" || strings.HasPrefix(strings.ToLower(raw), "data:") {
				return
			}
			if decoded, err := url.PathUnescape(raw); err == nil {
				raw = decoded
			}
			joined := raw
			if dir != "" {
				joined = path.Join(dir, raw)
			}
			add(joined)
		}
		for _, b := range doc.Buffers {
			resolveURI(b.URI)
		}
		for _, img := range doc.Images {
			resolveURI(img.URI)
		}
	case ".obj":
		sc := bufio.NewScanner(bytes.NewReader(data))
		sc.Buffer(make([]byte, 0, 64*1024), int(maxModelFileBytes)+1)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if strings.HasPrefix(line, "mtllib ") {
				mtlName := strings.TrimSpace(strings.TrimPrefix(line, "mtllib "))
				if mtlName == "" {
					continue
				}
				mtlRel := mtlName
				if dir != "" {
					mtlRel = path.Join(dir, mtlName)
				}
				add(mtlRel)
				if mtlData, err := readConfinedFileLimited(rootDir, mtlRel, maxYAMLFileBytes); err == nil {
					mtlDir := path.Dir(mtlRel)
					if mtlDir == "." {
						mtlDir = ""
					}
					msc := bufio.NewScanner(bytes.NewReader(mtlData))
					msc.Buffer(make([]byte, 0, 64*1024), int(maxYAMLFileBytes)+1)
					for msc.Scan() {
						ml := strings.TrimSpace(msc.Text())
						fields := strings.Fields(ml)
						if len(fields) >= 2 && strings.HasPrefix(strings.ToLower(fields[0]), "map_") {
							tex := fields[len(fields)-1]
							if mtlDir != "" {
								tex = path.Join(mtlDir, tex)
							}
							add(tex)
						}
					}
				}
			}
		}
	}
}

// scanYAMLFieldValues extracts scalar string values for the requested YAML mapping keys
// without importing yaml.v3 directly, keeping thumbcache focused on caching rather than format parsing.
func scanYAMLFieldValues(data []byte, keys map[string]bool) []string {
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), int(maxYAMLFileBytes)+1)
	for sc.Scan() {
		line := sc.Text()
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = line[:idx]
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "---") || strings.HasPrefix(trimmed, "...") {
			continue
		}
		trimmed = strings.TrimPrefix(trimmed, "- ")
		trimmed = strings.TrimSpace(trimmed)
		colon := strings.IndexByte(trimmed, ':')
		if colon <= 0 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(trimmed[:colon]))
		if !keys[k] {
			continue
		}
		val := strings.TrimSpace(trimmed[colon+1:])
		val = strings.Trim(val, `"'`)
		if val != "" && !strings.HasPrefix(val, "{") && !strings.HasPrefix(val, "[") {
			out = append(out, val)
		}
	}
	return out
}

func collectPrefabDeps(rootDir string, data []byte, depth int, seen map[string]bool, add func(string)) {
	if depth >= maxDependencyDepth {
		return
	}
	prefabKeys := map[string]bool{
		"model": true, "material": true, "texture": true, "particles": true,
		"file": true, "scene": true, "inherits": true, "prefab": true,
	}
	var nested []string
	for _, val := range scanYAMLFieldValues(data, prefabKeys) {
		if clean, err := NormalizePath(val); err == nil {
			wasSeen := seen[clean]
			add(clean)
			if !wasSeen {
				nested = append(nested, clean)
			}
		}
	}

	for _, dep := range nested {
		lower := strings.ToLower(dep)
		switch {
		case strings.HasSuffix(lower, ".material.yaml"), strings.HasSuffix(lower, ".material.yml"):
			if matBytes, err := readConfinedFileLimited(rootDir, dep, maxYAMLFileBytes); err == nil {
				collectMaterialDeps(matBytes, add)
			}
		case strings.HasSuffix(lower, ".gltf"), strings.HasSuffix(lower, ".obj"):
			if mBytes, err := readConfinedFileLimited(rootDir, dep, maxModelFileBytes); err == nil {
				collectModelDeps(rootDir, dep, mBytes, add)
			}
		case strings.HasSuffix(lower, ".prefab.yaml"), strings.HasSuffix(lower, ".prefab.yml"):
			if pBytes, err := readConfinedFileLimited(rootDir, dep, maxYAMLFileBytes); err == nil {
				collectPrefabDeps(rootDir, pBytes, depth+1, seen, add)
			}
		}
	}
}

func collectParticleDeps(data []byte, add func(string)) {
	particleKeys := map[string]bool{"texture": true, "material": true, "mesh": true}
	for _, val := range scanYAMLFieldValues(data, particleKeys) {
		add(val)
	}
}
