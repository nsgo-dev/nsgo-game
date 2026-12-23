package gpufluid

import (
	"testing"

	"github.com/nsgo-dev/nsgo/gpu"
)

func TestBindGroupLayoutsWithinStorageLimit(t *testing.T) {
	layouts := []gpu.BindGroupLayoutDesc{
		domainSimLayoutDesc("domain"),
		domainPackLayoutDesc("domain"),
		domainWriteLayoutDesc("domain"),
		liquidP2GLayoutDesc("liquid"),
		liquidExtrapolateLayoutDesc("liquid"),
		liquidPressureLayoutDesc("liquid"),
		liquidAdvectPackLayoutDesc("liquid"),
	}
	for _, desc := range layouts {
		totalStorage := 0
		rwStorage := 0
		for _, e := range desc.Entries {
			switch e.Type {
			case gpu.BindingStorage:
				totalStorage++
				rwStorage++
			case gpu.BindingStorageRead:
				totalStorage++
			}
		}
		if totalStorage > 8 {
			t.Errorf("layout %q binds %d storage buffers, exceeds portable limit 8", desc.Label, totalStorage)
		}
		if rwStorage > 8 {
			t.Errorf("layout %q binds %d read_write storage buffers, exceeds limit 8", desc.Label, rwStorage)
		}
	}
}

func TestLiquidDispatch1DShapeRespectsMaxDim(t *testing.T) {
	wx, wy := dispatch1DShape(128, 65535)
	if wx != 2 || wy != 1 {
		t.Fatalf("small dispatch = (%d, %d), want (2, 1)", wx, wy)
	}
	const maxDim = uint32(512)
	const count = 150_000
	wx, wy = dispatch1DShape(count, maxDim)
	if wx > maxDim || wy > maxDim {
		t.Fatalf("dispatch (%d, %d) exceeds maxDim %d", wx, wy, maxDim)
	}
	if uint64(wx)*uint64(wy)*gpuLiquidPartWG < count {
		t.Fatalf("dispatch (%d, %d) covers only %d particles, want >= %d", wx, wy, uint64(wx)*uint64(wy)*gpuLiquidPartWG, count)
	}
}
