package particles_test

import (
	"bytes"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
)

// linearField returns a vector field over [-2, 2]^3 whose samples follow fieldAt, which trilinear interpolation reproduces exactly.
func linearField(n int) *particles.VectorField3D {
	f := &particles.VectorField3D{
		Min:   math3d.Vec3{X: -2, Y: -2, Z: -2},
		Max:   math3d.Vec3{X: 2, Y: 2, Z: 2},
		SizeX: n, SizeY: n, SizeZ: n,
		Vectors: make([]math3d.Vec3, n*n*n),
	}
	step := 4 / float32(n-1)
	for z := range n {
		for y := range n {
			for x := range n {
				p := math3d.Vec3{X: -2 + float32(x)*step, Y: -2 + float32(y)*step, Z: -2 + float32(z)*step}
				f.Vectors[(z*n+y)*n+x] = fieldAt(p)
			}
		}
	}
	return f
}

func fieldAt(p math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{X: 1 + p.Y, Y: 0.5 * p.Z, Z: 2 - p.X}
}

// accelAt returns the acceleration attractor gives a resting particle at p, measured over one short step.
func accelAt(t *testing.T, a particles.Attractor3D, p math3d.Vec3) math3d.Vec3 {
	t.Helper()
	const dt = 10 * time.Millisecond
	e := particles.NewEmitter3D(particles.Emitter3DConfig{
		Position:     p,
		MaxParticles: 1,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
		Attractors:   []particles.Attractor3D{a},
	})
	e.Burst(1)
	e.Step(dt)
	if e.Count() != 1 {
		t.Fatalf("emitter has %d particles, want 1", e.Count())
	}
	return e.Particle(0).Velocity.Scale(1 / float32(dt.Seconds()))
}

func vecNear(a, b math3d.Vec3, tol float32) bool {
	return a.Sub(b).Len() <= tol*max(1, b.Len())
}

func TestVectorFieldAttractorRotatedWithoutSizeSamplesInItsFrame(t *testing.T) {
	rot := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1, Y: 2, Z: -1}.Norm(), 0.9)
	pivot := math3d.Vec3{X: 0.3, Y: -0.2, Z: 0.1}
	p := math3d.Vec3{X: 0.7, Y: 0.4, Z: -0.5}
	// The point the rotated field reads: p moved into the attractor's unrotated frame about its Position.
	inv := pivot.Add(rot.Inverse().RotateVec3(p.Sub(pivot)))

	cases := map[string]func() particles.Attractor3D{
		"grid": func() particles.Attractor3D {
			return particles.VectorFieldAttractor3D(pivot, math3d.Vec3{}, linearField(5), 3)
		},
		"callback": func() particles.Attractor3D {
			return particles.Attractor3D{Kind: particles.Attractor3DVectorField, Position: pivot, Strength: 3, VectorFieldFn: fieldAt}
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			rotated := build()
			rotated.Rotation = rot
			got := accelAt(t, rotated, p)
			unrotated := accelAt(t, build(), inv)
			want := rot.RotateVec3(unrotated)
			if !vecNear(got, want, 1e-4) {
				t.Fatalf("rotated attractor at %v = %v, want the unrotated field at %v (%v) rotated: %v", p, got, inv, unrotated, want)
			}
			if exact := rot.RotateVec3(fieldAt(inv)).Scale(3); !vecNear(got, exact, 1e-4) {
				t.Fatalf("rotated attractor at %v = %v, want %v", p, got, exact)
			}
		})
	}
}

func TestVectorFieldAttractorSizedAndUnsizedAgreeInsideBounds(t *testing.T) {
	rot := math3d.QuatFromAxisAngle(math3d.Vec3Up(), 1.2)
	p := math3d.Vec3{X: 0.5, Y: 0.25, Z: -0.4}
	unsized := particles.VectorFieldAttractor3D(math3d.Vec3{}, math3d.Vec3{}, linearField(5), 2)
	unsized.Rotation = rot
	sized := particles.VectorFieldAttractor3D(math3d.Vec3{}, math3d.Vec3{X: 3, Y: 3, Z: 3}, linearField(5), 2)
	sized.Rotation = rot
	if a, b := accelAt(t, unsized, p), accelAt(t, sized, p); !vecNear(a, b, 1e-5) {
		t.Fatalf("unsized rotated field gives %v, sized one gives %v at the same point", a, b)
	}
}

func uniformField(v math3d.Vec3) *particles.VectorField3D {
	f := &particles.VectorField3D{
		Min:   math3d.Vec3{X: -5, Y: -5, Z: -5},
		Max:   math3d.Vec3{X: 5, Y: 5, Z: 5},
		SizeX: 2, SizeY: 2, SizeZ: 2,
		Vectors: make([]math3d.Vec3, 8),
	}
	for i := range f.Vectors {
		f.Vectors[i] = v
	}
	return f
}

func TestVectorFieldTightnessOneSetsFieldVelocityInOneStep(t *testing.T) {
	att := particles.VectorFieldAttractor3D(math3d.Vec3{}, math3d.Vec3{}, uniformField(math3d.Vec3{X: 3, Y: -1, Z: 2}), 2)
	att.Tightness = 1
	e := particles.NewEmitter3D(particles.Emitter3DConfig{
		Position:     math3d.Vec3{X: 0.5, Y: -0.75, Z: 1},
		Direction:    math3d.Vec3{X: 1},
		SpeedMin:     7,
		SpeedMax:     7,
		Gravity:      math3d.Vec3{Y: -9.8},
		Drag:         0.5,
		MaxParticles: 1,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
		Attractors:   []particles.Attractor3D{att},
	})
	e.Burst(1)
	e.Step(time.Second / 60)
	want := math3d.Vec3{X: 6, Y: -2, Z: 4}
	if got := e.Particle(0).Velocity; got != want {
		t.Fatalf("velocity after one step with tightness 1 = %v, want the field velocity %v", got, want)
	}
}

func TestVectorFieldTightnessBlendsIndependentOfStepSize(t *testing.T) {
	field := math3d.Vec3{X: 4, Z: -2}
	run := func(steps int, dt time.Duration) math3d.Vec3 {
		att := particles.VectorFieldAttractor3D(math3d.Vec3{}, math3d.Vec3{}, uniformField(field), 1)
		att.Tightness = 0.5
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Direction:    math3d.Vec3{Y: 1},
			SpeedMin:     6,
			SpeedMax:     6,
			MaxParticles: 1,
			LifetimeMin:  time.Second,
			LifetimeMax:  time.Second,
			Attractors:   []particles.Attractor3D{att},
		})
		e.Burst(1)
		for range steps {
			e.Step(dt)
		}
		return e.Particle(0).Velocity
	}
	v0 := math3d.Vec3{Y: 6}
	want := v0.Add(field.Sub(v0).Scale(0.5))
	one := run(1, time.Second/60)
	if !vecNear(one, want, 1e-5) {
		t.Fatalf("tightness 0.5 over 1/60 s gives %v, want half way to the field: %v", one, want)
	}
	if two := run(2, time.Second/120); !vecNear(two, one, 1e-4) {
		t.Fatalf("two 1/120 s steps give %v, one 1/60 s step gives %v", two, one)
	}
}

func TestVectorFieldTightnessLeavesParticlesOutsideTheField(t *testing.T) {
	att := particles.VectorFieldAttractor3D(math3d.Vec3{}, math3d.Vec3{X: 2, Y: 2, Z: 2}, uniformField(math3d.Vec3{X: 3}), 1)
	att.Tightness = 1
	e := particles.NewEmitter3D(particles.Emitter3DConfig{
		Position:     math3d.Vec3{Y: 4},
		Direction:    math3d.Vec3{Y: 1},
		SpeedMin:     2,
		SpeedMax:     2,
		MaxParticles: 1,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
		Attractors:   []particles.Attractor3D{att},
	})
	e.Burst(1)
	for range 10 {
		e.Step(time.Second / 60)
	}
	if got := e.Particle(0).Velocity; got != (math3d.Vec3{Y: 2}) {
		t.Fatalf("particle outside the field's bounds has velocity %v, want it unchanged", got)
	}
}

func TestVectorFieldTightnessInLocalSpaceRotatesIntoTheEmitterFrame(t *testing.T) {
	rot := math3d.QuatFromAxisAngle(math3d.Vec3Up(), math.Pi/2)
	field := math3d.Vec3{X: 3, Y: 1}
	att := particles.VectorFieldAttractor3D(math3d.Vec3{}, math3d.Vec3{}, uniformField(field), 1)
	att.Tightness = 1
	e := particles.NewEmitter3D(particles.Emitter3DConfig{
		Space:        particles.SpaceLocal,
		Rotation:     rot,
		MaxParticles: 1,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
		Attractors:   []particles.Attractor3D{att},
	})
	e.Burst(1)
	e.Step(time.Second / 60)
	world := rot.RotateVec3(e.Particle(0).Velocity)
	if !vecNear(world, field, 1e-5) {
		t.Fatalf("local-space particle's world velocity = %v, want the field velocity %v", world, field)
	}
}

// slabSDF returns a grid over [-2, 2]^3 whose distance is the local y coordinate: solid below y = 0.
func slabSDF() *particles.SDFGrid3D {
	g := &particles.SDFGrid3D{
		Min:   math3d.Vec3{X: -2, Y: -2, Z: -2},
		Max:   math3d.Vec3{X: 2, Y: 2, Z: 2},
		SizeX: 3, SizeY: 3, SizeZ: 3,
		Distances: make([]float32, 27),
	}
	for z := range 3 {
		for y := range 3 {
			for x := range 3 {
				g.Distances[(z*3+y)*3+x] = -2 + float32(y)*2
			}
		}
	}
	return g
}

func TestSDFGridColliderFollowsItsTransform(t *testing.T) {
	// Rotating +Y onto -X, moving to x = 5 and scaling by 2 turns the slab into a wall whose surface is the plane x = 5, solid toward +X, spanning x in [1, 9] and y, z in [-4, 4].
	col := particles.SDFGridCollider3D(slabSDF(), 0, 0)
	col.Position = math3d.Vec3{X: 5}
	col.Rotation = math3d.QuatFromAxisAngle(math3d.Vec3UnitZ(), math.Pi/2)
	col.Scale = 2
	e := particles.NewEmitter3D(particles.Emitter3DConfig{
		Position:        math3d.Vec3{X: 3, Y: 0.5, Z: -1},
		Direction:       math3d.Vec3{X: 1},
		SpeedMin:        10,
		SpeedMax:        10,
		CollisionRadius: 0.5,
		MaxParticles:    1,
		LifetimeMin:     time.Second,
		LifetimeMax:     time.Second,
		Colliders:       []particles.Collider3D{col},
	})
	e.Burst(1)
	maxX := float32(-1)
	for range 30 {
		e.Step(time.Second / 60)
		maxX = max(maxX, e.Particle(0).Position.X)
	}
	got := e.Particle(0)
	if !(maxX <= 4.5+1e-3) {
		t.Fatalf("particle reached x = %v, past the moved surface at x = 5 less its 0.5 radius", maxX)
	}
	// The swept contact is refined to 1/64 of a step (about 0.003 here).
	if !(math.Abs(float64(got.Position.X-4.5)) <= 0.005) || !(got.Velocity.X <= 1e-3) {
		t.Fatalf("particle rests at %v with velocity %v, want it stopped against the wall at x = 4.5", got.Position, got.Velocity)
	}
}

func TestSDFFuncColliderFollowsItsTransform(t *testing.T) {
	col := particles.SDFCollider3D(func(p math3d.Vec3) float32 { return p.Len() - 1 }, 0, 0)
	col.Position = math3d.Vec3{X: -6, Y: 1}
	col.Scale = 3
	e := particles.NewEmitter3D(particles.Emitter3DConfig{
		Position:     math3d.Vec3{X: -6, Y: 8},
		Direction:    math3d.Vec3{Y: -1},
		SpeedMin:     12,
		SpeedMax:     12,
		MaxParticles: 1,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
		Colliders:    []particles.Collider3D{col},
	})
	e.Burst(1)
	for range 40 {
		e.Step(time.Second / 60)
	}
	if y := e.Particle(0).Position.Y; !(math.Abs(float64(y-4)) <= 0.05) {
		t.Fatalf("particle stops at y = %v, want the top of the sphere of radius 3 at (-6, 1): 4", y)
	}
}

func TestVectorFieldFileOf128CubedLoads(t *testing.T) {
	for _, enc := range []particles.FieldEncoding3D{particles.FieldFloat32, particles.FieldFloat16} {
		t.Run(enc.String(), func(t *testing.T) {
			const n = 128
			f := &particles.VectorField3D{
				Min: math3d.Vec3{X: -8, Y: -8, Z: -8}, Max: math3d.Vec3{X: 8, Y: 8, Z: 8},
				SizeX: n, SizeY: n, SizeZ: n,
				File: "fields/wind.vf.bin", Encoding: enc,
				Vectors: make([]math3d.Vec3, n*n*n),
			}
			for z := range n {
				for y := range n {
					for x := range n {
						// Multiples of 1/8 below 16 are exact in float16.
						f.Vectors[(z*n+y)*n+x] = math3d.Vec3{X: float32(x) / 8, Y: -float32(y) / 8, Z: float32(z%7) / 8}
					}
				}
			}
			blob, err := f.MarshalBinary()
			if err != nil {
				t.Fatal(err)
			}
			if want := n * n * n * 3 * map[particles.FieldEncoding3D]int{particles.FieldFloat32: 4, particles.FieldFloat16: 2}[enc]; len(blob) != want {
				t.Fatalf("encoded %d bytes, want %d", len(blob), want)
			}
			cfg := particles.Emitter3DConfig{
				MaxParticles: 8,
				LifetimeMin:  time.Second,
				LifetimeMax:  time.Second,
				Attractors:   []particles.Attractor3D{particles.VectorFieldAttractor3D(math3d.Vec3{}, math3d.Vec3{}, f, 1)},
			}
			data, err := particles.MarshalConfig3DYAML(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(data, []byte("vectors:")) || !bytes.Contains(data, []byte("file: fields/wind.vf.bin")) {
				t.Fatalf("YAML does not reference the field file instead of listing it:\n%s", data[:min(len(data), 600)])
			}

			// LoadConfig3DFile resolves field files against the working directory, the asset root of a game run from its project directory.
			root := t.TempDir()
			writeFile(t, filepath.Join(root, "fields", "wind.vf.bin"), blob)
			writeFile(t, filepath.Join(root, "effects", "wind.particles3d.yaml"), data)
			t.Chdir(root)

			got, err := particles.LoadConfig3DFile(filepath.Join("effects", "wind.particles3d.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			gf := got.Attractors[0].VectorField
			if gf.File != f.File || gf.Encoding != enc || len(gf.Vectors) != len(f.Vectors) {
				t.Fatalf("loaded field %s %v with %d vectors, want %s %v with %d", gf.File, gf.Encoding, len(gf.Vectors), f.File, enc, len(f.Vectors))
			}
			for i := range f.Vectors {
				if gf.Vectors[i] != f.Vectors[i] {
					t.Fatalf("vector %d = %v, want %v", i, gf.Vectors[i], f.Vectors[i])
				}
			}
			again, err := particles.MarshalConfig3DYAML(got)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(again, data) {
				t.Fatalf("saving the loaded config changed its YAML:\n%s\nwant:\n%s", again, data)
			}
		})
	}
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

const fieldFileYAML = `version: 1
space: world
shape:
  kind: point
billboard: spherical
blend: alpha
maxParticles: 4
colliders:
  - kind: sdf
    position:
      x: 1
    rotation:
      y: 1
    scale: 2
    sdf:
      min:
        x: -1
        y: -1
        z: -1
      max:
        x: 1
        y: 1
        z: 1
      sizeX: 2
      sizeY: 2
      sizeZ: 2
      file: fields/rock.sdf.bin
      encoding: float16
attractors:
  - kind: vectorField
    strength: 1.5
    tightness: 0.25
    vectorField:
      min:
        x: -1
        y: -1
        z: -1
      max:
        x: 1
        y: 1
        z: 1
      sizeX: 2
      sizeY: 2
      sizeZ: 2
      file: fields/wind.vf.bin
subEmitters:
  - mode: atEnd
    config:
      space: world
      shape:
        kind: point
      billboard: spherical
      blend: alpha
      maxParticles: 2
      attractors:
        - kind: vectorField
          strength: 1
          vectorField:
            min:
              x: -1
              y: -1
              z: -1
            max:
              x: 1
              y: 1
              z: 1
            sizeX: 2
            sizeY: 2
            sizeZ: 2
            file: fields/wind.vf.bin
`

func fieldFiles(t *testing.T) fstest.MapFS {
	t.Helper()
	vf := &particles.VectorField3D{SizeX: 2, SizeY: 2, SizeZ: 2, Vectors: make([]math3d.Vec3, 8)}
	for i := range vf.Vectors {
		vf.Vectors[i] = math3d.Vec3{X: float32(i), Y: 0.5, Z: -1}
	}
	vblob, err := vf.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	g := &particles.SDFGrid3D{SizeX: 2, SizeY: 2, SizeZ: 2, Encoding: particles.FieldFloat16, Distances: []float32{-1, -0.5, 0, 0.25, 0.5, 1, 1.5, 2}}
	gblob, err := g.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	return fstest.MapFS{
		"effects/rock.particles3d.yaml": {Data: []byte(fieldFileYAML)},
		"fields/wind.vf.bin":            {Data: vblob},
		"fields/rock.sdf.bin":           {Data: gblob},
	}
}

func TestFieldFileReferencesRoundTripAndLoadFromTheProjectRoot(t *testing.T) {
	cfg, err := particles.UnmarshalConfig3DYAML([]byte(fieldFileYAML))
	if err != nil {
		t.Fatal(err)
	}
	if vf := cfg.Attractors[0].VectorField; vf.File != "fields/wind.vf.bin" || vf.Vectors != nil {
		t.Fatalf("decoded vector field %+v, want an unloaded file reference", vf)
	}
	out, err := particles.MarshalConfig3DYAML(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != fieldFileYAML {
		t.Fatalf("round trip changed the YAML:\n%s\nwant:\n%s", out, fieldFileYAML)
	}

	shared := cfg
	if err := particles.LoadFieldFiles3D(fieldFiles(t), &cfg); err != nil {
		t.Fatal(err)
	}
	if shared.Attractors[0].VectorField.Vectors != nil || shared.SubEmitters[0].Config.Attractors[0].VectorField.Vectors != nil || shared.Colliders[0].SDF.Distances != nil {
		t.Fatal("LoadFieldFiles3D changed another copy of the config")
	}
	if got := cfg.Attractors[0].VectorField.Vectors[5]; got != (math3d.Vec3{X: 5, Y: 0.5, Z: -1}) {
		t.Fatalf("vector 5 = %v", got)
	}
	if got := cfg.SubEmitters[0].Config.Attractors[0].VectorField.Vectors[7]; got != (math3d.Vec3{X: 7, Y: 0.5, Z: -1}) {
		t.Fatalf("sub-emitter vector 7 = %v", got)
	}
	if got := cfg.Colliders[0].SDF.Distances; len(got) != 8 || got[3] != 0.25 || got[7] != 2 {
		t.Fatalf("SDF distances = %v", got)
	}

	fromFS, err := particles.LoadConfig3DFS(fieldFiles(t), "effects/rock.particles3d.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(fromFS.Colliders[0].SDF.Distances) != 8 || len(fromFS.Attractors[0].VectorField.Vectors) != 8 {
		t.Fatal("LoadConfig3DFS did not load the field files from the FS root")
	}
}

func TestFieldFileErrors(t *testing.T) {
	files := fieldFiles(t)
	short := fstest.MapFS{"fields/wind.vf.bin": {Data: files["fields/wind.vf.bin"].Data[:10]}, "fields/rock.sdf.bin": files["fields/rock.sdf.bin"]}
	cfg, err := particles.UnmarshalConfig3DYAML([]byte(fieldFileYAML))
	if err != nil {
		t.Fatal(err)
	}
	if err := particles.LoadFieldFiles3D(short, &cfg); err == nil || !strings.Contains(err.Error(), "has 10 bytes, want 96") {
		t.Fatalf("short field file: err = %v", err)
	}
	if err := particles.LoadFieldFiles3D(fstest.MapFS{}, &cfg); err == nil || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing field file: err = %v", err)
	}
	// The vector field loads before the missing SDF file fails; the failed call must not leave it loaded.
	noSDF := fstest.MapFS{"fields/wind.vf.bin": files["fields/wind.vf.bin"]}
	if err := particles.LoadFieldFiles3D(noSDF, &cfg); err == nil || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing SDF file: err = %v", err)
	}
	if cfg.Attractors[0].VectorField.Vectors != nil {
		t.Fatal("LoadFieldFiles3D changed cfg although it failed")
	}

	refused := map[string][2]string{
		"file and vectors": {"      file: fields/wind.vf.bin\n", "      file: fields/wind.vf.bin\n      vectors:\n        - x: 1\n"},
		"encoding alone":   {"      file: fields/wind.vf.bin\n", "      encoding: float16\n"},
		"unknown encoding": {"      encoding: float16\n", "      encoding: float64\n"},
		"escaping path":    {"      file: fields/rock.sdf.bin\n", "      file: ../rock.sdf.bin\n"},
		"tightness > 1":    {"    tightness: 0.25\n", "    tightness: 1.5\n"},
	}
	for name, edit := range refused {
		t.Run(name, func(t *testing.T) {
			doc := strings.Replace(fieldFileYAML, edit[0], edit[1], 1)
			if doc == fieldFileYAML {
				t.Fatalf("edit %q matched nothing", edit[0])
			}
			if _, err := particles.UnmarshalConfig3DYAML([]byte(doc)); err == nil {
				t.Fatalf("UnmarshalConfig3DYAML accepted:\n%s", doc)
			}
		})
	}

	sphere := particles.SphereAttractor3D(math3d.Vec3{}, 1, 1, 0)
	sphere.Tightness = 0.5
	if _, err := particles.MarshalConfig3DYAML(particles.Emitter3DConfig{Attractors: []particles.Attractor3D{sphere}}); err == nil {
		t.Fatal("tightness on a sphere attractor was accepted")
	}
	box := particles.BoxCollider3D(math3d.Vec3{}, math3d.Vec3{X: 1, Y: 1, Z: 1}, 0, 0)
	box.Scale = 2
	if _, err := particles.MarshalConfig3DYAML(particles.Emitter3DConfig{Colliders: []particles.Collider3D{box}}); err == nil {
		t.Fatal("scale on a box collider was accepted")
	}
}

func TestFieldFloat16Encoding(t *testing.T) {
	g := &particles.SDFGrid3D{SizeX: 2, SizeY: 2, SizeZ: 2, Encoding: particles.FieldFloat16,
		Distances: []float32{0, -2, 65504, -65504, 0.1, 1e-6, 6.1035156e-05, 1.0009766}}
	blob, err := g.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	if len(blob) != 16 {
		t.Fatalf("encoded %d bytes, want 16", len(blob))
	}
	back := &particles.SDFGrid3D{SizeX: 2, SizeY: 2, SizeZ: 2, Encoding: particles.FieldFloat16}
	if err := back.UnmarshalBinary(blob); err != nil {
		t.Fatal(err)
	}
	// 0.1 rounds to the nearest half, 1e-6 to the nearest subnormal (17 * 2^-24); the others are exact halves.
	want := []float32{0, -2, 65504, -65504, 0.099975586, 17.0 / (1 << 24), 6.1035156e-05, 1.0009766}
	for i := range want {
		if back.Distances[i] != want[i] {
			t.Fatalf("distance %d = %v, want %v", i, back.Distances[i], want[i])
		}
	}
	g.Distances[2] = 70000
	if _, err := g.MarshalBinary(); err == nil {
		t.Fatal("70000 was encoded as float16")
	}
}

func TestEffectPlayerLoadsFieldFilesOfInline3DConfigs(t *testing.T) {
	cfg, err := particles.UnmarshalConfig3DYAML([]byte(fieldFileYAML))
	if err != nil {
		t.Fatal(err)
	}
	fx := particles.Effect{Emitters3D: []particles.EffectEmitter3D{{Config: &cfg}}}
	if _, err := particles.NewEffectPlayer(&fx, particles.EffectFiles{}); err == nil {
		t.Fatal("NewEffectPlayer without ReadFile accepted an inline config that names a field file")
	}
	files := fieldFiles(t)
	player, err := particles.NewEffectPlayer(&fx, particles.EffectFiles{ReadFile: func(name string) ([]byte, error) { return fs.ReadFile(files, name) }})
	if err != nil {
		t.Fatal(err)
	}
	em := player.Emitters3D()[0]
	if len(em.Attractors[0].VectorField.Vectors) != 8 || len(em.Colliders[0].SDF.Distances) != 8 {
		t.Fatal("NewEffectPlayer did not load the field files of an inline 3D config")
	}
	if cfg.Attractors[0].VectorField.Vectors != nil {
		t.Fatal("NewEffectPlayer changed the effect's inline config")
	}
}
