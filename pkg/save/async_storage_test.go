package save_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestStorageAsyncRunsOnOwningScope(t *testing.T) {
	constructors := []struct {
		name string
		new  func(core.Storage) *save.Store
	}{
		{"direct", func(storage core.Storage) *save.Store { return save.NewStorageStore(storage, "save") }},
		{"wrapped", func(storage core.Storage) *save.Store {
			return save.NewStore(&recordingBackend{Backend: save.StorageBackend(storage, "save")})
		}},
	}
	for _, constructor := range constructors {
		t.Run(constructor.name, func(t *testing.T) {
			var store *save.Store
			var completed *core.Signal[int]
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				store = constructor.new(cx.Storage())
				completed = core.NewSignal(cx, 0)
				return core.View{}
			})
			var returned, results []error
			var completedWhenReturned []int
			var got map[string]int
			done := func(err error) {
				results = append(results, err)
				completed.Set(completed.Get() + 1)
			}
			app.Post(func() {
				returned = append(returned, store.SaveAsync("slot", map[string]int{"value": 1}, done))
				completedWhenReturned = append(completedWhenReturned, completed.Get())
				returned = append(returned, store.SaveAsync("slot", map[string]int{"value": 2}, done))
				completedWhenReturned = append(completedWhenReturned, completed.Get())
				returned = append(returned, store.LoadAsync("slot", &got, done))
				completedWhenReturned = append(completedWhenReturned, completed.Get())
				returned = append(returned, store.LoadAsync("missing", &got, done))
				completedWhenReturned = append(completedWhenReturned, completed.Get())
				store.Flush()
			})
			app.Settle()
			for _, err := range returned {
				if err != nil {
					t.Errorf("starting operation: %v", err)
				}
			}
			if !slices.Equal(completedWhenReturned, []int{1, 2, 3, 4}) {
				t.Errorf("completion counts at return = %v, want [1 2 3 4]", completedWhenReturned)
			}
			if len(results) != 4 || results[0] != nil || results[1] != nil || results[2] != nil || !errors.Is(results[3], save.ErrNotFound) {
				t.Errorf("completion results = %v, want [nil nil nil ErrNotFound]", results)
			}
			if got["value"] != 2 {
				t.Errorf("loaded value = %v, want value 2", got)
			}
		})
	}
}
