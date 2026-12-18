package entities_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
)

type fuzzWorldBackend struct {
	primary []byte
}

func (b *fuzzWorldBackend) Read(string) ([]byte, error) {
	if b.primary == nil {
		return nil, save.ErrNotFound
	}
	return b.primary, nil
}

func (b *fuzzWorldBackend) ReadBackup(string) ([]byte, error) { return nil, save.ErrNotFound }
func (b *fuzzWorldBackend) Write(_ string, data []byte) error {
	b.primary = append([]byte(nil), data...)
	return nil
}
func (b *fuzzWorldBackend) Delete(string) error { b.primary = nil; return nil }
func (b *fuzzWorldBackend) Exists(string) bool  { return b.primary != nil }
func (b *fuzzWorldBackend) Slots() ([]string, error) {
	if b.primary != nil {
		return []string{"world"}, nil
	}
	return nil, nil
}

func FuzzLoadWorld(f *testing.F) {
	f.Add([]byte(`{"version":1,"data":{"entities":[{"index":0,"generation":1,"components":[{"type":"hp","data":{"value":10}}]}]}}`))
	f.Add([]byte(`{"version":1,"data":{"entities":[{"index":0,"generation":1}],"resources":[{"name":"score","data":{"points":42,"combo":2}}]}}`))
	f.Add([]byte(`{"version":1,"data":{"entities":[],"resources":[{"name":"score","data":null}]}}`))
	f.Add([]byte(`{"version":1,"data":{"entities":[{"index":0,"generation":1},{"index":1,"generation":2,"parent":0,"components":[{"type":"hp","data":{"value":5}}]}]}}`))
	f.Add([]byte(`{"version":1,"data":{"entities":[{"index":0,"generation":1,"parent":1},{"index":1,"generation":1,"parent":0}]}}`))
	f.Add([]byte(`{"version":1,"data":{"entities":[{"index":999999999,"generation":1}]}}`))
	f.Add([]byte(`{"version":1,"data":{"entities":[{"index":1048575,"generation":1}]}}`))
	f.Add([]byte(`{"version":1,"data":{"entities":[]}}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(``))

	f.Fuzz(func(t *testing.T, data []byte) {
		w := entities.NewWorld()
		if err := entities.RegisterCodec[hp](w, "hp"); err != nil {
			t.Fatal(err)
		}
		if err := entities.RegisterResourceCodec[scoreResource](w, "score"); err != nil {
			t.Fatal(err)
		}
		store := save.NewStore(&fuzzWorldBackend{primary: data})
		var err error
		// maxSnapshotIndex (1<<20) allows up to ~1M slots (~16 MiB for gens/alive/free),
		// so a 32 MiB floor permits valid sparse worlds while catching unbounded allocations.
		fuzztest.CheckAlloc(t, "entities.LoadWorld", len(data), 512, 32<<20, func() {
			err = entities.LoadWorld(store, "world", w)
		})
		if err != nil {
			return
		}
		if _, err := w.Snapshot(); err != nil {
			t.Fatalf("Snapshot after LoadWorld failed: %v", err)
		}
	})
}
