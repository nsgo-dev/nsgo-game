package library

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

// TrustStateFile is where a project keeps its TrustState, relative to the project directory. It sits under .game, which projects do not commit, as the file only remembers what this checkout saw.
const TrustStateFile = ".game/library-trust.yaml"

// TrustStateVersion is the version of the trust state file this package reads and writes.
const TrustStateVersion = 1

// TrustState remembers, for a project, the newest revocation list it saw of each publisher root, so that an index serving an older list, or none, cannot undo a revocation (ErrStaleRevocations). Library.Verify updates it; VerifyInProject reads and writes it in TrustStateFile.
type TrustState struct {
	// Version is the schema version; it must equal TrustStateVersion (1).
	Version int `yaml:"version"`
	// Revocations are the newest list seen of each root, sorted by root.
	Revocations []SeenRevocations `yaml:"revocations,omitempty"`
}

// SeenRevocations is the newest revocation list a project saw of one publisher root.
type SeenRevocations struct {
	// Root is the root's key ID (KeyID); a root is tracked by its key, not its publisher ID, which another index may give someone else.
	Root string `yaml:"root"`
	// Publisher is the ID the index gave the root's publisher when the list was seen, for people reading the file.
	Publisher string `yaml:"publisher"`
	// Sequence is the sequence number of the newest list seen.
	Sequence uint64 `yaml:"sequence"`
}

// NewTrustState returns an empty state.
func NewTrustState() *TrustState { return &TrustState{Version: TrustStateVersion} }

// observe checks list, publisher's verified revocation list or nil, against what s saw of root, and records it when it is newer.
func (s *TrustState) observe(publisher string, root ed25519.PublicKey, list *RevocationList) error {
	id := KeyID(root)
	i := slices.IndexFunc(s.Revocations, func(r SeenRevocations) bool { return r.Root == id })
	var seen uint64
	if i >= 0 {
		seen = s.Revocations[i].Sequence
	}
	switch {
	case list == nil && seen > 0:
		return fmt.Errorf("%w: publisher %s (root %s) has no revocation list, where list %d was seen", ErrStaleRevocations, publisher, id, seen)
	case list == nil:
		return nil
	case list.Sequence < seen:
		return fmt.Errorf("%w: publisher %s (root %s) serves list %d, where list %d was seen", ErrStaleRevocations, publisher, id, list.Sequence, seen)
	case list.Sequence == seen:
		return nil
	}
	if i >= 0 {
		s.Revocations[i].Sequence, s.Revocations[i].Publisher = list.Sequence, publisher
		return nil
	}
	s.Revocations = append(s.Revocations, SeenRevocations{Root: id, Publisher: publisher, Sequence: list.Sequence})
	slices.SortFunc(s.Revocations, func(a, b SeenRevocations) int { return strings.Compare(a.Root, b.Root) })
	return nil
}

// ParseTrustState decodes a trust state file and validates it. Unknown fields and trailing YAML documents are refused.
func ParseTrustState(data []byte) (*TrustState, error) {
	var s TrustState
	if err := decodeStrict(data, &s); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("library: trust state: %w", err), "", data, "delete "+TrustStateFile+" to start over; it only remembers revocation lists")
	}
	if err := validateTrustState(&s); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	return &s, nil
}

// EncodeTrustState validates s and serializes it as deterministic 2-space YAML that ParseTrustState reads back unchanged.
func EncodeTrustState(s *TrustState) ([]byte, error) {
	if err := validateTrustState(s); err != nil {
		return nil, err
	}
	data, err := encode("# Written by game library: the newest revocation list seen of each publisher root.", s)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func validateTrustState(s *TrustState) error {
	if s == nil {
		return loaderr.Errorf("", "pass a non-nil *library.TrustState", "library: nil trust state")
	}
	if s.Version != TrustStateVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of %s", TrustStateVersion, TrustStateFile), "library: trust state: unsupported version %d (want %d)", s.Version, TrustStateVersion)
	}
	for i, r := range s.Revocations {
		rPath := fmt.Sprintf("revocations[%d]", i)
		if !isKeyID(r.Root) {
			return loaderr.Errorf(rPath+".root", "set root to a key ID of 16 lower-case hexadecimal digits", "library: trust state: root %q is not a key ID", r.Root)
		}
		if i > 0 && s.Revocations[i-1].Root >= r.Root {
			return loaderr.Errorf(rPath+".root", "list each root once, sorted", "library: trust state: roots must be unique and sorted")
		}
		if err := validatePublisherID(r.Publisher); err != nil {
			return loaderr.Errorf(rPath+".publisher", "set publisher to the publisher's ID", "library: trust state: %w", err)
		}
		if r.Sequence == 0 {
			return loaderr.Errorf(rPath+".sequence", "set sequence to 1 or more", "library: trust state: root %s: revocation lists count from 1", r.Root)
		}
	}
	return nil
}

// ReadTrustState reads the trust state of the project in projectDir, or returns an empty one when the project has none.
func ReadTrustState(projectDir string) (*TrustState, error) {
	name := filepath.Join(projectDir, filepath.FromSlash(TrustStateFile))
	data, err := os.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return NewTrustState(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("library: %w", err)
	}
	s, err := ParseTrustState(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return s, nil
}

// WriteTrustState writes s as the trust state of the project in projectDir.
func WriteTrustState(projectDir string, s *TrustState) error {
	data, err := EncodeTrustState(s)
	if err != nil {
		return err
	}
	name := filepath.Join(projectDir, filepath.FromSlash(TrustStateFile))
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return fmt.Errorf("library: %w", err)
	}
	if err := os.WriteFile(name, data, 0o644); err != nil {
		return fmt.Errorf("library: %w", err)
	}
	return nil
}

// VerifyInProject verifies the entry called name for the project in projectDir, whose game.yaml is f: it refuses an unsigned entry when f.RequireSigned is set, and keeps the project's TrustState in TrustStateFile, writing it back when Verify saw a newer revocation list. f may be nil for a directory without a project, which requires nothing and remembers nothing.
func (l *Library) VerifyInProject(projectDir string, f *project.File, name string) (Verification, error) {
	if f == nil {
		return l.Verify(name, nil, false)
	}
	state, err := ReadTrustState(projectDir)
	if err != nil {
		return Verification{}, err
	}
	before, err := EncodeTrustState(state)
	if err != nil {
		return Verification{}, err
	}
	v, verr := l.Verify(name, state, f.RequireSigned)
	after, err := EncodeTrustState(state)
	if err != nil {
		return v, err
	}
	if !bytes.Equal(before, after) {
		if err := WriteTrustState(projectDir, state); err != nil {
			return v, err
		}
	}
	return v, verr
}
