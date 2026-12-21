// Package lfs is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package lfs recognizes Git LFS pointer files: the small text file that a checkout without fetched LFS content holds in place of the media or source art Git LFS tracks. The runtime loaders a release build links (pkg/gltf and pkg/scenemodel) report unfetched content in these terms, and pkg/tooling/refs records a pointer's oid as the content's hash, so the package sits flat under pkg/ rather than in the dev-time tooling group.
package lfs

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// PointerPrefixSize is how many leading bytes a loader reads to recognize a Git LFS pointer without loading the whole file: a strict pointer is the version line and the oid and size lines, far fewer than this.
const PointerPrefixSize = 1024

// Pointer is the object ID and byte size recorded by a Git LFS pointer.
type Pointer struct {
	// OID is the lowercase SHA-256 object ID.
	OID string
	// Size is the object's non-negative byte length.
	Size int64
}

// ParsePointer parses a strict Git LFS pointer file: the version line, then the oid and size lines in that order, as the Git LFS specification sorts the keys. It returns false for ordinary files and malformed pointers. A strict pointer has three short lines, so anything longer than PointerPrefixSize is refused without converting the content to a string.
func ParsePointer(data []byte) (Pointer, bool) {
	if len(data) > PointerPrefixSize {
		return Pointer{}, false
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) < 3 || lines[0] != "version https://git-lfs.github.com/spec/v1" {
		return Pointer{}, false
	}
	var p Pointer
	var haveOID, haveSize bool
	for _, line := range lines[1:] {
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return Pointer{}, false
		}
		switch fields[0] {
		case "oid":
			if haveOID || haveSize || !strings.HasPrefix(fields[1], "sha256:") {
				return Pointer{}, false
			}
			p.OID = strings.TrimPrefix(fields[1], "sha256:")
			haveOID = true
		case "size":
			if haveSize || fields[1] == "" {
				return Pointer{}, false
			}
			n, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil || n < 0 {
				return Pointer{}, false
			}
			p.Size = n
			haveSize = true
		default:
			return Pointer{}, false
		}
	}
	if !haveOID || !haveSize || len(p.OID) != sha256.Size*2 {
		return Pointer{}, false
	}
	if _, err := hex.DecodeString(p.OID); err != nil || p.OID != strings.ToLower(p.OID) {
		return Pointer{}, false
	}
	return p, true
}

// ContentSHA256 returns the lowercase SHA-256 digest of data.
func ContentSHA256(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// fetchFix is what ContentError tells a reader to do to fetch the content a pointer names.
const fetchFix = `run "git lfs pull" to fetch the content`

// ContentError returns the error a loader or check reports for data that is a Git LFS pointer whose content was not fetched, and nil when data is not a pointer. The pointer's oid is the SHA-256 of the content, so the caller can name the file and keep the content's identity, but cannot use the bytes. The error's File is empty: a decoder handed bytes uses it, and the caller that read them names the file with loaderr.WithFile, or calls ContentErrorFile instead.
func ContentError(data []byte) error {
	return ContentErrorFile("", data)
}

// ContentErrorFile is ContentError for the file at path: the *loaderr.Error it returns has File set to path, so a caller that only forwards it still says which file needs fetching. data may be the whole file or only its first PointerPrefixSize bytes.
func ContentErrorFile(path string, data []byte) error {
	p, ok := ParsePointer(data)
	if !ok {
		return nil
	}
	e := loaderr.Errorf("", fetchFix, "Git LFS pointer, content not fetched (sha256:%s, size %d)", p.OID, p.Size)
	e.File = path
	return e
}
