package gpuxpbd

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/gpu"
)

func TestBindGroupLayoutsWithinStorageLimit(t *testing.T) {
	layouts := []gpu.BindGroupLayoutDesc{
		simLayoutDesc("test"),
		constraintLayoutDesc("test"),
		meshLayoutDesc("test"),
		batchLayoutDesc("test"),
		meshColliderLayoutDesc("test"),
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

func TestDispatch1DShapeRespectsMaxDim(t *testing.T) {
	wx, wy := dispatch1DShape(100, 65535)
	if wx != 2 || wy != 1 {
		t.Fatalf("small dispatch = (%d, %d), want (2, 1)", wx, wy)
	}
	const maxDim = uint32(1024)
	const count = 200_000
	wx, wy = dispatch1DShape(count, maxDim)
	if wx > maxDim || wy > maxDim {
		t.Fatalf("dispatch (%d, %d) exceeds maxDim %d", wx, wy, maxDim)
	}
	if uint64(wx)*uint64(wy)*workgroupSize < count {
		t.Fatalf("dispatch (%d, %d) covers only %d items, want >= %d", wx, wy, uint64(wx)*uint64(wy)*workgroupSize, count)
	}
}

func TestNormalizeAnglePi(t *testing.T) {
	cases := []struct {
		in   float32
		want float32
	}{
		{0, 0},
		{float32(3 * math.Pi), float32(math.Pi)},
		{float32(-3 * math.Pi), float32(math.Pi)},
		{float32(5 * math.Pi / 2), float32(math.Pi / 2)},
		{float32(-5 * math.Pi / 2), float32(-math.Pi / 2)},
		{float32(math.NaN()), 0},
		{float32(math.Inf(1)), 0},
	}
	for _, tc := range cases {
		got := normalizeAnglePi(tc.in)
		if math.IsNaN(float64(got)) || !(math.Abs(float64(got-tc.want)) <= 1e-5) {
			t.Errorf("normalizeAnglePi(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
