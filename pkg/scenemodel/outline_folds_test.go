package scenemodel_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// rippledBellGLB returns a glTF binary of one smooth, closed bell-shaped surface of revolution about +Y whose radius carries shallow ripples along its height, like the ring seams a sculpted or marching-cubes mesh leaves on a skirt. Its normals are the analytic ones, so the surface shades smoothly while the ripples still make small folds whose back faces sit just behind the front ones.
func rippledBellGLB(t testing.TB) []byte {
	t.Helper()
	const rings, segments = 160, 96
	radius := func(y float64) float64 {
		// A dome from radius 0.12 at the top to 0.5 at the rim, with 24 ripples of 0.004 along the height.
		return 0.12 + 0.38*math.Sqrt(1-y) + 0.004*math.Sin(24*2*math.Pi*y)
	}
	slope := func(y float64) float64 {
		const h = 1e-4
		return (radius(y+h) - radius(y-h)) / (2 * h)
	}
	var pos, nrm, uv []float32
	var idx []uint32
	for i := 0; i <= rings; i++ {
		y := 0.02 + 0.96*float64(i)/rings
		r, dr := radius(y), slope(y)
		for j := 0; j <= segments; j++ {
			a := 2 * math.Pi * float64(j) / segments
			c, s := math.Cos(a), math.Sin(a)
			pos = append(pos, float32(r*c), float32(y), float32(r*s))
			n := [3]float64{c, -dr, s}
			l := math.Sqrt(n[0]*n[0] + n[1]*n[1] + n[2]*n[2])
			nrm = append(nrm, float32(n[0]/l), float32(n[1]/l), float32(n[2]/l))
			uv = append(uv, float32(j)/segments, float32(i)/rings)
		}
	}
	row := uint32(segments + 1)
	for i := uint32(0); i < rings; i++ {
		for j := uint32(0); j < segments; j++ {
			a, b := i*row+j, i*row+j+1
			c, d := a+row, b+row
			// Counter-clockwise seen from outside.
			idx = append(idx, a, c, b, b, c, d)
		}
	}
	// Close the top and bottom with flat caps, so the hull is a closed surface.
	for _, cap := range []struct {
		ring uint32
		up   bool
	}{{0, false}, {rings, true}} {
		y := pos[3*cap.ring*row+1]
		center := uint32(len(pos) / 3)
		ny := float32(-1)
		if cap.up {
			ny = 1
		}
		pos = append(pos, 0, y, 0)
		nrm = append(nrm, 0, ny, 0)
		uv = append(uv, 0.5, 0.5)
		first := center + 1
		for j := uint32(0); j <= segments; j++ {
			k := 3 * (cap.ring*row + j)
			pos = append(pos, pos[k], pos[k+1], pos[k+2])
			nrm = append(nrm, 0, ny, 0)
			uv = append(uv, 0.5, 0.5)
		}
		for j := uint32(0); j < segments; j++ {
			if cap.up {
				idx = append(idx, center, first+j+1, first+j)
			} else {
				idx = append(idx, center, first+j, first+j+1)
			}
		}
	}
	return singleMeshGLB(t, pos, nrm, uv, idx)
}

// singleMeshGLB packs one triangle primitive with positions, normals, UVs and 32-bit indices, and a white non-metallic material, into a glTF binary.
func singleMeshGLB(t testing.TB, pos, nrm, uv []float32, idx []uint32) []byte {
	t.Helper()
	var bin bytes.Buffer
	var views []map[string]int
	addView := func(data []byte, target int) int {
		for bin.Len()%4 != 0 {
			bin.WriteByte(0)
		}
		views = append(views, map[string]int{"buffer": 0, "byteOffset": bin.Len(), "byteLength": len(data), "target": target})
		bin.Write(data)
		return len(views) - 1
	}
	floats := func(vs []float32) []byte {
		out := make([]byte, 4*len(vs))
		for i, v := range vs {
			binary.LittleEndian.PutUint32(out[4*i:], math.Float32bits(v))
		}
		return out
	}
	ints := make([]byte, 4*len(idx))
	for i, v := range idx {
		binary.LittleEndian.PutUint32(ints[4*i:], v)
	}
	minP := []float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32}
	maxP := []float32{-math.MaxFloat32, -math.MaxFloat32, -math.MaxFloat32}
	for i, v := range pos {
		minP[i%3], maxP[i%3] = min(minP[i%3], v), max(maxP[i%3], v)
	}
	n := len(pos) / 3
	accessors := []any{
		map[string]any{"bufferView": addView(floats(pos), 34962), "componentType": 5126, "count": n, "type": "VEC3", "min": minP, "max": maxP},
		map[string]any{"bufferView": addView(floats(nrm), 34962), "componentType": 5126, "count": n, "type": "VEC3"},
		map[string]any{"bufferView": addView(floats(uv), 34962), "componentType": 5126, "count": n, "type": "VEC2"},
		map[string]any{"bufferView": addView(ints, 34963), "componentType": 5125, "count": len(idx), "type": "SCALAR"},
	}
	for bin.Len()%4 != 0 {
		bin.WriteByte(0)
	}
	doc := map[string]any{
		"asset":  map[string]any{"version": "2.0", "generator": "scenemodel test fixture"},
		"scene":  0,
		"scenes": []any{map[string]any{"nodes": []int{0}}},
		"nodes":  []any{map[string]any{"name": "Shape", "mesh": 0}},
		"meshes": []any{map[string]any{"primitives": []any{map[string]any{
			"attributes": map[string]int{"POSITION": 0, "NORMAL": 1, "TEXCOORD_0": 2},
			"indices":    3,
			"material":   0,
		}}}},
		"materials":   []any{map[string]any{"name": "White", "pbrMetallicRoughness": map[string]any{"metallicFactor": 0, "roughnessFactor": 1}}},
		"accessors":   accessors,
		"bufferViews": views,
		"buffers":     []any{map[string]int{"byteLength": bin.Len()}},
	}
	js, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	for len(js)%4 != 0 {
		js = append(js, ' ')
	}
	var out bytes.Buffer
	header := func(vs ...uint32) {
		for _, v := range vs {
			_ = binary.Write(&out, binary.LittleEndian, v)
		}
	}
	header(0x46546C67, 2, uint32(12+8+len(js)+8+bin.Len()))
	header(uint32(len(js)), 0x4E4F534A)
	out.Write(js)
	header(uint32(bin.Len()), 0x004E4942)
	out.Write(bin.Bytes())
	return out.Bytes()
}

const outlineFoldsSceneYAML = `version: 4
name: OutlineFolds
environment:
  sky: {kind: color, color: '#ffffff'}
  ambientIntensity: 1
layers:
  - name: main
    objects:
      - {id: cam, "y": 0.55, posZ: 2.4, camera: {fov: 35, current: true}}
      - {id: bell, model: models/bell.glb, material: materials/bell.material.yaml}
`

// TestMaterialOutlineHasNoDashesInsideSmoothSurface renders a rippled bell, whose ripples fold its surface the way a sculpted mesh's seams do, with a screen-space and a world-space outline, and checks the outline only draws along the silhouette: away from the bell's edge every pixel matches the render without an outline. Before the hull was pushed away from the camera, the back faces of the folds slid out from behind the front ones as rows of short dark dashes.
func TestMaterialOutlineHasNoDashesInsideSmoothSurface(t *testing.T) {
	const w, h = 240, 200
	doc, err := sceneformat.Parse([]byte(outlineFoldsSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	glb := rippledBellGLB(t)
	render := func(material string) *image.RGBA {
		t.Helper()
		assets := scenemodel.NewAssets(fstest.MapFS{
			"models/bell.glb":              {Data: glb},
			"materials/bell.material.yaml": {Data: []byte(material)},
		})
		img, err := scenemodel.RenderImage(doc, assets, scenemodel.RenderImageOptions{Width: w, Height: h})
		if err != nil {
			t.Fatalf("RenderImage: %v", err)
		}
		return img
	}
	const unlit = "type: material\nversion: 1\nbaseColor: '#e0e0e0'\nunlit: true\n"
	plain := render(unlit)
	// The interior is every bell pixel at least margin pixels from a background pixel, so the silhouette line, and the contours the ripples themselves draw where the surface turns away near it, stay out of it.
	const margin = 10
	isBell := func(x, y int) bool {
		c := plain.RGBAAt(x, y)
		return c.R < 250 || c.G < 250 || c.B < 250
	}
	interior := func(x, y int) bool {
		for dy := -margin; dy <= margin; dy++ {
			for dx := -margin; dx <= margin; dx++ {
				px, py := x+dx, y+dy
				if px < 0 || py < 0 || px >= w || py >= h || !isBell(px, py) {
					return false
				}
			}
		}
		return true
	}
	area := 0
	for y := range h {
		for x := range w {
			if interior(x, y) {
				area++
			}
		}
	}
	if area < 3000 {
		t.Fatalf("bell interior covers %d pixels, want at least 3000: the camera no longer frames it", area)
	}
	for _, tc := range []struct{ space, width string }{{"screen", "2"}, {"world", "0.015"}} {
		t.Run(tc.space, func(t *testing.T) {
			got := render(unlit + fmt.Sprintf("outline: {color: '#000000', width: %s, space: %s}\n", tc.width, tc.space))
			dashes, edge := 0, 0
			for y := range h {
				for x := range w {
					if got.RGBAAt(x, y) == plain.RGBAAt(x, y) {
						continue
					}
					if interior(x, y) {
						dashes++
					} else {
						edge++
					}
				}
			}
			if edge == 0 {
				t.Fatal("the outline drew nothing along the silhouette")
			}
			if dashes > 0 {
				t.Fatalf("the outline changed %d pixels inside the bell, more than %d pixels from its silhouette; want none", dashes, margin)
			}
		})
	}
}
