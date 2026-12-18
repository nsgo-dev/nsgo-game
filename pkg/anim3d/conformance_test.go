package anim3d_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
)

func TestBoneMapFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[anim3d.BoneMap]{
		Decode: anim3d.DecodeBoneMap,
		Encode: anim3d.EncodeBoneMap,
		Files:  []string{"testdata/*.bonemap.yaml"},
		Doc:    "anim3d#bonemap",
	})
}
