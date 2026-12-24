package particles_test

import (
	"errors"
	"io/fs"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
)

const meshShape3DYAML = `version: 1
shape:
  kind: mesh
  meshPath: models/rock.glb
maxParticles: 64
lifetimeMin: 1s
lifetimeMax: 1s
seed: 9
`

// liftedTriangle is a unit right triangle in the plane y = 5, starting at x = 10, far from the emitter origin so a particle spawned on it cannot be mistaken for one spawned at the origin.
func liftedTriangle() *particles.MeshSurface3D {
	return particles.NewMeshSurface3D([]math3d.Vec3{{X: 10, Y: 5}, {X: 11, Y: 5}, {X: 10, Y: 5, Z: 1}}, nil)
}

func meshResolver(t *testing.T, want string, surf *particles.MeshSurface3D) particles.Config3DOptions {
	t.Helper()
	return particles.Config3DOptions{ResolveMeshSurface: func(path string) (*particles.MeshSurface3D, error) {
		if path != want {
			t.Errorf("resolved mesh %q, want %q", path, want)
		}
		return surf, nil
	}}
}

// requireSpawnsOnLiftedTriangle bursts cfg and fails unless every particle starts on liftedTriangle.
func requireSpawnsOnLiftedTriangle(t *testing.T, cfg particles.Emitter3DConfig) {
	t.Helper()
	e := particles.NewEmitter3D(cfg)
	e.Burst(32)
	if e.Count() == 0 {
		t.Fatal("mesh emitter spawned no particles")
	}
	for i := range e.Count() {
		p := e.Particle(i).Position
		const eps = 1e-4
		if !(math.Abs(float64(p.Y-5)) <= eps) || !(p.X >= 10-eps) || !(p.X <= 11+eps) || !(p.Z >= -eps) || !(p.Z <= 1+eps) || !(p.X-10+p.Z <= 1+eps) {
			t.Fatalf("particle %d spawned at %v, not on the mesh surface", i, p)
		}
	}
}

func TestLoadConfig3DMeshShapeResolvesSurface(t *testing.T) {
	surf := liftedTriangle()
	opts := meshResolver(t, "models/rock.glb", surf)

	cfg, err := particles.UnmarshalConfig3DYAMLWith([]byte(meshShape3DYAML), opts)
	if err != nil {
		t.Fatalf("UnmarshalConfig3DYAMLWith: %v", err)
	}
	if cfg.Shape.MeshPath() != "models/rock.glb" || cfg.Shape.Surface() != surf {
		t.Fatalf("shape = (%q, %p), want (models/rock.glb, %p)", cfg.Shape.MeshPath(), cfg.Shape.Surface(), surf)
	}
	requireSpawnsOnLiftedTriangle(t, cfg)

	fsys := fstest.MapFS{"fx/rock.particles3d.yaml": {Data: []byte(meshShape3DYAML)}}
	cfg, err = particles.LoadConfig3DFSWith(fsys, "fx/rock.particles3d.yaml", opts)
	if err != nil {
		t.Fatalf("LoadConfig3DFSWith: %v", err)
	}
	requireSpawnsOnLiftedTriangle(t, cfg)

	j, err := particles.MarshalConfig3DJSON(cfg)
	if err != nil {
		t.Fatalf("MarshalConfig3DJSON: %v", err)
	}
	cfg, err = particles.UnmarshalConfig3DJSONWith(j, opts)
	if err != nil {
		t.Fatalf("UnmarshalConfig3DJSONWith: %v", err)
	}
	requireSpawnsOnLiftedTriangle(t, cfg)
}

func TestLoadConfig3DMeshShapeInSubEmitter(t *testing.T) {
	const doc = `version: 1
subEmitters:
  - mode: atStart
    config:
      shape:
        kind: mesh
        meshPath: models/shard.glb
`
	surf := liftedTriangle()
	cfg, err := particles.UnmarshalConfig3DYAMLWith([]byte(doc), meshResolver(t, "models/shard.glb", surf))
	if err != nil {
		t.Fatalf("UnmarshalConfig3DYAMLWith: %v", err)
	}
	if got := cfg.SubEmitters[0].Config.Shape.Surface(); got != surf {
		t.Fatalf("sub-emitter surface = %p, want %p", got, surf)
	}

	_, err = particles.UnmarshalConfig3DYAML([]byte(doc))
	le, ok := loaderr.As(err)
	if !ok || le.Field != "subEmitters[0].config.shape.meshPath" || le.Line != 7 || !strings.Contains(err.Error(), `"models/shard.glb"`) {
		t.Fatalf("unresolved sub-emitter mesh error = %v, want one at subEmitters[0].config.shape.meshPath line 7 naming the path", err)
	}
}

func TestLoadConfig3DMeshShapeErrorsNameThePath(t *testing.T) {
	missing := errors.New("no such model")
	for _, tc := range []struct {
		name    string
		opts    particles.Config3DOptions
		wantErr error
		want    string
	}{
		{"no resolver", particles.Config3DOptions{}, nil, "needs a mesh resolver"},
		{"missing mesh", particles.Config3DOptions{ResolveMeshSurface: func(string) (*particles.MeshSurface3D, error) { return nil, missing }}, missing, "no such model"},
		{"mesh without triangles", particles.Config3DOptions{ResolveMeshSurface: func(string) (*particles.MeshSurface3D, error) {
			return particles.NewMeshSurface3D(nil, nil), nil
		}}, nil, "no triangles"},
		{"nil surface", particles.Config3DOptions{ResolveMeshSurface: func(string) (*particles.MeshSurface3D, error) { return nil, nil }}, nil, "no triangles"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := particles.UnmarshalConfig3DYAMLWith([]byte(meshShape3DYAML), tc.opts)
			if err == nil {
				t.Fatal("loaded a mesh shape whose surface did not resolve")
			}
			if !strings.Contains(err.Error(), `"models/rock.glb"`) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one naming models/rock.glb and saying %q", err, tc.want)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want it to wrap %v", err, tc.wantErr)
			}
			le, ok := loaderr.As(err)
			if !ok || le.Field != "shape.meshPath" || le.Line != 4 {
				t.Fatalf("error = %#v, want a loaderr.Error at shape.meshPath line 4", err)
			}
		})
	}

	fsys := fstest.MapFS{"fx/rock.particles3d.yaml": {Data: []byte(meshShape3DYAML)}}
	if _, err := particles.LoadConfig3DFS(fsys, "fx/rock.particles3d.yaml"); err == nil || !strings.Contains(err.Error(), "fx/rock.particles3d.yaml:4") || !strings.Contains(err.Error(), `"models/rock.glb"`) {
		t.Fatalf("LoadConfig3DFS error = %v, want one at fx/rock.particles3d.yaml:4 naming models/rock.glb", err)
	}
	j, err := particles.MarshalConfig3DJSON(particles.Emitter3DConfig{Shape: particles.MeshShape3D("models/rock.glb", liftedTriangle())})
	if err != nil {
		t.Fatalf("MarshalConfig3DJSON: %v", err)
	}
	if _, err := particles.UnmarshalConfig3DJSON(j); err == nil || !strings.Contains(err.Error(), `"models/rock.glb"`) {
		t.Fatalf("UnmarshalConfig3DJSON error = %v, want one naming models/rock.glb", err)
	}
}

func TestConfig3DMeshShapeNeedsMeshPath(t *testing.T) {
	if _, err := particles.UnmarshalConfig3DYAMLWith([]byte("version: 1\nshape:\n  kind: mesh\n"), meshResolver(t, "", liftedTriangle())); err == nil || !strings.Contains(err.Error(), "needs meshPath") {
		t.Fatalf("mesh shape without meshPath error = %v, want one saying it needs meshPath", err)
	}
	for _, shape := range []particles.Shape3D{particles.MeshSurface(liftedTriangle()), particles.MeshShape3D("", liftedTriangle())} {
		_, err := particles.MarshalConfig3DYAML(particles.Emitter3DConfig{Shape: shape})
		if le, ok := loaderr.As(err); !ok || le.Field != "shape.meshPath" {
			t.Fatalf("saving a mesh shape without meshPath: error = %v, want one at shape.meshPath", err)
		}
	}
}

// TestSaveLoadConfig3DMeshShapeKeepsEmitting is the round trip of #4135: an emitter built in code with MeshShape3D(path, surface), saved and loaded back with a resolver, still emits from the mesh.
func TestSaveLoadConfig3DMeshShapeKeepsEmitting(t *testing.T) {
	surf := liftedTriangle()
	cfg := particles.Emitter3DConfig{
		Shape:        particles.MeshShape3D("models/rock.glb", surf),
		MaxParticles: 64,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
		Seed:         3,
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "rock.particles3d.yaml")
	if err := particles.SaveConfig3DFile(file, cfg); err != nil {
		t.Fatalf("SaveConfig3DFile: %v", err)
	}
	got, err := particles.LoadConfig3DFileWith(file, meshResolver(t, "models/rock.glb", surf))
	if err != nil {
		t.Fatalf("LoadConfig3DFileWith: %v", err)
	}
	requireSpawnsOnLiftedTriangle(t, got)
	if _, err := particles.LoadConfig3DFile(file); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("LoadConfig3DFile without a resolver: error = %v, want a mesh resolver error", err)
	}
}

func TestEffectPlayerResolvesInlineMeshShape(t *testing.T) {
	const doc = `version: 1
emitters3d:
  - config:
      shape:
        kind: mesh
        meshPath: models/rock.glb
      maxParticles: 64
      lifetimeMin: 1s
      lifetimeMax: 1s
`
	e, err := particles.UnmarshalEffectYAML([]byte(doc))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML: %v", err)
	}
	if _, err := particles.NewEffectPlayer(&e, particles.EffectFiles{}); err == nil || !strings.Contains(err.Error(), `"models/rock.glb"`) || !strings.Contains(err.Error(), "emitters3d[0].config.shape.meshPath") {
		t.Fatalf("NewEffectPlayer without MeshSurface3D: error = %v, want one naming models/rock.glb at emitters3d[0].config.shape.meshPath", err)
	}
	surf := liftedTriangle()
	p, err := particles.NewEffectPlayer(&e, particles.EffectFiles{MeshSurface3D: meshResolver(t, "models/rock.glb", surf).ResolveMeshSurface})
	if err != nil {
		t.Fatalf("NewEffectPlayer: %v", err)
	}
	if e.Emitters3D[0].Config.Shape.Surface() != nil {
		t.Fatal("NewEffectPlayer changed the effect's inline config")
	}
	em := p.Emitters3D()[0]
	em.Burst(16)
	for i := range em.Count() {
		if pos := em.Particle(i).Position; !(math.Abs(float64(pos.Y-5)) <= 1e-4) || !(pos.X >= 10-1e-4) {
			t.Fatalf("particle %d spawned at %v, not on the mesh surface", i, pos)
		}
	}
	if em.Count() == 0 {
		t.Fatal("effect mesh emitter spawned no particles")
	}
}

// TestLoadConfig3DMeshShapeKeepsShapeTransform checks that resolving a mesh shape's surface keeps the offset, rotation and scale the definition gives the shape.
func TestLoadConfig3DMeshShapeKeepsShapeTransform(t *testing.T) {
	const doc = `version: 1
shape:
  kind: mesh
  meshPath: models/rock.glb
  offset: {x: 100}
  rotation: {w: 1}
  scale: {x: 2, y: 1, z: 1}
maxParticles: 64
lifetimeMin: 1s
lifetimeMax: 1s
seed: 9
`
	cfg, err := particles.UnmarshalConfig3DYAMLWith([]byte(doc), meshResolver(t, "models/rock.glb", liftedTriangle()))
	if err != nil {
		t.Fatalf("UnmarshalConfig3DYAMLWith: %v", err)
	}
	if got := cfg.Shape; got.Offset != (math3d.Vec3{X: 100}) || got.Rotation != (math3d.Quat{W: 1}) || got.Scale != (math3d.Vec3{X: 2, Y: 1, Z: 1}) {
		t.Fatalf("shape transform = offset %v rotation %v scale %v, want offset (100, 0, 0), identity rotation, scale (2, 1, 1)", got.Offset, got.Rotation, got.Scale)
	}
	e := particles.NewEmitter3D(cfg)
	e.Burst(32)
	if e.Count() == 0 {
		t.Fatal("mesh emitter spawned no particles")
	}
	for i := range e.Count() {
		if x := e.Particle(i).Position.X; !(x >= 120-1e-3) || !(x <= 122+1e-3) {
			t.Fatalf("particle %d spawned at x = %g, want the scaled and offset triangle in [120, 122]", i, x)
		}
	}
}
