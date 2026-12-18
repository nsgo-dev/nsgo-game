package render3d_test

import (
	"errors"
	"math"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func physicalSkySun(elevationDeg, azimuthDeg float64) math3d.Vec3 {
	e, a := elevationDeg*math.Pi/180, azimuthDeg*math.Pi/180
	return math3d.Vec3{X: float32(math.Cos(e) * math.Cos(a)), Y: float32(math.Sin(e)), Z: float32(math.Cos(e) * math.Sin(a))}
}

func bakePhysicalSky(t *testing.T, p render3d.PhysicalSky, size int) *render3d.HDRCubemap {
	t.Helper()
	cm, err := render3d.PhysicalSkyHDRCubemap(p, size)
	if err != nil {
		t.Fatalf("PhysicalSkyHDRCubemap: %v", err)
	}
	if err := cm.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	return cm
}

// cubeTexel returns the face, column and row of the texel containing dir.
func cubeTexel(cm *render3d.HDRCubemap, dir math3d.Vec3) (int, int, int) {
	face, u, v := render3d.CubeDirectionToFaceUV(dir.Norm())
	px := min(int(u*float32(cm.Size)), cm.Size-1)
	py := min(int(v*float32(cm.Size)), cm.Size-1)
	return int(face), px, py
}

func cubeSample(cm *render3d.HDRCubemap, dir math3d.Vec3) [3]float32 {
	face, px, py := cubeTexel(cm, dir)
	return cm.Faces[face][py*cm.Size+px]
}

func luminance(c [3]float32) float32 { return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2] }

func TestPhysicalSkyZenithBluerThanHorizonAtNoon(t *testing.T) {
	cm := bakePhysicalSky(t, render3d.PhysicalSky{SunDirection: physicalSkySun(60, 0), SunColor: [3]float32{3, 3, 3}, GroundColor: [3]float32{0.2, 0.2, 0.2}}, 32)
	zenith := cubeSample(cm, math3d.Vec3{Y: 1})
	horizon := cubeSample(cm, physicalSkySun(3, 90))
	if luminance(zenith) <= 0 {
		t.Fatalf("zenith radiance %v is black", zenith)
	}
	if zenith[2]/zenith[0] <= horizon[2]/horizon[0] {
		t.Fatalf("zenith %v is not bluer than horizon %v", zenith, horizon)
	}
}

func TestPhysicalSkyHorizonOppositeLowSunIsRedderThanAtNoon(t *testing.T) {
	horizonOpposite := physicalSkySun(3, 180)
	noon := bakePhysicalSky(t, render3d.PhysicalSky{SunDirection: physicalSkySun(60, 0), SunColor: [3]float32{3, 3, 3}}, 32)
	sunset := bakePhysicalSky(t, render3d.PhysicalSky{SunDirection: physicalSkySun(2, 0), SunColor: [3]float32{3, 3, 3}}, 32)
	a, b := cubeSample(noon, horizonOpposite), cubeSample(sunset, horizonOpposite)
	if b[0]/b[2] <= a[0]/a[2] {
		t.Fatalf("sunset anti-solar horizon %v is not redder than noon %v", b, a)
	}
}

func TestPhysicalSkySunDiskStandsOutOnlyWhenScaled(t *testing.T) {
	sun := math3d.Vec3{X: 0.31, Y: 0.52, Z: 0.8}.Norm()
	for _, size := range []int{16, 32, 128} {
		withDisk := bakePhysicalSky(t, render3d.PhysicalSky{SunDirection: sun, SunColor: [3]float32{3, 3, 3}, SunDiskScale: 1}, size)
		face, px, py := cubeTexel(withDisk, sun)
		sunLum := luminance(withDisk.Faces[face][py*size+px])
		for f := range 6 {
			for i, c := range withDisk.Faces[f] {
				if f == face && i == py*size+px {
					continue
				}
				if l := luminance(c); l >= sunLum {
					t.Fatalf("size %d: texel %d on face %d luminance %v not below the sun texel's %v", size, i, f, l, sunLum)
				}
			}
		}

		noDisk := bakePhysicalSky(t, render3d.PhysicalSky{SunDirection: sun, SunColor: [3]float32{3, 3, 3}}, size)
		center := luminance(noDisk.Faces[face][py*size+px])
		var neighbors float32
		for _, d := range [][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
			neighbors = max(neighbors, luminance(noDisk.Faces[face][(py+d[1])*size+px+d[0]]))
		}
		if center > 1.5*neighbors {
			t.Fatalf("size %d: without a disk the sun texel %v stands out over its neighbors %v", size, center, neighbors)
		}
		if center*4 > sunLum {
			t.Fatalf("size %d: disk texel %v is not much brighter than the sky there %v", size, sunLum, center)
		}
	}
}

func TestPhysicalSkyDeterministic(t *testing.T) {
	p := render3d.PhysicalSky{SunDirection: physicalSkySun(20, 40), SunColor: [3]float32{2, 1.8, 1.5}, SunDiskScale: 2, Rotation: math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.7), GroundColor: [3]float32{0.1, 0.08, 0.05}}
	a := bakePhysicalSky(t, p, 24)
	b := bakePhysicalSky(t, p, 24)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("two bakes of the same sky differ")
	}
}

func TestPhysicalSkyRotationMovesSun(t *testing.T) {
	sun := physicalSkySun(30, 0)
	rot := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/2)
	cm := bakePhysicalSky(t, render3d.PhysicalSky{SunDirection: sun, SunColor: [3]float32{3, 3, 3}, SunDiskScale: 1, Rotation: rot}, 32)
	moved := rot.RotateVec3(sun)
	if luminance(cubeSample(cm, moved)) <= 10*luminance(cubeSample(cm, sun)) {
		t.Fatalf("rotated sun at %v (%v) is not brighter than the unrotated spot %v (%v)", moved, cubeSample(cm, moved), sun, cubeSample(cm, sun))
	}
}

func TestPhysicalSkyGroundBelowHorizon(t *testing.T) {
	cm := bakePhysicalSky(t, render3d.PhysicalSky{SunDirection: physicalSkySun(45, 0), SunColor: [3]float32{3, 3, 3}, GroundColor: [3]float32{0.3, 0.3, 0.3}}, 32)
	dark := bakePhysicalSky(t, render3d.PhysicalSky{SunDirection: physicalSkySun(45, 0), SunColor: [3]float32{3, 3, 3}}, 32)
	down := math3d.Vec3{Y: -1}
	if luminance(cubeSample(cm, down)) <= luminance(cubeSample(dark, down)) {
		t.Fatalf("ground albedo does not brighten the nadir: %v vs %v", cubeSample(cm, down), cubeSample(dark, down))
	}
}

func TestPhysicalSkyInvalidInput(t *testing.T) {
	nan := float32(math.NaN())
	valid := render3d.PhysicalSky{SunDirection: math3d.Vec3{Y: 1}, SunColor: [3]float32{1, 1, 1}}
	cases := map[string]func(p *render3d.PhysicalSky) int{
		"face size":       func(p *render3d.PhysicalSky) int { return 0 },
		"zero sun":        func(p *render3d.PhysicalSky) int { p.SunDirection = math3d.Vec3{}; return 8 },
		"nan sun":         func(p *render3d.PhysicalSky) int { p.SunDirection.X = nan; return 8 },
		"negative color":  func(p *render3d.PhysicalSky) int { p.SunColor[1] = -1; return 8 },
		"nan ground":      func(p *render3d.PhysicalSky) int { p.GroundColor[2] = nan; return 8 },
		"negative disk":   func(p *render3d.PhysicalSky) int { p.SunDiskScale = -1; return 8 },
		"nan rotation":    func(p *render3d.PhysicalSky) int { p.Rotation.W = nan; return 8 },
		"infinite colour": func(p *render3d.PhysicalSky) int { p.SunColor[0] = float32(math.Inf(1)); return 8 },
	}
	for name, mutate := range cases {
		p := valid
		size := mutate(&p)
		if _, err := render3d.PhysicalSkyHDRCubemap(p, size); !errors.Is(err, render3d.ErrInvalidCubemap) {
			t.Errorf("%s: err = %v, want ErrInvalidCubemap", name, err)
		}
	}
}

func TestPhysicalSkyEdgeCases(t *testing.T) {
	// A very large SunDiskScale must clamp at pi instead of wrapping cos(diskRadius) and must not paint the sun disk below the horizon.
	hugeDisk := bakePhysicalSky(t, render3d.PhysicalSky{
		SunDirection: physicalSkySun(20, 0),
		SunColor:     [3]float32{3, 3, 3},
		SunDiskScale: 1350,
		GroundColor:  [3]float32{0.2, 0.2, 0.2},
	}, 16)
	noDisk := bakePhysicalSky(t, render3d.PhysicalSky{
		SunDirection: physicalSkySun(20, 0),
		SunColor:     [3]float32{3, 3, 3},
		GroundColor:  [3]float32{0.2, 0.2, 0.2},
	}, 16)
	if luminance(cubeSample(hugeDisk, math3d.Vec3{Y: 1})) <= 10*luminance(cubeSample(noDisk, math3d.Vec3{Y: 1})) {
		t.Fatalf("huge SunDiskScale wrapped instead of lighting the upper sky: %v vs %v", cubeSample(hugeDisk, math3d.Vec3{Y: 1}), cubeSample(noDisk, math3d.Vec3{Y: 1}))
	}
	below := physicalSkySun(-20, 0)
	if got, want := cubeSample(hugeDisk, below), cubeSample(noDisk, below); got != want {
		t.Fatalf("huge SunDiskScale bled below the horizon: got %v, want ground %v", got, want)
	}

	// A sun below the horizon produces a finite dark sky with no disk.
	night := bakePhysicalSky(t, render3d.PhysicalSky{
		SunDirection: physicalSkySun(-30, 0),
		SunColor:     [3]float32{3, 3, 3},
		SunDiskScale: 1,
		GroundColor:  [3]float32{0.2, 0.2, 0.2},
	}, 16)
	for f := range 6 {
		for _, c := range night.Faces[f] {
			if c != [3]float32{} {
				t.Fatalf("sun below horizon produced non-zero radiance %v on face %d", c, f)
			}
		}
	}

	// A sun straight at the zenith produces a finite, azimuthally symmetric sky.
	zenithSun := bakePhysicalSky(t, render3d.PhysicalSky{
		SunDirection: math3d.Vec3{Y: 1},
		SunColor:     [3]float32{3, 3, 3},
		SunDiskScale: 1,
	}, 16)
	east := cubeSample(zenithSun, physicalSkySun(20, 0))
	north := cubeSample(zenithSun, physicalSkySun(20, 90))
	for c := range 3 {
		if math.Abs(float64(east[c]-north[c])) > 1e-4 {
			t.Fatalf("zenith sun broke azimuthal symmetry: east %v vs north %v", east, north)
		}
	}
}
