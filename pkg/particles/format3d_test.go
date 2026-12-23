package particles_test

import (
	"bytes"
	"encoding/json"
	"math"
	"path/filepath"
	"reflect"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/core"
)

func sampleConfig3D() particles.Emitter3DConfig {
	return particles.Emitter3DConfig{
		Position:           math3d.Vec3{X: 1, Y: 2, Z: -3},
		Direction:          math3d.Vec3{X: 0, Y: 1, Z: 0},
		Up:                 math3d.Vec3{X: 0, Y: 0, Z: 1},
		Rotation:           math3d.QuatFromAxisAngle(math3d.Vec3Up(), 0.5),
		Space:              particles.SpaceLocal,
		Shape:              particles.Cone(1.5, 0.4),
		Billboard:          particles.BillboardStretched,
		Blend:              particles.BlendAdditive,
		StretchFactor:      0.08,
		Axis:               math3d.Vec3Up(),
		Rate:               500,
		MaxParticles:       10000,
		LifetimeMin:        300 * time.Millisecond,
		LifetimeMax:        900 * time.Millisecond,
		SpeedMin:           2,
		SpeedMax:           8,
		Spread:             0.25,
		Drag:               0.4,
		Gravity:            math3d.Vec3{Y: -9.8},
		SizeMin:            0.1,
		SizeMax:            0.35,
		InitialRotationMin: 0,
		InitialRotationMax: 3.14,
		RotationSpeedMin:   -1.5,
		RotationSpeedMax:   1.5,
		SizeCurve: particles.FloatCurve{
			{T: 0, Value: 0.5},
			{T: 1, Value: 0},
		},
		AlphaCurve: particles.FloatCurve{
			{T: 0, Value: 1},
			{T: 1, Value: 0},
		},
		RotationCurve: particles.FloatCurve{
			{T: 0, Value: 0},
			{T: 1, Value: 0.5},
		},
		ColorCurve: particles.ColorCurve{
			{T: 0, Color: core.RGBA(0xffcc33, 1)},
			{T: 1, Color: core.RGBA(0xff2200, 0)},
		},
		Color: core.RGBA(0xff8800, 1),
		Seed:  280,
	}
}

func TestConfig3DYAMLRoundTripDeterministic(t *testing.T) {
	cfg := sampleConfig3D()

	data1, err := particles.MarshalConfig3DYAML(cfg)
	if err != nil {
		t.Fatalf("MarshalConfig3DYAML: %v", err)
	}
	got, err := particles.UnmarshalConfig3DYAML(data1)
	if err != nil {
		t.Fatalf("UnmarshalConfig3DYAML: %v\n%s", err, data1)
	}
	if !reflect.DeepEqual(got, cfg) {
		t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", got, cfg)
	}
	data2, err := particles.MarshalConfig3DYAML(got)
	if err != nil {
		t.Fatalf("second MarshalConfig3DYAML: %v", err)
	}
	if !bytes.Equal(data1, data2) {
		t.Fatalf("YAML round-trip changed bytes:\n--- first ---\n%s\n--- second ---\n%s", data1, data2)
	}

	// File and FS helpers.
	dir := t.TempDir()
	path := filepath.Join(dir, "sparks3d.yaml")
	if err := particles.SaveConfig3DFile(path, cfg); err != nil {
		t.Fatalf("SaveConfig3DFile: %v", err)
	}
	fromFile, err := particles.LoadConfig3DFile(path)
	if err != nil {
		t.Fatalf("LoadConfig3DFile: %v", err)
	}
	if !reflect.DeepEqual(fromFile, cfg) {
		t.Fatalf("LoadConfig3DFile mismatch")
	}

	fsys := fstest.MapFS{"fx/sparks3d.yaml": {Data: data1}}
	fromFS, err := particles.LoadConfig3DFS(fsys, "fx/sparks3d.yaml")
	if err != nil {
		t.Fatalf("LoadConfig3DFS: %v", err)
	}
	if !reflect.DeepEqual(fromFS, cfg) {
		t.Fatalf("LoadConfig3DFS mismatch")
	}
}

func TestConfig3DJSONRoundTripAndShapes(t *testing.T) {
	shapes := []particles.Shape3D{
		particles.Point3D(),
		particles.Sphere(2.5),
		particles.Hemisphere(1.25),
		particles.Box(1, 2, 3),
		particles.Cone(0.5, 0.3),
		particles.Ring3D(4),
	}
	for _, sh := range shapes {
		t.Run(sh.String(), func(t *testing.T) {
			cfg := particles.Emitter3DConfig{
				Shape:     sh,
				Billboard: particles.BillboardCylindrical,
				Blend:     particles.BlendPremultiplied,
				Seed:      7,
			}
			j, err := particles.MarshalConfig3DJSON(cfg)
			if err != nil {
				t.Fatalf("MarshalConfig3DJSON: %v", err)
			}
			got, err := particles.UnmarshalConfig3DJSON(j)
			if err != nil {
				t.Fatalf("UnmarshalConfig3DJSON: %v", err)
			}
			if !reflect.DeepEqual(got, cfg) {
				t.Fatalf("JSON round-trip mismatch: got %+v, want %+v", got, cfg)
			}
		})
	}
}

func TestConfig3DYAMLRejectsInvalid(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{"empty", ""},
		{"missing_version", "rate: 10\n"},
		{"wrong_version", "version: 2\n"},
		{"unknown_field", "version: 1\nbogus: 123\n"},
		{"null_value", "version: 1\ncolor: #ff8800\n"},
		{"trailing_doc", "version: 1\n---\nversion: 1\n"},
		{"fraction_int", "version: 1\nmaxParticles: 12.5\n"},
		{"negative_max", "version: 1\nmaxParticles: -5\n"},
		{"negative_drag", "version: 1\ndrag: -1\n"},
		{"negative_spread", "version: 1\nspread: -0.5\n"},
		{"bad_space", "version: 1\nspace: galactic\n"},
		{"bad_billboard", "version: 1\nbillboard: planar\n"},
		{"bad_blend", "version: 1\nblend: screen\n"},
		{"bad_shape_kind", "version: 1\nshape:\n  kind: pyramid\n"},
		{"sphere_with_width", "version: 1\nshape:\n  kind: sphere\n  radius: 1\n  width: 2\n"},
		{"box_with_radius", "version: 1\nshape:\n  kind: box\n  width: 1\n  radius: 2\n"},
		{"point_with_radius", "version: 1\nshape:\n  kind: point\n  radius: 1\n"},
		{"cone_with_depth", "version: 1\nshape:\n  kind: cone\n  radius: 1\n  depth: 2\n"},
		{"negative_radius", "version: 1\nshape:\n  kind: ring\n  radius: -1\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := particles.UnmarshalConfig3DYAML([]byte(tc.yaml)); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}

	// Non-finite float rejected on marshal.
	bad := particles.Emitter3DConfig{Drag: float32(math.NaN())}
	if _, err := particles.MarshalConfig3DYAML(bad); err == nil {
		t.Fatal("MarshalConfig3DYAML(NaN) succeeded, want error")
	}
	bad = particles.Emitter3DConfig{Simulation: "nope"}
	if _, err := particles.MarshalConfig3DYAML(bad); err == nil {
		t.Fatal("MarshalConfig3DYAML(unknown simulation) succeeded, want error")
	}
	bad = particles.Emitter3DConfig{FallbackMaxParticles: -1}
	if _, err := particles.MarshalConfig3DYAML(bad); err == nil {
		t.Fatal("MarshalConfig3DYAML(negative fallbackMaxParticles) succeeded, want error")
	}
}

func TestEmitter3DNewAndReloadConfig(t *testing.T) {
	cfg := sampleConfig3D()
	e := particles.NewEmitter3D(cfg)
	if !reflect.DeepEqual(e.Config(), cfg) {
		t.Fatalf("Config() mismatch after NewEmitter3D")
	}
	e.Burst(50)
	if e.Count() != 50 {
		t.Fatalf("Count = %d, want 50", e.Count())
	}

	// ReloadConfig keeps live particles (clamping if MaxParticles shrinks).
	cfg.MaxParticles = 20
	e.ReloadConfig(cfg)
	if e.Count() != 20 {
		t.Fatalf("Count after shrinking MaxParticles = %d, want 20", e.Count())
	}
}

func TestSimulationMode3D(t *testing.T) {
	defaultCfg, err := particles.UnmarshalConfig3DYAML([]byte("version: 1\n"))
	if err != nil || defaultCfg.Simulation != "" {
		t.Fatalf("empty simulation = (%q, %v), want empty CPU-default metadata", defaultCfg.Simulation, err)
	}
	cfg := sampleConfig3D()
	cfg.Simulation = "gpu"
	cfg.FallbackMaxParticles = 123
	data, err := particles.MarshalConfig3DYAML(cfg)
	if err != nil {
		t.Fatal(err)
	}
	got, err := particles.UnmarshalConfig3DYAML(data)
	if err != nil {
		t.Fatal(err)
	}
	if got.Simulation != cfg.Simulation || got.FallbackMaxParticles != cfg.FallbackMaxParticles {
		t.Fatalf("simulation metadata = (%q, %d), want (%q, %d)", got.Simulation, got.FallbackMaxParticles, cfg.Simulation, cfg.FallbackMaxParticles)
	}
	if _, err := particles.LoadConfig3DFS(fstest.MapFS{"x.yaml": &fstest.MapFile{Data: []byte("version: 1\nsimulation: gpu\nfallbackMaxParticles: 100\n")}}, "x.yaml"); err != nil {
		t.Fatal(err)
	}
	if _, err := particles.LoadConfig3DFS(fstest.MapFS{"x.yaml": &fstest.MapFile{Data: []byte("version: 1\nsimulation: nope\n")}}, "x.yaml"); err == nil {
		t.Fatal("expected invalid simulation")
	}
}

func TestConfig3DExtendedFeaturesYAMLRoundTripAndValidation(t *testing.T) {
	debris := particles.NewMeshSurface3D([]math3d.Vec3{{}, {X: 1}, {Z: 1}}, nil)
	opts := particles.Config3DOptions{ResolveMeshSurface: func(path string) (*particles.MeshSurface3D, error) {
		if path != "models/debris.glb" {
			t.Fatalf("resolved mesh %q, want models/debris.glb", path)
		}
		return debris, nil
	}}
	cfg := sampleConfig3D()
	cfg.MaxTotalParticles = 20000
	cfg.OrbitVelocity = particles.FloatCurve{{T: 0, Value: 1.5}, {T: 1, Value: 0}}
	cfg.RadialAccel = particles.FloatCurve{{T: 0, Value: -2}, {T: 1, Value: 1}}
	cfg.TangentialAccel = particles.FloatCurve{{T: 0, Value: 3}}
	cfg.Damping = particles.FloatCurve{{T: 0, Value: 0.5}}
	cfg.AngularVelocityMin = math3d.Vec3{X: -1, Y: -2, Z: -3}
	cfg.AngularVelocityMax = math3d.Vec3{X: 1, Y: 2, Z: 3}
	cfg.AlignToVelocity = true
	cfg.Flipbook = particles.Flipbook3D{Columns: 4, Rows: 2, FPS: 12, Offset: 1, Loop: true, RandomStart: true}
	cfg.CollisionRadius = 0.25
	cfg.Colliders = []particles.Collider3D{
		particles.PlaneCollider3D(math3d.Vec3{Y: -1}, math3d.Vec3Up(), 0.6, 0.2),
		particles.BoxCollider3D(math3d.Vec3{X: 2}, math3d.Vec3{X: 1, Y: 2, Z: 3}, 0.4, 0.1),
		particles.SphereCollider3D(math3d.Vec3{Z: -2}, 1.5, 0.8, 0.3),
		particles.SDFGridCollider3D(&particles.SDFGrid3D{
			Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1},
			SizeX: 2, SizeY: 2, SizeZ: 2,
			Distances: []float32{1, 1, 1, 1, -1, -1, -1, -1},
		}, 0.5, 0.1),
		particles.HeightFieldCollider3D(&particles.HeightGrid3D{
			Origin: math3d.Vec3{X: -1, Z: -1}, CellSize: 1, HeightScale: 2,
			Cols: 2, Rows: 2, Heights: []float32{0, 0.5, 0.5, 1},
		}, 0.7, 0.2),
	}
	cfg.Attractors = []particles.Attractor3D{
		particles.SphereAttractor3D(math3d.Vec3{Y: 3}, 8, 5, 1.5),
		particles.BoxAttractor3D(math3d.Vec3{X: -2}, math3d.Vec3{X: 4, Y: 4, Z: 4}, -3, 1),
		particles.VectorFieldAttractor3D(math3d.Vec3{}, math3d.Vec3{X: 2, Y: 2, Z: 2}, &particles.VectorField3D{
			Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1},
			SizeX: 2, SizeY: 2, SizeZ: 2,
			Vectors: []math3d.Vec3{{Y: 1}, {Y: 1}, {Y: 1}, {Y: 1}, {Y: 1}, {Y: 1}, {Y: 1}, {Y: 1}},
		}, 4),
	}
	cfg.Turbulence = particles.Turbulence3D{Strength: 2.5, Scale: 0.6, Speed: 0.8, Seed: 77}
	cfg.Trail = &particles.Trail3DConfig{
		Mode:           particles.Trail3DTube,
		MaxPoints:      24,
		Lifetime:       400 * time.Millisecond,
		MinDistance:    0.05,
		Width:          0.3,
		RadialSegments: 8,
		WidthCurve:     particles.FloatCurve{{T: 0, Value: 1}, {T: 1, Value: 0}},
		ColorCurve:     particles.ColorCurve{{T: 0, Color: core.RGBA(0xffffff, 1)}, {T: 1, Color: core.RGBA(0x0088ff, 0)}},
		Color:          core.RGBA(0x00ffaa, 1),
	}
	cfg.SubEmitters = []particles.SubEmitterRule3D{
		{
			Mode:            particles.SubEmitterAtCollision,
			Amount:          4,
			InheritVelocity: 0.3,
			Config: particles.Emitter3DConfig{
				Shape:        particles.PointsWithNormals3D([]math3d.Vec3{{X: 1}, {X: -1}}, []math3d.Vec3{{X: 1}, {X: -1}}),
				MaxParticles: 128,
				LifetimeMin:  100 * time.Millisecond,
				LifetimeMax:  250 * time.Millisecond,
			},
		},
		{
			Mode:      particles.SubEmitterConstant,
			Amount:    2,
			Frequency: 10,
			Config: particles.Emitter3DConfig{
				Shape:        particles.MeshShape3D("models/debris.glb", debris),
				MaxParticles: 64,
			},
		},
	}
	cfg.DrawPasses = []particles.DrawPass3D{
		{Kind: particles.DrawPass3DMesh, MeshPath: "models/chunk.glb", Material: "materials/rock.mat.yaml"},
		{Kind: particles.DrawPass3DTrail},
	}

	y1, err := particles.MarshalConfig3DYAML(cfg)
	if err != nil {
		t.Fatalf("MarshalConfig3DYAML extended: %v", err)
	}
	got, err := particles.UnmarshalConfig3DYAMLWith(y1, opts)
	if err != nil {
		t.Fatalf("UnmarshalConfig3DYAMLWith extended: %v\n%s", err, y1)
	}
	if !reflect.DeepEqual(got, cfg) {
		t.Fatalf("extended YAML round-trip mismatch:\ngot:  %+v\nwant: %+v", got, cfg)
	}
	y2, err := particles.MarshalConfig3DYAML(got)
	if err != nil {
		t.Fatalf("second MarshalConfig3DYAML extended: %v", err)
	}
	if !bytes.Equal(y1, y2) {
		t.Fatalf("extended YAML not byte-deterministic:\n--- 1 ---\n%s\n--- 2 ---\n%s", y1, y2)
	}

	j1, err := particles.MarshalConfig3DJSON(cfg)
	if err != nil {
		t.Fatalf("MarshalConfig3DJSON extended: %v", err)
	}
	gotJ, err := particles.UnmarshalConfig3DJSONWith(j1, opts)
	if err != nil {
		t.Fatalf("UnmarshalConfig3DJSONWith extended: %v", err)
	}
	if !reflect.DeepEqual(gotJ, cfg) {
		t.Fatal("extended JSON round-trip mismatch")
	}

	// Strict validation rejections for every new field.
	invalidYAML := []struct {
		name string
		yaml string
	}{
		{"negative_flipbook_cols", "version: 1\nflipbook:\n  columns: -2\n"},
		{"negative_flipbook_fps", "version: 1\nflipbook:\n  fps: -5\n"},
		{"negative_flipbook_offset", "version: 1\nflipbook:\n  offset: -1\n"},
		{"bad_collider_kind", "version: 1\ncolliders:\n  - kind: cylinder\n"},
		{"negative_collider_bounce", "version: 1\ncolliders:\n  - kind: plane\n    bounce: -0.2\n"},
		{"bad_collider_friction", "version: 1\ncolliders:\n  - kind: plane\n    friction: 1.5\n"},
		{"bad_sdf_length", "version: 1\ncolliders:\n  - kind: sdf\n    sdf:\n      min: {x: -1, y: -1, z: -1}\n      max: {x: 1, y: 1, z: 1}\n      sizeX: 2\n      sizeY: 2\n      sizeZ: 2\n      distances: [1, 2]\n"},
		{"bad_heightgrid_length", "version: 1\ncolliders:\n  - kind: heightfield\n    heightGrid:\n      cellSize: 1\n      cols: 2\n      rows: 2\n      heights: [0]\n"},
		{"bad_attractor_kind", "version: 1\nattractors:\n  - kind: vortex\n"},
		{"bad_attractor_dir", "version: 1\nattractors:\n  - kind: sphere\n    radius: 2\n    directionality: 2\n"},
		{"negative_turbulence", "version: 1\nturbulence:\n  strength: -1\n"},
		{"bad_trail_mode", "version: 1\ntrail:\n  mode: mesh\n"},
		{"negative_trail_width", "version: 1\ntrail:\n  width: -1\n"},
		{"bad_subemitter_mode", "version: 1\nsubEmitters:\n  - mode: onBoom\n"},
		{"nested_subemitter_version", "version: 1\nsubEmitters:\n  - mode: atEnd\n    config:\n      version: 1\n"},
		{"excessive_subemitter_depth", "version: 1\nsubEmitters:\n  - mode: atStart\n    config:\n      subEmitters:\n        - mode: atStart\n          config:\n            subEmitters:\n              - mode: atStart\n                config:\n                  subEmitters:\n                    - mode: atStart\n                      config:\n                        subEmitters:\n                          - mode: atStart\n                            config:\n                              maxParticles: 1\n"},
		{"bad_drawpass_kind", "version: 1\ndrawPasses:\n  - kind: sprite\n"},
		{"points_mismatched_normals", "version: 1\nshape:\n  kind: points\n  points: [{x: 1}]\n  normals: [{x: 1}, {x: 2}]\n"},
		{"mesh_shape_with_radius", "version: 1\nshape:\n  kind: mesh\n  radius: 1\n"},
		{"negative_max_total", "version: 1\nmaxTotalParticles: -1\n"},
		{"negative_collision_radius", "version: 1\ncollisionRadius: -0.1\n"},
		{"overflow_heightgrid_dims", "version: 1\ncolliders:\n  - kind: heightfield\n    heightGrid:\n      cellSize: 1\n      cols: 4294967296\n      rows: 4294967296\n"},
		{"overflow_sdf_dims", "version: 1\ncolliders:\n  - kind: sdf\n    sdf:\n      min: {x: -1, y: -1, z: -1}\n      max: {x: 1, y: 1, z: 1}\n      sizeX: 4194304\n      sizeY: 4194304\n      sizeZ: 4194304\n"},
		{"overflow_vectorfield_dims", "version: 1\nattractors:\n  - kind: vectorField\n    vectorField:\n      min: {x: -1, y: -1, z: -1}\n      max: {x: 1, y: 1, z: 1}\n      sizeX: 4194304\n      sizeY: 4194304\n      sizeZ: 4194304\n"},
	}
	for _, tc := range invalidYAML {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := particles.UnmarshalConfig3DYAML([]byte(tc.yaml)); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}

	// Non-finite sub-emitter floats rejected on marshal.
	badSubFreq := particles.Emitter3DConfig{
		SubEmitters: []particles.SubEmitterRule3D{{Mode: particles.SubEmitterConstant, Frequency: float32(math.NaN())}},
	}
	if _, err := particles.MarshalConfig3DYAML(badSubFreq); err == nil {
		t.Fatal("MarshalConfig3DYAML(NaN sub-emitter frequency) succeeded, want error")
	}
	badSubInherit := particles.Emitter3DConfig{
		SubEmitters: []particles.SubEmitterRule3D{{Mode: particles.SubEmitterAtEnd, InheritVelocity: float32(math.Inf(1))}},
	}
	if _, err := particles.MarshalConfig3DYAML(badSubInherit); err == nil {
		t.Fatal("MarshalConfig3DYAML(Inf sub-emitter inheritVelocity) succeeded, want error")
	}
}

func TestConfig3DJSONStrictAndTrailingData(t *testing.T) {
	for _, tc := range []struct {
		name      string
		data      string
		wantField string
	}{
		{"top_level_unknown", `{"version":1,"rate":10,"maxParticle":5}`, "maxParticle"},
		{"nested_unknown", `{"version":1,"shape":{"kind":"sphere","unknownKey":1}}`, "shape.unknownKey"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := particles.UnmarshalConfig3DJSON([]byte(tc.data))
			if err == nil {
				t.Fatalf("UnmarshalConfig3DJSON(%s) = nil, want error", tc.data)
			}
			if le, ok := loaderr.As(err); !ok || le.Field != tc.wantField {
				t.Fatalf("err = %v (field=%q), want field %q", err, fieldOf(le), tc.wantField)
			}
		})
	}

	for _, tc := range []struct {
		name string
		data string
	}{
		{"null", `null`},
		{"empty_object", `{}`},
		{"trailing_garbage", `{"version":1,"rate":10} garbage`},
		{"trailing_object", `{"version":1,"rate":10}{}`},
		{"trailing_null", `{"version":1,"rate":10} null`},
		{"trailing_number", `{"version":1,"rate":10} 123`},
		{"trailing_comma", `{"version":1,"rate":10},`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := particles.UnmarshalConfig3DJSON([]byte(tc.data))
			if err == nil {
				t.Fatalf("UnmarshalConfig3DJSON(%s) = nil, want error", tc.data)
			}
			if _, ok := loaderr.As(err); !ok {
				t.Fatalf("UnmarshalConfig3DJSON(%s) err %T is not *loaderr.Error", tc.data, err)
			}
		})
	}

	if _, err := particles.UnmarshalConfig3DJSON([]byte("{\"version\":1,\"rate\":10} \n\t")); err != nil {
		t.Fatalf("UnmarshalConfig3DJSON with trailing whitespace failed: %v", err)
	}
}

func TestConfig3DErrorFieldPathsAndLines(t *testing.T) {
	// 1) Bad box shape inside subEmitters[0].config reports subEmitters[0].config.shape on line 9.
	subShapeYAML := "version: 1\nshape:\n  kind: sphere\n  radius: 1\nsubEmitters:\n  - mode: atEnd\n    amount: 1\n    config:\n      shape:\n        kind: box\n        radius: 2\n"
	_, err := particles.UnmarshalConfig3DYAML([]byte(subShapeYAML))
	le, ok := loaderr.As(err)
	if !ok || le.Field != "subEmitters[0].config.shape" || le.Line != 9 {
		t.Fatalf("sub-emitter shape err = %v (field=%q line=%d), want field subEmitters[0].config.shape line 9", err, fieldOf(le), lineOf(le))
	}

	// 2) Second collider bad bounce reports colliders[1].bounce on line 5.
	secondColliderYAML := "version: 1\ncolliders:\n  - kind: plane\n  - kind: plane\n    bounce: -1\n"
	_, err = particles.UnmarshalConfig3DYAML([]byte(secondColliderYAML))
	le, ok = loaderr.As(err)
	if !ok || le.Field != "colliders[1].bounce" || le.Line != 5 {
		t.Fatalf("second collider err = %v (field=%q line=%d), want field colliders[1].bounce line 5", err, fieldOf(le), lineOf(le))
	}

	// 3) Bad collider in an effect's second 3D emitter reports emitters3d[1].config.colliders[0].bounce on line 8.
	effectColliderYAML := "version: 1\nemitters3d:\n  - config:\n      rate: 1\n  - config:\n      colliders:\n        - kind: plane\n          bounce: -1\n"
	_, err = particles.UnmarshalEffectYAML([]byte(effectColliderYAML))
	le, ok = loaderr.As(err)
	if !ok || le.Field != "emitters3d[1].config.colliders[0].bounce" || le.Line != 8 {
		t.Fatalf("effect 3D collider err = %v (field=%q line=%d), want field emitters3d[1].config.colliders[0].bounce line 8", err, fieldOf(le), lineOf(le))
	}

	// Additional nested paths: drawPasses, attractors, flipbook, turbulence, sub-emitter version, trail.
	cases := []struct {
		name      string
		yaml      string
		wantField string
		wantLine  int
	}{
		{
			name:      "second_draw_pass",
			yaml:      "version: 1\ndrawPasses:\n  - kind: quad\n  - kind: sprite\n",
			wantField: "drawPasses[1].kind",
			wantLine:  4,
		},
		{
			name:      "second_attractor",
			yaml:      "version: 1\nattractors:\n  - kind: sphere\n  - kind: sphere\n    radius: -2\n",
			wantField: "attractors[1].radius",
			wantLine:  5,
		},
		{
			name:      "nested_flipbook_rows",
			yaml:      "version: 1\nsubEmitters:\n  - mode: atEnd\n    config:\n      flipbook:\n        rows: -1\n",
			wantField: "subEmitters[0].config.flipbook.rows",
			wantLine:  6,
		},
		{
			name:      "nested_turbulence_scale",
			yaml:      "version: 1\nsubEmitters:\n  - mode: atEnd\n    config:\n      turbulence:\n        scale: -1\n",
			wantField: "subEmitters[0].config.turbulence.scale",
			wantLine:  6,
		},
		{
			name:      "nested_subemitter_version",
			yaml:      "version: 1\nsubEmitters:\n  - mode: atEnd\n    config:\n      version: 1\n",
			wantField: "subEmitters[0].config.version",
			wantLine:  5,
		},
		{
			name:      "nested_trail_mode",
			yaml:      "version: 1\nsubEmitters:\n  - mode: atEnd\n    config:\n      trail:\n        mode: mesh\n",
			wantField: "subEmitters[0].config.trail.mode",
			wantLine:  6,
		},
		{
			name:      "nested_trail_width",
			yaml:      "version: 1\nsubEmitters:\n  - mode: atEnd\n    config:\n      trail:\n        width: -1\n",
			wantField: "subEmitters[0].config.trail.width",
			wantLine:  6,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := particles.UnmarshalConfig3DYAML([]byte(tc.yaml))
			le, ok := loaderr.As(err)
			if !ok || le.Field != tc.wantField || le.Line != tc.wantLine {
				t.Fatalf("err = %v (field=%q line=%d), want field %q line %d", err, fieldOf(le), lineOf(le), tc.wantField, tc.wantLine)
			}
		})
	}
}

func lineOf(e *loaderr.Error) int {
	if e == nil {
		return 0
	}
	return e.Line
}

func TestConfig3DRefusesMismatchedColliderAndAttractorPayloads(t *testing.T) {
	planeWithSDF := "version: 1\ncolliders:\n  - kind: plane\n    sdf:\n      min: {x: 0}\n      max: {x: 1, y: 1, z: 1}\n      sizeX: 2\n      sizeY: 2\n      sizeZ: 2\n      distances: [1, 1, 1, 1, 1, 1, 1, 1]\n"
	_, err := particles.UnmarshalConfig3DYAML([]byte(planeWithSDF))
	le, ok := loaderr.As(err)
	if !ok || le.Field != "colliders[0].sdf" || le.Line != 4 {
		t.Fatalf("plane with sdf err = %v (field=%q line=%d), want field colliders[0].sdf line 4", err, fieldOf(le), lineOf(le))
	}

	sphereWithHeightGrid := "version: 1\ncolliders:\n  - kind: sphere\n    radius: 1\n    heightGrid:\n      cellSize: 1\n      cols: 2\n      rows: 2\n      heights: [0, 0, 0, 0]\n"
	_, err = particles.UnmarshalConfig3DYAML([]byte(sphereWithHeightGrid))
	le, ok = loaderr.As(err)
	if !ok || le.Field != "colliders[0].heightGrid" || le.Line != 5 {
		t.Fatalf("sphere with heightGrid err = %v (field=%q line=%d), want field colliders[0].heightGrid line 5", err, fieldOf(le), lineOf(le))
	}

	sdfWithHeightGrid := "version: 1\ncolliders:\n  - kind: sdf\n    heightGrid:\n      cellSize: 1\n      cols: 2\n      rows: 2\n      heights: [0, 0, 0, 0]\n"
	if _, err := particles.UnmarshalConfig3DYAML([]byte(sdfWithHeightGrid)); err == nil {
		t.Fatal("expected sdf collider with heightGrid to be refused")
	}

	heightfieldWithSDF := "version: 1\ncolliders:\n  - kind: heightfield\n    sdf:\n      min: {x: 0}\n      max: {x: 1, y: 1, z: 1}\n      sizeX: 2\n      sizeY: 2\n      sizeZ: 2\n      distances: [1, 1, 1, 1, 1, 1, 1, 1]\n"
	if _, err := particles.UnmarshalConfig3DYAML([]byte(heightfieldWithSDF)); err == nil {
		t.Fatal("expected heightfield collider with sdf to be refused")
	}

	sphereWithVectorField := "version: 1\nattractors:\n  - kind: sphere\n    radius: 2\n    vectorField:\n      min: {x: 0}\n      max: {x: 1, y: 1, z: 1}\n      sizeX: 2\n      sizeY: 2\n      sizeZ: 2\n      vectors: [{x: 1}, {x: 1}, {x: 1}, {x: 1}, {x: 1}, {x: 1}, {x: 1}, {x: 1}]\n"
	_, err = particles.UnmarshalConfig3DYAML([]byte(sphereWithVectorField))
	le, ok = loaderr.As(err)
	if !ok || le.Field != "attractors[0].vectorField" || le.Line != 5 {
		t.Fatalf("sphere attractor with vectorField err = %v (field=%q line=%d), want field attractors[0].vectorField line 5", err, fieldOf(le), lineOf(le))
	}

	boxWithVectorField := "version: 1\nattractors:\n  - kind: box\n    vectorField:\n      min: {x: 0}\n      max: {x: 1, y: 1, z: 1}\n      sizeX: 2\n      sizeY: 2\n      sizeZ: 2\n      vectors: [{x: 1}, {x: 1}, {x: 1}, {x: 1}, {x: 1}, {x: 1}, {x: 1}, {x: 1}]\n"
	if _, err := particles.UnmarshalConfig3DYAML([]byte(boxWithVectorField)); err == nil {
		t.Fatal("expected box attractor with vectorField to be refused")
	}

	// Marshal also refuses mismatched payloads.
	badColCfg := particles.Emitter3DConfig{
		Colliders: []particles.Collider3D{{
			Kind: particles.Collider3DPlane,
			SDF: &particles.SDFGrid3D{
				Min: math3d.Vec3{}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1},
				SizeX: 2, SizeY: 2, SizeZ: 2,
				Distances: []float32{1, 1, 1, 1, 1, 1, 1, 1},
			},
		}},
	}
	if _, err := particles.MarshalConfig3DYAML(badColCfg); err == nil {
		t.Fatal("MarshalConfig3DYAML accepted plane collider with SDF grid")
	}
	badAttCfg := particles.Emitter3DConfig{
		Attractors: []particles.Attractor3D{{
			Kind: particles.Attractor3DSphere,
			VectorField: &particles.VectorField3D{
				Min: math3d.Vec3{}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1},
				SizeX: 2, SizeY: 2, SizeZ: 2,
				Vectors: make([]math3d.Vec3, 8),
			},
		}},
	}
	if _, err := particles.MarshalConfig3DYAML(badAttCfg); err == nil {
		t.Fatal("MarshalConfig3DYAML accepted sphere attractor with VectorField")
	}

	// Runtime-hook kinds without inline grids stay allowed and round-trip cleanly.
	runtimeHooksYAML := "version: 1\ncolliders:\n  - kind: sdf\n  - kind: heightfield\n  - kind: raycast\nattractors:\n  - kind: vectorField\n"
	got, err := particles.UnmarshalConfig3DYAML([]byte(runtimeHooksYAML))
	if err != nil {
		t.Fatalf("runtime hooks YAML refused: %v", err)
	}
	out, err := particles.MarshalConfig3DYAML(got)
	if err != nil {
		t.Fatalf("MarshalConfig3DYAML(runtime hooks): %v", err)
	}
	back, err := particles.UnmarshalConfig3DYAML(out)
	if err != nil {
		t.Fatalf("reload runtime hooks: %v", err)
	}
	if !reflect.DeepEqual(got, back) {
		t.Fatalf("runtime hooks round-trip mismatch:\ngot:  %+v\nback: %+v", got, back)
	}
}

// shape3DReadout is everything a Shape3D reports through its accessors, so a test can compare two shapes field by field.
type shape3DReadout struct {
	Kind           particles.Shape3DKind
	Radius         float32
	InnerRadius    float32
	HasInnerRadius bool
	Angle          float32
	Width          float32
	Height         float32
	Depth          float32
	Points         []math3d.Vec3
	Normals        []math3d.Vec3
	Colors         []core.Color
	PointCachePath string
	MeshPath       string
}

func readShape3D(sh particles.Shape3D) shape3DReadout {
	inner, hasInner := sh.InnerRadius()
	return shape3DReadout{
		Kind:           sh.Kind(),
		Radius:         sh.Radius(),
		InnerRadius:    inner,
		HasInnerRadius: hasInner,
		Angle:          sh.Angle(),
		Width:          sh.Width(),
		Height:         sh.Height(),
		Depth:          sh.Depth(),
		Points:         sh.Points(),
		Normals:        sh.PointNormals(),
		Colors:         sh.PointColors(),
		PointCachePath: sh.PointCachePath(),
		MeshPath:       sh.MeshPath(),
	}
}

func TestShape3DAccessorsRoundTrip(t *testing.T) {
	tri := []math3d.Vec3{{X: 0}, {X: 1}, {Y: 1}}
	red := core.RGBA(0xff0000, 1)
	tests := []struct {
		name  string
		shape particles.Shape3D
		want  shape3DReadout
		// unsaved marks a shape the format refuses to save, which is checked through its accessors only.
		unsaved bool
	}{
		{name: "point", shape: particles.Point3D(), want: shape3DReadout{Kind: particles.Shape3DPoint}},
		{name: "zero", shape: particles.Shape3D{}, want: shape3DReadout{Kind: particles.Shape3DPoint}},
		{name: "sphere", shape: particles.Sphere(2.5), want: shape3DReadout{Kind: particles.Shape3DSphere, Radius: 2.5}},
		{name: "hemisphere", shape: particles.Hemisphere(1.25), want: shape3DReadout{Kind: particles.Shape3DHemisphere, Radius: 1.25}},
		{name: "box", shape: particles.Box(1, 2, 3), want: shape3DReadout{Kind: particles.Shape3DBox, Width: 1, Height: 2, Depth: 3}},
		{name: "cone", shape: particles.Cone(0.5, 2), want: shape3DReadout{Kind: particles.Shape3DCone, Radius: 0.5, Angle: 2}},
		{name: "ring", shape: particles.Ring3D(4), want: shape3DReadout{Kind: particles.Shape3DRing, Radius: 4}},
		{name: "ringThick", shape: particles.RingThick3D(4, 1.5), want: shape3DReadout{Kind: particles.Shape3DRing, Radius: 4, InnerRadius: 1.5, HasInnerRadius: true}},
		{name: "disc", shape: particles.RingThick3D(4, 0), want: shape3DReadout{Kind: particles.Shape3DRing, Radius: 4, HasInnerRadius: true}},
		{
			name:  "points",
			shape: particles.Points3D([]math3d.Vec3{{X: 1}, {Y: -2}}),
			want:  shape3DReadout{Kind: particles.Shape3DPoints, Points: []math3d.Vec3{{X: 1}, {Y: -2}}},
		},
		{
			name:  "pointsWithNormals",
			shape: particles.PointsWithNormals3D([]math3d.Vec3{{X: 1}, {Z: 3}}, []math3d.Vec3{{X: 2}, {Z: -5}}),
			want:  shape3DReadout{Kind: particles.Shape3DPoints, Points: []math3d.Vec3{{X: 1}, {Z: 3}}, Normals: []math3d.Vec3{{X: 1}, {Z: -1}}},
		},
		{
			name:  "pointCloud",
			shape: particles.PointCloud3D(particles.PointCache{Positions: []math3d.Vec3{{X: 1}}, Colors: []core.Color{red}}),
			want:  shape3DReadout{Kind: particles.Shape3DPoints, Points: []math3d.Vec3{{X: 1}}, Colors: []core.Color{red}},
		},
		{
			name:  "pointCache",
			shape: particles.PointCacheShape3D("fx/embers.pcache", particles.PointCache{}),
			want:  shape3DReadout{Kind: particles.Shape3DPoints, PointCachePath: "fx/embers.pcache"},
		},
		{
			name:  "meshShape",
			shape: particles.MeshShape3D("models/debris.glb", particles.NewMeshSurface3D(tri, nil)),
			want:  shape3DReadout{Kind: particles.Shape3DMesh, MeshPath: "models/debris.glb"},
		},
		{name: "meshSurface", shape: particles.MeshSurface(particles.NewMeshSurface3D(tri, nil)), want: shape3DReadout{Kind: particles.Shape3DMesh}, unsaved: true},
		{name: "emitFromTriangles", shape: particles.EmitFromTriangles(tri, nil), want: shape3DReadout{Kind: particles.Shape3DMesh}, unsaved: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := readShape3D(tc.shape); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("constructed accessors:\ngot:  %+v\nwant: %+v", got, tc.want)
			}
			if got, want := tc.shape.Kind().String(), tc.shape.String(); got != want {
				t.Fatalf("Kind().String() = %q, Shape3D.String() = %q", got, want)
			}
			if tc.unsaved {
				if _, err := particles.MarshalConfig3DJSON(particles.Emitter3DConfig{Shape: tc.shape}); err == nil {
					t.Fatal("MarshalConfig3DJSON saved a mesh shape without meshPath")
				}
				return
			}
			j, err := particles.MarshalConfig3DJSON(particles.Emitter3DConfig{Shape: tc.shape})
			if err != nil {
				t.Fatalf("MarshalConfig3DJSON: %v", err)
			}
			var doc struct {
				Shape *struct {
					Kind string `json:"kind"`
				} `json:"shape"`
			}
			if err := json.Unmarshal(j, &doc); err != nil {
				t.Fatalf("json.Unmarshal: %v", err)
			}
			// An omitted shape decodes as a point shape.
			serializedKind := particles.Shape3DPoint.String()
			if doc.Shape != nil {
				serializedKind = doc.Shape.Kind
			}
			if serializedKind != tc.want.Kind.String() {
				t.Errorf("serialized shape kind = %q, want %q: %s", serializedKind, tc.want.Kind.String(), j)
			}
			back, err := particles.UnmarshalConfig3DJSONWith(j, particles.Config3DOptions{
				ResolveMeshSurface: func(string) (*particles.MeshSurface3D, error) { return particles.NewMeshSurface3D(tri, nil), nil },
			})
			if err != nil {
				t.Fatalf("UnmarshalConfig3DJSONWith: %v", err)
			}
			if got := readShape3D(back.Shape); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("decoded accessors:\ngot:  %+v\nwant: %+v", got, tc.want)
			}
		})
	}
}

func TestShape3DPointAccessorsReturnCopies(t *testing.T) {
	sh := particles.PointsWithNormals3D([]math3d.Vec3{{X: 1}}, []math3d.Vec3{{Y: 1}})
	sh.Points()[0] = math3d.Vec3{X: 9}
	sh.PointNormals()[0] = math3d.Vec3{X: 9}
	if got := sh.Points(); got[0] != (math3d.Vec3{X: 1}) {
		t.Fatalf("Points() exposed internal storage: %+v", got)
	}
	if got := sh.PointNormals(); got[0] != (math3d.Vec3{Y: 1}) {
		t.Fatalf("PointNormals() exposed internal storage: %+v", got)
	}
}
