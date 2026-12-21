package render3d_test

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestWriteCubemapHDR(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(4, 4, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	day, err := render3d.GradientSkyHDRCubemap([3]float32{0.2, 0.4, 0.9}, [3]float32{0.7, 0.8, 0.9}, [3]float32{0.1, 0.1, 0.1}, 8)
	if err != nil {
		t.Fatal(err)
	}
	night, err := render3d.GradientSkyHDRCubemap([3]float32{0.01, 0.01, 0.03}, [3]float32{0.05, 0.04, 0.08}, [3]float32{0.01, 0.01, 0.01}, 8)
	if err != nil {
		t.Fatal(err)
	}
	cube, err := render3d.UploadCubemapHDR(nil, dev, day, render3d.CubemapUpload{Label: "write"})
	if err != nil {
		t.Fatalf("UploadCubemapHDR: %v", err)
	}
	defer func() { _ = cube.Close() }()
	if err := render3d.WriteCubemapHDR(dev, cube, night); err != nil {
		t.Fatalf("WriteCubemapHDR(same size): %v", err)
	}

	mipped, err := render3d.UploadCubemapHDR(nil, dev, day, render3d.CubemapUpload{Label: "write-mips", GenerateMips: true})
	if err != nil {
		t.Fatalf("UploadCubemapHDR(GenerateMips): %v", err)
	}
	defer func() { _ = mipped.Close() }()
	small, err := render3d.GradientSkyHDRCubemap([3]float32{1, 1, 1}, [3]float32{1, 1, 1}, [3]float32{1, 1, 1}, 4)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		dev  *gpu.Device
		dst  *render3d.GPUCubemap
		src  *render3d.HDRCubemap
		want error
	}{
		{"different size", dev, cube, small, render3d.ErrInvalidCubemap},
		{"missing mip levels", dev, mipped, night, render3d.ErrInvalidCubemap},
		{"invalid source", dev, cube, &render3d.HDRCubemap{Size: 8}, render3d.ErrInvalidCubemap},
		{"nil source", dev, cube, nil, render3d.ErrInvalidCubemap},
	} {
		if err := render3d.WriteCubemapHDR(tc.dev, tc.dst, tc.src); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
	var lost gpu.Error
	if err := render3d.WriteCubemapHDR(nil, cube, night); !errors.As(err, &lost) || lost.Code != gpu.ErrDeviceLost {
		t.Errorf("nil device: err = %v, want a device-lost gpu.Error", err)
	}
	closed, err := render3d.UploadCubemapHDR(nil, dev, day, render3d.CubemapUpload{Label: "closed"})
	if err != nil {
		t.Fatal(err)
	}
	_ = closed.Close()
	if err := render3d.WriteCubemapHDR(dev, closed, night); !errors.As(err, &lost) || lost.Code != gpu.ErrDeviceLost {
		t.Errorf("closed cubemap: err = %v, want a device-lost gpu.Error", err)
	}
}
