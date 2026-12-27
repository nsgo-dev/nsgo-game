// Package save stores a game's save slots as versioned JSON in either the app's key-value storage (core.Storage) or files in a directory such as cx.DataDir.
//
// Each slot holds a {"version": N, "data": ...} envelope, with optional "header" and "seal" fields; an envelope with any other field, or with a field given twice, is corrupt. When a Store loads a save written by an older version, it runs its registered migrations one version at a time (v to v+1) before unmarshaling into the caller's value; a save from a newer version is refused with ErrFutureVersion rather than read into an older shape.
//
// Writes keep the previous valid save as a backup before replacing the primary copy (with a write, sync and rename on disk, or a backup key in core.Storage), so a failed write leaves the last good save intact and a corrupted primary falls back to the backup on Load.
//
// Player settings (audio, bindings, display, locale, accessibility and custom preferences) are persisted separately via SettingsStore and DefaultSettingsStore outside the save-slot namespace, so deleting or clearing save slots never touches player settings, and LoadAndApply wires loaded settings to game subsystems on startup.
package save

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/savefile"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
)

var (
	// ErrNotFound reports that no save exists in the named slot.
	ErrNotFound = errors.New("save: slot not found")
	// ErrInvalidSlot reports that a slot name is empty or unsafe for storage keys or file paths.
	ErrInvalidSlot = errors.New("save: invalid slot name")
	// ErrFutureVersion reports that a save was written by a newer schema version than the store supports.
	ErrFutureVersion = errors.New("save: version newer than supported")
	// ErrMissingMigration reports that a store lacks a migration step needed to bring a save up to its current version.
	ErrMissingMigration = errors.New("save: missing migration")
	// ErrCorrupt reports invalid save contents, including a malformed envelope or data of the wrong JSON type.
	ErrCorrupt = errors.New("save: corrupt data")
	// ErrStorageFull reports that the backend could not persist the save because storage is full.
	ErrStorageFull = errors.New("save: storage full")
	// ErrTampered reports a configured seal that does not match the envelope. It also wraps ErrCorrupt.
	ErrTampered = errors.New("save: tampered data")
)

// normalizeStorageFull wraps err in ErrStorageFull when it reports a full storage: a *core.StorageFullError from core.Storage, or the file system's disk-full error (ENOSPC, or ERROR_DISK_FULL and ERROR_HANDLE_DISK_FULL on Windows) from a file write.
func normalizeStorageFull(err error) error {
	if err == nil || errors.Is(err, ErrStorageFull) {
		return err
	}
	var full *core.StorageFullError
	if errors.As(err, &full) || isDiskFull(err) {
		return fmt.Errorf("%w: %w", ErrStorageFull, err)
	}
	return err
}

// SealPolicy controls what Load does when a configured seal does not match.
type SealPolicy int

const (
	// SealRefuse refuses a copy whose seal does not match with an error matching ErrTampered and ErrCorrupt, so Load falls back to the backup. It is the default.
	SealRefuse SealPolicy = iota
	// SealReport loads a copy whose seal does not match and passes the mismatch to SealOptions.Report.
	SealReport
)

// SealOptions configures an HMAC-SHA256 seal over each envelope's version, data and Bind.
type SealOptions struct {
	// Key returns the secret the seal is computed with: a stable per-install secret kept outside the save, such as in the platform keychain. An error or an empty key fails Save, and fails Load's check as a mismatch.
	Key func() ([]byte, error)
	// Bind is mixed into the seal, such as the player's account ID, so a save copied to another account does not match.
	Bind string
	// OnMismatch is what Load does with a copy whose seal does not match; SealRefuse when zero.
	OnMismatch SealPolicy
	// Report, when set, is called with every mismatch Load finds, whatever OnMismatch is.
	Report func(error)
	// AcceptUnsealed loads a copy that has no seal field, as a build from before sealing wrote it, instead of treating it as a mismatch; the next Save seals it. Removing the field is otherwise all an edit needs to pass, so turn it on only for the releases that upgrade unsealed saves.
	AcceptUnsealed bool
}

// WithSeal enables tamper-evident envelopes: Save adds a "seal" field to each envelope and Load checks it, as opts describes.
func WithSeal(opts SealOptions) Option { return func(s *Store) { s.seal = opts } }

// Migration converts a save's raw JSON data from one schema version to the next (v to v+1).
type Migration func(data json.RawMessage) (json.RawMessage, error)

// Option configures a Store returned by NewStore, NewStorageStore or NewFileStore.
type Option func(*Store)

// WithVersion sets the store's current save schema version. Versions below 1 are treated as 1.
func WithVersion(v int) Option {
	return func(s *Store) {
		s.Version = v
	}
}

// WithMigration registers fn to migrate a save's JSON data from version from to from+1.
func WithMigration(from int, fn Migration) Option {
	return func(s *Store) {
		s.RegisterMigration(from, fn)
	}
}

// WithMigrations registers each migration in m, keyed by its starting version (from to from+1).
func WithMigrations(m map[int]Migration) Option {
	return func(s *Store) {
		for from, fn := range m {
			s.RegisterMigration(from, fn)
		}
	}
}

// PayloadValidator checks the original JSON data of a supported save version.
// It must inspect only its arguments and must not modify data. Saves and loads
// can run validation concurrently and on workers when using the async methods.
type PayloadValidator func(version int, data json.RawMessage) error

// WithPayloadValidator checks new and loaded data with validate. The built-in
// backends also use it before rotating the primary or preserving a damaged
// copy, so data refused by the game cannot replace a usable backup.
func WithPayloadValidator(validate PayloadValidator) Option {
	return func(s *Store) { s.payloadValidator = validate }
}

// Store saves and loads versioned JSON game state across named slots backed by a Backend.
type Store struct {
	// Version is the current save schema version written by Save and expected by Load; 1 when 0 or negative.
	Version int
	// Migrations maps a version v to the Migration that upgrades a save's JSON data from v to v+1.
	Migrations map[int]Migration

	backend          Backend
	seal             SealOptions
	payloadValidator PayloadValidator
	asyncMu          sync.Mutex
	asyncSlots       map[string]*asyncQueue
	asyncWG          sync.WaitGroup
}

type asyncJob struct {
	work func() error
	done func(error)
}
type asyncQueue struct {
	mu      sync.Mutex
	jobs    []asyncJob
	running bool
}

// SaveAsync marshals value on the caller's goroutine. With a StorageBackend,
// call it on the storage's owning scope: the write and done run before
// SaveAsync returns. Other backends write on a worker in per-slot queue order.
// If done is set, it receives the write result once, including ErrStorageFull
// for a full backend.
func (s *Store) SaveAsync(slot string, value any, done func(error)) error {
	if err := validateSlot(slot); err != nil {
		return err
	}
	if s.backend == nil {
		return errors.New("save: store has no backend")
	}
	raw, err := s.encodePayload(slot, nil, value)
	if err != nil {
		return err
	}
	s.enqueueAsync(slot, func() error { return s.writePayload(slot, raw) }, done)
	return nil
}

// LoadAsync loads a slot and calls done when complete. With a StorageBackend,
// call it on the storage's owning scope: the load and done run before
// LoadAsync returns. Other backends load on a worker, so read dst from done
// or after Flush returns.
func (s *Store) LoadAsync(slot string, dst any, done func(error)) error {
	if err := validateSlot(slot); err != nil {
		return err
	}
	if s.backend == nil {
		return errors.New("save: store has no backend")
	}
	s.enqueueAsync(slot, func() error { return s.Load(slot, dst) }, done)
	return nil
}

// Flush waits for all queued asynchronous save and load operations.
func (s *Store) Flush() { s.asyncWG.Wait() }

func (s *Store) enqueueWorker(slot string, work func() error, done func(error)) {
	s.asyncMu.Lock()
	if s.asyncSlots == nil {
		s.asyncSlots = make(map[string]*asyncQueue)
	}
	queue := s.asyncSlots[slot]
	if queue == nil {
		queue = &asyncQueue{}
		s.asyncSlots[slot] = queue
	}
	s.asyncWG.Add(1)
	s.asyncMu.Unlock()
	queue.mu.Lock()
	queue.jobs = append(queue.jobs, asyncJob{work: work, done: done})
	if queue.running {
		queue.mu.Unlock()
		return
	}
	queue.running = true
	queue.mu.Unlock()
	go s.runAsyncQueue(queue)
}

func (s *Store) runAsyncQueue(queue *asyncQueue) {
	for {
		queue.mu.Lock()
		if len(queue.jobs) == 0 {
			queue.running = false
			queue.mu.Unlock()
			return
		}
		job := queue.jobs[0]
		queue.jobs = queue.jobs[1:]
		queue.mu.Unlock()
		err := job.work()
		if job.done != nil {
			job.done(err)
		}
		s.asyncWG.Done()
	}
}

// NewStore returns a Store backed by backend, defaulting to Version 1 before applying opts.
func NewStore(backend Backend, opts ...Option) *Store {
	s := &Store{
		Version: 1,
		backend: backend,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// NewStorageStore returns a Store backed by store under keys starting with prefix.
func NewStorageStore(store core.Storage, prefix string, opts ...Option) *Store {
	return NewStore(StorageBackend(store, prefix), opts...)
}

// NewFileStore returns a Store backed by JSON files inside dir (such as cx.DataDir()).
func NewFileStore(dir string, opts ...Option) *Store {
	return NewStore(FileBackend(dir), opts...)
}

// RegisterMigration registers fn to upgrade a save's JSON data from version from to from+1.
func (s *Store) RegisterMigration(from int, fn Migration) {
	if s.Migrations == nil {
		s.Migrations = make(map[int]Migration)
	}
	s.Migrations[from] = fn
}

// Save encodes value into a versioned JSON envelope and writes it to slot.
//
// Marshaling happens before the backend is touched, so an encoding error leaves any previous save in slot untouched.
func (s *Store) Save(slot string, value any) error {
	return s.write(slot, nil, value)
}

// SaveWithHeader is Save with a header: header, which must encode to a JSON object, is written in the same envelope as value, as {"version": N, "header": {...}, "data": ...}, so the header and the data it describes are replaced together by one write and cannot disagree. Headers lists it without unmarshaling the data. Load ignores the header.
//
// Keep the header small (a chapter, a location, play time, a date): Headers reads every slot's envelope to list them.
func (s *Store) SaveWithHeader(slot string, header, value any) error {
	h, err := json.Marshal(header)
	if err != nil {
		return fmt.Errorf("save: marshal header %q: %w", slot, err)
	}
	if t := bytes.TrimSpace(h); len(t) == 0 || t[0] != '{' {
		return fmt.Errorf("save: header for %q is not a JSON object", slot)
	}
	return s.write(slot, h, value)
}

// write encodes value, with header when it is not nil, into a versioned envelope and writes it to slot.
func (s *Store) write(slot string, header json.RawMessage, value any) error {
	if err := validateSlot(slot); err != nil {
		return err
	}
	if s.backend == nil {
		return errors.New("save: store has no backend")
	}
	payload, err := s.encodePayload(slot, header, value)
	if err != nil {
		return err
	}
	return s.writePayload(slot, payload)
}

func (s *Store) writePayload(slot string, payload []byte) error {
	if s.payloadValidator != nil {
		if b, ok := s.backend.(checkedBackend); ok {
			return normalizeStorageFull(b.writeChecked(slot, payload, s.validStoredPayload))
		}
	}
	return normalizeStorageFull(s.backend.Write(slot, payload))
}

func (s *Store) validStoredPayload(raw []byte) bool {
	env, err := parseEnvelope(raw)
	if err != nil {
		return false
	}
	return env.Version > s.version() || s.payloadValidator(env.Version, env.Data) == nil
}

func (s *Store) encodePayload(slot string, header json.RawMessage, value any) ([]byte, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("save: marshal %q: %w", slot, err)
	}
	env := envelope{
		Version: s.version(),
		Header:  header,
		Data:    json.RawMessage(raw),
	}
	if err := validateStoredData(s.payloadValidator, env); err != nil {
		return nil, fmt.Errorf("save: validate %q: %w", slot, err)
	}
	if s.seal.Key != nil {
		if err := s.applySeal(&env); err != nil {
			return nil, fmt.Errorf("save: seal %q: %w", slot, err)
		}
	}
	// Assemble the compact JSON envelope directly around raw and header,
	// avoiding json.Marshal(env) re-scanning and copying multi-megabyte Data.
	extra := 32 + len(env.Seal) + 16
	if len(env.Header) > 0 {
		extra += 12 + len(env.Header)
	}
	payload := make([]byte, 0, len(raw)+extra)
	payload = append(payload, `{"version":`...)
	payload = strconv.AppendInt(payload, int64(env.Version), 10)
	if len(env.Header) > 0 {
		payload = append(payload, `,"header":`...)
		payload = append(payload, env.Header...)
	}
	payload = append(payload, `,"data":`...)
	payload = append(payload, raw...)
	if env.Seal != "" {
		payload = append(payload, `,"seal":"`...)
		payload = append(payload, env.Seal...)
		payload = append(payload, '"')
	}
	payload = append(payload, '}')
	return payload, nil
}

// Headers returns the header of every slot saved with SaveWithHeader, keyed by slot name, without unmarshaling any slot's data into a Go value. A slot saved with Save, or by a build that predates headers, has no header and is left out; Slots still lists it.
//
// Each header comes from the copy Load would read: the primary, or the backup when the primary is missing or is not a valid envelope. A slot neither of whose copies is a valid envelope is left out too, and Load reports what is wrong with it.
func (s *Store) Headers() (map[string]json.RawMessage, error) {
	slots, err := s.Slots()
	if err != nil {
		return nil, err
	}
	out := make(map[string]json.RawMessage)
	for _, slot := range slots {
		env, ok := s.readEnvelope(slot)
		if ok && len(env.Header) > 0 {
			out[slot] = append(json.RawMessage(nil), env.Header...)
		}
	}
	return out, nil
}

// readEnvelope parses the envelope of slot's primary copy, or of its backup when the primary cannot be read or parsed.
func (s *Store) readEnvelope(slot string) (envelope, bool) {
	if raw, err := s.backend.Read(slot); err == nil {
		if env, err := parseEnvelope(raw); err == nil {
			return env, true
		}
	}
	if raw, err := s.backend.ReadBackup(slot); err == nil {
		if env, err := parseEnvelope(raw); err == nil {
			return env, true
		}
	}
	return envelope{}, false
}

// Load reads slot, migrates older save versions up to s.Version one step at a time, and unmarshals the data into dst.
//
// If the primary copy is missing, unreadable or corrupted, Load automatically recovers from the slot's backup copy. It rewrites the primary from that backup only when the primary is missing or is not a JSON object at all (empty, truncated or garbage); a primary that failed to read for another reason, or that is a JSON object Load cannot use, is left as it is, because it may be newer than the backup. A save whose version exceeds s.Version returns an error wrapping ErrFutureVersion without falling back to an older backup, even when its envelope has fields this build does not know.
//
// Load never writes a migrated save back: migrations run in memory on every Load until the slot is saved again, so each Migration must be a pure function of its input that gives the same result every time it runs.
//
// An error about a copy's contents is a *loaderr.Error that names the copy, the line in the stored JSON and a fix. FileBackend names it by its file path (<dir>/<slot>.json, or <dir>/<slot>.json.bak for the backup) and StorageBackend by its storage key; another Backend by the slot, with " (backup)" for its backup copy.
func (s *Store) Load(slot string, dst any) error {
	return s.LoadChecked(slot, dst, nil)
}

// LoadChecked is Load with a check of the decoded value: after a copy decodes into dst, LoadChecked calls check, and a copy check refuses is treated as corrupted, so the backup is tried as it would be for one that does not decode.
//
// Before the backup is decoded, and when LoadChecked returns an error, dst is put back to the value it had when LoadChecked was called, so nothing of a refused copy is left in it.
//
// When check returns a *loaderr.Error whose Field is a path in dst's JSON, the error LoadChecked returns gives that field's line in the stored copy, under "data". A nil check checks nothing.
func (s *Store) LoadChecked(slot string, dst any, check func() error) error {
	_, err := s.LoadInfo(slot, dst, check)
	return err
}

// LoadResult describes a successfully loaded save.
type LoadResult struct {
	// FromBackup reports whether LoadInfo used the slot's backup copy.
	FromBackup bool
	// PrimaryErr explains why LoadInfo could not use the primary copy.
	PrimaryErr error
	// BackupTime is the backup copy's modification time, or zero when unavailable.
	BackupTime time.Time
}

// LoadInfo loads and checks a save like LoadChecked and reports whether it recovered from the backup.
func (s *Store) LoadInfo(slot string, dst any, check func() error) (LoadResult, error) {
	if err := validateSlot(slot); err != nil {
		return LoadResult{}, err
	}
	if s.backend == nil {
		return LoadResult{}, errors.New("save: store has no backend")
	}
	restore := snapshot(dst)
	decode := func(backup bool, payload []byte) error {
		err := s.decode(copyName(s.backend, slot, backup), payload, dst, check)
		if err != nil {
			restore()
		}
		return err
	}
	primary, readErr := s.backend.Read(slot)
	primaryErr := readErr
	if readErr == nil {
		primaryErr = decode(false, primary)
		if primaryErr == nil || refusesFallback(primaryErr) {
			return LoadResult{}, primaryErr
		}
	}
	backup, backupTime, err := readBackup(s.backend, slot)
	if err == nil {
		err = decode(true, backup)
		if err == nil {
			// A failed read may hide a valid primary newer than the backup.
			if errors.Is(readErr, ErrNotFound) || (readErr == nil && isDamagedPayload(primary)) {
				s.repair(slot, backup)
			}
			return LoadResult{FromBackup: true, PrimaryErr: primaryErr, BackupTime: backupTime}, nil
		}
		if readErr != nil || refusesFallback(err) {
			return LoadResult{}, err
		}
	}
	if readErr != nil {
		return LoadResult{}, fmt.Errorf("save: load %q: %w", slot, primaryErr)
	}
	return LoadResult{}, primaryErr
}

func refusesFallback(err error) bool {
	return errors.Is(err, ErrFutureVersion) || errors.Is(err, ErrMissingMigration)
}

func readBackup(b Backend, slot string) ([]byte, time.Time, error) {
	if timed, ok := b.(interface {
		ReadBackupWithTime(string) ([]byte, time.Time, error)
	}); ok {
		return timed.ReadBackupWithTime(slot)
	}
	payload, err := b.ReadBackup(slot)
	return payload, time.Time{}, err
}

// snapshot records the value dst points at and returns a func that puts a copy of that value back into dst. The copy is deep, as unmarshalClean's base is, so decoding into dst again cannot change what is put back. For a dst that is not a non-nil pointer it returns a func that does nothing.
func snapshot(dst any) func() {
	rv := reflect.ValueOf(dst)
	if !rv.IsValid() || rv.Kind() != reflect.Pointer || rv.IsNil() {
		return func() {}
	}
	t := rv.Elem().Type()
	base, err := json.Marshal(rv.Elem().Interface())
	if err != nil {
		// A value JSON cannot encode is put back as it was, sharing its maps and slices with what decoding left.
		orig := reflect.New(t).Elem()
		orig.Set(rv.Elem())
		return func() { rv.Elem().Set(orig) }
	}
	return func() {
		fresh := reflect.New(t)
		if json.Unmarshal(base, fresh.Interface()) == nil {
			rv.Elem().Set(fresh.Elem())
		}
	}
}

// repair rewrites a missing or damaged primary copy from the backup Load just recovered, so the slot is whole again instead of depending on the backup until the next Save (#546). The backend keeps the backup, because Write preserves only a valid primary. Repair is best effort: Load has already succeeded, and a failed rewrite leaves the slot exactly as it was.
func (s *Store) repair(slot string, backup []byte) {
	_ = s.writePayload(slot, backup)
}

// Delete removes slot and its backup copy. Deleting a slot that does not exist returns nil. The backup goes first, so an interrupted Delete leaves either the whole slot or nothing that Load could resurrect.
func (s *Store) Delete(slot string) error {
	if err := validateSlot(slot); err != nil {
		return err
	}
	if s.backend == nil {
		return errors.New("save: store has no backend")
	}
	return s.backend.Delete(slot)
}

// DeleteAll removes every save slot and its backup copy. Player settings stored alongside save slots are never touched.
func (s *Store) DeleteAll() error {
	if s.backend == nil {
		return errors.New("save: store has no backend")
	}
	slots, err := s.Slots()
	if err != nil {
		return err
	}
	var errs []error
	for _, slot := range slots {
		if err := s.backend.Delete(slot); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Exists reports whether slot has a stored save or backup copy.
func (s *Store) Exists(slot string) bool {
	if validateSlot(slot) != nil || s.backend == nil {
		return false
	}
	return s.backend.Exists(slot)
}

// Slots returns the sorted names of all slots stored in the backend.
func (s *Store) Slots() ([]string, error) {
	if s.backend == nil {
		return nil, errors.New("save: store has no backend")
	}
	raw, err := s.backend.Slots()
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	slots := make([]string, 0, len(raw))
	for _, slot := range raw {
		if validateSlot(slot) == nil {
			slots = append(slots, slot)
		}
	}
	if len(slots) == 0 {
		return nil, nil
	}
	return slots, nil
}

// Damaged returns the sorted names of slots whose damaged primaries were kept
// aside during a save. Backends without quarantine support return an empty list.
func (s *Store) Damaged() ([]string, error) {
	if s.backend == nil {
		return nil, errors.New("save: store has no backend")
	}
	if b, ok := s.backend.(damagedBackend); ok {
		return b.Damaged()
	}
	return nil, nil
}

// DiscardDamaged removes the quarantined copy for slot, if any.
func (s *Store) DiscardDamaged(slot string) error {
	if err := validateSlot(slot); err != nil {
		return err
	}
	if s.backend == nil {
		return errors.New("save: store has no backend")
	}
	if b, ok := s.backend.(damagedBackend); ok {
		return b.DiscardDamaged(slot)
	}
	return nil
}

func (s *Store) version() int {
	if s.Version <= 0 {
		return 1
	}
	return s.Version
}

// backupName names a slot's backup copy in errors when its backend has no name for it.
func backupName(slot string) string { return slot + " (backup)" }

// copyNamer is implemented by the backends this package provides, to name a copy of a slot in errors by the file path or storage key that holds it, which an editor can open or a developer can look up.
type copyNamer interface {
	copyName(slot string, backup bool) string
}

// copyName names the primary or backup copy of slot in b for errors: b's own name for it when b has one, else the slot, with " (backup)" for its backup.
func copyName(b any, slot string, backup bool) string {
	if n, ok := b.(copyNamer); ok {
		return n.copyName(slot, backup)
	}
	if backup {
		return backupName(slot)
	}
	return slot
}

// decode decodes payload, the copy of a save named name, into dst.
func (s *Store) decode(name string, payload []byte, dst any, check func() error) error {
	return decodeEnvelope(name, payload, s.version(), s.Migrations, dst, check, s.seal, s.payloadValidator)
}

// decodeEnvelope decodes payload, the copy of a save named name, into dst. Its errors are *loaderr.Error values that name name and the line of the problem in payload, and match ErrCorrupt, ErrFutureVersion or ErrMissingMigration with errors.Is.
//
// When check is not nil, it runs after dst is decoded, and a *loaderr.Error it returns about a field of dst is reported at that field under "data".
func decodeEnvelope(name string, payload []byte, target int, migrations map[int]Migration, dst any, check func() error, seal SealOptions, validator PayloadValidator) error {
	// A save is always JSON. loaderr.Locate would do the same but links the YAML parser into every game that saves.
	return loaderr.LocateJSON(decodeEnvelopeData(payload, target, migrations, dst, check, seal, validator), name, payload, fixCorrupt)
}

// futureVersion is the error for a save copy whose version, v, is newer than target, the version this build reads. It matches ErrFutureVersion with errors.Is.
func futureVersion(v, target int) error {
	return &loaderr.Error{Field: "version", Problem: fmt.Sprintf("save version %d exceeds current version %d", v, target), Expected: fmt.Sprintf("%d or lower", target), Fix: "load the save with the game version that wrote it, or a newer one", Err: ErrFutureVersion}
}

// fixCorrupt is the fix for a save copy that cannot be read.
const fixCorrupt = "the copy is damaged or was not written by this game; delete the slot to start over, or restore the file from a backup"

func decodeEnvelopeData(payload []byte, target int, migrations map[int]Migration, dst any, check func() error, seal SealOptions, validator PayloadValidator) error {
	env, err := parseEnvelope(payload)
	if err != nil {
		// An envelope a newer build wrote may carry fields this one does not know; report it as a future version rather than as corrupt, so Load does not fall back to an older backup.
		if v, ok := EnvelopeVersion(payload); ok && v > target {
			return futureVersion(v, target)
		}
		return err
	}
	if seal.Key != nil && (env.Seal != "" || !seal.AcceptUnsealed) {
		if err := verifySeal(env, seal); err != nil {
			if seal.Report != nil {
				seal.Report(err)
			}
			if seal.OnMismatch != SealReport {
				return err
			}
		}
	}
	if env.Version > target {
		return futureVersion(env.Version, target)
	}
	if err := validateStoredData(validator, env); err != nil {
		return err
	}
	data := env.Data
	migrated := env.Version < target
	for v := env.Version; v < target; v++ {
		var fn Migration
		if migrations != nil {
			fn = migrations[v]
		}
		if fn == nil {
			return loaderr.Errorf("version", fmt.Sprintf("register a migration from version %d with RegisterMigration", v), "no migration from version %d to %d: %w", v, v+1, ErrMissingMigration)
		}
		next, err := fn(data)
		if err != nil {
			return loaderr.Errorf("data", fmt.Sprintf("fix the migration from version %d, or the data it refused", v), "migrate version %d to %d: %w", v, v+1, err)
		}
		if len(next) == 0 || !json.Valid(next) {
			return loaderr.Errorf("data", fmt.Sprintf("make the migration from version %d return valid JSON", v), "migration %d to %d returned invalid JSON: %w", v, v+1, ErrCorrupt)
		}
		data = next
	}
	if err := unmarshalClean(data, dst); err != nil {
		field := "data"
		var typ *json.UnmarshalTypeError
		if errors.As(err, &typ) {
			if !migrated && typ.Field != "" {
				if e, ok := loaderr.As(loaderr.LocateJSON(err, "", data, "")); ok {
					field = underData(e.Field)
				}
			}
			err = fmt.Errorf("%w: %w", ErrCorrupt, err)
		}
		return loaderr.Errorf(field, "write the value the game's save type expects here, or delete the slot to start over", "unmarshal: %w", err)
	}
	if check != nil {
		if err := check(); err != nil {
			e, ok := loaderr.As(err)
			if !ok {
				return loaderr.Errorf("data", fixCorrupt, "%w", err)
			}
			c := *e
			// Migrated data is not the payload's text, so its fields have no line there.
			if migrated {
				c.Field = "data"
			} else {
				c.Field = underData(e.Field)
			}
			if c.Fix == "" {
				c.Fix = fixCorrupt
			}
			return &c
		}
	}
	return nil
}

func validateStoredData(validator PayloadValidator, env envelope) error {
	if validator == nil {
		return nil
	}
	if err := validator(env.Version, env.Data); err != nil {
		return loaderr.Errorf("data", fixCorrupt, "%w: %w", ErrCorrupt, err)
	}
	return nil
}

// underData returns the path of field, a path in a save's data, in the whole envelope, where data sits under "data".
func underData(field string) string {
	switch {
	case field == "":
		return "data"
	case field[0] == '[':
		return "data" + field
	}
	return "data." + field
}

// envelope is the on-disk and in-storage JSON wrapper around a slot's payload. Header is the optional object SaveWithHeader writes; Save leaves it out.
type envelope struct {
	Version int             `json:"version"`
	Header  json.RawMessage `json:"header,omitempty"`
	Data    json.RawMessage `json:"data"`
	Seal    string          `json:"seal,omitempty"`
}

func writeSealMessage(h hash.Hash, e envelope, bind string) {
	var numBuf [24]byte
	ver := strconv.AppendInt(numBuf[:0], int64(e.Version), 10)
	ver = append(ver, '\n')
	_, _ = h.Write(ver)
	_, _ = h.Write(e.Data)
	_, _ = h.Write([]byte{'\n'})
	if bind != "" {
		_, _ = h.Write([]byte(bind))
	}
}
func (s *Store) applySeal(e *envelope) error {
	key, err := s.seal.Key()
	if err != nil {
		return err
	}
	if len(key) == 0 {
		return errors.New("empty seal key")
	}
	mac := hmac.New(sha256.New, key)
	writeSealMessage(mac, *e, s.seal.Bind)
	e.Seal = "hmac-sha256:" + hex.EncodeToString(mac.Sum(nil))
	return nil
}
func verifySeal(e envelope, opts SealOptions) error {
	key, err := opts.Key()
	if err != nil {
		return errors.Join(ErrTampered, ErrCorrupt, fmt.Errorf("key unavailable: %w", err))
	}
	if len(key) == 0 || !strings.HasPrefix(e.Seal, "hmac-sha256:") {
		return errors.Join(ErrTampered, ErrCorrupt)
	}
	got, err := hex.DecodeString(strings.TrimPrefix(e.Seal, "hmac-sha256:"))
	if err != nil {
		return errors.Join(ErrTampered, ErrCorrupt)
	}
	mac := hmac.New(sha256.New, key)
	writeSealMessage(mac, e, opts.Bind)
	if !hmac.Equal(got, mac.Sum(nil)) {
		return errors.Join(ErrTampered, ErrCorrupt)
	}
	return nil
}

func parseEnvelope(payload []byte) (envelope, error) {
	if len(payload) == 0 {
		return envelope{}, loaderr.Errorf("", fixCorrupt, "empty save: %w", ErrCorrupt)
	}
	env, handled, err := parseEnvelopeFast(payload)
	if !handled {
		if err := checkEnvelopeKeys(payload); err != nil {
			return envelope{}, err
		}
		if err := json.Unmarshal(payload, &env); err != nil {
			// Join keeps the decode error, which loaderr.LocateJSON reads for its line, beside ErrCorrupt.
			return envelope{}, errors.Join(ErrCorrupt, err)
		}
	} else if err != nil {
		return envelope{}, err
	}
	if env.Version < 1 {
		return envelope{}, loaderr.Errorf("version", fixCorrupt, "save version %d is not 1 or more: %w", env.Version, ErrCorrupt)
	}
	// A literal null (or a scalar) is never a legitimate save body; accepting it
	// would "load" an empty value and skip the backup that may be intact.
	data := bytes.TrimSpace(env.Data)
	if len(data) == 0 || (data[0] != '{' && data[0] != '[') {
		return envelope{}, loaderr.Errorf("data", fixCorrupt, "save data is missing or not an object or array: %w", ErrCorrupt)
	}
	if env.Header != nil {
		if h := bytes.TrimSpace(env.Header); len(h) == 0 || h[0] != '{' {
			return envelope{}, loaderr.Errorf("header", fixCorrupt, "save header is not an object: %w", ErrCorrupt)
		}
	}
	return env, nil
}

// parseEnvelopeFast scans the top-level JSON object in one zero-copy pass, checking for unknown or duplicate keys and slicing env.Data directly into payload without decoding multi-megabyte data twice. Any syntactic error returns handled=false so the fallback path produces encoding/json's exact error and byte offset for loaderr.LocateJSON.
func parseEnvelopeFast(payload []byte) (envelope, bool, error) {
	pos := skipJSONWS(payload, 0)
	if pos >= len(payload) || payload[pos] != '{' {
		return envelope{}, false, nil
	}
	pos = skipJSONWS(payload, pos+1)
	var env envelope
	if pos < len(payload) && payload[pos] == '}' {
		pos = skipJSONWS(payload, pos+1)
		if pos != len(payload) {
			return envelope{}, false, nil
		}
		return env, true, nil
	}
	var seenVersion, seenHeader, seenData, seenSeal bool
	for {
		if pos >= len(payload) || payload[pos] != '"' {
			return envelope{}, false, nil
		}
		keyStart := pos
		pos = skipJSONString(payload, pos)
		if pos < 0 {
			return envelope{}, false, nil
		}
		rawKey := payload[keyStart+1 : pos-1]
		var key string
		if bytes.IndexByte(rawKey, '\\') >= 0 {
			if err := json.Unmarshal(payload[keyStart:pos], &key); err != nil {
				return envelope{}, false, nil
			}
		} else {
			key = string(rawKey)
		}
		switch {
		case key == "version" && !seenVersion:
			seenVersion = true
		case key == "header" && !seenHeader:
			seenHeader = true
		case key == "data" && !seenData:
			seenData = true
		case key == "seal" && !seenSeal:
			seenSeal = true
		case key == "version" || key == "header" || key == "data" || key == "seal":
			return envelope{}, true, loaderr.Errorf(key, fixCorrupt, "%w: duplicate envelope field %q", ErrCorrupt, key)
		default:
			return envelope{}, true, loaderr.Errorf(key, fixCorrupt, "%w: unknown envelope field %q", ErrCorrupt, key)
		}
		pos = skipJSONWS(payload, pos)
		if pos >= len(payload) || payload[pos] != ':' {
			return envelope{}, false, nil
		}
		valStart := skipJSONWS(payload, pos+1)
		valEnd := skipJSONValue(payload, valStart)
		if valEnd < 0 {
			return envelope{}, false, nil
		}
		val := payload[valStart:valEnd:valEnd]
		switch key {
		case "version":
			if !json.Valid(val) {
				return envelope{}, false, nil
			}
			if err := json.Unmarshal(val, &env.Version); err != nil {
				return envelope{}, false, nil
			}
		case "seal":
			if !json.Valid(val) {
				return envelope{}, false, nil
			}
			if err := json.Unmarshal(val, &env.Seal); err != nil {
				return envelope{}, false, nil
			}
		case "header":
			if !json.Valid(val) {
				return envelope{}, false, nil
			}
			// Clone small header bytes so callers of Headers() never retain the full payload slice.
			env.Header = bytes.Clone(val)
		case "data":
			if !json.Valid(val) {
				return envelope{}, false, nil
			}
			env.Data = val
		}
		pos = skipJSONWS(payload, valEnd)
		if pos >= len(payload) {
			return envelope{}, false, nil
		}
		if payload[pos] == ',' {
			pos = skipJSONWS(payload, pos+1)
			continue
		}
		if payload[pos] == '}' {
			pos = skipJSONWS(payload, pos+1)
			if pos != len(payload) {
				return envelope{}, false, nil
			}
			return env, true, nil
		}
		return envelope{}, false, nil
	}
}

func skipJSONWS(b []byte, i int) int {
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return i
		}
	}
	return i
}

func skipJSONString(b []byte, i int) int {
	i++ // opening '"'
	for i < len(b) {
		c := b[i]
		if c == '"' {
			return i + 1
		}
		if c == '\\' {
			i += 2
			continue
		}
		if c < 0x20 {
			return -1
		}
		i++
	}
	return -1
}

// skipJSONValue finds the end offset of one syntactically balanced JSON value
// starting at i; callers still validate the slice with json.Valid.
func skipJSONValue(b []byte, i int) int {
	if i >= len(b) {
		return -1
	}
	switch b[i] {
	case '"':
		return skipJSONString(b, i)
	case '{', '[':
		depth := 0
		for i < len(b) {
			switch b[i] {
			case '"':
				i = skipJSONString(b, i)
				if i < 0 {
					return -1
				}
			case '{', '[':
				depth++
				i++
			case '}', ']':
				depth--
				i++
				if depth == 0 {
					return i
				}
			default:
				i++
			}
		}
		return -1
	default:
		for i < len(b) {
			switch b[i] {
			case ' ', '\t', '\r', '\n', ',', '}', ']':
				return i
			default:
				i++
			}
		}
		return i
	}
}

// checkEnvelopeKeys refuses an envelope with a key other than "version", "header", "data" and "seal" or with a key given twice, which encoding/json would silently ignore or resolve to the last value (#546). A payload that is not a JSON object is left to json.Unmarshal, whose error gives the line.
func checkEnvelopeKeys(payload []byte) error {
	dec := json.NewDecoder(bytes.NewReader(payload))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		// json.Unmarshal, which parseEnvelope runs next, reports what is wrong and where.
		return nil
	}
	var seenVersion, seenHeader, seenData, seenSeal bool
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil
		}
		key, _ := tok.(string)
		switch {
		case key == "version" && !seenVersion:
			seenVersion = true
		case key == "header" && !seenHeader:
			seenHeader = true
		case key == "data" && !seenData:
			seenData = true
		case key == "seal" && !seenSeal:
			seenSeal = true
		case key == "version" || key == "header" || key == "data" || key == "seal":
			return loaderr.Errorf(key, fixCorrupt, "%w: duplicate envelope field %q", ErrCorrupt, key)
		default:
			return loaderr.Errorf(key, fixCorrupt, "%w: unknown envelope field %q", ErrCorrupt, key)
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return nil
		}
	}
	return nil
}

// isValidEnvelope reports whether payload is an envelope this build can parse; backends keep only such a primary as the backup when a new save replaces it.
func isValidEnvelope(payload []byte) bool {
	_, err := parseEnvelope(payload)
	return err == nil
}

// isDamagedPayload reports whether payload is not a JSON object at all: empty, truncated or garbage. Only such a primary is rewritten from the backup; a JSON object Load cannot use may come from a newer build and is left alone.
func isDamagedPayload(payload []byte) bool {
	p := bytes.TrimSpace(payload)
	return len(p) == 0 || p[0] != '{' || !json.Valid(p)
}

// unmarshalClean decodes data into a copy of *dst first so a failed unmarshal never leaves dst half-written before backup recovery runs.
func unmarshalClean(data []byte, dst any) error {
	rv := reflect.ValueOf(dst)
	if !rv.IsValid() || rv.Kind() != reflect.Pointer || rv.IsNil() {
		return json.Unmarshal(data, dst)
	}
	tmp := reflect.New(rv.Elem().Type())
	// Deep-copy the base value first when non-zero: a shallow copy shares maps,
	// slices and pointers, which encoding/json mutates in place on the way to a failure.
	if !rv.Elem().IsZero() {
		if base, err := json.Marshal(rv.Elem().Interface()); err == nil {
			if err := json.Unmarshal(base, tmp.Interface()); err == nil {
				rv.Elem().Set(tmp.Elem())
			}
		}
	}
	if err := json.Unmarshal(data, tmp.Interface()); err != nil {
		return err
	}
	rv.Elem().Set(tmp.Elem())
	return nil
}

// EnvelopeVersion returns the schema version recorded in a save envelope payload, or (0, false) when payload does not carry a positive integer "version" field.
//
// Like Store.Load, it reads a JSON object carrying unknown fields so a save written by a newer build with extra envelope fields still reports its version.
func EnvelopeVersion(payload []byte) (int, bool) {
	if env, err := parseEnvelope(payload); err == nil {
		return env.Version, true
	}
	trimmed := bytes.TrimSpace(payload)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return 0, false
	}
	var lenient struct {
		Version int `json:"version"`
	}
	if json.Unmarshal(trimmed, &lenient) == nil && lenient.Version >= 1 {
		return lenient.Version, true
	}
	return 0, false
}

// ValidateSlot reports whether slot is a name a Store accepts, returning an error wrapping ErrInvalidSlot when it is not. Code that takes slot names from outside the game, such as a cloud listing, checks them with it before handing them to a Backend.
func ValidateSlot(slot string) error { return validateSlot(slot) }

// validateSlot rejects empty names, path separators, traversal sequences, control characters and Windows-reserved filenames.
func validateSlot(slot string) error {
	if err := savefile.ValidateName(slot); err != nil {
		return fmt.Errorf("%w: %q", ErrInvalidSlot, slot)
	}
	if strings.EqualFold(slot, settingsKey) {
		return fmt.Errorf("%w: %q is reserved for settings", ErrInvalidSlot, slot)
	}
	return nil
}
