package render3d

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// ltcLUTSize is the edge resolution (64x64) of the GPU LTC1 and LTC2 lookup textures.
	ltcLUTSize = 64
	// ltcLUTBytesPerTex is the byte size of one 64x64 FormatRGBA16Float LTC lookup texture (32 KiB).
	ltcLUTBytesPerTex = ltcLUTSize * ltcLUTSize * 8
)

type ltcLUTData struct {
	// Float32 copies quantized through float16 so CPU evaluation matches GPU RGBA16F sampling.
	ltc1F32   [ltcLUTSize * ltcLUTSize][4]float32
	ltc2F32   [ltcLUTSize * ltcLUTSize][4]float32
	ltc1Bytes [ltcLUTBytesPerTex]byte
	ltc2Bytes [ltcLUTBytesPerTex]byte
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
				return 0
			}
			return float32(val)
		}

		for y := range ltcLUTSize {
			v := float64(y) / float64(ltcLUTSize-1)
			for x := range ltcLUTSize {
				u := float64(x) / float64(ltcLUTSize-1)
				idx := y*ltcLUTSize + x

				m00 := bicubic(u, v, 0)
				m02 := bicubic(u, v, 1)
				m20 := bicubic(u, v, 2)
				m22 := max(bicubic(u, v, 3), 1e-4)
				fScale := clamp01(bicubic(u, v, 4))
				fBias := clamp01(bicubic(u, v, 5))

				h1 := [4]uint16{
					float32ToFloat16(m00),
					float32ToFloat16(m02),
					float32ToFloat16(m20),
					float32ToFloat16(m22),
				}
				h2 := [4]uint16{
					float32ToFloat16(fScale),
					float32ToFloat16(fBias),
					float32ToFloat16(0),
					float32ToFloat16(1),
				}
				off := idx * 8
				for c := range 4 {
					binary.LittleEndian.PutUint16(ltcTablesVal.ltc1Bytes[off+c*2:], h1[c])
					binary.LittleEndian.PutUint16(ltcTablesVal.ltc2Bytes[off+c*2:], h2[c])
					ltcTablesVal.ltc1F32[idx][c] = float16ToFloat32(h1[c])
					ltcTablesVal.ltc2F32[idx][c] = float16ToFloat32(h2[c])
				}
			}
		}
	})
	return &ltcTablesVal
}

// ltcSampleCPU evaluates the 64x64 LTC1 (Minv components) and LTC2 (GGX split-sum Fresnel
// scale and bias) tables with bilinear interpolation matching GPU textureSampleLevel.
func ltcSampleCPU(roughness, ndotv float32) (m00, m02, m20, m22, fScale, fBias float32) {
	tab := ltcTables()
	r := clampRange(roughness, minPerceptualRoughness, 1)
	u := (r - minPerceptualRoughness) / (1.0 - minPerceptualRoughness)
	v := float32(math.Sqrt(math.Max(0, 1.0-float64(clamp01(ndotv)))))

	fx := float64(clamp01(u)) * float64(ltcLUTSize-1)
	fy := float64(clamp01(v)) * float64(ltcLUTSize-1)
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	x1 := min(x0+1, ltcLUTSize-1)
	y1 := min(y0+1, ltcLUTSize-1)
	tx := float32(fx - float64(x0))
	ty := float32(fy - float64(y0))

	bilerp := func(arr *[ltcLUTSize * ltcLUTSize][4]float32, ch int) float32 {
		c00 := arr[y0*ltcLUTSize+x0][ch]
		c10 := arr[y0*ltcLUTSize+x1][ch]
		c01 := arr[y1*ltcLUTSize+x0][ch]
		c11 := arr[y1*ltcLUTSize+x1][ch]
		top := c00*(1-tx) + c10*tx
		bot := c01*(1-tx) + c11*tx
		return top*(1-ty) + bot*ty
	}
	return bilerp(&tab.ltc1F32, 0),
		bilerp(&tab.ltc1F32, 1),
		bilerp(&tab.ltc1F32, 2),
		bilerp(&tab.ltc1F32, 3),
		bilerp(&tab.ltc2F32, 0),
		bilerp(&tab.ltc2F32, 1)
}

// ltcBindingIndices returns the bind-group binding slots for LTC1 and LTC2 textures given
// a clustered system's baseBinding. For baseBinding < 16 (standalone ClusteredLightSystem at 3,
// or custom groups), slots are baseBinding+4 and baseBinding+5; for baseBinding >= 16
// (scenemodel's composite scene bind group where +4 and +5 hold CSM uniforms and decal atlas),
// slots are baseBinding+6 and baseBinding+7 (22 and 23) to avoid any collision.
func ltcBindingIndices(baseBinding uint32) (ltc1, ltc2 uint32) {
	if baseBinding >= 16 {
		return baseBinding + 6, baseBinding + 7
	}
	return baseBinding + 4, baseBinding + 5
}

// ltcGPULUT owns the pair of 64x64 FormatRGBA16Float textures holding LTC1 and LTC2 on a GPU device.
type ltcGPULUT struct {
	scope   *core.Scope
	ltc1    *gpu.Texture
	ltc2    *gpu.Texture
	tracked trackedResourceSet
}

func newLTCGPULUT(cx *core.Scope, dev *gpu.Device, retained bool, label string) (*ltcGPULUT, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: disposed scope"}
	}
	if label == "" {
		label = "render3d.ltc"
	}
	tab := ltcTables()
	sc := ownedChildScope(cx)
	var (
		t1, t2 *gpu.Texture
		err    error
	)
	runInScope(sc, func() {
		t1, err = dev.CreateTexture(sc, gpu.TextureDesc{
			Label:     label + ".ltc1",
			Dimension: gpu.Dim2D,
			Width:     ltcLUTSize,
			Height:    ltcLUTSize,
			MipLevels: 1,
			Format:    gpu.FormatRGBA16Float,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
			Retained:  retained,
		})
		if err != nil {
			return
		}
		t2, err = dev.CreateTexture(sc, gpu.TextureDesc{
			Label:     label + ".ltc2",
			Dimension: gpu.Dim2D,
			Width:     ltcLUTSize,
			Height:    ltcLUTSize,
			MipLevels: 1,
			Format:    gpu.FormatRGBA16Float,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
			Retained:  retained,
		})
	})
	if err != nil {
		if t1 != nil {
			_ = t1.Close()
		}
		if sc != nil {
			sc.Dispose()
		}
		return nil, err
	}
	dev.WriteTextureMip(t1, 0, 0, tab.ltc1Bytes[:], ltcLUTSize*8)
	dev.WriteTextureMip(t2, 0, 0, tab.ltc2Bytes[:], ltcLUTSize*8)

	lut := &ltcGPULUT{
		scope: sc,
		ltc1:  t1,
		ltc2:  t2,
	}
	lut.tracked.add(sc, GPUResource{
		Label:  label + ".ltc1",
		Kind:   GPUResourceTexture,
		Bytes:  ltcLUTBytesPerTex,
		Format: gpu.FormatRGBA16Float.String(),
		Owner:  "lighting",
	})
	lut.tracked.add(sc, GPUResource{
		Label:  label + ".ltc2",
		Kind:   GPUResourceTexture,
		Bytes:  ltcLUTBytesPerTex,
		Format: gpu.FormatRGBA16Float.String(),
		Owner:  "lighting",
	})
	return lut, nil
}

func (l *ltcGPULUT) valid() bool {
	return l != nil && l.ltc1.Valid() && l.ltc2.Valid()
}

func (l *ltcGPULUT) byteSize() uint64 {
	if l == nil {
		return 0
	}
	return 2 * ltcLUTBytesPerTex
}

func (l *ltcGPULUT) close() error {
	if l == nil {
		return nil
	}
	l.tracked.release()
	var err error
	if l.ltc1 != nil {
		err = errors.Join(err, l.ltc1.Close())
		l.ltc1 = nil
	}
	if l.ltc2 != nil {
		err = errors.Join(err, l.ltc2.Close())
		l.ltc2 = nil
	}
	if l.scope != nil {
		l.scope.Dispose()
		l.scope = nil
	}
	return err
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
	if lamMax <= 1e-8 {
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
	l := float32(math.Sqrt(math.Max(float64(a2*b2)/math.Max(float64((1.0+a2)*(1.0+b2)), 1e-12), 0)))
	h := float32(math.Sqrt(math.Max(float64(clamp01(l)), 0)))
	return clippedDiskIrradiance(best.Z, h)
}
