package render3d

import (
	"encoding/base64"
	"encoding/binary"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const (
	// ltcLUTSize is the edge resolution (16x16) of the LTC1 and LTC2 lookup tables
	// embedded inside ClusterParams and FallbackLightUniform (0 extra GPU texture bindings).
	ltcLUTSize = 16
	// ltcUniformByteSize is the std140/WGSL byte size of ltc1 (256 vec4<f32> = 4096 B)
	// plus ltc2 (128 vec4<f32> = 2048 B, packing two (fScale, fBias) pairs per vec4) = 6144 B.
	ltcUniformByteSize = ltcLUTSize*ltcLUTSize*16 + (ltcLUTSize*ltcLUTSize/2)*16
)

type ltcLUTData struct {
	ltc1F32  [ltcLUTSize * ltcLUTSize][4]float32
	ltc2F32  [ltcLUTSize * ltcLUTSize][2]float32
	uboBytes [ltcUniformByteSize]byte
}

var (
	ltcTablesOnce sync.Once
	ltcTablesVal  ltcLUTData
)

func catmullRom(p0, p1, p2, p3, t float64) float64 {
	t2 := t * t
	t3 := t2 * t
	return 0.5 * ((2.0 * p1) +
		(-p0+p2)*t +
		(2.0*p0-5.0*p1+4.0*p2-p3)*t2 +
		(-p0+3.0*p1-3.0*p2+p3)*t3)
}

func ltcTables() *ltcLUTData {
	ltcTablesOnce.Do(func() {
		raw, err := base64.StdEncoding.DecodeString(ltcControlGridBase64)
		if err != nil || len(raw) < ltcControlGridSize*ltcControlGridSize*6*2 {
			panic("render3d: corrupt embedded LTC control grid")
		}
		var ctrl [ltcControlGridSize * ltcControlGridSize][6]float64
		for i := range ctrl {
			base := i * 12
			for c := range 6 {
				ctrl[i][c] = float64(float16ToFloat32(binary.LittleEndian.Uint16(raw[base+c*2:])))
			}
		}
		sampleCtrl := func(x, y, ch int) float64 {
			x = min(max(x, 0), ltcControlGridSize-1)
			y = min(max(y, 0), ltcControlGridSize-1)
			return ctrl[y*ltcControlGridSize+x][ch]
		}
		// Monotonicity-preserving Catmull-Rom bicubic resampling clamped to the enclosing
		// 2x2 control knot range so overshoot can never flip the sign of m00, m22, or det(Minv).
		bicubic := func(u, v float64, ch int) float32 {
			fx := u * float64(ltcControlGridSize-1)
			fy := v * float64(ltcControlGridSize-1)
			ix := int(math.Floor(fx))
			iy := int(math.Floor(fy))
			tx := fx - float64(ix)
			ty := fy - float64(iy)
			var row [4]float64
			for dy := -1; dy <= 2; dy++ {
				row[dy+1] = catmullRom(
					sampleCtrl(ix-1, iy+dy, ch),
					sampleCtrl(ix+0, iy+dy, ch),
					sampleCtrl(ix+1, iy+dy, ch),
					sampleCtrl(ix+2, iy+dy, ch),
					tx,
				)
			}
			val := catmullRom(row[0], row[1], row[2], row[3], ty)
			if math.IsNaN(val) || math.IsInf(val, 0) {
				val = sampleCtrl(ix, iy, ch)
			}
			k00 := sampleCtrl(ix, iy, ch)
			k10 := sampleCtrl(ix+1, iy, ch)
			k01 := sampleCtrl(ix, iy+1, ch)
			k11 := sampleCtrl(ix+1, iy+1, ch)
			lo := min(min(k00, k10), min(k01, k11))
			hi := max(max(k00, k10), max(k01, k11))
			return float32(min(max(val, lo), hi))
		}

		const ltc2Offset = ltcLUTSize * ltcLUTSize * 16
		for y := range ltcLUTSize {
			v := float64(y) / float64(ltcLUTSize-1)
			for x := range ltcLUTSize {
				u := float64(x) / float64(ltcLUTSize-1)
				idx := y*ltcLUTSize + x

				m00 := max(bicubic(u, v, 0), 1e-4)
				m02 := bicubic(u, v, 1)
				m20 := bicubic(u, v, 2)
				m22 := max(bicubic(u, v, 3), 1e-4)
				fScale := clamp01(bicubic(u, v, 4))
				fBias := clamp01(bicubic(u, v, 5))

				ltcTablesVal.ltc1F32[idx] = [4]float32{m00, m02, m20, m22}
				ltcTablesVal.ltc2F32[idx] = [2]float32{fScale, fBias}

				off1 := idx * 16
				binary.LittleEndian.PutUint32(ltcTablesVal.uboBytes[off1+0:], math.Float32bits(m00))
				binary.LittleEndian.PutUint32(ltcTablesVal.uboBytes[off1+4:], math.Float32bits(m02))
				binary.LittleEndian.PutUint32(ltcTablesVal.uboBytes[off1+8:], math.Float32bits(m20))
				binary.LittleEndian.PutUint32(ltcTablesVal.uboBytes[off1+12:], math.Float32bits(m22))

				// Pack two consecutive (fScale, fBias) pairs into one vec4<f32>:
				// even idx -> .xy, odd idx -> .zw.
				off2 := ltc2Offset + (idx/2)*16 + (idx&1)*8
				binary.LittleEndian.PutUint32(ltcTablesVal.uboBytes[off2+0:], math.Float32bits(fScale))
				binary.LittleEndian.PutUint32(ltcTablesVal.uboBytes[off2+4:], math.Float32bits(fBias))
			}
		}
	})
	return &ltcTablesVal
}

// encodeLTCUniformBytes copies the static 16x16 LTC1 + LTC2 uniform table (6144 bytes) into dst.
func encodeLTCUniformBytes(dst []byte) {
	copy(dst, ltcTables().uboBytes[:])
}

// ltcSampleCPU evaluates the 16x16 LTC1 (Minv components) and LTC2 (GGX split-sum Fresnel
// scale and bias) tables with bilinear interpolation matching ltc_sample in WGSL.
func ltcSampleCPU(roughness, ndotv float32) (m00, m02, m20, m22, fScale, fBias float32) {
	tab := ltcTables()
	r := clampRange(roughness, minPerceptualRoughness, 1)
	u := clamp01((r - minPerceptualRoughness) / (1.0 - minPerceptualRoughness))
	v := clamp01(float32(math.Sqrt(math.Max(0, 1.0-float64(clamp01(ndotv))))))

	fx := float64(u) * float64(ltcLUTSize-1)
	fy := float64(v) * float64(ltcLUTSize-1)
	x0 := min(int(math.Floor(fx)), ltcLUTSize-1)
	y0 := min(int(math.Floor(fy)), ltcLUTSize-1)
	x1 := min(x0+1, ltcLUTSize-1)
	y1 := min(y0+1, ltcLUTSize-1)
	tx := float32(fx - float64(x0))
	ty := float32(fy - float64(y0))

	i00 := y0*ltcLUTSize + x0
	i10 := y0*ltcLUTSize + x1
	i01 := y1*ltcLUTSize + x0
	i11 := y1*ltcLUTSize + x1

	bilerp4 := func(ch int) float32 {
		top := tab.ltc1F32[i00][ch]*(1-tx) + tab.ltc1F32[i10][ch]*tx
		bot := tab.ltc1F32[i01][ch]*(1-tx) + tab.ltc1F32[i11][ch]*tx
		return top*(1-ty) + bot*ty
	}
	bilerp2 := func(ch int) float32 {
		top := tab.ltc2F32[i00][ch]*(1-tx) + tab.ltc2F32[i10][ch]*tx
		bot := tab.ltc2F32[i01][ch]*(1-tx) + tab.ltc2F32[i11][ch]*tx
		return top*(1-ty) + bot*ty
	}
	return bilerp4(0), bilerp4(1), bilerp4(2), bilerp4(3), bilerp2(0), bilerp2(1)
}

// clippedDiskIrradiance returns the exact analytical horizon-clipped cosine-weighted
// integral (1/pi) * int_{cap & (z>=0)} cos(theta) dw for a spherical cap of angular
// radius alpha with h = sin(alpha) in [0, 1] centered at elevation z = cos(theta_0) in [-1, 1].
// Matches clipped_disk_irradiance in WGSL.
func clippedDiskIrradiance(z, h float32) float32 {
	h = clamp01(h)
	if h <= 0 {
		return 0
	}
	z = clampRange(z, -1, 1)
	if z >= h {
		return z * h * h
	}
	if z <= -h {
		return 0
	}
	const invPi = float32(1.0 / 3.14159265)
	cosAlpha := float32(math.Sqrt(math.Max(float64(1.0-h*h), 0)))
	sinTheta := float32(math.Sqrt(math.Max(float64(1.0-z*z), 1e-8)))
	phi0 := float32(math.Acos(float64(clampRange(-z*cosAlpha/max(sinTheta*h, 1e-6), -1, 1))))
	psi0 := float32(math.Acos(float64(clampRange(cosAlpha/max(sinTheta, 1e-6), -1, 1))))
	rad := float32(math.Sqrt(math.Max(float64(h*h-z*z), 0)))
	return max((z*h*h*phi0+psi0-cosAlpha*rad)*invPi, 0)
}

// ltcEvaluateDisk evaluates the horizon-clipped cosine-weighted integral (normalized by pi,
// so a full hemisphere equals 1) of an ellipse P(u, v) = c + u*v1 + v*v2 (u^2 + v^2 <= 1)
// in cosine-lobe space via exact 3x3 symmetric eigen-decomposition of the dual cone
// S = c*c^T - v1*v1^T - v2*v2^T and clippedDiskIrradiance. Matches ltc_evaluate_disk in WGSL.
func ltcEvaluateDisk(c, v1, v2 math3d.Vec3) float32 {
	cLen := c.Len()
	v1Len := v1.Len()
	v2Len := v2.Len()
	scale := max(cLen, max(v1Len, v2Len))
	if scale <= 1e-8 {
		return 0
	}
	invScale := 1.0 / scale
	cs := c.Scale(invScale)
	u1 := v1.Scale(invScale)
	u2 := v2.Scale(invScale)

	// Small-angle exact fallback avoids float32 cancellation in S when |v1|,|v2| << |c|.
	csLen := cs.Len()
	cr := u1.Cross(u2)
	crLen := cr.Len()
	if crLen <= 1e-12 {
		return 0
	}
	if csLen > 1e-4 && (u1.LenSq()+u2.LenSq()) < 1e-4*csLen*csLen {
		l := float32(math.Abs(float64(cs.Dot(cr)))) / max(csLen*csLen*csLen, 1e-8)
		h := float32(math.Sqrt(math.Max(float64(clamp01(l)), 0)))
		return clippedDiskIrradiance(cs.Z/csLen, h)
	}

	// Symmetric 3x3 matrix S = cs*cs^T - u1*u1^T - u2*u2^T.
	s00 := cs.X*cs.X - u1.X*u1.X - u2.X*u2.X
	s11 := cs.Y*cs.Y - u1.Y*u1.Y - u2.Y*u2.Y
	s22 := cs.Z*cs.Z - u1.Z*u1.Z - u2.Z*u2.Z
	s01 := cs.X*cs.Y - u1.X*u1.Y - u2.X*u2.Y
	s02 := cs.X*cs.Z - u1.X*u1.Z - u2.X*u2.Z
	s12 := cs.Y*cs.Z - u1.Y*u1.Z - u2.Y*u2.Z

	p1 := s01*s01 + s02*s02 + s12*s12
	q := (s00 + s11 + s22) / 3.0
	d0 := s00 - q
	d1 := s11 - q
	d2 := s22 - q
	p2 := d0*d0 + d1*d1 + d2*d2 + 2.0*p1
	p := float32(math.Sqrt(math.Max(float64(p2/6.0), 0)))
	if p <= 1e-8 {
		return 0
	}

	var lamMax, lamMid, lamMin float32
	if p1 <= 1e-12*p2 {
		// Diagonal matrix: eigenvalues are s00, s11, s22.
		lamMax = max(s00, max(s11, s22))
		lamMin = min(s00, min(s11, s22))
		lamMid = (s00 + s11 + s22) - lamMax - lamMin
	} else {
		invP := 1.0 / p
		b00, b11, b22 := d0*invP, d1*invP, d2*invP
		b01, b02, b12 := s01*invP, s02*invP, s12*invP
		detB := b00*(b11*b22-b12*b12) - b01*(b01*b22-b12*b02) + b02*(b01*b12-b11*b02)
		r := clampRange(detB*0.5, -1, 1)
		phi := float32(math.Acos(float64(r))) / 3.0
		const twoPiThirds = float32(2.09439510)
		lamMax = q + 2.0*p*float32(math.Cos(float64(phi)))
		lamMin = q + 2.0*p*float32(math.Cos(float64(phi+twoPiThirds)))
		lamMid = 3.0*q - lamMax - lamMin
	}
	if lamMax <= 1e-12 {
		// Very close / large disk (d/R -> 0) fills the entire emitter half-space.
		if lamMin < -1e-6 && lamMid < -1e-6 {
			planeN := cr.Scale(1.0 / crLen)
			if planeN.Dot(cs) < 0 {
				planeN = planeN.Scale(-1)
			}
			return clippedDiskIrradiance(planeN.Z, 1.0)
		}
		return 0
	}

	// Eigenvector u3 for the unique positive eigenvalue lamMax (rank-2 nullspace of S - lamMax*I).
	r0 := math3d.Vec3{X: s00 - lamMax, Y: s01, Z: s02}
	r1 := math3d.Vec3{X: s01, Y: s11 - lamMax, Z: s12}
	r2 := math3d.Vec3{X: s02, Y: s12, Z: s22 - lamMax}
	c01 := r0.Cross(r1)
	c12 := r1.Cross(r2)
	c20 := r2.Cross(r0)
	best := c01
	bestLen2 := c01.LenSq()
	if l2 := c12.LenSq(); l2 > bestLen2 {
		best = c12
		bestLen2 = l2
	}
	if l2 := c20.LenSq(); l2 > bestLen2 {
		best = c20
		bestLen2 = l2
	}
	if bestLen2 <= 1e-16 {
		if csLen > 1e-8 {
			best = cs.Scale(1.0 / csLen)
		} else {
			return 0
		}
	} else {
		best = best.Scale(float32(1.0 / math.Sqrt(float64(bestLen2))))
	}
	if best.Dot(cs) < 0 {
		best = best.Scale(-1)
	}

	a2 := max(-lamMin/lamMax, 0)
	b2 := max(-lamMid/lamMax, 0)
	fa := a2 / (1.0 + a2)
	fb := b2 / (1.0 + b2)
	l := float32(math.Sqrt(math.Max(float64(fa*fb), 0)))
	h := float32(math.Sqrt(math.Max(float64(clamp01(l)), 0)))
	return clippedDiskIrradiance(best.Z, h)
}
