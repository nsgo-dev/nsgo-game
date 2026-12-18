package selfhost

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// fileExt is the extension of a period's file.
const fileExt = ".jsonl"

// compactMin is the fewest lines a period file has before Load considers rewriting it.
const compactMin = 1024

// FileStore is a Store in a directory of text files: one JSON Lines file per board and period, at <dir>/<board>/<period>.jsonl, each line an account's new best score:
//
//	{"account":"3f9a...","score":4200,"achieved":"2026-11-24T09:15:02.5Z"}
//
// Save appends a line and Drop deletes a period's file; DeleteAccount rewrites a period's file without the account's lines. Load replays the files; it cuts off a last line a crash left unfinished, and rewrites a file whose lines are mostly superseded scores with one line per account. The hidden accounts and manual resets are in <dir>/_admin.yaml (AdminState), rewritten whole on every change. A rewrite goes through a temporary file and a rename. It is safe for concurrent use.
type FileStore struct {
	dir  string
	sync bool

	mu    sync.Mutex
	files map[string]*os.File
	// torn holds the paths whose last Save failed and could not be taken back, so the file may end in part of a line; the next Save cuts it off before appending.
	torn map[string]bool

	// writeLine, syncFile, closeFile and renameFile perform the file operations that tests replace to make Save or compaction fail part way.
	writeLine  func(*os.File, []byte) (int, error)
	syncFile   func(*os.File) error
	closeFile  func(*os.File) error
	renameFile func(string, string) error
}

// FileStoreOptions are a FileStore's settings.
type FileStoreOptions struct {
	// Sync flushes every Save to the disk before it returns. Without it a Save reaches the operating system, which survives the process crashing but not the machine losing power.
	Sync bool
}

// OpenFileStore returns a FileStore in dir, creating the directory when it does not exist.
func OpenFileStore(dir string, opts FileStoreOptions) (*FileStore, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("selfhost: %w", err)
	}
	return &FileStore{
		dir:        dir,
		sync:       opts.Sync,
		files:      map[string]*os.File{},
		torn:       map[string]bool{},
		writeLine:  (*os.File).Write,
		syncFile:   (*os.File).Sync,
		closeFile:  (*os.File).Close,
		renameFile: os.Rename,
	}, nil
}

// fileRecord is one line of a period file.
type fileRecord struct {
	Account  string          `json:"account"`
	Score    int64           `json:"score"`
	Subscore int64           `json:"subscore,omitempty"`
	Metadata json.RawMessage `json:"metadata,omitempty"`
	Achieved time.Time       `json:"achieved"`
}

func (f *FileStore) path(board, period string) string {
	return filepath.Join(f.dir, board, period+fileExt)
}

// Load replays every period file, boards and periods in name order.
func (f *FileStore) Load(ctx context.Context, fn func(Record) error) error {
	boards, err := os.ReadDir(f.dir)
	if err != nil {
		return fmt.Errorf("selfhost: %w", err)
	}
	for _, b := range boards {
		if !b.IsDir() || !validName(b.Name()) {
			continue
		}
		files, err := os.ReadDir(filepath.Join(f.dir, b.Name()))
		if err != nil {
			return fmt.Errorf("selfhost: %w", err)
		}
		for _, file := range files {
			period, ok := strings.CutSuffix(file.Name(), fileExt)
			if !ok || file.IsDir() || !validPeriodID(period) {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := f.loadFile(b.Name(), period, fn); err != nil {
				return err
			}
		}
	}
	return nil
}

func (f *FileStore) loadFile(board, period string, fn func(Record) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := f.path(board, period)
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("selfhost: %w", err)
	}
	if data, err = cutPartialLine(path, data); err != nil {
		return err
	}
	delete(f.torn, path)
	records, err := decodePeriod(path, board, period, data, fn)
	if err != nil {
		return err
	}
	lines := bytes.Count(data, []byte{'\n'})
	if lines >= compactMin && lines > 2*len(records) {
		return f.rewrite(path, records)
	}
	return nil
}

// decodePeriod decodes the lines of a period file, calling fn, when it is not nil, with each in order, and returns the account's latest record of each account in the order the accounts first appear.
func decodePeriod(path, board, period string, data []byte, fn func(Record) error) ([]Record, error) {
	latest := map[string]int{}
	var records []Record
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for line := 1; sc.Scan(); line++ {
		var fr fileRecord
		dec := json.NewDecoder(bytes.NewReader(sc.Bytes()))
		dec.DisallowUnknownFields()
		var extra any
		if err := dec.Decode(&fr); err != nil || dec.Decode(&extra) != io.EOF || !validAccount(fr.Account) {
			return nil, fmt.Errorf("selfhost: %s line %d: malformed record", path, line)
		}
		rec := Record{Board: board, Period: period, Account: fr.Account, Score: fr.Score, Subscore: fr.Subscore, Metadata: append(json.RawMessage(nil), fr.Metadata...), Achieved: fr.Achieved}
		if i, ok := latest[fr.Account]; ok {
			records[i] = rec
		} else {
			latest[fr.Account] = len(records)
			records = append(records, rec)
		}
		if fn != nil {
			if err := fn(rec); err != nil {
				return nil, err
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("selfhost: %s: %w", path, err)
	}
	return records, nil
}

// rewrite replaces a period file with one line per record, through a temporary file and a rename.
func (f *FileStore) rewrite(path string, records []Record) error {
	if old := f.files[path]; old != nil {
		_ = old.Close()
		delete(f.files, path)
	}
	var buf bytes.Buffer
	for _, r := range records {
		buf.Write(encodeRecord(r))
	}
	if err := f.replaceFile(path, buf.Bytes()); err != nil {
		return fmt.Errorf("selfhost: compact %s: %w", path, err)
	}
	return nil
}

// replaceFile replaces the file at path with data, through a temporary file in its directory, flushed to the disk, and a rename.
func (f *FileStore) replaceFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".compact-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	closed := false
	renamed := false
	defer func() {
		if !closed {
			_ = f.closeFile(tmp)
		}
		if !renamed {
			_ = os.Remove(name)
		}
	}()
	if n, err := f.writeLine(tmp, data); err != nil {
		return err
	} else if n != len(data) {
		return io.ErrShortWrite
	}
	if err := f.syncFile(tmp); err != nil {
		return err
	}
	closed = true
	if err := f.closeFile(tmp); err != nil {
		return err
	}
	if err := f.renameFile(name, path); err != nil {
		return err
	}
	renamed = true
	return nil
}

// cutPartialLine truncates the file at path, whose contents are data, after its last whole line, and returns the whole lines. A partial line is a score that was never acknowledged: the process stopped, or a Save failed, in the middle of writing it.
func cutPartialLine(path string, data []byte) ([]byte, error) {
	end := bytes.LastIndexByte(data, '\n') + 1
	if end == len(data) {
		return data, nil
	}
	if err := os.Truncate(path, int64(end)); err != nil {
		return nil, fmt.Errorf("selfhost: %w", err)
	}
	return data[:end], nil
}

func encodeRecord(r Record) []byte {
	line, _ := json.Marshal(fileRecord{Account: r.Account, Score: r.Score, Subscore: r.Subscore, Metadata: r.Metadata, Achieved: r.Achieved.UTC()})
	return append(line, '\n')
}

// Save appends rec to its period's file.
func (f *FileStore) Save(ctx context.Context, rec Record) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validName(rec.Board) || !validPeriodID(rec.Period) || !validAccount(rec.Account) {
		return errors.New("selfhost: invalid record")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	path := f.path(rec.Board, rec.Period)
	file := f.files[path]
	if file == nil {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return fmt.Errorf("selfhost: %w", err)
		}
		if f.torn[path] {
			data, err := os.ReadFile(path)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("selfhost: %w", err)
			}
			if err == nil {
				if _, err := cutPartialLine(path, data); err != nil {
					return err
				}
			}
			delete(f.torn, path)
		}
		var err error
		// Not O_APPEND: on Windows that opens the file without FILE_WRITE_DATA, so Truncate could never take back a failed Save; the store is the file's only writer, so each Save writes at the end it stats instead.
		if file, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0o644); err != nil {
			return fmt.Errorf("selfhost: %w", err)
		}
		f.files[path] = file
	}
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("selfhost: %w", err)
	}
	if _, err := file.Seek(info.Size(), io.SeekStart); err != nil {
		return fmt.Errorf("selfhost: %w", err)
	}
	_, err = f.writeLine(file, encodeRecord(rec))
	if err == nil && f.sync {
		err = f.syncFile(file)
	}
	if err != nil {
		// Take back whatever of the line reached the file, so a failed Save neither leaves a score the caller was told is lost nor a broken line the next Save would append after.
		if terr := file.Truncate(info.Size()); terr != nil {
			_ = file.Close()
			delete(f.files, path)
			f.torn[path] = true
			return fmt.Errorf("selfhost: %w", errors.Join(err, terr))
		}
		return fmt.Errorf("selfhost: %w", err)
	}
	return nil
}

// Drop deletes a period's file.
func (f *FileStore) Drop(ctx context.Context, board, period string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validName(board) || !validPeriodID(period) {
		return errors.New("selfhost: invalid period")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	path := f.path(board, period)
	if file := f.files[path]; file != nil {
		_ = file.Close()
		delete(f.files, path)
	}
	delete(f.torn, path)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("selfhost: %w", err)
	}
	return nil
}

// DeleteAccount rewrites the board's period file, or every period file of the board when period is empty, without the account's lines, through a temporary file and a rename; a file left with no lines is deleted.
func (f *FileStore) DeleteAccount(ctx context.Context, board, period, account string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validName(board) || period != "" && !validPeriodID(period) || !validAccount(account) {
		return errors.New("selfhost: invalid record")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	periods := []string{period}
	if period == "" {
		files, err := os.ReadDir(filepath.Join(f.dir, board))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("selfhost: %w", err)
		}
		periods = periods[:0]
		for _, file := range files {
			if p, ok := strings.CutSuffix(file.Name(), fileExt); ok && !file.IsDir() && validPeriodID(p) {
				periods = append(periods, p)
			}
		}
	}
	for _, p := range periods {
		if err := f.deleteFrom(board, p, account); err != nil {
			return err
		}
	}
	return nil
}

// deleteFrom removes the account's lines from one period file. f.mu must be held.
func (f *FileStore) deleteFrom(board, period, account string) error {
	path := f.path(board, period)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("selfhost: %w", err)
	}
	if data, err = cutPartialLine(path, data); err != nil {
		return err
	}
	delete(f.torn, path)
	records, err := decodePeriod(path, board, period, data, nil)
	if err != nil {
		return err
	}
	kept := slices.DeleteFunc(records, func(r Record) bool { return r.Account == account })
	if len(kept) == len(records) && bytes.Count(data, []byte{'\n'}) == len(records) {
		return nil
	}
	if len(kept) == 0 {
		if file := f.files[path]; file != nil {
			_ = file.Close()
			delete(f.files, path)
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("selfhost: %w", err)
		}
		return nil
	}
	return f.rewrite(path, kept)
}

// adminFile is the name of the operator state file in a FileStore's directory.
const adminFile = "_admin.yaml"

// LoadAdmin reads _admin.yaml in the store's directory; a store without one has no hidden accounts or manual resets.
func (f *FileStore) LoadAdmin(ctx context.Context) (AdminState, error) {
	if err := ctx.Err(); err != nil {
		return AdminState{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.readAdmin()
}

// readAdmin reads _admin.yaml. f.mu must be held.
func (f *FileStore) readAdmin() (AdminState, error) {
	path := filepath.Join(f.dir, adminFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return AdminState{Version: AdminStateVersion}, nil
	}
	if err != nil {
		return AdminState{}, fmt.Errorf("selfhost: %w", err)
	}
	st, err := ParseAdminState(data)
	if err != nil {
		return AdminState{}, loaderr.Locate(err, path, nil, "")
	}
	return st, nil
}

// updateAdmin reads _admin.yaml, applies change and writes the result through a temporary file and a rename.
func (f *FileStore) updateAdmin(ctx context.Context, change func(*AdminState)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	st, err := f.readAdmin()
	if err != nil {
		return err
	}
	change(&st)
	data, err := st.Marshal()
	if err != nil {
		return err
	}
	return f.replaceFile(filepath.Join(f.dir, adminFile), data)
}

// SaveHidden writes h to _admin.yaml, replacing an earlier hiding of the same board and account.
func (f *FileStore) SaveHidden(ctx context.Context, h Hidden) error {
	return f.updateAdmin(ctx, func(st *AdminState) {
		st.Hidden = slices.DeleteFunc(st.Hidden, func(o Hidden) bool { return o.Board == h.Board && o.Account == h.Account })
		st.Hidden = append(st.Hidden, h)
	})
}

// DeleteHidden removes the hiding of the account on the board from _admin.yaml.
func (f *FileStore) DeleteHidden(ctx context.Context, board, account string) error {
	return f.updateAdmin(ctx, func(st *AdminState) {
		st.Hidden = slices.DeleteFunc(st.Hidden, func(o Hidden) bool { return o.Board == board && o.Account == account })
	})
}

// SaveReset adds a manual reset to _admin.yaml.
func (f *FileStore) SaveReset(ctx context.Context, r BoardReset) error {
	return f.updateAdmin(ctx, func(st *AdminState) { st.Resets = append(st.Resets, r) })
}

// Close closes the files the store has open for appending.
func (f *FileStore) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	paths := make([]string, 0, len(f.files))
	for p := range f.files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var errs []error
	for _, p := range paths {
		if err := f.files[p].Close(); err != nil && !errors.Is(err, fs.ErrClosed) {
			errs = append(errs, err)
		}
		delete(f.files, p)
	}
	return errors.Join(errs...)
}

// validPeriodID reports whether id names a period: AllTimePeriod, a date in periodLayout, a month ("2026-11") or the time of a manual reset in resetPeriodLayout.
func validPeriodID(id string) bool {
	if id == AllTimePeriod {
		return true
	}
	if _, ok := parseResetPeriodID(id); ok {
		return true
	}
	for _, layout := range []string{periodLayout, monthLayout} {
		if t, err := time.Parse(layout, id); err == nil && t.Format(layout) == id {
			return true
		}
	}
	return false
}
