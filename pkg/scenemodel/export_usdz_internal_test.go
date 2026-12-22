package scenemodel

import (
	"archive/zip"
	"bytes"
	"io"
	"math"
	"strings"
	"testing"
)

func TestWriteUSDZAlignedZipBoundaryRemainders(t *testing.T) {
	// Entry 0 local header size is 30 + len(name) bytes before extra field.
	// Choose name lengths so (30 + len(name)) % 64 hits 60, 61, 62, 63, 0, 1, 59!
	for _, targetRem := range []int{0, 1, 59, 60, 61, 62, 63} {
		nameLen := (targetRem - 30 + 64) % 64
		if nameLen == 0 {
			nameLen = 64
		}
		name := strings.Repeat("a", nameLen-5) + ".usda"
		entries := []usdzZipEntry{
			{name: name, data: []byte("#usda 1.0\n")},
			{name: "textures/b.bin", data: []byte{1, 2, 3, 4, 5}},
		}
		var buf bytes.Buffer
		if err := writeUSDZAlignedZip(&buf, entries); err != nil {
			t.Fatalf("rem=%d: writeUSDZAlignedZip: %v", targetRem, err)
		}
		raw := buf.Bytes()
		zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatalf("rem=%d: zip.NewReader: %v", targetRem, err)
		}
		if len(zr.File) != len(entries) {
			t.Fatalf("rem=%d: entries=%d want %d", targetRem, len(zr.File), len(entries))
		}
		for i, f := range zr.File {
			off, err := f.DataOffset()
			if err != nil {
				t.Fatalf("rem=%d entry %d DataOffset: %v", targetRem, i, err)
			}
			if off%64 != 0 {
				t.Fatalf("rem=%d entry %d (%s) DataOffset=%d not 64-byte aligned", targetRem, i, f.Name, off)
			}
			rc, err := f.Open()
			if err != nil {
				t.Fatalf("rem=%d entry %d Open: %v", targetRem, i, err)
			}
			got, err := io.ReadAll(rc)
			_ = rc.Close()
			if err != nil {
				t.Fatalf("rem=%d entry %d ReadAll: %v", targetRem, i, err)
			}
			if !bytes.Equal(got, entries[i].data) {
				t.Fatalf("rem=%d entry %d payload mismatch", targetRem, i)
			}
		}
	}

	// Reject >= math.MaxUint16 entries (0xFFFF is ZIP64 sentinel).
	tooMany := make([]usdzZipEntry, math.MaxUint16)
	if err := writeUSDZAlignedZip(io.Discard, tooMany); err == nil {
		t.Fatalf("expected error for len(entries) == math.MaxUint16")
	}
}
