package save_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/save"
)

func BenchmarkLoad5MB(b *testing.B) {
	store := save.NewFileStore(b.TempDir())
	value := benchmarkSaveValue()
	if err := store.Save("slot", value); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(value.Payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		var dst benchmarkSaveState
		if err := store.Load("slot", &dst); err != nil {
			b.Fatal(err)
		}
	}
}
