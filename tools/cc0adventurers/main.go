// Command cc0adventurers generates the CC0-1.0 rigged character glTF models for library/packs/cc0-adventurers.
package main

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
)

func main() {
	outDir := flag.String("out", filepath.Join("library", "packs", "cc0-adventurers"), "output directory for knight.gltf and mage.gltf")
	flag.Parse()

	files, err := generateAll()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(*outDir, name), data, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}

func generateAll() (map[string][]byte, error) {
	knight, err := buildKnight()
	if err != nil {
		return nil, fmt.Errorf("knight: %w", err)
	}
	mage, err := buildMage()
	if err != nil {
		return nil, fmt.Errorf("mage: %w", err)
	}
	return map[string][]byte{
		"knight.gltf": knight,
		"mage.gltf":   mage,
	}, nil
}

type vec3 [3]float32

type jointDef struct {
	name     string
	parent   int // -1 for Hips (child of Root)
	localPos vec3
}

var humanoidJoints = []jointDef{
	{name: "Hips", parent: -1, localPos: vec3{0, 0.90, 0}},
	{name: "Spine", parent: 0, localPos: vec3{0, 0.22, 0}},
	{name: "Chest", parent: 1, localPos: vec3{0, 0.24, 0}},
	{name: "Head", parent: 2, localPos: vec3{0, 0.24, 0}},
	{name: "LeftUpperArm", parent: 2, localPos: vec3{0.24, 0.14, 0}},
	{name: "LeftLowerArm", parent: 4, localPos: vec3{0, -0.24, 0}},
	{name: "RightUpperArm", parent: 2, localPos: vec3{-0.24, 0.14, 0}},
	{name: "RightLowerArm", parent: 6, localPos: vec3{0, -0.24, 0}},
	{name: "LeftUpperLeg", parent: 0, localPos: vec3{0.11, -0.05, 0}},
	{name: "LeftLowerLeg", parent: 8, localPos: vec3{0, -0.42, 0}},
	{name: "RightUpperLeg", parent: 0, localPos: vec3{-0.11, -0.05, 0}},
	{name: "RightLowerLeg", parent: 10, localPos: vec3{0, -0.42, 0}},
}

const (
	jHips = iota
	jSpine
	jChest
	jHead
	jLeftUpperArm
	jLeftLowerArm
	jRightUpperArm
	jRightLowerArm
	jLeftUpperLeg
	jLeftLowerLeg
	jRightUpperLeg
	jRightLowerLeg
)

func jointWorldPositions() []vec3 {
	world := make([]vec3, len(humanoidJoints))
	for i, j := range humanoidJoints {
		p := j.localPos
		if j.parent >= 0 {
			pw := world[j.parent]
			p = vec3{pw[0] + p[0], pw[1] + p[1], pw[2] + p[2]}
		}
		world[i] = p
	}
	return world
}

type materialDef struct {
	name      string
	baseColor [4]float32
	metallic  float32
	roughness float32
	emissive  [3]float32
}

type primBuilder struct {
	material  int
	positions []vec3
	normals   []vec3
	joints    [][4]uint8
	weights   [][4]float32
	indices   []uint16
}

func (p *primBuilder) addQuad(a, b, c, d, n vec3, joint uint8) {
	base := uint16(len(p.positions))
	p.positions = append(p.positions, a, b, c, d)
	p.normals = append(p.normals, n, n, n, n)
	for range 4 {
		p.joints = append(p.joints, [4]uint8{joint, 0, 0, 0})
		p.weights = append(p.weights, [4]float32{1, 0, 0, 0})
	}
	p.indices = append(p.indices, base, base+1, base+2, base, base+2, base+3)
}

func (p *primBuilder) addTri(a, b, c vec3, joint uint8) {
	u := vec3{b[0] - a[0], b[1] - a[1], b[2] - a[2]}
	v := vec3{c[0] - a[0], c[1] - a[1], c[2] - a[2]}
	n := normalize3(vec3{
		u[1]*v[2] - u[2]*v[1],
		u[2]*v[0] - u[0]*v[2],
		u[0]*v[1] - u[1]*v[0],
	})
	base := uint16(len(p.positions))
	p.positions = append(p.positions, a, b, c)
	p.normals = append(p.normals, n, n, n)
	for range 3 {
		p.joints = append(p.joints, [4]uint8{joint, 0, 0, 0})
		p.weights = append(p.weights, [4]float32{1, 0, 0, 0})
	}
	p.indices = append(p.indices, base, base+1, base+2)
}

// addBox appends an axis-aligned box with center c and full sizes (sx, sy, sz).
func (p *primBuilder) addBox(cx, cy, cz, sx, sy, sz float32, joint uint8) {
	hx, hy, hz := sx/2, sy/2, sz/2
	x0, x1 := cx-hx, cx+hx
	y0, y1 := cy-hy, cy+hy
	z0, z1 := cz-hz, cz+hz

	// +Z front
	p.addQuad(vec3{x0, y0, z1}, vec3{x1, y0, z1}, vec3{x1, y1, z1}, vec3{x0, y1, z1}, vec3{0, 0, 1}, joint)
	// -Z back
	p.addQuad(vec3{x1, y0, z0}, vec3{x0, y0, z0}, vec3{x0, y1, z0}, vec3{x1, y1, z0}, vec3{0, 0, -1}, joint)
	// +X left
	p.addQuad(vec3{x1, y0, z1}, vec3{x1, y0, z0}, vec3{x1, y1, z0}, vec3{x1, y1, z1}, vec3{1, 0, 0}, joint)
	// -X right
	p.addQuad(vec3{x0, y0, z0}, vec3{x0, y0, z1}, vec3{x0, y1, z1}, vec3{x0, y1, z0}, vec3{-1, 0, 0}, joint)
	// +Y top
	p.addQuad(vec3{x0, y1, z1}, vec3{x1, y1, z1}, vec3{x1, y1, z0}, vec3{x0, y1, z0}, vec3{0, 1, 0}, joint)
	// -Y bottom
	p.addQuad(vec3{x0, y0, z0}, vec3{x1, y0, z0}, vec3{x1, y0, z1}, vec3{x0, y0, z1}, vec3{0, -1, 0}, joint)
}

// addTaperedBox appends a frustum with bottom size (bx, bz) at y0 and top size (tx, tz) at y1.
func (p *primBuilder) addTaperedBox(cx, y0, y1, cz, bx, bz, tx, tz float32, joint uint8) {
	hbx, hbz := bx/2, bz/2
	htx, htz := tx/2, tz/2

	b0 := vec3{cx - hbx, y0, cz + hbz}
	b1 := vec3{cx + hbx, y0, cz + hbz}
	b2 := vec3{cx + hbx, y0, cz - hbz}
	b3 := vec3{cx - hbx, y0, cz - hbz}

	t0 := vec3{cx - htx, y1, cz + htz}
	t1 := vec3{cx + htx, y1, cz + htz}
	t2 := vec3{cx + htx, y1, cz - htz}
	t3 := vec3{cx - htx, y1, cz - htz}

	quadN := func(v0, v1, v2, v3 vec3) {
		u := vec3{v1[0] - v0[0], v1[1] - v0[1], v1[2] - v0[2]}
		v := vec3{v3[0] - v0[0], v3[1] - v0[1], v3[2] - v0[2]}
		n := normalize3(vec3{
			u[1]*v[2] - u[2]*v[1],
			u[2]*v[0] - u[0]*v[2],
			u[0]*v[1] - u[1]*v[0],
		})
		p.addQuad(v0, v1, v2, v3, n, joint)
	}

	quadN(b0, b1, t1, t0) // +Z
	quadN(b2, b3, t3, t2) // -Z
	quadN(b1, b2, t2, t1) // +X
	quadN(b3, b0, t0, t3) // -X
	p.addQuad(t0, t1, t2, t3, vec3{0, 1, 0}, joint)
	p.addQuad(b3, b2, b1, b0, vec3{0, -1, 0}, joint)
}

// addPyramid appends a 4-sided pyramid with base centered at (cx, y0, cz) and apex at (cx, y1, cz).
func (p *primBuilder) addPyramid(cx, y0, y1, cz, sx, sz float32, joint uint8) {
	hx, hz := sx/2, sz/2
	b0 := vec3{cx - hx, y0, cz + hz}
	b1 := vec3{cx + hx, y0, cz + hz}
	b2 := vec3{cx + hx, y0, cz - hz}
	b3 := vec3{cx - hx, y0, cz - hz}
	apex := vec3{cx, y1, cz}
	p.addTri(b0, b1, apex, joint)
	p.addTri(b1, b2, apex, joint)
	p.addTri(b2, b3, apex, joint)
	p.addTri(b3, b0, apex, joint)
	p.addQuad(b3, b2, b1, b0, vec3{0, -1, 0}, joint)
}

func normalize3(v vec3) vec3 {
	l := float32(math.Sqrt(float64(v[0]*v[0] + v[1]*v[1] + v[2]*v[2])))
	if l == 0 {
		return vec3{0, 1, 0}
	}
	return vec3{v[0] / l, v[1] / l, v[2] / l}
}

func eulerXYZ(degX, degY, degZ float32) [4]float32 {
	rx := float64(degX) * math.Pi / 360
	ry := float64(degY) * math.Pi / 360
	rz := float64(degZ) * math.Pi / 360
	cx, sx := math.Cos(rx), math.Sin(rx)
	cy, sy := math.Cos(ry), math.Sin(ry)
	cz, sz := math.Cos(rz), math.Sin(rz)

	// Q = Qy * Qx * Qz (yaw, pitch, roll) normalized
	qw := cy*cx*cz + sy*sx*sz
	qx := cy*sx*cz + sy*cx*sz
	qy := sy*cx*cz - cy*sx*sz
	qz := cy*cx*sz - sy*sx*cz
	l := math.Sqrt(qx*qx + qy*qy + qz*qz + qw*qw)
	if l == 0 {
		return [4]float32{0, 0, 0, 1}
	}
	return [4]float32{float32(qx / l), float32(qy / l), float32(qz / l), float32(qw / l)}
}

type channelSpec struct {
	joint  int
	path   string // "rotation" or "translation"
	times  []float32
	values []float32
}

type clipSpec struct {
	name     string
	channels []channelSpec
}

func rotTrack(joint int, times []float32, eulers ...[3]float32) channelSpec {
	vals := make([]float32, 0, len(eulers)*4)
	for _, e := range eulers {
		q := eulerXYZ(e[0], e[1], e[2])
		vals = append(vals, q[0], q[1], q[2], q[3])
	}
	return channelSpec{joint: joint, path: "rotation", times: times, values: vals}
}

func posTrack(joint int, times []float32, offsets ...vec3) channelSpec {
	rest := humanoidJoints[joint].localPos
	vals := make([]float32, 0, len(offsets)*3)
	for _, o := range offsets {
		vals = append(vals, rest[0]+o[0], rest[1]+o[1], rest[2]+o[2])
	}
	return channelSpec{joint: joint, path: "translation", times: times, values: vals}
}

func sharedClips() []clipSpec {
	return []clipSpec{
		{
			name: "Idle",
			channels: []channelSpec{
				posTrack(jHips, []float32{0, 0.8, 1.6}, vec3{0, 0, 0}, vec3{0, 0.015, 0}, vec3{0, 0, 0}),
				rotTrack(jChest, []float32{0, 0.8, 1.6}, [3]float32{0, 0, 0}, [3]float32{3, 0, 0}, [3]float32{0, 0, 0}),
				rotTrack(jLeftUpperArm, []float32{0, 0.8, 1.6}, [3]float32{0, 0, 5}, [3]float32{4, 0, 7}, [3]float32{0, 0, 5}),
				rotTrack(jRightUpperArm, []float32{0, 0.8, 1.6}, [3]float32{0, 0, -5}, [3]float32{4, 0, -7}, [3]float32{0, 0, -5}),
			},
		},
		{
			name: "Walk",
			channels: []channelSpec{
				posTrack(jHips, []float32{0, 0.2, 0.4, 0.6, 0.8}, vec3{0, 0, 0}, vec3{0, 0.03, 0}, vec3{0, 0, 0}, vec3{0, 0.03, 0}, vec3{0, 0, 0}),
				rotTrack(jSpine, []float32{0, 0.2, 0.4, 0.6, 0.8}, [3]float32{4, -6, 0}, [3]float32{4, 0, 0}, [3]float32{4, 6, 0}, [3]float32{4, 0, 0}, [3]float32{4, -6, 0}),
				rotTrack(jLeftUpperLeg, []float32{0, 0.2, 0.4, 0.6, 0.8}, [3]float32{-25, 0, 0}, [3]float32{0, 0, 0}, [3]float32{25, 0, 0}, [3]float32{0, 0, 0}, [3]float32{-25, 0, 0}),
				rotTrack(jLeftLowerLeg, []float32{0, 0.2, 0.4, 0.6, 0.8}, [3]float32{8, 0, 0}, [3]float32{25, 0, 0}, [3]float32{10, 0, 0}, [3]float32{35, 0, 0}, [3]float32{8, 0, 0}),
				rotTrack(jRightUpperLeg, []float32{0, 0.2, 0.4, 0.6, 0.8}, [3]float32{25, 0, 0}, [3]float32{0, 0, 0}, [3]float32{-25, 0, 0}, [3]float32{0, 0, 0}, [3]float32{25, 0, 0}),
				rotTrack(jRightLowerLeg, []float32{0, 0.2, 0.4, 0.6, 0.8}, [3]float32{10, 0, 0}, [3]float32{35, 0, 0}, [3]float32{8, 0, 0}, [3]float32{25, 0, 0}, [3]float32{10, 0, 0}),
				rotTrack(jLeftUpperArm, []float32{0, 0.2, 0.4, 0.6, 0.8}, [3]float32{22, 0, 5}, [3]float32{0, 0, 5}, [3]float32{-22, 0, 5}, [3]float32{0, 0, 5}, [3]float32{22, 0, 5}),
				rotTrack(jRightUpperArm, []float32{0, 0.2, 0.4, 0.6, 0.8}, [3]float32{-22, 0, -5}, [3]float32{0, 0, -5}, [3]float32{22, 0, -5}, [3]float32{0, 0, -5}, [3]float32{-22, 0, -5}),
			},
		},
		{
			name: "Run",
			channels: []channelSpec{
				posTrack(jHips, []float32{0, 0.125, 0.25, 0.375, 0.5}, vec3{0, -0.02, 0}, vec3{0, 0.06, 0}, vec3{0, -0.02, 0}, vec3{0, 0.06, 0}, vec3{0, -0.02, 0}),
				rotTrack(jSpine, []float32{0, 0.125, 0.25, 0.375, 0.5}, [3]float32{14, -10, 0}, [3]float32{12, 0, 0}, [3]float32{14, 10, 0}, [3]float32{12, 0, 0}, [3]float32{14, -10, 0}),
				rotTrack(jLeftUpperLeg, []float32{0, 0.125, 0.25, 0.375, 0.5}, [3]float32{-48, 0, 0}, [3]float32{0, 0, 0}, [3]float32{45, 0, 0}, [3]float32{0, 0, 0}, [3]float32{-48, 0, 0}),
				rotTrack(jLeftLowerLeg, []float32{0, 0.125, 0.25, 0.375, 0.5}, [3]float32{15, 0, 0}, [3]float32{55, 0, 0}, [3]float32{20, 0, 0}, [3]float32{65, 0, 0}, [3]float32{15, 0, 0}),
				rotTrack(jRightUpperLeg, []float32{0, 0.125, 0.25, 0.375, 0.5}, [3]float32{45, 0, 0}, [3]float32{0, 0, 0}, [3]float32{-48, 0, 0}, [3]float32{0, 0, 0}, [3]float32{45, 0, 0}),
				rotTrack(jRightLowerLeg, []float32{0, 0.125, 0.25, 0.375, 0.5}, [3]float32{20, 0, 0}, [3]float32{65, 0, 0}, [3]float32{15, 0, 0}, [3]float32{55, 0, 0}, [3]float32{20, 0, 0}),
				rotTrack(jLeftUpperArm, []float32{0, 0.125, 0.25, 0.375, 0.5}, [3]float32{42, 0, 8}, [3]float32{0, 0, 8}, [3]float32{-42, 0, 8}, [3]float32{0, 0, 8}, [3]float32{42, 0, 8}),
				rotTrack(jLeftLowerArm, []float32{0, 0.25, 0.5}, [3]float32{-45, 0, 0}, [3]float32{-55, 0, 0}, [3]float32{-45, 0, 0}),
				rotTrack(jRightUpperArm, []float32{0, 0.125, 0.25, 0.375, 0.5}, [3]float32{-42, 0, -8}, [3]float32{0, 0, -8}, [3]float32{42, 0, -8}, [3]float32{0, 0, -8}, [3]float32{-42, 0, -8}),
				rotTrack(jRightLowerArm, []float32{0, 0.25, 0.5}, [3]float32{-45, 0, 0}, [3]float32{-55, 0, 0}, [3]float32{-45, 0, 0}),
			},
		},
		{
			name: "Jump",
			channels: []channelSpec{
				posTrack(jHips, []float32{0, 0.15, 0.4, 0.65, 0.75}, vec3{0, -0.10, 0}, vec3{0, 0.32, 0}, vec3{0, 0.42, 0}, vec3{0, -0.06, 0}, vec3{0, 0, 0}),
				rotTrack(jLeftUpperLeg, []float32{0, 0.15, 0.4, 0.75}, [3]float32{-20, 0, 0}, [3]float32{-45, 0, 0}, [3]float32{-35, 0, 0}, [3]float32{0, 0, 0}),
				rotTrack(jLeftLowerLeg, []float32{0, 0.15, 0.4, 0.75}, [3]float32{35, 0, 0}, [3]float32{65, 0, 0}, [3]float32{50, 0, 0}, [3]float32{0, 0, 0}),
				rotTrack(jRightUpperLeg, []float32{0, 0.15, 0.4, 0.75}, [3]float32{-15, 0, 0}, [3]float32{-30, 0, 0}, [3]float32{-25, 0, 0}, [3]float32{0, 0, 0}),
				rotTrack(jLeftUpperArm, []float32{0, 0.25, 0.55, 0.75}, [3]float32{25, 0, 15}, [3]float32{-110, 0, 25}, [3]float32{-80, 0, 20}, [3]float32{0, 0, 5}),
				rotTrack(jRightUpperArm, []float32{0, 0.25, 0.55, 0.75}, [3]float32{25, 0, -15}, [3]float32{-110, 0, -25}, [3]float32{-80, 0, -20}, [3]float32{0, 0, -5}),
			},
		},
		{
			name: "Attack",
			channels: []channelSpec{
				rotTrack(jSpine, []float32{0, 0.18, 0.35, 0.6}, [3]float32{0, 0, 0}, [3]float32{-6, -24, 0}, [3]float32{14, 28, 0}, [3]float32{0, 0, 0}),
				rotTrack(jChest, []float32{0, 0.18, 0.35, 0.6}, [3]float32{0, 0, 0}, [3]float32{-5, -18, 0}, [3]float32{12, 22, 0}, [3]float32{0, 0, 0}),
				rotTrack(jRightUpperArm, []float32{0, 0.18, 0.35, 0.6}, [3]float32{0, 0, -10}, [3]float32{-115, -20, -20}, [3]float32{35, 30, -15}, [3]float32{0, 0, -5}),
				rotTrack(jRightLowerArm, []float32{0, 0.18, 0.35, 0.6}, [3]float32{-20, 0, 0}, [3]float32{-55, 0, 0}, [3]float32{-15, 0, 0}, [3]float32{0, 0, 0}),
				rotTrack(jLeftUpperArm, []float32{0, 0.18, 0.35, 0.6}, [3]float32{0, 0, 10}, [3]float32{-30, 15, 25}, [3]float32{18, -15, 20}, [3]float32{0, 0, 5}),
			},
		},
		{
			name: "AttackHeavy",
			channels: []channelSpec{
				posTrack(jHips, []float32{0, 0.35, 0.6, 0.95}, vec3{0, 0, 0}, vec3{0, 0.04, -0.04}, vec3{0, -0.08, 0.08}, vec3{0, 0, 0}),
				rotTrack(jSpine, []float32{0, 0.35, 0.6, 0.95}, [3]float32{0, 0, 0}, [3]float32{-16, -28, 0}, [3]float32{26, 32, 0}, [3]float32{0, 0, 0}),
				rotTrack(jChest, []float32{0, 0.35, 0.6, 0.95}, [3]float32{0, 0, 0}, [3]float32{-12, -20, 0}, [3]float32{18, 25, 0}, [3]float32{0, 0, 0}),
				rotTrack(jRightUpperArm, []float32{0, 0.35, 0.6, 0.95}, [3]float32{0, 0, -10}, [3]float32{-150, -10, -25}, [3]float32{50, 25, -10}, [3]float32{0, 0, -5}),
				rotTrack(jRightLowerArm, []float32{0, 0.35, 0.6, 0.95}, [3]float32{-15, 0, 0}, [3]float32{-35, 0, 0}, [3]float32{-10, 0, 0}, [3]float32{0, 0, 0}),
				rotTrack(jLeftUpperArm, []float32{0, 0.35, 0.6, 0.95}, [3]float32{0, 0, 10}, [3]float32{-85, 20, 15}, [3]float32{25, -15, 20}, [3]float32{0, 0, 5}),
			},
		},
		{
			name: "Block",
			channels: []channelSpec{
				posTrack(jHips, []float32{0, 0.5, 1.0}, vec3{0, -0.06, 0}, vec3{0, -0.07, 0}, vec3{0, -0.06, 0}),
				rotTrack(jSpine, []float32{0, 0.5, 1.0}, [3]float32{10, 18, 0}, [3]float32{12, 18, 0}, [3]float32{10, 18, 0}),
				rotTrack(jLeftUpperArm, []float32{0, 0.5, 1.0}, [3]float32{-55, 35, 15}, [3]float32{-58, 35, 15}, [3]float32{-55, 35, 15}),
				rotTrack(jLeftLowerArm, []float32{0, 0.5, 1.0}, [3]float32{-75, 0, 0}, [3]float32{-78, 0, 0}, [3]float32{-75, 0, 0}),
				rotTrack(jRightUpperArm, []float32{0, 0.5, 1.0}, [3]float32{15, 0, -18}, [3]float32{18, 0, -18}, [3]float32{15, 0, -18}),
			},
		},
		{
			name: "Dodge",
			channels: []channelSpec{
				posTrack(jHips, []float32{0, 0.15, 0.35, 0.55}, vec3{0, 0, 0}, vec3{0, -0.18, 0.12}, vec3{0, -0.14, 0.22}, vec3{0, 0, 0}),
				rotTrack(jSpine, []float32{0, 0.15, 0.35, 0.55}, [3]float32{0, 0, 0}, [3]float32{32, 0, 12}, [3]float32{26, 0, -10}, [3]float32{0, 0, 0}),
				rotTrack(jLeftUpperLeg, []float32{0, 0.15, 0.35, 0.55}, [3]float32{0, 0, 0}, [3]float32{-42, 0, 0}, [3]float32{-30, 0, 0}, [3]float32{0, 0, 0}),
				rotTrack(jLeftLowerLeg, []float32{0, 0.15, 0.35, 0.55}, [3]float32{0, 0, 0}, [3]float32{65, 0, 0}, [3]float32{45, 0, 0}, [3]float32{0, 0, 0}),
				rotTrack(jRightUpperLeg, []float32{0, 0.15, 0.35, 0.55}, [3]float32{0, 0, 0}, [3]float32{25, 0, 0}, [3]float32{18, 0, 0}, [3]float32{0, 0, 0}),
			},
		},
		{
			name: "Hit",
			channels: []channelSpec{
				posTrack(jHips, []float32{0, 0.12, 0.4}, vec3{0, 0, 0}, vec3{0, -0.04, -0.08}, vec3{0, 0, 0}),
				rotTrack(jSpine, []float32{0, 0.12, 0.4}, [3]float32{0, 0, 0}, [3]float32{-22, 12, 0}, [3]float32{0, 0, 0}),
				rotTrack(jChest, []float32{0, 0.12, 0.4}, [3]float32{0, 0, 0}, [3]float32{-18, 8, 0}, [3]float32{0, 0, 0}),
				rotTrack(jHead, []float32{0, 0.12, 0.4}, [3]float32{0, 0, 0}, [3]float32{-25, 0, 0}, [3]float32{0, 0, 0}),
				rotTrack(jLeftUpperArm, []float32{0, 0.12, 0.4}, [3]float32{0, 0, 5}, [3]float32{18, 0, 32}, [3]float32{0, 0, 5}),
				rotTrack(jRightUpperArm, []float32{0, 0.12, 0.4}, [3]float32{0, 0, -5}, [3]float32{18, 0, -32}, [3]float32{0, 0, -5}),
			},
		},
		{
			name: "Death",
			channels: []channelSpec{
				posTrack(jHips, []float32{0, 0.45, 0.9, 1.2}, vec3{0, 0, 0}, vec3{0, -0.35, -0.15}, vec3{0, -0.74, -0.32}, vec3{0, -0.76, -0.34}),
				rotTrack(jHips, []float32{0, 0.45, 0.9, 1.2}, [3]float32{0, 0, 0}, [3]float32{-35, 0, 5}, [3]float32{-86, 0, 8}, [3]float32{-88, 0, 8}),
				rotTrack(jSpine, []float32{0, 0.45, 1.2}, [3]float32{0, 0, 0}, [3]float32{10, 0, 0}, [3]float32{12, 0, 0}),
				rotTrack(jLeftUpperArm, []float32{0, 0.5, 1.2}, [3]float32{0, 0, 5}, [3]float32{-20, 0, 45}, [3]float32{-10, 0, 62}),
				rotTrack(jRightUpperArm, []float32{0, 0.5, 1.2}, [3]float32{0, 0, -5}, [3]float32{-20, 0, -45}, [3]float32{-10, 0, -62}),
			},
		},
		{
			name: "Defeat",
			channels: []channelSpec{
				posTrack(jHips, []float32{0, 0.5, 1.5}, vec3{0, 0, 0}, vec3{0, -0.32, 0}, vec3{0, -0.34, 0}),
				rotTrack(jSpine, []float32{0, 0.5, 1.5}, [3]float32{0, 0, 0}, [3]float32{24, 0, 0}, [3]float32{28, 0, 0}),
				rotTrack(jChest, []float32{0, 0.5, 1.5}, [3]float32{0, 0, 0}, [3]float32{18, 0, 0}, [3]float32{22, 0, 0}),
				rotTrack(jHead, []float32{0, 0.5, 1.5}, [3]float32{0, 0, 0}, [3]float32{30, 0, 0}, [3]float32{32, 0, 0}),
				rotTrack(jLeftUpperLeg, []float32{0, 0.5, 1.5}, [3]float32{0, 0, 0}, [3]float32{-65, 0, 0}, [3]float32{-68, 0, 0}),
				rotTrack(jLeftLowerLeg, []float32{0, 0.5, 1.5}, [3]float32{0, 0, 0}, [3]float32{110, 0, 0}, [3]float32{115, 0, 0}),
				rotTrack(jRightUpperLeg, []float32{0, 0.5, 1.5}, [3]float32{0, 0, 0}, [3]float32{-65, 0, 0}, [3]float32{-68, 0, 0}),
				rotTrack(jRightLowerLeg, []float32{0, 0.5, 1.5}, [3]float32{0, 0, 0}, [3]float32{110, 0, 0}, [3]float32{115, 0, 0}),
			},
		},
		{
			name: "Victory",
			channels: []channelSpec{
				posTrack(jHips, []float32{0, 0.3, 0.55, 0.85, 1.4}, vec3{0, 0, 0}, vec3{0, 0.14, 0}, vec3{0, 0, 0}, vec3{0, 0.04, 0}, vec3{0, 0, 0}),
				rotTrack(jChest, []float32{0, 0.3, 0.85, 1.4}, [3]float32{0, 0, 0}, [3]float32{-12, 0, 0}, [3]float32{-8, 0, 0}, [3]float32{-6, 0, 0}),
				rotTrack(jRightUpperArm, []float32{0, 0.3, 0.85, 1.4}, [3]float32{0, 0, -10}, [3]float32{-155, 0, -18}, [3]float32{-145, 0, -22}, [3]float32{-148, 0, -18}),
				rotTrack(jLeftUpperArm, []float32{0, 0.3, 0.85, 1.4}, [3]float32{0, 0, 10}, [3]float32{-45, 0, 35}, [3]float32{-35, 0, 28}, [3]float32{-40, 0, 30}),
			},
		},
	}
}

func buildKnight() ([]byte, error) {
	const (
		mSteel = iota
		mTunic
		mGold
		mLeather
	)
	mats := []materialDef{
		{name: "SteelArmor", baseColor: [4]float32{0.68, 0.72, 0.78, 1}, metallic: 0.75, roughness: 0.35},
		{name: "RoyalTunic", baseColor: [4]float32{0.16, 0.32, 0.68, 1}, metallic: 0.05, roughness: 0.80},
		{name: "GoldTrim", baseColor: [4]float32{0.85, 0.68, 0.22, 1}, metallic: 0.85, roughness: 0.28},
		{name: "Leather", baseColor: [4]float32{0.28, 0.18, 0.12, 1}, metallic: 0.05, roughness: 0.85},
	}
	prims := make([]*primBuilder, len(mats))
	for i := range prims {
		prims[i] = &primBuilder{material: i}
	}

	// Pelvis & belt
	prims[mLeather].addBox(0, 0.90, 0, 0.30, 0.12, 0.20, jHips)
	prims[mGold].addBox(0, 0.91, 0.105, 0.08, 0.08, 0.02, jHips)
	// Waist tunic
	prims[mTunic].addTaperedBox(0, 0.96, 1.22, 0, 0.30, 0.20, 0.34, 0.22, jSpine)
	// Armored chest & shoulder pauldrons
	prims[mSteel].addBox(0, 1.36, 0, 0.38, 0.28, 0.24, jChest)
	prims[mGold].addBox(0, 1.37, 0.125, 0.16, 0.14, 0.02, jChest)
	prims[mSteel].addBox(0.24, 1.48, 0, 0.16, 0.12, 0.18, jLeftUpperArm)
	prims[mSteel].addBox(-0.24, 1.48, 0, 0.16, 0.12, 0.18, jRightUpperArm)
	// Helmet, visor & crest
	prims[mSteel].addBox(0, 1.66, 0, 0.24, 0.26, 0.24, jHead)
	prims[mGold].addBox(0, 1.67, 0.125, 0.18, 0.06, 0.02, jHead)
	prims[mTunic].addTaperedBox(0, 1.79, 1.88, -0.02, 0.06, 0.22, 0.04, 0.16, jHead)
	// Left arm + heater shield
	prims[mTunic].addBox(0.24, 1.36, 0, 0.11, 0.20, 0.11, jLeftUpperArm)
	prims[mSteel].addBox(0.24, 1.14, 0, 0.11, 0.22, 0.11, jLeftLowerArm)
	prims[mSteel].addTaperedBox(0.32, 0.94, 1.32, 0.06, 0.04, 0.22, 0.04, 0.30, jLeftLowerArm)
	prims[mGold].addBox(0.345, 1.14, 0.06, 0.02, 0.12, 0.12, jLeftLowerArm)
	// Right arm + broadsword
	prims[mTunic].addBox(-0.24, 1.36, 0, 0.11, 0.20, 0.11, jRightUpperArm)
	prims[mSteel].addBox(-0.24, 1.14, 0, 0.11, 0.22, 0.11, jRightLowerArm)
	prims[mLeather].addBox(-0.24, 1.00, 0.06, 0.04, 0.04, 0.14, jRightLowerArm)
	prims[mGold].addBox(-0.24, 1.00, 0.14, 0.16, 0.04, 0.03, jRightLowerArm)
	prims[mSteel].addTaperedBox(-0.24, 0.98, 1.02, 0.42, 0.05, 0.54, 0.02, 0.54, jRightLowerArm)
	// Legs & boots
	prims[mTunic].addBox(0.11, 0.64, 0, 0.13, 0.36, 0.14, jLeftUpperLeg)
	prims[mSteel].addBox(0.11, 0.24, 0, 0.13, 0.40, 0.14, jLeftLowerLeg)
	prims[mLeather].addBox(0.11, 0.05, 0.03, 0.14, 0.10, 0.20, jLeftLowerLeg)
	prims[mTunic].addBox(-0.11, 0.64, 0, 0.13, 0.36, 0.14, jRightUpperLeg)
	prims[mSteel].addBox(-0.11, 0.24, 0, 0.13, 0.40, 0.14, jRightLowerLeg)
	prims[mLeather].addBox(-0.11, 0.05, 0.03, 0.14, 0.10, 0.20, jRightLowerLeg)

	return assembleGLTF("KnightMesh", mats, prims)
}

func buildMage() ([]byte, error) {
	const (
		mRobe = iota
		mGold
		mSkin
		mWood
		mCrystal
	)
	mats := []materialDef{
		{name: "ArcaneRobe", baseColor: [4]float32{0.34, 0.18, 0.56, 1}, metallic: 0.05, roughness: 0.85},
		{name: "GoldTrim", baseColor: [4]float32{0.88, 0.72, 0.28, 1}, metallic: 0.80, roughness: 0.30},
		{name: "Skin", baseColor: [4]float32{0.86, 0.69, 0.56, 1}, metallic: 0.00, roughness: 0.75},
		{name: "StaffWood", baseColor: [4]float32{0.32, 0.20, 0.11, 1}, metallic: 0.00, roughness: 0.80},
		{name: "ArcaneCrystal", baseColor: [4]float32{0.20, 0.85, 0.95, 1}, metallic: 0.10, roughness: 0.20, emissive: [3]float32{0.15, 0.65, 0.80}},
	}
	prims := make([]*primBuilder, len(mats))
	for i := range prims {
		prims[i] = &primBuilder{material: i}
	}

	// Flared robe skirt & sash
	prims[mRobe].addTaperedBox(0, 0.36, 0.94, 0, 0.46, 0.36, 0.30, 0.22, jHips)
	prims[mGold].addBox(0, 0.94, 0, 0.31, 0.08, 0.23, jHips)
	// Waist & mantle
	prims[mRobe].addTaperedBox(0, 0.98, 1.24, 0, 0.30, 0.21, 0.32, 0.22, jSpine)
	prims[mRobe].addBox(0, 1.36, 0, 0.34, 0.26, 0.22, jChest)
	prims[mGold].addTaperedBox(0, 1.44, 1.50, 0, 0.42, 0.26, 0.28, 0.20, jChest)
	// Head & wide-brim wizard hat
	prims[mSkin].addBox(0, 1.62, 0, 0.20, 0.20, 0.20, jHead)
	prims[mRobe].addBox(0, 1.73, 0, 0.46, 0.04, 0.46, jHead)
	prims[mGold].addBox(0, 1.76, 0, 0.26, 0.04, 0.26, jHead)
	prims[mRobe].addPyramid(0, 1.78, 2.08, 0, 0.24, 0.24, jHead)
	// Sleeved arms
	prims[mRobe].addBox(0.24, 1.36, 0, 0.12, 0.20, 0.12, jLeftUpperArm)
	prims[mRobe].addTaperedBox(0.24, 1.02, 1.26, 0, 0.16, 0.16, 0.11, 0.11, jLeftLowerArm)
	prims[mRobe].addBox(-0.24, 1.36, 0, 0.12, 0.20, 0.12, jRightUpperArm)
	prims[mRobe].addTaperedBox(-0.24, 1.02, 1.26, 0, 0.16, 0.16, 0.11, 0.11, jRightLowerArm)
	// Arcane staff + crystal in right hand
	prims[mWood].addBox(-0.24, 0.90, 0.12, 0.045, 1.56, 0.045, jRightLowerArm)
	prims[mGold].addBox(-0.24, 1.70, 0.12, 0.08, 0.05, 0.08, jRightLowerArm)
	prims[mCrystal].addPyramid(-0.24, 1.73, 1.88, 0.12, 0.11, 0.11, jRightLowerArm)
	// Legs & boots peeking below robe
	prims[mRobe].addBox(0.11, 0.64, 0, 0.11, 0.34, 0.11, jLeftUpperLeg)
	prims[mWood].addBox(0.11, 0.18, 0.02, 0.12, 0.36, 0.16, jLeftLowerLeg)
	prims[mRobe].addBox(-0.11, 0.64, 0, 0.11, 0.34, 0.11, jRightUpperLeg)
	prims[mWood].addBox(-0.11, 0.18, 0.02, 0.12, 0.36, 0.16, jRightLowerLeg)

	return assembleGLTF("MageMesh", mats, prims)
}

func assembleGLTF(meshName string, mats []materialDef, prims []*primBuilder) ([]byte, error) {
	var bin []byte
	type bv struct {
		Buffer     int `json:"buffer"`
		ByteOffset int `json:"byteOffset"`
		ByteLength int `json:"byteLength"`
		Target     int `json:"target,omitempty"`
	}
	type acc struct {
		BufferView    int       `json:"bufferView"`
		ComponentType int       `json:"componentType"`
		Count         int       `json:"count"`
		Type          string    `json:"type"`
		Min           []float32 `json:"min,omitempty"`
		Max           []float32 `json:"max,omitempty"`
	}

	var views []bv
	var accessors []acc

	appendPadded := func(data []byte, target int) int {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		off := len(bin)
		bin = append(bin, data...)
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		idx := len(views)
		views = append(views, bv{Buffer: 0, ByteOffset: off, ByteLength: len(data), Target: target})
		return idx
	}

	addFloat32Acc := func(vals []float32, accType string, count, target int, minV, maxV []float32) int {
		buf := make([]byte, 0, len(vals)*4)
		for _, v := range vals {
			if v == 0 {
				v = 0
			}
			buf = binary.LittleEndian.AppendUint32(buf, math.Float32bits(v))
		}
		vIdx := appendPadded(buf, target)
		aIdx := len(accessors)
		accessors = append(accessors, acc{
			BufferView:    vIdx,
			ComponentType: 5126,
			Count:         count,
			Type:          accType,
			Min:           minV,
			Max:           maxV,
		})
		return aIdx
	}

	addVec3Acc := func(vecs []vec3, target int, withBounds bool) int {
		floats := make([]float32, 0, len(vecs)*3)
		var minV, maxV []float32
		if withBounds && len(vecs) > 0 {
			mn := vecs[0]
			mx := vecs[0]
			for _, v := range vecs[1:] {
				for k := range 3 {
					if v[k] < mn[k] {
						mn[k] = v[k]
					}
					if v[k] > mx[k] {
						mx[k] = v[k]
					}
				}
			}
			minV = []float32{mn[0], mn[1], mn[2]}
			maxV = []float32{mx[0], mx[1], mx[2]}
		}
		for _, v := range vecs {
			floats = append(floats, v[0], v[1], v[2])
		}
		return addFloat32Acc(floats, "VEC3", len(vecs), target, minV, maxV)
	}

	// Build mesh primitives.
	var gltfPrims []map[string]any
	for _, pr := range prims {
		if len(pr.positions) == 0 {
			continue
		}
		posAcc := addVec3Acc(pr.positions, 34962, true)
		normAcc := addVec3Acc(pr.normals, 34962, false)

		jBuf := make([]byte, 0, len(pr.joints)*4)
		for _, j := range pr.joints {
			jBuf = append(jBuf, j[0], j[1], j[2], j[3])
		}
		jAcc := len(accessors)
		accessors = append(accessors, acc{
			BufferView:    appendPadded(jBuf, 34962),
			ComponentType: 5121,
			Count:         len(pr.joints),
			Type:          "VEC4",
		})

		wFloats := make([]float32, 0, len(pr.weights)*4)
		for _, w := range pr.weights {
			wFloats = append(wFloats, w[0], w[1], w[2], w[3])
		}
		wAcc := addFloat32Acc(wFloats, "VEC4", len(pr.weights), 34962, nil, nil)

		iBuf := make([]byte, 0, len(pr.indices)*2)
		for _, idx := range pr.indices {
			iBuf = binary.LittleEndian.AppendUint16(iBuf, idx)
		}
		iAcc := len(accessors)
		accessors = append(accessors, acc{
			BufferView:    appendPadded(iBuf, 34963),
			ComponentType: 5123,
			Count:         len(pr.indices),
			Type:          "SCALAR",
		})

		gltfPrims = append(gltfPrims, map[string]any{
			"attributes": map[string]int{
				"POSITION":  posAcc,
				"NORMAL":    normAcc,
				"JOINTS_0":  jAcc,
				"WEIGHTS_0": wAcc,
			},
			"indices":  iAcc,
			"material": pr.material,
		})
	}

	// Inverse bind matrices for the 12 joints.
	worldPos := jointWorldPositions()
	ibmFloats := make([]float32, 0, len(worldPos)*16)
	for _, wp := range worldPos {
		// Column-major 4x4 translation by -wp.
		ibmFloats = append(ibmFloats,
			1, 0, 0, 0,
			0, 1, 0, 0,
			0, 0, 1, 0,
			-wp[0], -wp[1], -wp[2], 1,
		)
	}
	ibmAcc := addFloat32Acc(ibmFloats, "MAT4", len(worldPos), 0, nil, nil)

	// Build nodes: 0 = Root, 1 = Body, 2..13 = joints.
	const jointBase = 2
	jointChildren := make([][]int, len(humanoidJoints))
	for i, j := range humanoidJoints {
		if j.parent >= 0 {
			jointChildren[j.parent] = append(jointChildren[j.parent], jointBase+i)
		}
	}
	nodes := make([]map[string]any, 0, jointBase+len(humanoidJoints))
	nodes = append(nodes, map[string]any{
		"name":     "Root",
		"children": []int{1, jointBase + jHips},
	})
	nodes = append(nodes, map[string]any{
		"name": "Body",
		"mesh": 0,
		"skin": 0,
	})
	skinJoints := make([]int, len(humanoidJoints))
	for i, j := range humanoidJoints {
		skinJoints[i] = jointBase + i
		node := map[string]any{
			"name":        j.name,
			"translation": []float32{j.localPos[0], j.localPos[1], j.localPos[2]},
		}
		if len(jointChildren[i]) > 0 {
			node["children"] = jointChildren[i]
		}
		nodes = append(nodes, node)
	}

	// Build materials.
	gltfMats := make([]map[string]any, 0, len(mats))
	for _, m := range mats {
		gm := map[string]any{
			"name": m.name,
			"pbrMetallicRoughness": map[string]any{
				"baseColorFactor": m.baseColor,
				"metallicFactor":  m.metallic,
				"roughnessFactor": m.roughness,
			},
		}
		if m.emissive != ([3]float32{}) {
			gm["emissiveFactor"] = m.emissive
		}
		gltfMats = append(gltfMats, gm)
	}

	// Build animations.
	clips := sharedClips()
	gltfAnims := make([]map[string]any, 0, len(clips))
	for _, cl := range clips {
		var samplers []map[string]any
		var channels []map[string]any
		for _, ch := range cl.channels {
			n := len(ch.times)
			if n == 0 {
				continue
			}
			inAcc := addFloat32Acc(ch.times, "SCALAR", n, 0, []float32{ch.times[0]}, []float32{ch.times[n-1]})
			outType := "VEC4"
			if ch.path == "translation" {
				outType = "VEC3"
			}
			outAcc := addFloat32Acc(ch.values, outType, n, 0, nil, nil)
			sIdx := len(samplers)
			samplers = append(samplers, map[string]any{
				"input":         inAcc,
				"output":        outAcc,
				"interpolation": "LINEAR",
			})
			channels = append(channels, map[string]any{
				"sampler": sIdx,
				"target": map[string]any{
					"node": jointBase + ch.joint,
					"path": ch.path,
				},
			})
		}
		gltfAnims = append(gltfAnims, map[string]any{
			"name":     cl.name,
			"samplers": samplers,
			"channels": channels,
		})
	}

	doc := map[string]any{
		"asset": map[string]any{
			"version":   "2.0",
			"generator": "nsgo cc0-adventurers",
			"copyright": "CC0-1.0 (nsgo-dev/nsgo-game contributors)",
		},
		"scene":       0,
		"scenes":      []map[string]any{{"nodes": []int{0}}},
		"nodes":       nodes,
		"materials":   gltfMats,
		"meshes":      []map[string]any{{"name": meshName, "primitives": gltfPrims}},
		"skins":       []map[string]any{{"name": "Humanoid", "skeleton": 0, "inverseBindMatrices": ibmAcc, "joints": skinJoints}},
		"buffers":     []map[string]any{{"byteLength": len(bin), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin)}},
		"bufferViews": views,
		"accessors":   accessors,
		"animations":  gltfAnims,
	}

	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}
