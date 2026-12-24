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
		domainReadLayoutDesc("domain"),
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

// TestGridReadsTransferOnlyRequestedFields checks the bytes ReadGridFields reads back: 4 per cell for one scalar grid, 4 per face for a velocity grid, and the interleaved buffer once for all four scalars (#5038).
func TestGridReadsTransferOnlyRequestedFields(t *testing.T) {
	g := &GPUDomain{nx: 6, ny: 7, nz: 5}
	const n = 6 * 7 * 5
	want := func(fields ...GridField) (w [gridFieldCount]bool) {
		for _, f := range fields {
			w[f] = true
		}
		return w
	}
	for _, tc := range []struct {
		name        string
		want        [gridFieldCount]bool
		interleaved bool
		bytes       uint64
	}{
		{"density", want(GridDensity), false, 4 * n},
		{"density and flame", want(GridDensity, GridFlame), false, 8 * n},
		{"velY", want(GridVelY), false, 4 * 6 * 8 * 5},
		{"every scalar", want(GridDensity, GridTemperature, GridFuel, GridFlame), true, 16 * n},
		{"nothing", want(), false, 0},
	} {
		var got uint64
		for _, r := range g.gridReads(tc.want, tc.interleaved) {
			got += r.size
		}
		if got != tc.bytes {
			t.Errorf("%s reads %d bytes, want %d", tc.name, got, tc.bytes)
		}
	}
}

// TestCellVelocityParallelMatchesSerial checks that a grid large enough to be split between CPUs averages to the same cells as a direct loop (#5038).
func TestCellVelocityParallelMatchesSerial(t *testing.T) {
	const nx, ny, nz = 48, 40, 64
	faces := make([]float32, nx*(ny+1)*nz)
	for i := range faces {
		faces[i] = float32((i*31)%97) / 97
	}
	got := cellVelocity(nx, ny, nz, GridVelY, faces)
	for k := range nz {
		for j := range ny {
			for i := range nx {
				want := 0.5 * (faces[i+nx*(j+(ny+1)*k)] + faces[i+nx*(j+1+(ny+1)*k)])
				if have := got[i+nx*(j+ny*k)]; have != want {
					t.Fatalf("cell (%d,%d,%d) = %v, want %v", i, j, k, have, want)
				}
			}
		}
	}
}
