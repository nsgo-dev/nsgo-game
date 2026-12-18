package save_test

import (
	"encoding/json"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
)

type fuzzMemBackend struct {
	primary []byte
	backup  []byte
}

func (b *fuzzMemBackend) Read(string) ([]byte, error) {
	if b.primary == nil {
		return nil, save.ErrNotFound
	}
	return b.primary, nil
}

func (b *fuzzMemBackend) ReadBackup(string) ([]byte, error) {
	if b.backup == nil {
		return nil, save.ErrNotFound
	}
	return b.backup, nil
}

func (b *fuzzMemBackend) Write(_ string, data []byte) error {
	b.backup = b.primary
	b.primary = append([]byte(nil), data...)
	return nil
}

func (b *fuzzMemBackend) Delete(string) error {
	b.primary = nil
	b.backup = nil
	return nil
}

func (b *fuzzMemBackend) Exists(string) bool {
	return b.primary != nil || b.backup != nil
}

func (b *fuzzMemBackend) Slots() ([]string, error) {
	if b.Exists("") {
		return []string{"slot1"}, nil
	}
	return nil, nil
}

func FuzzStoreLoad(f *testing.F) {
	f.Add([]byte(`{"version":1,"data":{"name":"Ada","level":4,"gold":120,"items":["key","lamp"]}}`))
	f.Add([]byte(`{"version":2,"header":{"label":"Camp"},"data":{"name":"Lin","level":9,"gold":850}}`))
	f.Add([]byte(`{"version":1,"seal":"0000000000000000000000000000000000000000000000000000000000000000","data":{"name":"Ada","level":1,"gold":0}}`))
	f.Add([]byte(`{"version":99,"data":{}}`))
	f.Add([]byte(`{"version":1,"extra":true,"data":{}}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(``))

	sealedOpts := save.WithSeal(save.SealOptions{
		Key:  func() ([]byte, error) { return []byte("fuzz-secret-key"), nil },
		Bind: "player-1",
	})
	migrate1to2 := save.WithMigration(1, func(raw json.RawMessage) (json.RawMessage, error) {
		return raw, nil
	})

	f.Fuzz(func(t *testing.T, data []byte) {
		backend := &fuzzMemBackend{primary: data}
		store := save.NewStore(backend, save.WithVersion(2), migrate1to2)
		var dst playerState
		fuzztest.CheckAlloc(t, "save.Store.Load", len(data), fuzztest.DefaultAllocMult, fuzztest.DefaultAllocFloor, func() {
			_ = store.Load("slot1", &dst)
		})

		sealedStore := save.NewStore(&fuzzMemBackend{primary: data}, save.WithVersion(2), migrate1to2, sealedOpts)
		var sealedDst playerState
		fuzztest.CheckAlloc(t, "save.Store.Load(sealed)", len(data), fuzztest.DefaultAllocMult, fuzztest.DefaultAllocFloor, func() {
			_ = sealedStore.Load("slot1", &sealedDst)
		})
	})
}
