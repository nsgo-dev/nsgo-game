package save_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestSavePreservesDamagedPrimary(t *testing.T) {
	const (
		slot      = "slot.1"
		damaged   = "{damaged primary\n"
		badBackup = "{damaged backup\n"
	)
	t.Run("File", func(t *testing.T) {
		dir := t.TempDir()
		store := save.NewFileStore(dir)
		primary := filepath.Join(dir, slot+".json")
		backup := filepath.Join(dir, slot+".json.bak")
		quarantine := filepath.Join(dir, slot+".json.damaged")
		for path, data := range map[string]string{primary: damaged, backup: badBackup} {
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		neighbor := slot + ".damaged"
		if err := store.Save(neighbor, playerState{Name: "Neighbor"}); err != nil {
			t.Fatal(err)
		}
		assertDamagedSave(t, store, slot, func() string {
			data, err := os.ReadFile(quarantine)
			if err != nil {
				t.Fatal(err)
			}
			return string(data)
		}, damaged, []string{neighbor})
		var got playerState
		if err := store.Load(neighbor, &got); err != nil || got.Name != "Neighbor" {
			t.Fatalf("Load neighbor = (%+v, %v), want Neighbor", got, err)
		}
	})
	t.Run("Storage", func(t *testing.T) {
		app, store, _ := startStorageApp(t)
		st := app.Storage()
		for key, data := range map[string]string{"save.slot.slot%2E1": damaged, "save.bak.slot%2E1": badBackup} {
			if err := st.SetItem(key, data); err != nil {
				t.Fatal(err)
			}
		}
		assertDamagedSave(t, store, slot, func() string {
			data, _ := st.GetItem("save.damaged.slot%2E1")
			return data
		}, damaged, nil)
	})
}

func assertDamagedSave(t *testing.T, store *save.Store, slot string, readDamaged func() string, expected string, remaining []string) {
	t.Helper()
	var got playerState
	if err := store.Load(slot, &got); !errors.Is(err, save.ErrCorrupt) {
		t.Fatalf("Load damaged slot = %v, want ErrCorrupt", err)
	}
	if err := store.Save(slot, playerState{Name: "Fresh"}); err != nil {
		t.Fatal(err)
	}
	if result, err := store.LoadInfo(slot, &got, nil); err != nil || result != (save.LoadResult{}) || got.Name != "Fresh" {
		t.Fatalf("LoadInfo fresh primary = (%+v, %+v, %v)", got, result, err)
	}
	if err := store.Save(slot, playerState{Name: "Later"}); err != nil {
		t.Fatal(err)
	}
	if data := readDamaged(); data != expected {
		t.Fatalf("quarantined bytes = %q, want %q", data, expected)
	}
	if err := store.Delete(slot); err != nil {
		t.Fatal(err)
	}
	if slots, err := store.Slots(); err != nil || !slices.Equal(slots, remaining) || store.Exists(slot) {
		t.Fatalf("Slots after Delete = (%v, %v), Exists = %t", slots, err, store.Exists(slot))
	}
	if slots, err := store.Damaged(); err != nil || !slices.Equal(slots, []string{slot}) {
		t.Fatalf("Damaged = (%v, %v), want [%s]", slots, err, slot)
	}
	if err := store.DiscardDamaged(slot); err != nil {
		t.Fatal(err)
	}
	if slots, err := store.Damaged(); err != nil || len(slots) != 0 {
		t.Fatalf("Damaged after discarding = (%v, %v), want empty", slots, err)
	}
}

func TestSaveKeepsPrimaryWhenQuarantineFails(t *testing.T) {
	t.Run("File", func(t *testing.T) {
		dir := t.TempDir()
		store := save.NewFileStore(dir)
		primary := filepath.Join(dir, "slot.json")
		damaged := filepath.Join(dir, "slot.json.damaged")
		if err := os.WriteFile(primary, []byte("{broken"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(damaged, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := store.Save("slot", playerState{Name: "Fresh"}); err == nil {
			t.Fatal("Save succeeded with quarantine blocked")
		}
		if data, err := os.ReadFile(primary); err != nil || string(data) != "{broken" {
			t.Fatalf("primary after failed save = (%q, %v)", data, err)
		}
		if err := os.Remove(damaged); err != nil {
			t.Fatal(err)
		}
		if err := store.Save("slot", playerState{Name: "Fresh"}); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(damaged); err != nil || string(data) != "{broken" {
			t.Fatalf("quarantine after retry = (%q, %v)", data, err)
		}
	})
	t.Run("Storage", func(t *testing.T) {
		var st core.Storage
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			cx.ProvideStorage("tight-quarantine-quota", 120)
			st = cx.Storage()
			return core.View{}
		})
		store := save.NewStorageStore(st, "save")
		raw := strings.Repeat("broken", 14)
		if err := st.SetItem("save.slot.slot", raw); err != nil {
			t.Fatal(err)
		}
		if err := store.Save("slot", playerState{Name: "Fresh"}); !errors.Is(err, save.ErrStorageFull) {
			t.Fatalf("Save = %v, want ErrStorageFull", err)
		}
		if got, ok := st.GetItem("save.slot.slot"); !ok || got != raw {
			t.Fatalf("primary after failed save = (%q, %t)", got, ok)
		}
	})
}

func TestPayloadValidatorPreservesDamagedProgress(t *testing.T) {
	const (
		good     = `{"version":1,"data":{"name":"Earlier"}}`
		bad      = `{"version":1,"data":{"name":""}}`
		otherBad = `{"version":1,"data":{}}`
	)
	rejected := errors.New("player name is missing")
	validate := save.WithPayloadValidator(func(version int, data json.RawMessage) error {
		if version != 1 {
			return fmt.Errorf("unexpected version %d", version)
		}
		var value playerState
		if err := json.Unmarshal(data, &value); err != nil {
			return err
		}
		if value.Name == "" {
			return rejected
		}
		return nil
	})
	for _, mode := range []string{"file", "storage"} {
		t.Run(mode, func(t *testing.T) {
			const slot = "campaign"
			var newBackend func() save.Backend
			var damagedBytes func() string
			if mode == "file" {
				dir := t.TempDir()
				newBackend = func() save.Backend { return save.FileBackend(dir) }
				damagedBytes = func() string {
					t.Helper()
					raw, err := os.ReadFile(filepath.Join(dir, slot+".json.damaged"))
					if err != nil {
						t.Fatal(err)
					}
					return string(raw)
				}
			} else {
				app, _, _ := startStorageApp(t)
				storage := app.Storage()
				newBackend = func() save.Backend { return save.StorageBackend(storage, "progress") }
				damagedBytes = func() string {
					raw, _ := storage.GetItem("progress.damaged." + slot)
					return raw
				}
			}
			seed := func(backup string) {
				t.Helper()
				backend := newBackend()
				for _, raw := range []string{backup, bad} {
					if err := backend.Write(slot, []byte(raw)); err != nil {
						t.Fatal(err)
					}
				}
			}
			seed(good)
			store := save.NewStore(newBackend(), validate)
			var got playerState
			result, err := store.LoadInfo(slot, &got, nil)
			if err != nil || !result.FromBackup || !errors.Is(result.PrimaryErr, save.ErrCorrupt) || !errors.Is(result.PrimaryErr, rejected) || got.Name != "Earlier" {
				t.Fatalf("LoadInfo = (%+v, %+v, %v), want accepted backup and rejected primary", got, result, err)
			}
			if err := store.Save(slot, playerState{}); !errors.Is(err, rejected) {
				t.Fatalf("Save invalid progress = %v, want validator error", err)
			}
			if raw, err := newBackend().Read(slot); err != nil || string(raw) != bad {
				t.Fatalf("primary after rejected Save = (%s, %v), want unchanged corrupt data", raw, err)
			}
			// A fresh store can honor the same policy without having called Load.
			store = save.NewStore(newBackend(), validate)
			next := playerState{Name: "Later"}
			if mode == "file" {
				done := make(chan error, 1)
				if err := store.SaveAsync(slot, next, func(err error) { done <- err }); err != nil {
					t.Fatal(err)
				}
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				store.Flush()
			} else if err := store.Save(slot, next); err != nil {
				t.Fatal(err)
			}
			if raw, err := newBackend().ReadBackup(slot); err != nil || string(raw) != good {
				t.Fatalf("backup after save = (%s, %v), want original accepted copy", raw, err)
			}

			seed(otherBad)
			store = save.NewStore(newBackend(), validate)
			assertDamagedSave(t, store, slot, damagedBytes, bad, nil)
		})
	}
}

// TestBackendWriteTreatsRawPayloadsAsDamaged pins the documented contract of the built-in backends (#4638): Backend.Write expects save envelopes, so a raw previous primary is never kept as the backup and, with no valid backup, is quarantined on every write, while the same data written through a Store or a SettingsStore on the backend leaves no damaged copy, and the settings stay out of the slots.
func TestBackendWriteTreatsRawPayloadsAsDamaged(t *testing.T) {
	const slot = "device"
	check := func(t *testing.T, backend save.Backend) {
		t.Helper()
		for _, raw := range []string{`{"volume":1}`, `{"volume":2}`, `{"volume":3}`} {
			if err := backend.Write(slot, []byte(raw)); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := backend.ReadBackup(slot); !errors.Is(err, save.ErrNotFound) {
			t.Fatalf("ReadBackup after raw writes = %v, want ErrNotFound", err)
		}
		store := save.NewStore(backend)
		if slots, err := store.Damaged(); err != nil || !slices.Equal(slots, []string{slot}) {
			t.Fatalf("Damaged after raw writes = (%v, %v), want [%s]", slots, err, slot)
		}
		if err := store.DiscardDamaged(slot); err != nil {
			t.Fatal(err)
		}
		if err := backend.Delete(slot); err != nil {
			t.Fatal(err)
		}
		for volume := range 3 {
			if err := store.Save(slot, map[string]int{"volume": volume}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := backend.ReadBackup(slot); err != nil {
			t.Fatalf("ReadBackup after Store saves = %v, want the previous save", err)
		}
		if slots, err := store.Damaged(); err != nil || len(slots) != 0 {
			t.Fatalf("Damaged after Store saves = (%v, %v), want empty", slots, err)
		}
		settings := save.NewSettingsStore(backend, func() map[string]int { return map[string]int{} })
		for volume := range 3 {
			if err := settings.Save(map[string]int{"volume": volume}); err != nil {
				t.Fatal(err)
			}
		}
		if slots, err := store.Damaged(); err != nil || len(slots) != 0 {
			t.Fatalf("Damaged after settings saves = (%v, %v), want empty", slots, err)
		}
		if slots, err := store.Slots(); err != nil || !slices.Equal(slots, []string{slot}) {
			t.Fatalf("Slots after settings saves = (%v, %v), want [%s]", slots, err, slot)
		}
	}
	t.Run("File", func(t *testing.T) {
		check(t, save.FileBackend(t.TempDir()))
	})
	t.Run("Storage", func(t *testing.T) {
		app, _, _ := startStorageApp(t)
		check(t, save.StorageBackend(app.Storage(), "raw"))
	})
}
