package particles_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io/fs"
	"math"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const asciiPCache = `pcache
format ascii 1.0
comment Exported with PointCache.cs
elements 3
property float position.x
property float position.y
property float position.z
property float normal.x
property float normal.y
property float normal.z
property float color.r
property float color.g
property float color.b
property float color.a
property float uv.x
property float uv.y
property float size
end_header
1 0 0 0 2 0 1 0 0 1 0.25 0.5 3
-1 0 0 0 0 1 0 1 0 0.5 0.75 1 4
0 2.5 0 1 0 0 0 0 1 1 0 0 5
`

func wantASCIIPCache() particles.PointCache {
	return particles.PointCache{
		Positions: []math3d.Vec3{{X: 1}, {X: -1}, {Y: 2.5}},
		Normals:   []math3d.Vec3{{Y: 2}, {Z: 1}, {X: 1}},
		Colors:    []core.Color{0xff0000ff, 0x00ff0080, 0x0000ffff},
		UVs:       [][2]float32{{0.25, 0.5}, {0.75, 1}, {0, 0}},
	}
}

// binaryPCache encodes wantASCIIPCache in the binary form, whose header names it format, with colors as uchar and an int property, as Unity's bake tool may write them.
func binaryPCache(t *testing.T, format string) []byte {
	t.Helper()
	var b bytes.Buffer
	b.WriteString("pcache\r\nformat " + format + " 1.0\r\nelements 3\r\n")
	for _, p := range []string{"float position.x", "float position.y", "float position.z", "int id", "float normal.x", "float normal.y", "float normal.z", "uchar color.r", "uchar color.g", "uchar color.b", "uchar color.a", "float uv.u", "float uv.v"} {
		b.WriteString("property " + p + "\r\n")
	}
	b.WriteString("end_header\r\n")
	want := wantASCIIPCache()
	f := func(v float32) { _ = binary.Write(&b, binary.LittleEndian, math.Float32bits(v)) }
	for i, p := range want.Positions {
		f(p.X)
		f(p.Y)
		f(p.Z)
		_ = binary.Write(&b, binary.LittleEndian, int32(i))
		n := want.Normals[i]
		f(n.X)
		f(n.Y)
		f(n.Z)
		c := want.Colors[i]
		b.Write([]byte{byte(c >> 24), byte(c >> 16), byte(c >> 8), byte(c)})
		f(want.UVs[i][0])
		f(want.UVs[i][1])
	}
	return b.Bytes()
}

func equalPointCache(t *testing.T, got, want particles.PointCache) {
	t.Helper()
	if len(got.Positions) != len(want.Positions) || len(got.Normals) != len(want.Normals) || len(got.Colors) != len(want.Colors) || len(got.UVs) != len(want.UVs) {
		t.Fatalf("point cache lengths = %d/%d/%d/%d, want %d/%d/%d/%d", len(got.Positions), len(got.Normals), len(got.Colors), len(got.UVs), len(want.Positions), len(want.Normals), len(want.Colors), len(want.UVs))
	}
	for i := range want.Positions {
		if got.Positions[i] != want.Positions[i] {
			t.Errorf("position %d = %v, want %v", i, got.Positions[i], want.Positions[i])
		}
	}
	for i := range want.Normals {
		if got.Normals[i] != want.Normals[i] {
			t.Errorf("normal %d = %v, want %v", i, got.Normals[i], want.Normals[i])
		}
	}
	for i := range want.Colors {
		if got.Colors[i] != want.Colors[i] {
			t.Errorf("color %d = %#08x, want %#08x", i, uint32(got.Colors[i]), uint32(want.Colors[i]))
		}
	}
	for i := range want.UVs {
		if got.UVs[i] != want.UVs[i] {
			t.Errorf("uv %d = %v, want %v", i, got.UVs[i], want.UVs[i])
		}
	}
}

func TestParsePointCacheASCIIAndBinary(t *testing.T) {
	ascii, err := particles.ParsePointCache([]byte(asciiPCache))
	if err != nil {
		t.Fatalf("ascii: %v", err)
	}
	equalPointCache(t, ascii, wantASCIIPCache())

	for _, format := range []string{"binary", "binary_little_endian"} {
		bin, err := particles.ParsePointCache(binaryPCache(t, format))
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		equalPointCache(t, bin, wantASCIIPCache())
	}

	// Positions alone, with an rgb color that defaults to opaque.
	pc, err := particles.ParsePointCache([]byte("pcache\nformat ascii 1.0\nelements 1\nproperty float position.x\nproperty float position.y\nproperty float position.z\nproperty uchar color.r\nproperty uchar color.g\nproperty uchar color.b\nend_header\n1 2 3 255 128 0"))
	if err != nil {
		t.Fatal(err)
	}
	if pc.Positions[0] != (math3d.Vec3{X: 1, Y: 2, Z: 3}) || pc.Colors[0] != 0xff8000ff || pc.Normals != nil || pc.UVs != nil {
		t.Fatalf("positions-and-rgb cache = %+v", pc)
	}
}

func TestParsePointCacheRefusesMalformedFiles(t *testing.T) {
	const pos = "property float position.x\nproperty float position.y\nproperty float position.z\n"
	cases := []struct {
		name, data, want string
	}{
		{"empty", "", "empty point cache"},
		{"no magic", "ply\nformat ascii 1.0\nelements 1\n" + pos + "end_header\n0 0 0\n", "must start with"},
		{"no end_header", "pcache\nformat ascii 1.0\nelements 1\n" + pos, "no end_header"},
		{"no format", "pcache\nelements 1\n" + pos + "end_header\n0 0 0\n", "no format line"},
		{"bad format", "pcache\nformat binary_big_endian 1.0\nelements 1\n" + pos + "end_header\n", "unsupported point cache format"},
		{"bad version", "pcache\nformat ascii 2.0\nelements 1\n" + pos + "end_header\n0 0 0\n", "format line"},
		{"no elements", "pcache\nformat ascii 1.0\n" + pos + "end_header\n0 0 0\n", "no elements line"},
		{"zero elements", "pcache\nformat ascii 1.0\nelements 0\n" + pos + "end_header\n", "positive integer"},
		{"no position", "pcache\nformat ascii 1.0\nelements 1\nproperty float position.x\nend_header\n0\n", "needs position.x"},
		{"partial normal", "pcache\nformat ascii 1.0\nelements 1\n" + pos + "property float normal.x\nend_header\n0 0 0 1\n", "normal needs"},
		{"partial color", "pcache\nformat ascii 1.0\nelements 1\n" + pos + "property float color.r\nproperty float color.a\nend_header\n0 0 0 1 1\n", "red, green and blue"},
		{"partial uv", "pcache\nformat ascii 1.0\nelements 1\n" + pos + "property float uv.x\nend_header\n0 0 0 1\n", "uv needs"},
		{"unknown type", "pcache\nformat ascii 1.0\nelements 1\n" + pos + "property double w\nend_header\n0 0 0 1\n", "unsupported type"},
		{"duplicate property", "pcache\nformat ascii 1.0\nelements 1\n" + pos + "property float position.x\nend_header\n0 0 0 0\n", "twice"},
		{"unknown header line", "pcache\nformat ascii 1.0\nelements 1\nobj_info x\n" + pos + "end_header\n0 0 0\n", "unknown point cache header line"},
		{"too few values", "pcache\nformat ascii 1.0\nelements 2\n" + pos + "end_header\n0 0 0\n1 1\n", "has 2 values"},
		{"trailing element", "pcache\nformat ascii 1.0\nelements 1\n" + pos + "end_header\n0 0 0\n1 1 1\n", "data after"},
		{"not a float", "pcache\nformat ascii 1.0\nelements 1\n" + pos + "end_header\n0 x 0\n", "is not a float"},
		{"nan", "pcache\nformat ascii 1.0\nelements 1\n" + pos + "end_header\n0 NaN 0\n", "not finite"},
		{"uchar overflow", "pcache\nformat ascii 1.0\nelements 1\n" + pos + "property uchar color.r\nproperty uchar color.g\nproperty uchar color.b\nend_header\n0 0 0 256 0 0\n", "is not a uchar"},
		{"huge count", "pcache\nformat ascii 1.0\nelements 2000000000\n" + pos + "end_header\n0 0 0\n", "holds fewer"},
		{"short binary", "pcache\nformat binary_little_endian 1.0\nelements 1\n" + pos + "end_header\n" + strings.Repeat("\x00", 11), "binary body is 11 bytes, want 12"},
		{"long binary", "pcache\nformat binary_little_endian 1.0\nelements 1\n" + pos + "end_header\n" + strings.Repeat("\x00", 13), "binary body is 13 bytes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := particles.ParsePointCache([]byte(tc.data))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// pointByPosition returns the index of the point at p.
func pointByPosition(t *testing.T, pts []math3d.Vec3, p math3d.Vec3) int {
	t.Helper()
	for i, q := range pts {
		if q == p {
			return i
		}
	}
	t.Fatalf("particle at %v is on no shape point", p)
	return -1
}

func TestEmitter3DPointColorsAndUVs(t *testing.T) {
	pc := particles.PointCache{
		Positions: []math3d.Vec3{{X: 1}, {X: 2}, {X: 3}, {X: 4}},
		Colors:    []core.Color{0xff0000ff, 0x00ff00ff, 0x0000ff80, 0x336699ff},
		UVs:       [][2]float32{{0, 0}, {0.25, 0.5}, {0.5, 1}, {1, 0.75}},
	}
	cfg := particles.Emitter3DConfig{
		Shape:        particles.PointCloud3D(pc),
		MaxParticles: 256,
		LifetimeMin:  time.Second,
		LifetimeMax:  4 * time.Second,
		Seed:         4136,
	}

	t.Run("initial color and uv match the chosen point", func(t *testing.T) {
		e := particles.NewEmitter3D(cfg)
		e.Burst(200)
		seen := map[int]bool{}
		for i := range e.Count() {
			p := e.Particle(i)
			k := pointByPosition(t, pc.Positions, p.Position)
			seen[k] = true
			if p.Color != pc.Colors[k] {
				t.Fatalf("particle on point %d has color %#08x, want %#08x", k, uint32(p.Color), uint32(pc.Colors[k]))
			}
			if want := float32(pc.Colors[k]&0xff) / 255; p.Alpha != want {
				t.Fatalf("particle on point %d has alpha %v, want %v", k, p.Alpha, want)
			}
			if p.PointUV != pc.UVs[k] {
				t.Fatalf("particle on point %d has uv %v, want %v", k, p.PointUV, pc.UVs[k])
			}
		}
		if len(seen) != len(pc.Positions) {
			t.Fatalf("burst reached %d of %d points", len(seen), len(pc.Positions))
		}

		// Stepping keeps each particle's tint through the swap-removals of the particles that expire first.
		e.Step(2 * time.Second)
		if e.Count() == 0 || e.Count() == 200 {
			t.Fatalf("Count after 2s = %d, want some but not all particles expired", e.Count())
		}
		for i := range e.Count() {
			p := e.Particle(i)
			k := pointByPosition(t, pc.Positions, p.Position)
			if p.Color != pc.Colors[k] || p.PointUV != pc.UVs[k] {
				t.Fatalf("after Step, particle on point %d has color %#08x uv %v, want %#08x %v", k, uint32(p.Color), p.PointUV, uint32(pc.Colors[k]), pc.UVs[k])
			}
		}
	})

	t.Run("the collision step keeps the tint", func(t *testing.T) {
		c := cfg
		c.Colliders = []particles.Collider3D{particles.PlaneCollider3D(math3d.Vec3{Y: -100}, math3d.Vec3{Y: 1}, 0, 0)}
		e := particles.NewEmitter3D(c)
		e.Burst(200)
		e.Step(2 * time.Second)
		if e.Count() == 0 || e.Count() == 200 {
			t.Fatalf("Count after 2s = %d, want some but not all particles expired", e.Count())
		}
		for i := range e.Count() {
			p := e.Particle(i)
			k := pointByPosition(t, pc.Positions, p.Position)
			if p.Color != pc.Colors[k] || p.PointUV != pc.UVs[k] {
				t.Fatalf("particle on point %d has color %#08x uv %v, want %#08x %v", k, uint32(p.Color), p.PointUV, uint32(pc.Colors[k]), pc.UVs[k])
			}
		}
	})

	t.Run("point color multiplies the color curve", func(t *testing.T) {
		c := cfg
		c.ColorCurve = particles.ColorCurve{{T: 0, Color: 0x808080ff}, {T: 1, Color: 0x808080ff}}
		e := particles.NewEmitter3D(c)
		e.Burst(50)
		e.Step(time.Millisecond)
		for i := range e.Count() {
			p := e.Particle(i)
			k := pointByPosition(t, pc.Positions, p.Position)
			want := pc.Colors[k]
			mul := func(shift uint) uint32 { return ((uint32(want>>shift)&0xff)*0x80 + 127) / 255 }
			wantRGB := core.Color(mul(24)<<24 | mul(16)<<16 | mul(8)<<8)
			if p.Color&0xffffff00 != wantRGB {
				t.Fatalf("particle on point %d has color %#08x, want rgb %#08x", k, uint32(p.Color), uint32(wantRGB))
			}
		}
	})

	t.Run("point color multiplies a StartColor sample", func(t *testing.T) {
		c := cfg
		c.StartColor = particles.ColorCurve{{T: 0, Color: 0x808080ff}, {T: 1, Color: 0x808080ff}}
		e := particles.NewEmitter3D(c)
		e.Burst(50)
		for i := range e.Count() {
			p := e.Particle(i)
			k := pointByPosition(t, pc.Positions, p.Position)
			want := pc.Colors[k]
			mul := func(shift uint) uint32 { return ((uint32(want>>shift)&0xff)*0x80 + 127) / 255 }
			wantRGB := core.Color(mul(24)<<24 | mul(16)<<16 | mul(8)<<8)
			if p.Color&0xffffff00 != wantRGB {
				t.Fatalf("particle on point %d has color %#08x, want rgb %#08x", k, uint32(p.Color), uint32(wantRGB))
			}
		}
	})

	t.Run("an Emit color override replaces the point color but keeps the uv", func(t *testing.T) {
		e := particles.NewEmitter3D(cfg)
		e.Emit(50, particles.EmitParams3D{Color: 0x102030ff})
		for i := range e.Count() {
			p := e.Particle(i)
			k := pointByPosition(t, pc.Positions, p.Position)
			if p.Color != 0x102030ff || p.PointUV != pc.UVs[k] {
				t.Fatalf("particle on point %d has color %#08x uv %v, want the override and %v", k, uint32(p.Color), p.PointUV, pc.UVs[k])
			}
		}
	})

	t.Run("sampling is deterministic and matches a plain points shape", func(t *testing.T) {
		a := particles.NewEmitter3D(cfg)
		b := particles.NewEmitter3D(cfg)
		plainCfg := cfg
		plainCfg.Shape = particles.Points3D(pc.Positions)
		plain := particles.NewEmitter3D(plainCfg)
		for _, e := range []*particles.Emitter3D{a, b, plain} {
			e.Burst(64)
			e.Step(500 * time.Millisecond)
			e.Burst(32)
		}
		if a.Count() != b.Count() || a.Count() != plain.Count() {
			t.Fatalf("counts %d, %d, %d differ", a.Count(), b.Count(), plain.Count())
		}
		for i := range a.Count() {
			pa, pb, pp := a.Particle(i), b.Particle(i), plain.Particle(i)
			if pa != pb {
				t.Fatalf("particle %d differs between equally seeded emitters: %+v vs %+v", i, pa, pb)
			}
			if pa.Position != pp.Position || pa.Velocity != pp.Velocity || pa.Lifetime != pp.Lifetime {
				t.Fatalf("particle %d placed differently from a plain points shape: %+v vs %+v", i, pa, pp)
			}
		}
	})

	t.Run("switching to a shape without colors spawns untinted particles", func(t *testing.T) {
		e := particles.NewEmitter3D(cfg)
		e.Burst(10)
		c := cfg
		c.Shape = particles.Points3D([]math3d.Vec3{{Y: 9}})
		e.ReloadConfig(c)
		e.Burst(10)
		for i := range e.Count() {
			if p := e.Particle(i); p.Position.Y == 9 && (p.Color != 0xffffffff || p.PointUV != [2]float32{}) {
				t.Fatalf("untinted particle has color %#08x uv %v", uint32(p.Color), p.PointUV)
			}
		}
	})
}

func TestPointCloud3DSanitizesAttributes(t *testing.T) {
	nan := float32(math.NaN())
	s := particles.PointCloud3D(particles.PointCache{
		Positions: []math3d.Vec3{{X: 1}, {X: nan}, {X: 2}},
		Normals:   []math3d.Vec3{{Y: 3}, {Y: 1}, {}},
		Colors:    []core.Color{1, 2},
		UVs:       [][2]float32{{0.5, 0.5}, {0, 0}, {nan, 1}},
	})
	if got := s.Points(); len(got) != 2 || got[0].X != 1 || got[1].X != 2 {
		t.Fatalf("Points = %v", got)
	}
	if got := s.PointNormals(); len(got) != 2 || got[0] != (math3d.Vec3{Y: 1}) || got[1] != (math3d.Vec3{}) {
		t.Fatalf("PointNormals = %v", got)
	}
	if s.PointColors() != nil {
		t.Fatalf("PointColors = %v, want nil for a mismatched length", s.PointColors())
	}
	if got := s.PointUVs(); len(got) != 2 || got[0] != [2]float32{0.5, 0.5} || got[1] != [2]float32{} {
		t.Fatalf("PointUVs = %v", got)
	}
}

func TestConfig3DPointsShapeColorsAndUVsRoundTrip(t *testing.T) {
	src := []byte(`version: 1
shape:
  kind: points
  points:
    - x: 1
    - y: 2
  normals:
    - x: 1
    - y: 1
  colors:
    - "#ff000080"
    - "#00ff00ff"
  uvs:
    - u: 0.25
      v: 0.5
    - {}
`)
	cfg, err := particles.UnmarshalConfig3DYAML(src)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Shape.PointColors(); len(got) != 2 || got[0] != 0xff000080 || got[1] != 0x00ff00ff {
		t.Fatalf("PointColors = %v", got)
	}
	if got := cfg.Shape.PointUVs(); len(got) != 2 || got[0] != [2]float32{0.25, 0.5} || got[1] != [2]float32{} {
		t.Fatalf("PointUVs = %v", got)
	}
	out, err := particles.MarshalConfig3DYAML(cfg)
	if err != nil {
		t.Fatal(err)
	}
	again, err := particles.UnmarshalConfig3DYAML(out)
	if err != nil {
		t.Fatalf("re-load %s: %v", out, err)
	}
	out2, err := particles.MarshalConfig3DYAML(again)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, out2) {
		t.Fatalf("save is not stable:\n%s\n---\n%s", out, out2)
	}
	js, err := particles.MarshalConfig3DJSON(cfg)
	if err != nil {
		t.Fatal(err)
	}
	fromJSON, err := particles.UnmarshalConfig3DJSON(js)
	if err != nil {
		t.Fatalf("JSON %s: %v", js, err)
	}
	if got := fromJSON.Shape.PointColors(); len(got) != 2 || got[0] != 0xff000080 {
		t.Fatalf("JSON PointColors = %v", got)
	}
}

func TestConfig3DPointsShapeRefusesBadAttributes(t *testing.T) {
	cases := []struct {
		name, shape, want string
	}{
		{"colors length", "kind: points\n  points: [{x: 1}]\n  colors: [\"#ffffff\", \"#000000\"]", "2 colors for 1 points"},
		{"uvs length", "kind: points\n  points: [{x: 1}]\n  uvs: [{u: 1}, {v: 1}]", "2 uvs for 1 points"},
		{"cache and points", "kind: points\n  points: [{x: 1}]\n  pointCache: fx/a.pcache", "not both"},
		{"absolute cache path", "kind: points\n  pointCache: /fx/a.pcache", "relative to the asset root"},
		{"escaping cache path", "kind: points\n  pointCache: ../a.pcache", "relative to the asset root"},
		{"backslash cache path", "kind: points\n  pointCache: 'fx\\a.pcache'", "relative to the asset root"},
		{"colors on sphere", "kind: sphere\n  radius: 1\n  colors: [\"#ffffff\"]", "takes only radius"},
		{"cache on mesh", "kind: mesh\n  meshPath: m.glb\n  pointCache: a.pcache", "takes only meshPath"},
		{"unquoted color", "kind: points\n  points: [{x: 1}]\n  colors: [16777215]", "quoted string"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := particles.UnmarshalConfig3DYAML([]byte("version: 1\nshape:\n  " + tc.shape + "\n"))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

const pcacheEmitterYAML = `version: 1
space: world
shape:
  kind: points
  pointCache: fx/embers.pcache
billboard: spherical
blend: alpha
maxParticles: 64
lifetimeMin: 1s
lifetimeMax: 1s
seed: 9
`

func TestLoadConfig3DFSResolvesPointCacheAndRoundTrips(t *testing.T) {
	fsys := fstest.MapFS{
		"fx/embers.particles3d.yaml": {Data: []byte(pcacheEmitterYAML)},
		"fx/embers.pcache":           {Data: []byte(asciiPCache)},
	}
	cfg, err := particles.LoadConfig3DFS(fsys, "fx/embers.particles3d.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Shape.String() != "points" || cfg.Shape.PointCachePath() != "fx/embers.pcache" {
		t.Fatalf("shape = %s from %q", cfg.Shape, cfg.Shape.PointCachePath())
	}
	want := wantASCIIPCache()
	if got := cfg.Shape.Points(); len(got) != 3 || got[2] != want.Positions[2] {
		t.Fatalf("Points = %v", got)
	}
	if got := cfg.Shape.PointNormals(); len(got) != 3 || got[0] != (math3d.Vec3{Y: 1}) {
		t.Fatalf("PointNormals = %v, want unit normals", got)
	}
	if got := cfg.Shape.PointColors(); len(got) != 3 || got[1] != want.Colors[1] {
		t.Fatalf("PointColors = %v", got)
	}

	// Saving writes the reference, not the cache's points, and reads back byte for byte.
	out, err := particles.MarshalConfig3DYAML(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != pcacheEmitterYAML {
		t.Fatalf("saved:\n%s\nwant:\n%s", out, pcacheEmitterYAML)
	}
	fsys["fx/embers.particles3d.yaml"] = &fstest.MapFile{Data: out}
	again, err := particles.LoadConfig3DFS(fsys, "fx/embers.particles3d.yaml")
	if err != nil {
		t.Fatal(err)
	}
	a, b := particles.NewEmitter3D(cfg), particles.NewEmitter3D(again)
	a.Burst(40)
	b.Burst(40)
	for i := range a.Count() {
		pa := a.Particle(i)
		if pa != b.Particle(i) {
			t.Fatalf("particle %d differs after the round trip", i)
		}
		k := pointByPosition(t, want.Positions, pa.Position)
		if pa.Color != want.Colors[k] {
			t.Fatalf("particle on point %d has color %#08x, want %#08x", k, uint32(pa.Color), uint32(want.Colors[k]))
		}
	}

	// The binary form loads to the same shape.
	fsys["fx/embers.pcache"] = &fstest.MapFile{Data: binaryPCache(t, "binary")}
	bin, err := particles.LoadConfig3DFS(fsys, "fx/embers.particles3d.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if got := bin.Shape.PointColors(); len(got) != 3 || got[1] != want.Colors[1] {
		t.Fatalf("binary PointColors = %v", got)
	}
}

func TestLoadConfig3DFSPointCacheKeepsShapeTransform(t *testing.T) {
	const def = `version: 1
space: world
shape:
  kind: points
  offset:
    y: 10
  scale:
    x: 2
    y: 2
    z: 2
  pointCache: fx/embers.pcache
billboard: spherical
blend: alpha
maxParticles: 64
lifetimeMin: 1s
lifetimeMax: 1s
seed: 9
`
	fsys := fstest.MapFS{
		"fx/e.particles3d.yaml": {Data: []byte(def)},
		"fx/embers.pcache":      {Data: []byte(asciiPCache)},
	}
	cfg, err := particles.LoadConfig3DFS(fsys, "fx/e.particles3d.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Shape.Offset != (math3d.Vec3{Y: 10}) || cfg.Shape.Scale != (math3d.Vec3{X: 2, Y: 2, Z: 2}) {
		t.Fatalf("resolved shape offset %v scale %v, want the definition's", cfg.Shape.Offset, cfg.Shape.Scale)
	}
	out, err := particles.MarshalConfig3DYAML(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != def {
		t.Fatalf("saved:\n%s\nwant:\n%s", out, def)
	}
	want := wantASCIIPCache()
	scaled := make([]math3d.Vec3, len(want.Positions))
	for i, p := range want.Positions {
		scaled[i] = p.Scale(2).Add(math3d.Vec3{Y: 10})
	}
	e := particles.NewEmitter3D(cfg)
	e.Burst(20)
	for i := range e.Count() {
		p := e.Particle(i)
		k := pointByPosition(t, scaled, p.Position)
		if p.Color != want.Colors[k] {
			t.Fatalf("particle on point %d has color %#08x, want %#08x", k, uint32(p.Color), uint32(want.Colors[k]))
		}
	}
}

func TestGPUEmitter3DPointColorsMatchCPU(t *testing.T) {
	cfg := particles.Emitter3DConfig{
		Simulation: particles.SimulationGPU,
		Shape: particles.PointCloud3D(particles.PointCache{
			Positions: []math3d.Vec3{{X: 1}, {X: 2}, {X: 3}},
			Colors:    []core.Color{0xff0000ff, 0x00ff0080, 0x3366ccff},
		}),
		MaxParticles: 64,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
		ColorCurve:   particles.ColorCurve{{T: 0, Color: 0xffffffff}, {T: 1, Color: 0x808080ff}},
		Seed:         4136,
	}
	cpu := particles.NewEmitter3D(cfg)
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	g, err := particles.NewGPUEmitter3D(nil, sr.Device(), cfg, particles.GPUEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewGPUEmitter3D: %v", err)
	}
	defer g.Close()
	cpu.Burst(64)
	g.Burst(64)
	cpu.Step(400 * time.Millisecond)
	g.Step(400 * time.Millisecond)
	camRight, camUp := math3d.Vec3Right(), math3d.Vec3Up()
	simulateOnce(t, sr, g, camRight, camUp)
	compareInstances(t, readInstances(t, sr, g), cpu.AppendInstances(nil, camRight, camUp))
}

func TestResolvePointCaches3DErrors(t *testing.T) {
	cfg, err := particles.UnmarshalConfig3DYAML([]byte(pcacheEmitterYAML))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Shape.Points(); got != nil {
		t.Fatalf("UnmarshalConfig3DYAML loaded points %v; it has no assets to read", got)
	}

	err = particles.ResolvePointCaches3D(&cfg, nil)
	if le, ok := loaderr.As(err); !ok || le.Field != "shape.pointCache" || !strings.Contains(err.Error(), "fx/embers.pcache") {
		t.Fatalf("nil reader: err = %v, want a loaderr at shape.pointCache naming the path", err)
	}

	_, err = particles.LoadConfig3DFS(fstest.MapFS{"e.yaml": {Data: []byte(pcacheEmitterYAML)}}, "e.yaml")
	if le, ok := loaderr.As(err); !ok || le.File != "e.yaml" || le.Field != "shape.pointCache" || le.Line != 5 || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing cache: err = %v, want a loaderr at e.yaml:5 shape.pointCache wrapping fs.ErrNotExist", err)
	}

	_, err = particles.LoadConfig3DFS(fstest.MapFS{"e.yaml": {Data: []byte(pcacheEmitterYAML)}, "fx/embers.pcache": {Data: []byte("pcache\n")}}, "e.yaml")
	if err == nil || !strings.Contains(err.Error(), "end_header") {
		t.Fatalf("bad cache: err = %v, want the parse error", err)
	}
}

func TestResolvePointCaches3DSubEmittersDoNotAliasTheCaller(t *testing.T) {
	child := particles.Emitter3DConfig{Shape: particles.PointCacheShape3D("fx/embers.pcache", particles.PointCache{})}
	cfg := particles.Emitter3DConfig{SubEmitters: []particles.SubEmitterRule3D{{Mode: particles.SubEmitterAtStart, Amount: 1, Config: child}}}
	orig := cfg.SubEmitters
	reads := 0
	read := func(p string) ([]byte, error) {
		reads++
		if p != "fx/embers.pcache" {
			t.Fatalf("read %q", p)
		}
		return []byte(asciiPCache), nil
	}
	if err := particles.ResolvePointCaches3D(&cfg, read); err != nil {
		t.Fatal(err)
	}
	if reads != 1 || len(cfg.SubEmitters[0].Config.Shape.Points()) != 3 {
		t.Fatalf("reads = %d, sub-emitter points = %v", reads, cfg.SubEmitters[0].Config.Shape.Points())
	}
	if orig[0].Config.Shape.Points() != nil {
		t.Fatal("ResolvePointCaches3D wrote into the caller's SubEmitters slice")
	}

	bad := particles.Emitter3DConfig{SubEmitters: []particles.SubEmitterRule3D{{Config: child}}}
	err := particles.ResolvePointCaches3D(&bad, nil)
	if le, ok := loaderr.As(err); !ok || le.Field != "subEmitters[0].config.shape.pointCache" {
		t.Fatalf("err = %v, want a loaderr at subEmitters[0].config.shape.pointCache", err)
	}
}

func TestEffectPlayerResolvesInlinePointCaches(t *testing.T) {
	cfg, err := particles.UnmarshalConfig3DYAML([]byte(pcacheEmitterYAML))
	if err != nil {
		t.Fatal(err)
	}
	eff := particles.Effect{Emitters3D: []particles.EffectEmitter3D{{Config: &cfg}}}
	if _, err := particles.NewEffectPlayer(&eff, particles.EffectFiles{}); err == nil || !strings.Contains(err.Error(), "fx/embers.pcache") {
		t.Fatalf("without ReadFile: err = %v, want one naming the point cache", err)
	}
	read := func(p string) ([]byte, error) { return []byte(asciiPCache), nil }
	player, err := particles.NewEffectPlayer(&eff, particles.EffectFiles{ReadFile: read})
	if err != nil {
		t.Fatal(err)
	}
	if got := player.Emitters3D()[0].Shape.PointColors(); len(got) != 3 {
		t.Fatalf("player emitter PointColors = %v", got)
	}
	if eff.Emitters3D[0].Config.Shape.Points() != nil {
		t.Fatal("NewEffectPlayer loaded the point cache into the effect's own config")
	}
}

func TestMeshSurface3DWithNormalsInterpolates(t *testing.T) {
	// One triangle in the XZ plane whose vertex normals tilt outward, as a smooth-shaded mesh's do.
	positions := []math3d.Vec3{{X: 0, Z: 0}, {X: 0, Z: 1}, {X: 1, Z: 0}}
	normals := []math3d.Vec3{{X: -1, Y: 1}, {Z: 1, Y: 1}, {X: 1, Y: 1}}
	smooth := particles.NewMeshSurface3DWithNormals(positions, normals, nil)
	flat := particles.NewMeshSurface3D(positions, nil)
	mk := func(s *particles.MeshSurface3D) *particles.Emitter3D {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:        particles.MeshSurface(s),
			SpeedMin:     1,
			SpeedMax:     1,
			MaxParticles: 200,
			LifetimeMin:  time.Second,
			LifetimeMax:  time.Second,
			Seed:         77,
		})
		e.Burst(200)
		return e
	}
	es, ef := mk(smooth), mk(flat)
	tilted := 0
	for i := range es.Count() {
		ps, pf := es.Particle(i), ef.Particle(i)
		if ps.Position != pf.Position {
			t.Fatalf("particle %d at %v, flat sampling put it at %v", i, ps.Position, pf.Position)
		}
		if pf.Velocity != (math3d.Vec3{Y: 1}) {
			t.Fatalf("flat particle %d velocity %v, want the face normal", i, pf.Velocity)
		}
		// Recompute the barycentric weights from the position to get the expected interpolated normal.
		wB, wC := ps.Position.Z, ps.Position.X
		wA := 1 - wB - wC
		n := normals[0].Scale(wA).Add(normals[1].Scale(wB)).Add(normals[2].Scale(wC))
		want := n.Scale(1 / n.Len())
		if d := ps.Velocity.Sub(want); !(d.Len() <= 1e-4) {
			t.Fatalf("smooth particle %d at %v has velocity %v, want %v", i, ps.Position, ps.Velocity, want)
		}
		if math.Abs(float64(ps.Velocity.Y)-1) > 1e-3 {
			tilted++
		}
	}
	if tilted == 0 {
		t.Fatal("no smooth particle left the face normal")
	}

	// Mismatched normals fall back to the face normal.
	fallback := mk(particles.NewMeshSurface3DWithNormals(positions, normals[:2], nil))
	for i := range fallback.Count() {
		if v := fallback.Particle(i).Velocity; v != (math3d.Vec3{Y: 1}) {
			t.Fatalf("fallback velocity %v, want the face normal", v)
		}
	}
}

func FuzzParsePointCache(f *testing.F) {
	f.Add([]byte(asciiPCache))
	f.Add([]byte("pcache\nformat binary_little_endian 1.0\nelements 1\nproperty float position.x\nproperty float position.y\nproperty float position.z\nend_header\n" + strings.Repeat("\x00", 12)))
	f.Fuzz(func(t *testing.T, data []byte) {
		pc, err := particles.ParsePointCache(data)
		if err != nil {
			return
		}
		n := len(pc.Positions)
		if n == 0 {
			t.Fatal("parsed a cache with no points")
		}
		if (pc.Normals != nil && len(pc.Normals) != n) || (pc.Colors != nil && len(pc.Colors) != n) || (pc.UVs != nil && len(pc.UVs) != n) {
			t.Fatalf("attribute lengths %d/%d/%d for %d points", len(pc.Normals), len(pc.Colors), len(pc.UVs), n)
		}
		for _, p := range pc.Positions {
			if !p.IsFinite() {
				t.Fatalf("non-finite position %v", p)
			}
		}
		e := particles.NewEmitter3D(particles.Emitter3DConfig{Shape: particles.PointCloud3D(pc), MaxParticles: 8})
		e.Burst(8)
	})
}

func TestMarshalConfig3DRefusesInvalidPointCachePath(t *testing.T) {
	for _, path := range []string{"../fx/embers.pcache", "/fx/embers.pcache", `fx\embers.pcache`, "."} {
		cfg := particles.Emitter3DConfig{Shape: particles.PointCacheShape3D(path, particles.PointCache{})}
		if _, err := particles.MarshalConfig3DYAML(cfg); err == nil || !strings.Contains(err.Error(), "pointCache") {
			t.Fatalf("pointCache %q: err = %v, want a pointCache path error instead of a file the loader refuses", path, err)
		}
	}
}
