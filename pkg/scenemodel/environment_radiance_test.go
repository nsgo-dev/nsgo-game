package scenemodel

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func TestHDRSkyFaceSizeDefaults(t *testing.T) {
	cases := []struct {
		width, requested, want int
	}{
		{width: 8, want: 16},
		{width: 256, want: 64},
		{width: 8192, want: 1024},
		{width: 4096, requested: 128, want: 128},
	}
	for _, tc := range cases {
		img := &render3d.HDRImage{Width: tc.width}
		if got := hdrSkyFaceSize(img, uint32(tc.requested)); got != tc.want {
			t.Errorf("hdrSkyFaceSize(width=%d, requested=%d) = %d, want %d", tc.width, tc.requested, got, tc.want)
		}
	}
}
