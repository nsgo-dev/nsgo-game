package gltf

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"math"
	pathpkg "path"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// OBJTopology holds the exact source topology of a Wavefront OBJ file without
// triangulating polygons, reordering vertices or faces, or splitting objects on g.
type OBJTopology struct {
	// Positions holds every v statement in exact file order.
	Positions []math3d.Vec3
	// Colors holds optional per-vertex RGBA colors from extended
	// "v x y z r g b [a]" statements in exact v order, or nil when no v
	// statement specifies vertex colors.
	Colors []math3d.Vec4
	// TexCoords holds every vt statement in exact file order as raw OBJ (u, v)
	// coordinates without V-flipping.
	TexCoords []math3d.Vec2
	// Normals holds every vn statement in exact file order.
	Normals []math3d.Vec3
	// Objects holds objects separated only by o statements, in file order.
	// Faces that appear before any o statement are placed in a leading object
	// with Name == "". o statements with zero faces are omitted.
	Objects []OBJObject
	// MTLLibs holds mtllib filenames declared in the OBJ, in file order.
	MTLLibs []string
	// MaterialNames holds unique usemtl material names referenced by faces, in
	// order of first use. Each [OBJFace.Material] indexes this slice, or is -1
	// when no material is active on that face.
	MaterialNames []string
	// Materials holds MTL material definitions resolved by [LoadOBJTopologyFS],
	// indexed identically to MaterialNames. It is nil when loaded via
	// [LoadOBJTopology].
	Materials []OBJMaterial
}

// OBJObject represents one object (o) in an [OBJTopology].
// g statements do not split objects; they are recorded per face in [OBJFace.Groups].
type OBJObject struct {
	Name  string
	Faces []OBJFace
}

// OBJCorner is one vertex corner of an [OBJFace].
// Position, TexCoord, and Normal are 0-based indices into [OBJTopology.Positions],
// [OBJTopology.TexCoords], and [OBJTopology.Normals]. TexCoord and Normal are -1
// when the corner omitted them.
type OBJCorner struct {
	Position int
	TexCoord int
	Normal   int
}

// OBJFace is a single polygon face in an [OBJObject], preserved in exact file
// order without triangulation or material regrouping.
type OBJFace struct {
	// Corners lists the polygon's vertex corners in winding order (len >= 3).
	Corners []OBJCorner
	// MaterialName is the active usemtl name for this face, or "" when none.
	MaterialName string
	// Material indexes [OBJTopology.MaterialNames] (and [OBJTopology.Materials]
	// when loaded via [LoadOBJTopologyFS]), or is -1 when no material is active.
	Material int
	// SmoothingGroup is the active smoothing group ID (0 for s off, s 0, or
	// unspecified; 1 for s on; positive integer for s <n> or named groups).
	SmoothingGroup int
	// SmoothingGroupName is the smoothing group token when active ("1", "2", or
	// a named smoothing group), or "" when smoothing is off.
	SmoothingGroupName string
	// Groups holds the active g group names for this face, or nil when none.
	// Sibling faces in the same g block share the slice backing array; callers
	// should treat it as read-only.
	Groups []string
}

// OBJMaterial holds material properties resolved from an MTL library for a
// material referenced by an OBJ file.
type OBJMaterial struct {
	Name string
	// Defined is true when Name was found in a loaded mtllib file.
	Defined      bool
	BaseColor    math3d.Vec4 // Kd (default 1,1,1) with alpha from d/Tr (default 1)
	Emissive     math3d.Vec3 // Ke (default 0,0,0)
	Roughness    float32     // Pr, or Ns/Ks fallback, default 1
	Metallic     float32     // Pm, default 0
	DiffuseMap   string      // map_Kd resolved relative to its .mtl, or ""
	EmissiveMap  string      // map_Ke resolved relative to its .mtl, or ""
	AlphaMap     string      // map_d resolved relative to its .mtl, or ""
	NormalMap    string      // map_Bump/bump/norm resolved relative to its .mtl, or ""
	BumpScale    float32     // -bm scale, default 1
	RoughnessMap string      // map_Pr resolved relative to its .mtl, or ""
	MetallicMap  string      // map_Pm resolved relative to its .mtl, or ""
}

// LoadOBJTopology parses Wavefront OBJ bytes and returns the exact source
// topology without triangulating polygons, reordering vertices or faces, or
// resolving external MTL files.
func LoadOBJTopology(data []byte) (*OBJTopology, error) {
	return parseOBJTopology(data, "")
}

// LoadOBJTopologyFS loads a Wavefront OBJ file from fsys and returns its exact
// source topology, resolving any referenced mtllib files relative to path.
func LoadOBJTopologyFS(fsys fs.FS, path string) (*OBJTopology, error) {
	if fsys == nil {
		return nil, errors.New("gltf: nil fs.FS")
	}
	data, err := fs.ReadFile(fsys, path)
	if err != nil {
		return nil, fmt.Errorf("gltf: read OBJ %s: %w", path, err)
	}
	topo, err := parseOBJTopology(data, path)
	if err != nil {
		return nil, err
	}

	type resolvedMTL struct {
		mat     *mtlMaterial
		mtlPath string
	}
	mtlByName := map[string]resolvedMTL{}
	for _, lib := range topo.MTLLibs {
		mtlPath := pathpkg.Join(pathpkg.Dir(path), strings.ReplaceAll(lib, `\`, "/"))
		mtlData, err := fs.ReadFile(fsys, mtlPath)
		if err != nil {
			return nil, fmt.Errorf("gltf: OBJ %s: mtllib %s: %w", path, mtlPath, err)
		}
		parsed, err := parseMTL(mtlData)
		if err != nil {
			return nil, fmt.Errorf("gltf: OBJ %s: parse MTL %s: %w", path, mtlPath, err)
		}
		for name, mm := range parsed {
			mtlByName[name] = resolvedMTL{mat: mm, mtlPath: mtlPath}
		}
	}

	if len(topo.MaterialNames) > 0 {
		topo.Materials = make([]OBJMaterial, len(topo.MaterialNames))
		for i, name := range topo.MaterialNames {
			om := OBJMaterial{
				Name:      name,
				BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
				Roughness: 1,
				BumpScale: 1,
			}
			if res, ok := mtlByName[name]; ok {
				mm := res.mat
				om.Defined = true
				kd := [3]float32{1, 1, 1}
				if mm.hasKd {
					kd = mm.kd
				}
				om.BaseColor = math3d.Vec4{X: kd[0], Y: kd[1], Z: kd[2], W: mm.alpha}
				if mm.hasKe {
					om.Emissive = math3d.Vec3{X: mm.ke[0], Y: mm.ke[1], Z: mm.ke[2]}
				}
				om.Roughness = mm.effectiveRoughness()
				om.Metallic = mm.metallic
				om.BumpScale = mm.bumpScale
				if mm.mapKd.file != "" {
					om.DiffuseMap = mtlImagePath(res.mtlPath, mm.mapKd)
				}
				if mm.mapKe.file != "" {
					om.EmissiveMap = mtlImagePath(res.mtlPath, mm.mapKe)
				}
				if mm.mapD.file != "" {
					om.AlphaMap = mtlImagePath(res.mtlPath, mm.mapD)
				}
				if mm.bump.file != "" {
					om.NormalMap = mtlImagePath(res.mtlPath, mm.bump)
				}
				if mm.mapPr.file != "" {
					om.RoughnessMap = mtlImagePath(res.mtlPath, mm.mapPr)
				}
				if mm.mapPm.file != "" {
					om.MetallicMap = mtlImagePath(res.mtlPath, mm.mapPm)
				}
			}
			topo.Materials[i] = om
		}
	}
	return topo, nil
}

func parseOBJTopology(data []byte, path string) (*OBJTopology, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})

	errf := func(line int, format string, args ...any) error {
		msg := fmt.Sprintf(format, args...)
		if path != "" {
			return fmt.Errorf("gltf: parse OBJ %s: line %d: %s", path, line, msg)
		}
		return fmt.Errorf("gltf: parse OBJ: line %d: %s", line, msg)
	}

	topo := &OBJTopology{}
	matIndex := map[string]int{}

	var (
		hasPendingObj     bool
		pendingObjName    string
		currentObjIdx     = -1
		activeGroups      []string
		activeMatName     string
		activeSmooth      int
		activeSmoothName  string
		usedNumericSmooth map[int]bool
		namedSmoothOrder  []string
		namedSmoothSeen   map[string]bool
	)

	ensureCurrentObj := func() *OBJObject {
		if currentObjIdx < 0 {
			name := ""
			if hasPendingObj {
				name = pendingObjName
				hasPendingObj = false
			}
			currentObjIdx = len(topo.Objects)
			topo.Objects = append(topo.Objects, OBJObject{Name: name})
		}
		return &topo.Objects[currentObjIdx]
	}

	rawLines := strings.Split(string(data), "\n")
	for i := 0; i < len(rawLines); i++ {
		lineNum := i + 1
		line := stripOBJInlineComment(strings.TrimSuffix(rawLines[i], "\r"))
		for strings.HasSuffix(line, `\`) && i+1 < len(rawLines) {
			next := stripOBJInlineComment(strings.TrimSuffix(rawLines[i+1], "\r"))
			line = strings.TrimSuffix(line, `\`) + next
			i++
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		key, rest := splitOBJKeyword(line)
		switch key {
		case "v":
			fields := strings.Fields(rest)
			if len(fields) < 3 || len(fields) == 5 || len(fields) > 7 {
				return nil, errf(lineNum, "v expects 3, 4, 6, or 7 numbers, got %d", len(fields))
			}
			vals, err := parseOBJFloats(fields)
			if err != nil {
				return nil, errf(lineNum, "v: %v", err)
			}
			topo.Positions = append(topo.Positions, math3d.Vec3{X: vals[0], Y: vals[1], Z: vals[2]})
			if len(vals) >= 6 {
				if topo.Colors == nil {
					topo.Colors = make([]math3d.Vec4, len(topo.Positions)-1, len(topo.Positions))
					for k := range topo.Colors {
						topo.Colors[k] = math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
					}
				}
				a := float32(1)
				if len(vals) == 7 {
					a = vals[6]
				}
				topo.Colors = append(topo.Colors, math3d.Vec4{X: vals[3], Y: vals[4], Z: vals[5], W: a})
			} else if topo.Colors != nil {
				topo.Colors = append(topo.Colors, math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1})
			}

		case "vt":
			fields := strings.Fields(rest)
			if len(fields) < 1 || len(fields) > 3 {
				return nil, errf(lineNum, "vt expects 1 to 3 numbers, got %d", len(fields))
			}
			vals, err := parseOBJFloats(fields)
			if err != nil {
				return nil, errf(lineNum, "vt: %v", err)
			}
			v := float32(0)
			if len(vals) >= 2 {
				v = vals[1]
			}
			topo.TexCoords = append(topo.TexCoords, math3d.Vec2{X: vals[0], Y: v})

		case "vn":
			fields := strings.Fields(rest)
			if len(fields) != 3 {
				return nil, errf(lineNum, "vn expects 3 numbers, got %d", len(fields))
			}
			vals, err := parseOBJFloats(fields)
			if err != nil {
				return nil, errf(lineNum, "vn: %v", err)
			}
			topo.Normals = append(topo.Normals, math3d.Vec3{X: vals[0], Y: vals[1], Z: vals[2]})

		case "o":
			pendingObjName = rest
			hasPendingObj = true
			currentObjIdx = -1

		case "g":
			fields := strings.Fields(rest)
			if len(fields) == 0 {
				activeGroups = nil
			} else {
				activeGroups = fields
			}

		case "usemtl":
			activeMatName = rest

		case "mtllib":
			if rest != "" {
				topo.MTLLibs = append(topo.MTLLibs, rest)
			}

		case "s":
			fields := strings.Fields(rest)
			if len(fields) == 0 || strings.EqualFold(fields[0], "off") || fields[0] == "0" {
				activeSmooth = 0
				activeSmoothName = ""
			} else if strings.EqualFold(fields[0], "on") {
				activeSmooth = 1
				activeSmoothName = "1"
				if usedNumericSmooth == nil {
					usedNumericSmooth = map[int]bool{}
				}
				usedNumericSmooth[1] = true
			} else if n, err := strconv.Atoi(fields[0]); err == nil {
				if n < 0 {
					return nil, errf(lineNum, "s: smoothing group %d must be non-negative", n)
				}
				if n == 0 {
					activeSmooth = 0
					activeSmoothName = ""
				} else {
					activeSmooth = n
					activeSmoothName = strconv.Itoa(n)
					if usedNumericSmooth == nil {
						usedNumericSmooth = map[int]bool{}
					}
					usedNumericSmooth[n] = true
				}
			} else {
				activeSmooth = -1
				activeSmoothName = rest
				if !namedSmoothSeen[rest] {
					if namedSmoothSeen == nil {
						namedSmoothSeen = map[string]bool{}
					}
					namedSmoothSeen[rest] = true
					namedSmoothOrder = append(namedSmoothOrder, rest)
				}
			}

		case "f":
			fields := strings.Fields(rest)
			if len(fields) < 3 {
				return nil, errf(lineNum, "f expects at least 3 vertices, got %d", len(fields))
			}
			corners := make([]OBJCorner, len(fields))
			for ci, tok := range fields {
				corner, err := parseOBJCorner(tok, len(topo.Positions), len(topo.TexCoords), len(topo.Normals))
				if err != nil {
					return nil, errf(lineNum, "f: %v", err)
				}
				corners[ci] = corner
			}
			mat := -1
			if activeMatName != "" {
				idx, ok := matIndex[activeMatName]
				if !ok {
					idx = len(topo.MaterialNames)
					topo.MaterialNames = append(topo.MaterialNames, activeMatName)
					matIndex[activeMatName] = idx
				}
				mat = idx
			}
			obj := ensureCurrentObj()
			obj.Faces = append(obj.Faces, OBJFace{
				Corners:            corners,
				MaterialName:       activeMatName,
				Material:           mat,
				SmoothingGroup:     activeSmooth,
				SmoothingGroupName: activeSmoothName,
				Groups:             activeGroups,
			})
		}
	}

	if len(namedSmoothOrder) > 0 {
		namedIDs := make(map[string]int, len(namedSmoothOrder))
		nextID := 1
		for _, name := range namedSmoothOrder {
			for usedNumericSmooth[nextID] {
				nextID++
			}
			namedIDs[name] = nextID
			nextID++
		}
		for oi := range topo.Objects {
			for fi := range topo.Objects[oi].Faces {
				f := &topo.Objects[oi].Faces[fi]
				if f.SmoothingGroup < 0 {
					f.SmoothingGroup = namedIDs[f.SmoothingGroupName]
				}
			}
		}
	}

	return topo, nil
}

func stripOBJInlineComment(line string) string {
	trimmed := strings.TrimLeft(line, " \t")
	if trimmed == "" || trimmed[0] == '#' {
		return ""
	}
	for i := 1; i < len(line); i++ {
		if line[i] == '#' && (line[i-1] == ' ' || line[i-1] == '\t') {
			return strings.TrimRight(line[:i], " \t")
		}
	}
	return strings.TrimRight(line, " \t")
}

func splitOBJKeyword(line string) (key, rest string) {
	end := strings.IndexAny(line, " \t")
	if end < 0 {
		return line, ""
	}
	return line[:end], strings.TrimSpace(line[end:])
}

func parseOBJFloats(fields []string) ([]float32, error) {
	out := make([]float32, len(fields))
	for i, f := range fields {
		v, err := strconv.ParseFloat(f, 32)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("%q is not a finite number", f)
		}
		out[i] = float32(v)
	}
	return out, nil
}

func parseOBJCorner(tok string, posCount, tcCount, normCount int) (OBJCorner, error) {
	parts := strings.Split(tok, "/")
	if len(parts) > 3 {
		return OBJCorner{}, fmt.Errorf("invalid face vertex %q", tok)
	}
	if parts[0] == "" {
		return OBJCorner{}, fmt.Errorf("missing position index in face vertex %q", tok)
	}
	pos, err := resolveOBJIndex(parts[0], posCount, "position")
	if err != nil {
		return OBJCorner{}, fmt.Errorf("face vertex %q: %w", tok, err)
	}
	tc := -1
	if len(parts) >= 2 && parts[1] != "" {
		tc, err = resolveOBJIndex(parts[1], tcCount, "texcoord")
		if err != nil {
			return OBJCorner{}, fmt.Errorf("face vertex %q: %w", tok, err)
		}
	}
	norm := -1
	if len(parts) == 3 && parts[2] != "" {
		norm, err = resolveOBJIndex(parts[2], normCount, "normal")
		if err != nil {
			return OBJCorner{}, fmt.Errorf("face vertex %q: %w", tok, err)
		}
	}
	return OBJCorner{Position: pos, TexCoord: tc, Normal: norm}, nil
}

func resolveOBJIndex(raw string, count int, kind string) (int, error) {
	idx, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid %s index %q", kind, raw)
	}
	if idx == 0 {
		return 0, fmt.Errorf("%s index 0 is out of range", kind)
	}
	var resolved int
	if idx > 0 {
		resolved = idx - 1
	} else {
		resolved = count + idx
	}
	if resolved < 0 || resolved >= count {
		return 0, fmt.Errorf("%s index %d out of range for %d entries", kind, idx, count)
	}
	return resolved, nil
}
