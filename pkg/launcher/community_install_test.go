//go:build !js && !wasm

package launcher

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

type tarTestEntry struct {
	name, link, body string
	typ              byte
}

func writeEntriesTarGz(t *testing.T, path string, entries []tarTestEntry) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Typeflag: e.typ, Linkname: e.link, Mode: 0o644, Size: int64(len(e.body))}
		if e.typ != tar.TypeReg {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if e.typ == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestExtractTarGzRefusesWritesThroughSymlinkChain(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on Windows")
	}
	home := t.TempDir()
	secret := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(secret, 0o755); err != nil {
		t.Fatal(err)
	}
	destDir := filepath.Join(home, "Games", "NSGo", "slug")
	archive := filepath.Join(t.TempDir(), "evil.tar.gz")
	// Each link looks contained when read as a string, but a/a/a is destDir itself on disk, so b really points at home/.ssh.
	writeEntriesTarGz(t, archive, []tarTestEntry{
		{name: "a", link: ".", typ: tar.TypeSymlink},
		{name: "a/a/a/b", link: "../../../.ssh", typ: tar.TypeSymlink},
		{name: "b/authorized_keys", body: "pwned", typ: tar.TypeReg},
	})
	if err := extractTarGzSafe(archive, destDir); err == nil {
		t.Fatalf("expected extraction to fail when an entry writes through a link that leaves the tree")
	}
	if _, err := os.Stat(filepath.Join(secret, "authorized_keys")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("archive wrote outside destDir: stat err=%v", err)
	}
}

func TestExtractTarGzKeepsContainedFrameworkSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on Windows")
	}
	destDir := filepath.Join(t.TempDir(), "out")
	archive := filepath.Join(t.TempDir(), "app.tar.gz")
	writeEntriesTarGz(t, archive, []tarTestEntry{
		{name: "X.framework/Versions/A/X", body: "bin", typ: tar.TypeReg},
		{name: "X.framework/Versions/Current", link: "A", typ: tar.TypeSymlink},
		{name: "X.framework/X", link: "Versions/Current/X", typ: tar.TypeSymlink},
		{name: "escape", link: "../../outside", typ: tar.TypeSymlink},
	})
	if err := extractTarGzSafe(archive, destDir); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(destDir, "X.framework", "X")); err != nil || string(got) != "bin" {
		t.Fatalf("framework link not usable: %q, %v", got, err)
	}
	if _, err := os.Lstat(filepath.Join(destDir, "escape")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected escaping link to be skipped, lstat err=%v", err)
	}
}

func TestExtractZipCreatesSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on Windows")
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, mode os.FileMode, body string) {
		hdr := &zip.FileHeader{Name: name, Method: zip.Store}
		hdr.SetMode(mode)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	add("Foo.app/Contents/Frameworks/X.framework/Versions/A/X", 0o755, "bin")
	add("Foo.app/Contents/Frameworks/X.framework/Versions/Current", os.ModeSymlink|0o755, "A")
	add("Foo.app/Contents/Frameworks/X.framework/X", os.ModeSymlink|0o755, "Versions/Current/X")
	add("leak", os.ModeSymlink|0o755, "../../etc")
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "foo.zip")
	if err := os.WriteFile(archive, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	destDir := filepath.Join(t.TempDir(), "out")
	if err := extractZipSafe(archive, destDir); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(destDir, "Foo.app/Contents/Frameworks/X.framework/Versions/Current")
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected Versions/Current to be a symlink, got %v, %v", fi, err)
	}
	if got, err := os.ReadFile(filepath.Join(destDir, "Foo.app/Contents/Frameworks/X.framework/X")); err != nil || string(got) != "bin" {
		t.Fatalf("framework binary link not usable: %q, %v", got, err)
	}
	if _, err := os.Lstat(filepath.Join(destDir, "leak")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected escaping zip link to be skipped, lstat err=%v", err)
	}
}

func TestCommunitySlugValidation(t *testing.T) {
	for _, slug := range []string{"ember-vigil", "nsgo-ui", "a1", "x.y_z"} {
		if !validCommunitySlug(slug) {
			t.Errorf("validCommunitySlug(%q) = false, want true", slug)
		}
	}
	for _, slug := range []string{"", ".", "..", "../x", "a/b", `a\b`, "-x", ".hidden", "Upper", "a b"} {
		if validCommunitySlug(slug) {
			t.Errorf("validCommunitySlug(%q) = true, want false", slug)
		}
		raw := []byte(`{"slug": ` + strconv.Quote(slug) + `, "name": "X"}`)
		if _, err := parseAwesomeAppJSON(raw, nil, ""); err == nil {
			t.Errorf("parseAwesomeAppJSON accepted slug %q", slug)
		}
	}

	// A hostile slug must never reach the filesystem: nothing next to or above gamesDir is removed.
	parent := t.TempDir()
	gamesDir := filepath.Join(parent, "NSGo")
	sibling := filepath.Join(parent, "keep.txt")
	if err := os.MkdirAll(gamesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sibling, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"..", ".", "../x"} {
		artifact := filepath.Join(gamesDir, "pkg.zip")
		if err := os.WriteFile(artifact, []byte("zip"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := installDownloadedPCArtifact(artifact, gamesDir, slug, runtime.GOOS); err == nil {
			t.Fatalf("installDownloadedPCArtifact accepted slug %q", slug)
		}
		if err := writeInstalledLibraryManifest(gamesDir, installedLibraryManifest{Slug: slug, Path: "x"}); err == nil {
			t.Fatalf("writeInstalledLibraryManifest accepted slug %q", slug)
		}
	}
	if _, err := os.Stat(sibling); err != nil {
		t.Fatalf("file beside gamesDir was removed: %v", err)
	}

	cache := filepath.Join(t.TempDir(), "cache.json")
	if err := os.WriteFile(cache, []byte(`{"source":"t","projects":[{"Slug":"..","Name":"Bad"},{"Slug":"good","Name":"Good"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := readCommunityCache(cache)
	if err != nil || len(cat.Projects) != 1 || cat.Projects[0].Slug != "good" {
		t.Fatalf("readCommunityCache kept an invalid slug: %+v, %v", cat.Projects, err)
	}
}

func TestInstallRefusesWindowsInstallers(t *testing.T) {
	gamesDir := t.TempDir()
	for _, name := range []string{"App-x64.msi", "App-setup.exe", "App-Installer-x64.exe"} {
		artifact := filepath.Join(gamesDir, name)
		if err := os.WriteFile(artifact, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := installDownloadedPCArtifact(artifact, gamesDir, "app", "windows"); err == nil {
			t.Fatalf("installer %s was installed as a runnable game", name)
		}
	}
	if !isInstallerReleaseAsset("App-x64.MSI") || isInstallerReleaseAsset("app-windows-x64.exe") || isInstallerReleaseAsset("setup-guide.zip") {
		t.Fatalf("isInstallerReleaseAsset misclassified an asset")
	}
}

func TestCommunityDownloadRejectsTruncatedAndCorruptAssets(t *testing.T) {
	body := []byte("release-body-bytes")
	sum := sha256.Sum256(body)
	mux := http.NewServeMux()
	// Chunked response without Content-Length, so only the release's asset size can reveal a short body.
	mux.HandleFunc("/chunked", func(w http.ResponseWriter, r *http.Request) {
		w.(http.Flusher).Flush()
		_, _ = w.Write(body)
	})
	mux.HandleFunc("/good.sha256", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(hex.EncodeToString(sum[:]) + "  game\n"))
	})
	mux.HandleFunc("/bad.sha256", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("0", 64) + "\n"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	project := CommunityProject{Slug: "game", Name: "Game"}
	download := func(asset CommunityReleaseAsset) (CommunityInstallResult, error) {
		gamesDir := t.TempDir()
		res, err := downloadCommunityProjectDesktop(project, CommunityRelease{Tag: "v1", HostAsset: &asset}, gamesDir, LanguageEN, nil, nil)
		if err != nil {
			if entries, _ := os.ReadDir(filepath.Join(gamesDir, ".downloads")); len(entries) != 0 {
				t.Fatalf("failed download left files behind: %v", entries)
			}
		}
		return res, err
	}

	if _, err := download(CommunityReleaseAsset{Name: "game", Size: int64(len(body)) + 10, DownloadURL: srv.URL + "/chunked"}); err == nil || !strings.Contains(err.Error(), "incomplete download") {
		t.Fatalf("expected a short body to be rejected, got %v", err)
	}
	if _, err := download(CommunityReleaseAsset{Name: "game", Size: int64(len(body)), DownloadURL: srv.URL + "/chunked", SHA256URL: srv.URL + "/bad.sha256"}); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected a checksum mismatch to be rejected, got %v", err)
	}
	res, err := download(CommunityReleaseAsset{Name: "game", Size: int64(len(body)), DownloadURL: srv.URL + "/chunked", SHA256URL: srv.URL + "/good.sha256"})
	if err != nil {
		t.Fatalf("verified download failed: %v", err)
	}
	if res.Size != int64(len(body)) {
		t.Fatalf("unexpected size %d", res.Size)
	}
}
