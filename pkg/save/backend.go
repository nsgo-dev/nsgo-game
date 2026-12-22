package save

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/nsgo-dev/nsgo-game/internal/savefile"
	"github.com/nsgo-dev/nsgo/core"
)

var errEmptyDir = errors.New("save: file backend requires a non-empty directory")

// Backend stores and retrieves raw save payloads and their backup copies by validated slot name.
//
// The built-in backends (StorageBackend and FileBackend) expect the save envelopes a Store writes. A valid payload is one that parses as such an envelope: a JSON object with a positive integer "version" and an object or array "data", optionally an object "header" and a "seal", and no other or repeated fields. Write keeps only a valid previous primary as the backup; any other previous primary, including raw bytes a caller wrote directly, is treated as damaged and, when the backup is missing or also invalid, quarantined as a damaged copy that Damaged reports, on every Write. To keep other data in a built-in backend, write it as envelopes: settings, such as device settings, through NewSettingsStore, which keeps them apart from the slots, and slot data through NewStore.
//
// A Backend that wraps another, such as one that records each write, can expose it with an Unwrap() Backend method. A SettingsStore built on the wrapper then keeps settings exactly where it would on the wrapped backend, without passing them through the wrapper.
//
// A Backend can provide ReadBackupWithTime(string) ([]byte, time.Time, error)
// to return the backup's modification time along with its contents for LoadInfo.
// Backends that quarantine damaged saves can expose their copies to Store with
// Damaged() ([]string, error) and DiscardDamaged(string) error.
type Backend interface {
	// Read returns the primary payload for slot, or an error wrapping ErrNotFound if absent.
	Read(slot string) ([]byte, error)
	// ReadBackup returns the previous valid payload kept as a backup for slot, or an error wrapping ErrNotFound if absent.
	ReadBackup(slot string) ([]byte, error)
	// Write saves data as the primary payload for slot, preserving any existing valid primary as the backup first. What counts as valid is up to the backend; for the built-in backends it is a save envelope, as described above.
	Write(slot string, data []byte) error
	// Delete removes both primary and backup payloads for slot, the backup first so an interrupted Delete never leaves a backup that resurrects the slot. Deleting an absent slot returns nil.
	Delete(slot string) error
	// Exists reports whether a primary or backup payload exists for slot.
	Exists(slot string) bool
	// Slots returns the sorted names of all slots that have a primary or backup payload.
	Slots() ([]string, error)
}

// checkedBackend classifies existing copies under the same lock as replacing the
// primary. Custom backends retain their Backend.Write contract.
type checkedBackend interface {
	writeChecked(slot string, data []byte, valid func([]byte) bool) error
}

type damagedBackend interface {
	Damaged() ([]string, error)
	DiscardDamaged(string) error
}

type storageBackend struct {
	store  core.Storage
	prefix string
	mu     sync.Mutex
}

// StorageBackend returns a Backend that keeps saves in store under keys starting with prefix.
//
// Each slot uses a primary key (<prefix>.slot.<slot>) and a backup key (<prefix>.bak.<slot>), so backup keys never collide with slot names and a failed SetItem (such as *core.StorageFullError) leaves the previous save intact.
//
// Payloads must be save envelopes (see Backend): a previous primary that is not one is kept under <prefix>.damaged.<slot> when there is no valid backup, so raw payloads written directly collect a damaged copy on each Write.
func StorageBackend(store core.Storage, prefix string) Backend {
	return &storageBackend{store: store, prefix: prefix}
}

func (b *storageBackend) primaryPrefix() string {
	if b.prefix == "" {
		return "slot."
	}
	return b.prefix + ".slot."
}

func (b *storageBackend) backupPrefix() string {
	if b.prefix == "" {
		return "bak."
	}
	return b.prefix + ".bak."
}

func (b *storageBackend) damagedPrefix() string {
	if b.prefix == "" {
		return "damaged."
	}
	return b.prefix + ".damaged."
}

var (
	slotKeyEscaper   = strings.NewReplacer(".", "%2E", "%", "%25")
	slotKeyUnescaper = strings.NewReplacer("%2E", ".", "%25", "%")
)

// escapeSlotKey keeps a slot name from colliding with a prefix boundary or a backup key: a dot, the separator between a prefix and the slot kind, is encoded, so prefix "save" with slot "slot.x" cannot share a key with prefix "save.slot" and slot "x" (#546).
func escapeSlotKey(slot string) string {
	if !strings.ContainsAny(slot, ".%") {
		return slot
	}
	return slotKeyEscaper.Replace(slot)
}

// unescapeSlotKey reverses escapeSlotKey, reporting false for a key part escapeSlotKey cannot have produced (such as a raw dot), which belongs to no slot.
func unescapeSlotKey(key string) (string, bool) {
	if !strings.ContainsAny(key, ".%") {
		return key, true
	}
	if strings.IndexByte(key, '.') >= 0 {
		return "", false
	}
	slot := slotKeyUnescaper.Replace(key)
	return slot, escapeSlotKey(slot) == key
}

func (b *storageBackend) primaryKey(slot string) string {
	return b.primaryPrefix() + escapeSlotKey(slot)
}
func (b *storageBackend) backupKey(slot string) string { return b.backupPrefix() + escapeSlotKey(slot) }
func (b *storageBackend) damagedKey(slot string) string {
	return b.damagedPrefix() + escapeSlotKey(slot)
}

func (b *storageBackend) copyName(slot string, backup bool) string {
	if backup {
		return b.backupKey(slot)
	}
	return b.primaryKey(slot)
}

func (b *storageBackend) Read(slot string) ([]byte, error) {
	v, ok := b.store.GetItem(b.primaryKey(slot))
	if !ok {
		return nil, ErrNotFound
	}
	return []byte(v), nil
}

func (b *storageBackend) ReadBackup(slot string) ([]byte, error) {
	v, ok := b.store.GetItem(b.backupKey(slot))
	if !ok {
		return nil, ErrNotFound
	}
	return []byte(v), nil
}

func (b *storageBackend) Write(slot string, data []byte) error {
	return b.writeChecked(slot, data, isValidEnvelope)
}

func (b *storageBackend) writeChecked(slot string, data []byte, valid func([]byte) bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	primary := b.primaryKey(slot)
	backup := b.backupKey(slot)
	if prev, ok := b.store.GetItem(primary); ok {
		if valid([]byte(prev)) {
			if err := b.store.SetItem(backup, prev); err != nil {
				return normalizeStorageFull(fmt.Errorf("save: write backup for %q: %w", slot, err))
			}
		} else if bak, ok := b.store.GetItem(backup); !ok || !valid([]byte(bak)) {
			if err := b.store.SetItem(b.damagedKey(slot), prev); err != nil {
				return normalizeStorageFull(fmt.Errorf("save: keep damaged copy for %q: %w", slot, err))
			}
		}
	}
	if err := b.store.SetItem(primary, string(data)); err != nil {
		return normalizeStorageFull(fmt.Errorf("save: write %q: %w", slot, err))
	}
	return nil
}

func (b *storageBackend) Delete(slot string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.store.RemoveItem(b.backupKey(slot))
	b.store.RemoveItem(b.primaryKey(slot))
	return nil
}

func (b *storageBackend) Exists(slot string) bool {
	if _, ok := b.store.GetItem(b.primaryKey(slot)); ok {
		return true
	}
	_, ok := b.store.GetItem(b.backupKey(slot))
	return ok
}

func (b *storageBackend) Slots() ([]string, error) {
	pPref := b.primaryPrefix()
	bPref := b.backupPrefix()
	seen := make(map[string]struct{})
	for _, k := range b.store.Keys() {
		var escaped string
		if s, ok := strings.CutPrefix(k, pPref); ok {
			escaped = s
		} else if s, ok := strings.CutPrefix(k, bPref); ok {
			escaped = s
		} else {
			continue
		}
		slot, ok := unescapeSlotKey(escaped)
		if ok && validateSlot(slot) == nil {
			seen[slot] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return nil, nil
	}
	slots := make([]string, 0, len(seen))
	for slot := range seen {
		slots = append(slots, slot)
	}
	slices.Sort(slots)
	return slots, nil
}

func (b *storageBackend) Damaged() ([]string, error) {
	var slots []string
	prefix := b.damagedPrefix()
	for _, key := range b.store.Keys() {
		if escaped, ok := strings.CutPrefix(key, prefix); ok {
			if slot, ok := unescapeSlotKey(escaped); ok && validateSlot(slot) == nil {
				slots = append(slots, slot)
			}
		}
	}
	slices.Sort(slots)
	return slots, nil
}

func (b *storageBackend) DiscardDamaged(slot string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.store.RemoveItem(b.damagedKey(slot))
	return nil
}

type fileBackend struct {
	dir       string
	sweepOnce sync.Once
	mu        sync.Mutex
}

// FileBackend returns a Backend that keeps each slot as <slot>.json and its backup as <slot>.json.bak inside dir (such as cx.DataDir()).
//
// Payloads must be save envelopes (see Backend): a previous primary that is not one is kept as <slot>.json.damaged when there is no valid backup, so raw payloads written directly collect a damaged copy on each Write.
//
// Writes stage data into a synced temporary file in dir, preserve any existing valid primary in <slot>.json.bak, atomically rename the temporary file into place and sync the directory, reporting a failed directory sync as a write error. The first Write removes .save-*.tmp files that an interrupted write left more than an hour ago. On the web, where Scope.DataDir is empty, use StorageBackend instead.
func FileBackend(dir string) Backend {
	return &fileBackend{dir: dir}
}

func (b *fileBackend) primaryPath(slot string) string { return filepath.Join(b.dir, slot+".json") }
func (b *fileBackend) backupPath(slot string) string  { return filepath.Join(b.dir, slot+".json.bak") }
func (b *fileBackend) damagedPath(slot string) string {
	return filepath.Join(b.dir, slot+".json.damaged")
}

func (b *fileBackend) copyName(slot string, backup bool) string {
	if backup {
		return b.backupPath(slot)
	}
	return b.primaryPath(slot)
}

func (b *fileBackend) Read(slot string) ([]byte, error) {
	if b.dir == "" {
		return nil, errEmptyDir
	}
	data, err := os.ReadFile(b.primaryPath(slot))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	return data, err
}

func (b *fileBackend) ReadBackup(slot string) ([]byte, error) {
	if b.dir == "" {
		return nil, errEmptyDir
	}
	data, err := os.ReadFile(b.backupPath(slot))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	return data, err
}

func (b *fileBackend) ReadBackupWithTime(slot string) ([]byte, time.Time, error) {
	if b.dir == "" {
		return nil, time.Time{}, errEmptyDir
	}
	f, err := os.Open(b.backupPath(slot))
	if errors.Is(err, os.ErrNotExist) {
		return nil, time.Time{}, ErrNotFound
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, time.Time{}, err
	}
	if info, err := f.Stat(); err == nil {
		return data, info.ModTime(), nil
	}
	return data, time.Time{}, nil
}

func (b *fileBackend) Write(slot string, data []byte) error {
	return normalizeStorageFull(b.writeChecked(slot, data, isValidEnvelope))
}

func (b *fileBackend) writeChecked(slot string, data []byte, valid func([]byte) bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.dir == "" {
		return errEmptyDir
	}
	if existing, collides := b.caseCollision(slot); collides {
		return fmt.Errorf("%w: %q collides with existing slot %q on a case-insensitive file system", ErrInvalidSlot, slot, existing)
	}
	if err := os.MkdirAll(b.dir, 0o755); err != nil {
		return fmt.Errorf("save: create directory %q: %w", b.dir, err)
	}
	b.sweepOnce.Do(func() { savefile.SweepStaleTemps(b.dir) })

	primary := b.primaryPath(slot)
	if err := savefile.WriteStaged(b.dir, primary, data, func() error {
		return b.keepPrevious(slot, valid)
	}); err != nil {
		return fmt.Errorf("save: write %q: %w", slot, err)
	}
	return nil
}

func (b *fileBackend) keepPrevious(slot string, valid func([]byte) bool) error {
	prev, err := b.Read(slot)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("save: read previous copy for %q: %w", slot, err)
	}
	if valid(prev) {
		if err := savefile.WriteAtomic(b.dir, b.backupPath(slot), prev); err != nil {
			return fmt.Errorf("save: write backup for %q: %w", slot, err)
		}
		return nil
	}
	backup, err := b.ReadBackup(slot)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return fmt.Errorf("save: read backup for %q: %w", slot, err)
	}
	if err == nil && valid(backup) {
		return nil
	}
	if err := savefile.WriteAtomic(b.dir, b.damagedPath(slot), prev); err != nil {
		return fmt.Errorf("save: keep damaged copy for %q: %w", slot, err)
	}
	return nil
}

func (b *fileBackend) Delete(slot string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.dir == "" {
		return errEmptyDir
	}
	// The backup goes first: removing the primary first and stopping there left a backup that Load recovered, resurrecting the deleted slot (#546).
	for _, p := range []string{b.backupPath(slot), b.primaryPath(slot)} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("save: delete %q: %w", slot, err)
		}
	}
	if err := savefile.SyncDir(b.dir); err != nil {
		return fmt.Errorf("save: delete %q: %w", slot, err)
	}
	return nil
}

// caseCollision reports an existing slot whose Unicode-normalized, case-folded
// name equals slot's, which would address the same file on a case-insensitive
// file system (Autosave/autosave) or after normalization (#546).
func (b *fileBackend) caseCollision(slot string) (string, bool) {
	slots, err := b.listSlots(".json", ".json.bak", ".json.damaged")
	if err != nil {
		return "", false
	}
	for _, existing := range slots {
		if existing != slot && strings.EqualFold(norm.NFC.String(existing), norm.NFC.String(slot)) {
			return existing, true
		}
	}
	return "", false
}

func (b *fileBackend) Exists(slot string) bool {
	if b.dir == "" {
		return false
	}
	for _, p := range []string{b.primaryPath(slot), b.backupPath(slot)} {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

func (b *fileBackend) Slots() ([]string, error) {
	return b.listSlots(".json", ".json.bak")
}

func (b *fileBackend) Damaged() ([]string, error) {
	return b.listSlots(".json.damaged")
}

func (b *fileBackend) DiscardDamaged(slot string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.dir == "" {
		return errEmptyDir
	}
	if existing, collides := b.caseCollision(slot); collides {
		return fmt.Errorf("%w: %q collides with existing slot %q on a case-insensitive file system", ErrInvalidSlot, slot, existing)
	}
	if err := os.Remove(b.damagedPath(slot)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("save: discard damaged copy for %q: %w", slot, err)
	}
	return savefile.SyncDir(b.dir)
}

func (b *fileBackend) listSlots(suffixes ...string) ([]string, error) {
	if b.dir == "" {
		return nil, errEmptyDir
	}
	entries, err := os.ReadDir(b.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("save: list slots: %w", err)
	}
	seen := make(map[string]struct{})
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		for _, suffix := range suffixes {
			if slot, ok := strings.CutSuffix(name, suffix); ok && validateSlot(slot) == nil {
				seen[slot] = struct{}{}
				break
			}
		}
	}
	if len(seen) == 0 {
		return nil, nil
	}
	slots := make([]string, 0, len(seen))
	for slot := range seen {
		slots = append(slots, slot)
	}
	slices.Sort(slots)
	return slots, nil
}

// dirSyncUnsupported forwards to savefile.DirSyncUnsupported for internal tests.
func dirSyncUnsupported(err error) bool {
	return savefile.DirSyncUnsupported(err)
}
