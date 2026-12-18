package save_test

import (
	"bytes"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/save"
)

func BenchmarkSave5MB(b *testing.B) {
	store := save.NewFileStore(b.TempDir())
	value := benchmarkSaveValue()
	b.SetBytes(int64(len(value.Payload)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := store.Save("slot", value); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSaveAsync5MBEngineGoroutine(b *testing.B) {
	store := save.NewFileStore(b.TempDir())
	value := benchmarkSaveValue()
	b.SetBytes(int64(len(value.Payload)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := store.SaveAsync("slot", value, nil); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	store.Flush()
}

type benchmarkSaveState struct {
	Payload []byte `json:"payload"`
}

func benchmarkSaveValue() benchmarkSaveState {
	return benchmarkSaveState{Payload: bytes.Repeat([]byte("save-data"), 5*1024*1024/len("save-data"))}
}
