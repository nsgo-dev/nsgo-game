package loopsubdiv

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

// makeBenchSphere builds a UV sphere with UV seams (split seam vertices that weld geometrically),
// UV2s, linear vertex colors, a 2-component custom attribute, and optional 4-joint skinning weights.
func makeBenchSphere(segU, segV int, skinned bool) Input {
	cols := segU + 1
	rows := segV + 1
	nVerts := cols * rows
	in := Input{
		Positions:    make([]math3d.Vec3, nVerts),
		UVs:          make([]math3d.Vec2, nVerts),
		UV2s:         make([]math3d.Vec2, nVerts),
		Colors:       make([]core.Color, nVerts),
		LinearColors: make([]math3d.Vec4, nVerts),
		Custom: []Attribute{{
			Components: 2,
			Data:       make([]float32, nVerts*2),
		}},
		Indices: make([]uint32, 0, segU*segV*6),
	}
	if skinned {
		in.Joints = make([][4]uint16, nVerts)
		in.Weights = make([]math3d.Vec4, nVerts)
	}
	for iv := range rows {
		v := float64(iv) / float64(segV)
		theta := v * math.Pi
		sinT := math.Sin(theta)
		cosT := math.Cos(theta)
		for iu := range cols {
			u := float64(iu) / float64(segU)
			phi := u * 2 * math.Pi
			if iu == segU {
				// Exact same position on the UV seam so welding merges the seam.
				phi = 0
			}
			idx := iv*cols + iu
			x := float32(sinT * math.Cos(phi))
			y := float32(cosT)
			z := float32(sinT * math.Sin(phi))
			in.Positions[idx] = math3d.Vec3{X: x, Y: y, Z: z}
			in.UVs[idx] = math3d.Vec2{X: float32(u), Y: float32(v)}
			in.UV2s[idx] = math3d.Vec2{X: float32(u * 0.5), Y: float32(v * 0.5)}
			r := uint32(u * 255)
			g := uint32(v * 255)
			in.Colors[idx] = core.Color((r << 24) | (g << 16) | (128 << 8) | 255)
			in.LinearColors[idx] = math3d.Vec4{X: float32(u), Y: float32(v), Z: 0.5, W: 1}
			in.Custom[0].Data[idx*2] = float32(u + v)
			in.Custom[0].Data[idx*2+1] = float32(u - v)
			if skinned {
				jBase := uint16((iv * 6) / rows)
				in.Joints[idx] = [4]uint16{jBase, jBase + 1, jBase + 2, jBase + 3}
				w0 := float32(0.4 + 0.3*(1-v))
				w1 := float32(0.2 + 0.3*v)
				w2 := float32(0.15 + 0.1*u)
				w3 := float32(0.1 + 0.1*(1-u))
				in.Weights[idx] = NormalizeWeights(math3d.Vec4{X: w0, Y: w1, Z: w2, W: w3})
			}
		}
	}
	for iv := range segV {
		for iu := range segU {
			a := uint32(iv*cols + iu)
			b := a + 1
			c := a + uint32(cols)
			d := c + 1
			in.Indices = append(in.Indices, a, c, b, b, c, d)
		}
	}
	return in
}

// makeOpenGrid builds an open quad grid with boundary edges, corners, UV seams, and optional skinning.
func makeOpenGrid(nx, ny int, skinned bool) Input {
	cols := nx + 1
	rows := ny + 1
	n := cols * rows
	in := Input{
		Positions: make([]math3d.Vec3, n),
		UVs:       make([]math3d.Vec2, n),
		Indices:   make([]uint32, 0, nx*ny*6),
	}
	if skinned {
		in.Joints = make([][4]uint16, n)
		in.Weights = make([]math3d.Vec4, n)
	}
	for iy := range rows {
		for ix := range cols {
			idx := iy*cols + ix
			u := float32(ix) / float32(nx)
			v := float32(iy) / float32(ny)
			in.Positions[idx] = math3d.Vec3{X: u*2 - 1, Y: 0.15 * float32(math.Sin(float64(u*math.Pi))*math.Sin(float64(v*math.Pi))), Z: v*2 - 1}
			in.UVs[idx] = math3d.Vec2{X: u, Y: v}
			if skinned {
				in.Joints[idx] = [4]uint16{0, 1, 2, 3}
				in.Weights[idx] = NormalizeWeights(math3d.Vec4{X: 1 - u, Y: u, Z: 0.25 * (1 - v), W: 0.25 * v})
			}
		}
	}
	for iy := range ny {
		for ix := range nx {
			a := uint32(iy*cols + ix)
			b := a + 1
			c := a + uint32(cols)
			d := c + 1
			in.Indices = append(in.Indices, a, c, b, b, c, d)
		}
	}
	return in
}

// makeDegenerateInput builds a mesh containing a degenerate triangle (two identical vertex indices)
// alongside normal triangles to exercise the degenerate attr/geo pairing path in buildMesh.
func makeDegenerateInput() Input {
	return Input{
		Positions: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 1, Y: 0, Z: 0},
			{X: 0, Y: 1, Z: 0},
			{X: 1, Y: 1, Z: 0},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0},
			{X: 1, Y: 0},
			{X: 0, Y: 1},
			{X: 1, Y: 1},
		},
		Indices: []uint32{
			0, 1, 2,
			1, 3, 2,
			0, 0, 1, // degenerate triangle with repeated index
		},
	}
}

func hashOutput(out Output) string {
	h := sha256.New()
	var buf [16]byte
	writeU32 := func(v uint32) {
		binary.LittleEndian.PutUint32(buf[:4], v)
		h.Write(buf[:4])
	}
	writeF32 := func(v float32) {
		writeU32(math.Float32bits(v))
	}
	writeU32(uint32(len(out.Positions)))
	for _, p := range out.Positions {
		writeF32(p.X)
		writeF32(p.Y)
		writeF32(p.Z)
	}
	writeU32(uint32(len(out.Normals)))
	for _, n := range out.Normals {
		writeF32(n.X)
		writeF32(n.Y)
		writeF32(n.Z)
	}
	writeU32(uint32(len(out.UVs)))
	for _, u := range out.UVs {
		writeF32(u.X)
		writeF32(u.Y)
	}
	writeU32(uint32(len(out.UV2s)))
	for _, u := range out.UV2s {
		writeF32(u.X)
		writeF32(u.Y)
	}
	writeU32(uint32(len(out.Colors)))
	for _, c := range out.Colors {
		writeU32(uint32(c))
	}
	writeU32(uint32(len(out.LinearColors)))
	for _, c := range out.LinearColors {
		writeF32(c.X)
		writeF32(c.Y)
		writeF32(c.Z)
		writeF32(c.W)
	}
	writeU32(uint32(len(out.Custom)))
	for _, a := range out.Custom {
		writeU32(uint32(a.Components))
		writeU32(uint32(len(a.Data)))
		for _, v := range a.Data {
			writeF32(v)
		}
	}
	writeU32(uint32(len(out.Indices)))
	for _, idx := range out.Indices {
		writeU32(idx)
	}
	writeU32(uint32(len(out.Joints)))
	for _, j := range out.Joints {
		binary.LittleEndian.PutUint16(buf[0:2], j[0])
		binary.LittleEndian.PutUint16(buf[2:4], j[1])
		binary.LittleEndian.PutUint16(buf[4:6], j[2])
		binary.LittleEndian.PutUint16(buf[6:8], j[3])
		h.Write(buf[:8])
	}
	writeU32(uint32(len(out.Weights)))
	for _, w := range out.Weights {
		writeF32(w.X)
		writeF32(w.Y)
		writeF32(w.Z)
		writeF32(w.W)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func refComputeNormals(pos []math3d.Vec3, geo []uint32) []math3d.Vec3 {
	normals := make([]math3d.Vec3, len(pos))
	for t := 0; t < len(geo); t += 3 {
		a, b, c := geo[t], geo[t+1], geo[t+2]
		n := triNormal(pos[a], pos[b], pos[c])
		normals[a] = normals[a].Add(n)
		normals[b] = normals[b].Add(n)
		normals[c] = normals[c].Add(n)
	}
	for i := range normals {
		normals[i] = unit(normals[i])
	}
	return normals
}

// refSubdivide is a straightforward map-based reference implementation of Loop subdivision
// used to verify bit-exact parity across architectures without hardcoded architecture-specific hashes.
func refSubdivide(in Input, levels int) Output {
	weld := make(map[qKey]uint32, len(in.Positions))
	canon := make([]uint32, len(in.Positions))
	s := refSurf{uv: in.UVs, uv2: in.UV2s, color: in.Colors, linearColor: in.LinearColors, custom: in.Custom}
	for i, p := range in.Positions {
		k := qKey{quantizeWeld(p.X), quantizeWeld(p.Y), quantizeWeld(p.Z)}
		c, ok := weld[k]
		if !ok {
			c = uint32(len(s.pos))
			weld[k] = c
			s.pos = append(s.pos, p)
		}
		canon[i] = c
	}
	hasAttr := len(in.UVs) > 0 || len(in.UV2s) > 0 || len(in.Colors) > 0 || len(in.LinearColors) > 0 || len(in.Custom) > 0
	if len(in.Indices) > 0 {
		for i := 0; i+2 < len(in.Indices); i += 3 {
			a, b, c := in.Indices[i], in.Indices[i+1], in.Indices[i+2]
			s.geo = append(s.geo, canon[a], canon[b], canon[c])
			if hasAttr {
				s.attr = append(s.attr, a, b, c)
			}
		}
	} else {
		for i := 0; i+2 < len(in.Positions); i += 3 {
			a, b, c := uint32(i), uint32(i+1), uint32(i+2)
			s.geo = append(s.geo, canon[a], canon[b], canon[c])
			if hasAttr {
				s.attr = append(s.attr, a, b, c)
			}
		}
	}
	if len(in.Joints) > 0 {
		nv := len(s.pos)
		groups := make([][]int, nv)
		for i, c := range canon {
			groups[c] = append(groups[c], i)
		}
		s.skin = make([]skinInfluence, nv)
		var acc skinAccum
		for c, verts := range groups {
			acc.reset()
			for _, idx := range verts {
				acc.add(skinInfluence{joints: in.Joints[idx], weights: NormalizeWeights(in.Weights[idx])}, 1.0)
			}
			s.skin[c] = acc.finish(in.Joints[verts[0]][0])
		}
	}

	for range levels {
		s = refSubdivideStep(s)
	}
	return refBuildMesh(s)
}

type refSurf struct {
	pos         []math3d.Vec3
	geo         []uint32
	attr        []uint32
	uv          []math3d.Vec2
	uv2         []math3d.Vec2
	color       []core.Color
	linearColor []math3d.Vec4
	custom      []Attribute
	skin        []skinInfluence
}

func refSubdivideStep(s refSurf) refSurf {
	type refEdgeInfo struct {
		e     loopEdge
		faces int
		opp   [2]uint32
	}
	nTri := len(s.geo) / 3
	edgeIdx := make(map[loopEdge]uint32, nTri*3/2+1)
	var edges []refEdgeInfo
	triEdges := make([]uint32, 0, len(s.geo))
	for t := range nTri {
		g := s.geo[t*3 : t*3+3]
		for k := range 3 {
			e := makeLoopEdge(g[k], g[(k+1)%3])
			i, ok := edgeIdx[e]
			if !ok {
				i = uint32(len(edges))
				edgeIdx[e] = i
				edges = append(edges, refEdgeInfo{e: e})
			}
			info := &edges[i]
			if info.faces < 2 {
				info.opp[info.faces] = g[(k+2)%3]
			}
			info.faces++
			triEdges = append(triEdges, i)
		}
	}
	nv := len(s.pos)
	sum := make([]math3d.Vec3, nv)
	valence := make([]int, nv)
	creases := make([]int, nv)
	creaseNb := make([][2]uint32, nv)
	var nbs [][]uint32
	hasSkin := len(s.skin) > 0
	if hasSkin {
		nbs = make([][]uint32, nv)
	}
	for _, info := range edges {
		a, b := info.e.a, info.e.b
		if a == b {
			continue
		}
		if info.faces == 2 {
			sum[a] = sum[a].Add(s.pos[b])
			sum[b] = sum[b].Add(s.pos[a])
			valence[a]++
			valence[b]++
			if hasSkin {
				nbs[a] = append(nbs[a], b)
				nbs[b] = append(nbs[b], a)
			}
			continue
		}
		for _, v := range [2][2]uint32{{a, b}, {b, a}} {
			if creases[v[0]] < 2 {
				creaseNb[v[0]][creases[v[0]]] = v[1]
			}
			creases[v[0]]++
		}
	}
	next := refSurf{pos: make([]math3d.Vec3, nv, nv+len(edges))}
	if hasSkin {
		next.skin = make([]skinInfluence, nv, nv+len(edges))
	}
	var acc skinAccum
	for v, p := range s.pos {
		switch {
		case creases[v] == 2:
			n0, n1 := s.pos[creaseNb[v][0]], s.pos[creaseNb[v][1]]
			if dot(unit(n0.Sub(p)), unit(n1.Sub(p))) > subdivideCornerCos {
				next.pos[v] = p
				if hasSkin {
					next.skin[v] = s.skin[v]
				}
				continue
			}
			next.pos[v] = blend(p, 0.75, n0.Add(n1), 0.125)
			if hasSkin {
				acc.reset()
				acc.add(s.skin[v], 0.75)
				acc.add(s.skin[creaseNb[v][0]], 0.125)
				acc.add(s.skin[creaseNb[v][1]], 0.125)
				next.skin[v] = acc.finish(s.skin[v].joints[0])
			}
		case creases[v] > 0 || valence[v] == 0:
			next.pos[v] = p
			if hasSkin {
				next.skin[v] = s.skin[v]
			}
		default:
			k := float64(valence[v])
			beta64 := loopBeta(k)
			beta := float32(beta64)
			next.pos[v] = blend(p, 1-float32(float32(k)*beta), sum[v], beta)
			if hasSkin {
				acc.reset()
				acc.add(s.skin[v], 1-float64(k*beta64))
				for _, nb := range nbs[v] {
					acc.add(s.skin[nb], beta64)
				}
				next.skin[v] = acc.finish(s.skin[v].joints[0])
			}
		}
	}
	for _, info := range edges {
		a, b := s.pos[info.e.a], s.pos[info.e.b]
		if info.faces == 2 && info.e.a != info.e.b {
			o0, o1 := s.pos[info.opp[0]], s.pos[info.opp[1]]
			next.pos = append(next.pos, blend(a.Add(b), 0.375, o0.Add(o1), 0.125))
			if hasSkin {
				acc.reset()
				acc.add(s.skin[info.e.a], 0.375)
				acc.add(s.skin[info.e.b], 0.375)
				acc.add(s.skin[info.opp[0]], 0.125)
				acc.add(s.skin[info.opp[1]], 0.125)
				next.skin = append(next.skin, acc.finish(s.skin[info.e.a].joints[0]))
			}
			continue
		}
		next.pos = append(next.pos, a.Add(b).Scale(0.5))
		if hasSkin {
			acc.reset()
			acc.add(s.skin[info.e.a], 0.5)
			acc.add(s.skin[info.e.b], 0.5)
			next.skin = append(next.skin, acc.finish(s.skin[info.e.a].joints[0]))
		}
	}
	for t := range nTri {
		a, b, c := s.geo[t*3], s.geo[t*3+1], s.geo[t*3+2]
		ab, bc, ca := uint32(nv)+triEdges[t*3], uint32(nv)+triEdges[t*3+1], uint32(nv)+triEdges[t*3+2]
		next.geo = append(next.geo, a, ab, ca, ab, b, bc, ca, bc, c, ab, bc, ca)
	}
	if s.attr != nil {
		refSubdivideAttrs(&next, s)
	}
	return next
}

func refSubdivideAttrs(next *refSurf, s refSurf) {
	next.uv = slices.Clone(s.uv)
	next.uv2 = slices.Clone(s.uv2)
	next.color = slices.Clone(s.color)
	next.linearColor = slices.Clone(s.linearColor)
	n := uint32(max(len(s.uv), len(s.uv2), len(s.color), len(s.linearColor)))
	if len(s.custom) > 0 {
		next.custom = make([]Attribute, len(s.custom))
		for i, a := range s.custom {
			next.custom[i] = Attribute{Components: a.Components, Data: slices.Clone(a.Data)}
			n = max(n, uint32(len(a.Data)/a.Components))
		}
	}
	mid := make(map[[2]uint32]uint32)
	midpoint := func(a, b uint32) uint32 {
		if a > b {
			a, b = b, a
		}
		if a == b {
			return a
		}
		if i, ok := mid[[2]uint32{a, b}]; ok {
			return i
		}
		i := n
		n++
		mid[[2]uint32{a, b}] = i
		if len(next.uv) > 0 {
			next.uv = append(next.uv, next.uv[a].Add(next.uv[b]).Scale(0.5))
		}
		if len(next.uv2) > 0 {
			next.uv2 = append(next.uv2, next.uv2[a].Add(next.uv2[b]).Scale(0.5))
		}
		if len(next.color) > 0 {
			next.color = append(next.color, midColor(next.color[a], next.color[b]))
		}
		if len(next.linearColor) > 0 {
			next.linearColor = append(next.linearColor, midLinearColor(next.linearColor[a], next.linearColor[b]))
		}
		for ci := range next.custom {
			c := &next.custom[ci]
			k := c.Components
			for j := range k {
				c.Data = append(c.Data, float32(0.5*(float64(c.Data[int(a)*k+j])+float64(c.Data[int(b)*k+j]))))
			}
		}
		return i
	}
	for t := 0; t < len(s.attr); t += 3 {
		a, b, c := s.attr[t], s.attr[t+1], s.attr[t+2]
		ab, bc, ca := midpoint(a, b), midpoint(b, c), midpoint(c, a)
		next.attr = append(next.attr, a, ab, ca, ab, b, bc, ca, bc, c, ab, bc, ca)
	}
}

func refBuildMesh(s refSurf) Output {
	normals := refComputeNormals(s.pos, s.geo)
	hasSkin := len(s.skin) > 0
	var out Output
	out.Indices = make([]uint32, len(s.geo))
	if len(s.custom) > 0 {
		out.Custom = make([]Attribute, len(s.custom))
		for i, a := range s.custom {
			out.Custom[i].Components = a.Components
		}
	}
	if s.attr == nil {
		out.Positions = s.pos
		out.Normals = normals
		copy(out.Indices, s.geo)
		if hasSkin {
			out.Joints = make([][4]uint16, len(s.pos))
			out.Weights = make([]math3d.Vec4, len(s.pos))
			for i, sk := range s.skin {
				out.Joints[i] = sk.joints
				out.Weights[i] = sk.weights
			}
		}
		return out
	}
	verts := make(map[[2]uint32]uint32, len(s.pos))
	for i, g := range s.geo {
		key := [2]uint32{g, s.attr[i]}
		v, ok := verts[key]
		if !ok {
			v = uint32(len(out.Positions))
			verts[key] = v
			out.Positions = append(out.Positions, s.pos[g])
			out.Normals = append(out.Normals, normals[g])
			if len(s.uv) > 0 {
				out.UVs = append(out.UVs, s.uv[key[1]])
			}
			if len(s.uv2) > 0 {
				out.UV2s = append(out.UV2s, s.uv2[key[1]])
			}
			if len(s.color) > 0 {
				out.Colors = append(out.Colors, s.color[key[1]])
			}
			if len(s.linearColor) > 0 {
				out.LinearColors = append(out.LinearColors, s.linearColor[key[1]])
			}
			for ci, a := range s.custom {
				k := int(key[1]) * a.Components
				out.Custom[ci].Data = append(out.Custom[ci].Data, a.Data[k:k+a.Components]...)
			}
			if hasSkin {
				out.Joints = append(out.Joints, s.skin[g].joints)
				out.Weights = append(out.Weights, s.skin[g].weights)
			}
		}
		out.Indices[i] = v
	}
	return out
}

func makeUnindexedFrom(src Input) Input {
	out := Input{
		Positions: make([]math3d.Vec3, len(src.Indices)),
		UVs:       make([]math3d.Vec2, len(src.Indices)),
	}
	if len(src.Joints) > 0 {
		out.Joints = make([][4]uint16, len(src.Indices))
		out.Weights = make([]math3d.Vec4, len(src.Indices))
	}
	for i, idx := range src.Indices {
		out.Positions[i] = src.Positions[idx]
		out.UVs[i] = src.UVs[idx]
		if len(src.Joints) > 0 {
			out.Joints[i] = src.Joints[idx]
			out.Weights[i] = src.Weights[idx]
		}
	}
	return out
}

// makeTriangleSoup returns nTri triangles over nv scattered vertices with repeated corners and shared edges as they fall: edges of more than two triangles, degenerate triangles, attributes meeting several positions and, over many vertices, close to three edges per triangle, which outgrow the edge and midpoint tables.
func makeTriangleSoup(nv, nTri int, skinned bool) Input {
	r := rand.New(rand.NewPCG(uint64(nv), uint64(nTri)))
	f := func() float32 { return r.Float32()*4 - 2 }
	in := Input{Custom: []Attribute{{Components: 3}}}
	for range nv {
		in.Positions = append(in.Positions, math3d.Vec3{X: f(), Y: f(), Z: f()})
		in.UVs = append(in.UVs, math3d.Vec2{X: f(), Y: f()})
		in.UV2s = append(in.UV2s, math3d.Vec2{X: f(), Y: f()})
		in.Colors = append(in.Colors, core.Color(r.Uint32()))
		in.LinearColors = append(in.LinearColors, math3d.Vec4{X: f(), Y: f(), Z: f(), W: 1})
		in.Custom[0].Data = append(in.Custom[0].Data, f(), f(), f())
		if skinned {
			in.Joints = append(in.Joints, [4]uint16{uint16(r.IntN(9)), uint16(r.IntN(9)), uint16(r.IntN(MaxJoints)), MaxJoints - 1})
			in.Weights = append(in.Weights, math3d.Vec4{X: r.Float32(), Y: r.Float32(), Z: r.Float32()})
		}
	}
	for range nTri * 3 {
		in.Indices = append(in.Indices, uint32(r.IntN(nv)))
	}
	return in
}

func TestSubdivideBitExactParity(t *testing.T) {
	cases := []struct {
		name   string
		in     Input
		levels int
	}{
		{"static_sphere_l1", makeBenchSphere(12, 8, false), 1},
		{"static_sphere_l2", makeBenchSphere(12, 8, false), 2},
		{"skinned_sphere_l1", makeBenchSphere(12, 8, true), 1},
		{"skinned_sphere_l2", makeBenchSphere(12, 8, true), 2},
		{"no_attr_l2", Input{Positions: makeBenchSphere(8, 6, false).Positions, Indices: makeBenchSphere(8, 6, false).Indices}, 2},
		{"no_attr_skinned_l2", Input{Positions: makeBenchSphere(8, 6, true).Positions, Indices: makeBenchSphere(8, 6, true).Indices, Joints: makeBenchSphere(8, 6, true).Joints, Weights: makeBenchSphere(8, 6, true).Weights}, 2},
		{"open_grid_l1", makeOpenGrid(6, 5, false), 1},
		{"open_grid_l2", makeOpenGrid(6, 5, false), 2},
		{"open_grid_skinned_l2", makeOpenGrid(6, 5, true), 2},
		{"unindexed_static_l2", makeUnindexedFrom(makeOpenGrid(5, 4, false)), 2},
		{"unindexed_skinned_l2", makeUnindexedFrom(makeOpenGrid(5, 4, true)), 2},
		{"unindexed_sphere_l1", makeUnindexedFrom(makeBenchSphere(12, 11, false)), 1},
		{"degenerate_l1", makeDegenerateInput(), 1},
		{"degenerate_l2", makeDegenerateInput(), 2},
		{"nonmanifold_soup_l3", makeTriangleSoup(12, 40, false), 3},
		{"nonmanifold_soup_skinned_l2", makeTriangleSoup(12, 40, true), 2},
		{"sparse_soup_l2", makeTriangleSoup(3000, 1000, false), 2},
		{"sparse_soup_skinned_l1", makeTriangleSoup(3000, 1000, true), 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			origUV := slices.Clone(tc.in.UVs)
			origIdx := slices.Clone(tc.in.Indices)
			want := refSubdivide(tc.in, tc.levels)
			// Run twice to exercise both cold and pooled scratch reuse.
			var firstHash string
			for run := range 2 {
				got := Subdivide(tc.in, tc.levels)
				h := hashOutput(got)
				if run == 0 {
					firstHash = h
				} else if h != firstHash {
					t.Fatalf("pooled run %d hash %s != cold run hash %s", run, h, firstHash)
				}
				if !reflect.DeepEqual(got.Positions, want.Positions) {
					t.Fatalf("run %d: Positions mismatch", run)
				}
				if !reflect.DeepEqual(got.Normals, want.Normals) {
					t.Fatalf("run %d: Normals mismatch", run)
				}
				if !reflect.DeepEqual(got.UVs, want.UVs) {
					t.Fatalf("run %d: UVs mismatch", run)
				}
				if !reflect.DeepEqual(got.UV2s, want.UV2s) {
					t.Fatalf("run %d: UV2s mismatch", run)
				}
				if !reflect.DeepEqual(got.Colors, want.Colors) {
					t.Fatalf("run %d: Colors mismatch", run)
				}
				if !reflect.DeepEqual(got.LinearColors, want.LinearColors) {
					t.Fatalf("run %d: LinearColors mismatch", run)
				}
				if !reflect.DeepEqual(got.Custom, want.Custom) {
					t.Fatalf("run %d: Custom mismatch", run)
				}
				if !reflect.DeepEqual(got.Indices, want.Indices) {
					t.Fatalf("run %d: Indices mismatch", run)
				}
				if !reflect.DeepEqual(got.Joints, want.Joints) {
					t.Fatalf("run %d: Joints mismatch", run)
				}
				if !reflect.DeepEqual(got.Weights, want.Weights) {
					t.Fatalf("run %d: Weights mismatch", run)
				}
			}
			if !slices.Equal(tc.in.UVs, origUV) || !slices.Equal(tc.in.Indices, origIdx) {
				t.Fatal("Subdivide mutated input slices")
			}
		})
	}
}

// TestSubdivideSameOnEveryArchitecture holds the result to one hash for amd64 and arm64, as a fused multiply-add anywhere in the subdivision changes it on arm64.
func TestSubdivideSameOnEveryArchitecture(t *testing.T) {
	const want = "2acf48f6c80b1e62"
	if got := hashOutput(Subdivide(makeTriangleSoup(12, 40, true), 2))[:16]; got != want {
		t.Errorf("hash %s, want %s", got, want)
	}
}

func TestSubdivideConcurrentAndOutputIsolation(t *testing.T) {
	staticIn := makeBenchSphere(12, 8, false)
	skinnedIn := makeBenchSphere(12, 8, true)
	noAttrIn := Input{Positions: staticIn.Positions, Indices: staticIn.Indices}
	wantStatic := hashOutput(Subdivide(staticIn, 2))
	wantSkinned := hashOutput(Subdivide(skinnedIn, 2))
	wantNoAttr := hashOutput(Subdivide(noAttrIn, 2))

	const workers = 4
	done := make(chan error, workers)
	for w := range workers {
		go func(id int) {
			for iter := range 8 {
				var out Output
				var want string
				switch (id + iter) % 3 {
				case 0:
					out, want = Subdivide(staticIn, 2), wantStatic
				case 1:
					out, want = Subdivide(skinnedIn, 2), wantSkinned
				default:
					out, want = Subdivide(noAttrIn, 2), wantNoAttr
				}
				if got := hashOutput(out); got != want {
					done <- &hashMismatchError{got: got, want: want}
					return
				}
				// Mutate returned output to confirm no scratch buffer aliases Output.
				if len(out.Positions) > 0 {
					out.Positions[0] = math3d.Vec3{X: 999, Y: -999, Z: 42}
				}
				if len(out.Normals) > 0 {
					out.Normals[0] = math3d.Vec3{X: 0, Y: 0, Z: 0}
				}
				if len(out.Indices) > 0 {
					out.Indices[0] = 0xdeadbeef
				}
			}
			done <- nil
		}(w)
	}
	for range workers {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

type hashMismatchError struct{ got, want string }

func (e *hashMismatchError) Error() string {
	return "output hash mismatch: got " + e.got + ", want " + e.want
}

func TestSubdivScratchCacheBound(t *testing.T) {
	subdivScratchCache.Store(nil)
	in := makeBenchSphere(12, 8, true)
	_ = Subdivide(in, 2)
	cached := subdivScratchCache.Load()
	if cached == nil {
		t.Fatal("expected normal-sized scratch to be retained in cache")
	}
	if b := subdivScratchBytes(cached); b > maxRetainedSubdivScratchBytes {
		t.Fatalf("retained scratch %d bytes exceeds bound %d", b, maxRetainedSubdivScratchBytes)
	}

	// Verify oversized scratch is rejected from the persistent cache slot.
	subdivScratchCache.Store(nil)
	oversized := &subdivScratch{
		edges: make([]loopEdgeInfo, maxRetainedSubdivScratchBytes/16+1),
	}
	putSubdivScratch(oversized)
	if subdivScratchCache.Load() != nil {
		t.Fatal("oversized scratch should not be retained in persistent cache slot")
	}
}

func BenchmarkSubdivideStaticLevel1(b *testing.B) {
	in := makeBenchSphere(40, 24, false)
	b.ReportAllocs()
	for b.Loop() {
		out := Subdivide(in, 1)
		if len(out.Indices) == 0 {
			b.Fatal("empty output")
		}
	}
}

func BenchmarkSubdivideStaticLevel2(b *testing.B) {
	in := makeBenchSphere(40, 24, false)
	b.ReportAllocs()
	for b.Loop() {
		out := Subdivide(in, 2)
		if len(out.Indices) == 0 {
			b.Fatal("empty output")
		}
	}
}

func BenchmarkSubdivideSkinnedLevel1(b *testing.B) {
	in := makeBenchSphere(40, 24, true)
	b.ReportAllocs()
	for b.Loop() {
		out := Subdivide(in, 1)
		if len(out.Indices) == 0 {
			b.Fatal("empty output")
		}
	}
}

func BenchmarkSubdivideSkinnedLevel2(b *testing.B) {
	in := makeBenchSphere(40, 24, true)
	b.ReportAllocs()
	for b.Loop() {
		out := Subdivide(in, 2)
		if len(out.Indices) == 0 {
			b.Fatal("empty output")
		}
	}
}
