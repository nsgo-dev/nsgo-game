//go:build !js

package remote_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/assets/remote"
)

func TestDLCMountServesVerifiedBytesAfterCacheFileIsReplaced(t *testing.T) {
	packBytes := buildTestZip(t, map[string][]byte{"story.txt": []byte("verified story")})
	shaHex := sha256Hex(packBytes)
	srv := httptest.NewServer(serveRangeBytes(packBytes, nil))
	defer srv.Close()

	cacheDir := t.TempDir()
	dlc := remote.NewDLCManager(remote.DLCOptions{AllowUnsigned: true, Cache: remote.NewDirPackCache(cacheDir), HTTPClient: srv.Client()})
	spec := remote.PackSpec{ID: "pack", URL: srv.URL + "/pack.zip", Size: int64(len(packBytes)), SHA256: shaHex}
	packFS, err := dlc.Fetch(context.Background(), spec, nil)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}

	// Swap the committed cache file for an unverified archive of the same size.
	evil := buildTestZip(t, map[string][]byte{"story.txt": []byte("evil  story!!!")})
	matches, _ := filepath.Glob(filepath.Join(cacheDir, "*.pack"))
	if len(matches) != 1 {
		t.Fatalf("cache files = %v, want one .pack", matches)
	}
	tmp := matches[0] + ".swap"
	if err := os.WriteFile(tmp, evil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, matches[0]); err != nil {
		// os.Rename on Windows is MoveFileEx without POSIX rename semantics, which can refuse ("Access is denied") to replace a file another handle has open; deleting the open cache file and moving the evil archive under its name is the same swap done in two steps.
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
		if err := os.Remove(matches[0]); err != nil {
			t.Fatalf("remove the mounted cache file: %v", err)
		}
		if err := os.Rename(tmp, matches[0]); err != nil {
			t.Fatal(err)
		}
	}

	got, err := fs.ReadFile(packFS, "story.txt")
	if err != nil || string(got) != "verified story" {
		t.Fatalf("mounted pack read %q, %v after the cache file was replaced; want the verified bytes", got, err)
	}
}

func TestDLCPackLimitsAreConfigurable(t *testing.T) {
	packBytes := buildTestZip(t, map[string][]byte{"a.txt": []byte("a"), "b.txt": []byte("b")})
	shaHex := sha256Hex(packBytes)
	srv := httptest.NewServer(serveRangeBytes(packBytes, nil))
	defer srv.Close()
	spec := remote.PackSpec{ID: "pack", URL: srv.URL + "/pack.zip", Size: int64(len(packBytes)), SHA256: shaHex}

	strict := remote.NewDLCManager(remote.DLCOptions{AllowUnsigned: true, HTTPClient: srv.Client(), Limits: remote.PackLimits{MaxEntries: 1}})
	if _, err := strict.Fetch(context.Background(), spec, nil); !errors.Is(err, remote.ErrCorruptPack) {
		t.Fatalf("Fetch with MaxEntries 1 = %v, want ErrCorruptPack", err)
	}
	if def := remote.DefaultPackLimits(); def.MaxEntries <= 1 || def.MaxFileBytes == 0 || def.MaxTotalBytes == 0 {
		t.Fatalf("DefaultPackLimits = %+v", def)
	}
	loose := remote.NewDLCManager(remote.DLCOptions{AllowUnsigned: true, HTTPClient: srv.Client()})
	if _, err := loose.Fetch(context.Background(), spec, nil); err != nil {
		t.Fatalf("Fetch with default limits: %v", err)
	}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestDLCWithoutPublicKeyFailsClosed(t *testing.T) {
	packBytes := buildTestZip(t, map[string][]byte{"a.txt": []byte("a")})
	srv := httptest.NewServer(serveRangeBytes(packBytes, nil))
	defer srv.Close()
	spec := remote.PackSpec{ID: "pack", URL: srv.URL + "/pack.zip", Size: int64(len(packBytes)), SHA256: sha256Hex(packBytes)}

	strict := remote.NewDLCManager(remote.DLCOptions{HTTPClient: srv.Client()})
	if _, err := strict.Fetch(context.Background(), spec, nil); !errors.Is(err, remote.ErrInvalidSignature) {
		t.Fatalf("Fetch without a key or AllowUnsigned = %v, want ErrInvalidSignature", err)
	}
	dev := remote.NewDLCManager(remote.DLCOptions{HTTPClient: srv.Client(), AllowUnsigned: true})
	if _, err := dev.Fetch(context.Background(), spec, nil); err != nil {
		t.Fatalf("Fetch with AllowUnsigned: %v", err)
	}
}
