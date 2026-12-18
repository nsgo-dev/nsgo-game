package save_test

import (
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/save"
)

func TestAsyncSaveLoadAndFlushSerializeSlot(t *testing.T) {
	s := save.NewFileStore(t.TempDir())
	var mu sync.Mutex
	var order []int
	for i := 0; i < 3; i++ {
		i := i
		if err := s.SaveAsync("slot", map[string]int{"value": i}, func(err error) {
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			order = append(order, i)
			mu.Unlock()
		}); err != nil {
			t.Fatal(err)
		}
	}
	s.Flush()
	var got map[string]int
	if err := s.Load("slot", &got); err != nil || got["value"] != 2 {
		t.Fatalf("got=%v err=%v", got, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(order) != 3 || order[0] != 0 || order[1] != 1 || order[2] != 2 {
		t.Fatalf("callbacks=%v, want [0 1 2]", order)
	}
}

func TestLoadAsyncRunsAndCallsDone(t *testing.T) {
	s := save.NewFileStore(t.TempDir())
	if err := s.Save("slot", map[string]string{"name": "Mina"}); err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	done := make(chan error, 1)
	if err := s.LoadAsync("slot", &got, func(err error) { done <- err }); err != nil {
		t.Fatal(err)
	}
	s.Flush()
	if err := <-done; err != nil || got["name"] != "Mina" {
		t.Fatalf("got=%v err=%v", got, err)
	}
}
