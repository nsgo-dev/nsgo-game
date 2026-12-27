package remotefile

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// An error in a manifest or a cache index names the file, the line and the field, and says how to fix it.
func TestLoadErrorsPointAtTheField(t *testing.T) {
	sum := strings.Repeat("0", 64)
	manifest := func(data []byte) error { _, err := ParseManifest(data); return err }
	index := func(data []byte) error { _, err := parseCacheIndex(data); return err }
	for _, tc := range []struct {
		name, file string
		parse      func([]byte) error
		data       string
		field      string
	}{
		{"manifest version", "remote.yaml", manifest, "version: 99\n", "version"},
		{"manifest base", "remote.yaml", manifest, "version: 1\nbase: ftp://cdn.example.com/\n", "base"},
		{"manifest size", "remote.yaml", manifest, "version: 1\nfiles:\n  - uri: asset:a.bin\n    path: a.bin\n    size: -1\n    sha256: \"" + sum + "\"\n", "files[0].size"},
		{"manifest digest", "remote.yaml", manifest, "version: 1\nfiles:\n  - uri: asset:a.bin\n    path: a.bin\n    size: 1\n    sha256: abc\n", "files[0].sha256"},
		{"index version", "index.yaml", index, "version: 99\n", "version"},
		{"index digest", "index.yaml", index, "version: 1\nentries:\n  - sha256: abc\n    size: 1\n    accessed: 1\n", "entries[0].sha256"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loaderrtest.ExpectField(t, loaderr.WithFile(tc.parse([]byte(tc.data)), tc.file), tc.file, []byte(tc.data), tc.field)
		})
	}

	loaderrtest.Expect(t, loaderr.WithFile(manifest([]byte("version: 1\nserail: 2\n")), "remote.yaml"), "remote.yaml", 2)
}
