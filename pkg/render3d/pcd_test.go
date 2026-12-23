package render3d_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func TestLoadPCDCloudAndFromGLTF(t *testing.T) {
	asciiPCD := []byte(`VERSION 0.7
FIELDS x y z rgb normal_x normal_y normal_z intensity
SIZE 4 4 4 4 4 4 4 4
TYPE F F F U F F F F
COUNT 1 1 1 1 1 1 1 1
WIDTH 2
HEIGHT 1
VIEWPOINT 1 2 3 0.70710678 0 0.70710678 0
POINTS 2
DATA ascii
1 2 3 16711680 0 1 0 0.5
-1 0 4 255 0 0 1 0.8
`)

	cloud, err := render3d.LoadPCDBytes(asciiPCD)
	if err != nil {
		t.Fatalf("LoadPCDBytes: %v", err)
	}
	if err := cloud.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if len(cloud.Positions) != 2 || len(cloud.Normals) != 2 || len(cloud.Colors) != 2 || len(cloud.Intensities) != 2 {
		t.Fatalf("unexpected slice lengths: pos=%d nrm=%d col=%d int=%d",
			len(cloud.Positions), len(cloud.Normals), len(cloud.Colors), len(cloud.Intensities))
	}
	if cloud.Viewpoint[0] != 1 || cloud.Viewpoint[1] != 2 || cloud.Viewpoint[2] != 3 {
		t.Errorf("Viewpoint = %v, want translation (1,2,3)", cloud.Viewpoint)
	}
	if cloud.Bounds.Min != (math3d.Vec3{X: -1, Y: 0, Z: 3}) || cloud.Bounds.Max != (math3d.Vec3{X: 1, Y: 2, Z: 4}) {
		t.Errorf("Bounds = %+v", cloud.Bounds)
	}
	if !(math.Abs(float64(cloud.Colors[0].X-1)) <= 1e-4) || !(math.Abs(float64(cloud.Colors[1].Z-1)) <= 1e-4) {
		t.Errorf("Colors = %+v", cloud.Colors)
	}

	// Test LoadPCD(io.Reader) and LoadPCDFS.
	if _, err := render3d.LoadPCD(bytes.NewReader(asciiPCD)); err != nil {
		t.Fatalf("LoadPCD: %v", err)
	}
	fsys := fstest.MapFS{"lidar/frame.pcd": {Data: asciiPCD}}
	if _, err := render3d.LoadPCDFS(fsys, "lidar/frame.pcd"); err != nil {
		t.Fatalf("LoadPCDFS: %v", err)
	}

	// Test binary PCD via LoadPCDBytes.
	var bin bytes.Buffer
	bin.WriteString("VERSION 0.7\nFIELDS x y z\nSIZE 4 4 4\nTYPE F F F\nWIDTH 1\nHEIGHT 1\nPOINTS 1\nDATA binary\n")
	_ = binary.Write(&bin, binary.LittleEndian, [3]float32{3, 4, 5})
	cBin, err := render3d.LoadPCDBytes(bin.Bytes())
	if err != nil {
		t.Fatalf("LoadPCDBytes(binary): %v", err)
	}
	if cBin.Positions[0] != (math3d.Vec3{X: 3, Y: 4, Z: 5}) {
		t.Errorf("binary pos[0] = %v", cBin.Positions[0])
	}

	// Test PCDCloudFromGLTF with a node transform baked in.
	doc, err := gltf.LoadPCDBytes(asciiPCD)
	if err != nil {
		t.Fatal(err)
	}
	doc.Nodes[0].Translation = math3d.Vec3{X: 10, Y: 0, Z: 0}
	transformed, err := render3d.PCDCloudFromGLTF(doc)
	if err != nil {
		t.Fatalf("PCDCloudFromGLTF: %v", err)
	}
	if transformed.Positions[0].X != 11 {
		t.Errorf("transformed pos[0].X = %v, want 11", transformed.Positions[0].X)
	}

	// Error wrapping and finiteness checks.
	if _, err := render3d.LoadPCDBytes([]byte("garbage")); !errors.Is(err, render3d.ErrInvalidPCD) {
		t.Errorf("expected ErrInvalidPCD, got %v", err)
	}
	if _, err := render3d.PCDCloudFromGLTF(nil); !errors.Is(err, render3d.ErrInvalidPCD) {
		t.Errorf("expected ErrInvalidPCD on nil doc, got %v", err)
	}
	nanCloud := &render3d.PCDCloud{Positions: []math3d.Vec3{{X: float32(math.NaN()), Y: 0, Z: 0}}}
	if err := nanCloud.Validate(); !errors.Is(err, render3d.ErrInvalidPCD) {
		t.Errorf("expected ErrInvalidPCD on NaN position, got %v", err)
	}
	// Non-finite point after node transform is skipped; if all points become non-finite, return ErrInvalidPCD.
	docInf, err := gltf.LoadPCDBytes(asciiPCD)
	if err != nil {
		t.Fatal(err)
	}
	docInf.Nodes[0].Scale = math3d.Vec3{X: float32(math.Inf(1)), Y: 1, Z: 1}
	if _, err := render3d.PCDCloudFromGLTF(docInf); !errors.Is(err, render3d.ErrInvalidPCD) {
		t.Errorf("expected ErrInvalidPCD when transformed points are non-finite, got %v", err)
	}
}
