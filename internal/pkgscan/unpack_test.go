package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/repocheck"
)

// The fixtures below assemble credential-shaped values and home directories from pieces, so this file does not itself contain a value the repository scan would refuse.
func fakeAWSKey() string { return "AKIA" + "IOSFODNN7" + "EXAMPLE" }

func fakeGitHubToken() string { return "ghp_" + strings.Repeat("A2c", 13) + "x" }

func personalHome() string { return "/" + "home/" + "alice/" }

type tarEntry struct {
	name     string
	typeflag byte
	linkname string
	mode     int64
	body     string
}

// tarBytes assembles a tar archive in format (tar.FormatUnknown lets archive/tar choose) with the given entries.
func tarBytes(t *testing.T, format tar.Format, entries ...tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		typeflag := e.typeflag
		if typeflag == 0 {
			typeflag = tar.TypeReg
		}
		mode := e.mode
		if mode == 0 {
			mode = 0o644
		}
		hdr := &tar.Header{Format: format, Name: e.name, Typeflag: typeflag, Linkname: e.linkname, Mode: mode, Uname: "root", Gname: "root"}
		if typeflag == tar.TypeReg {
			hdr.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if hdr.Size > 0 {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gz.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type zipEntry struct {
	name string
	mode os.FileMode
	body string
}

func zipBytes(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			hdr.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type arMember struct {
	name string
	body []byte
}

// arBytes lays out an ar archive the way nsgo build's debPackage does (cmd/nsgo/linuxpkg.go in nsgo v0.4.0): the names without a trailing slash, padded with spaces, and odd-sized members padded with a newline.
func arBytes(members ...arMember) []byte {
	var ar bytes.Buffer
	ar.WriteString("!<arch>\n")
	for _, m := range members {
		fmt.Fprintf(&ar, "%-16s%-12d%-6d%-6d%-8s%-10d`\n", m.name, 1700000000, 0, 0, "100644", len(m.body))
		ar.Write(m.body)
		if len(m.body)%2 == 1 {
			ar.WriteByte('\n')
		}
	}
	return ar.Bytes()
}

func writeFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// editorBinary stands in for the editor executable: binary (it holds NUL bytes), with text between them.
func editorBinary(extra string) string {
	return "\x7fELF\x00\x00runtime.main\x00" + extra + "\x00\x01\x02"
}

// linuxPayload is the file list nsgo build's linuxPackageFiles writes for an app: its directory under /opt, the executable, and the usr/bin link to it with an absolute target.
func linuxPayload(prefix, binary string) []tarEntry {
	return []tarEntry{
		{name: prefix + "opt/", typeflag: tar.TypeDir, mode: 0o755},
		{name: prefix + "opt/nsgo-game-editor/", typeflag: tar.TypeDir, mode: 0o755},
		{name: prefix + "opt/nsgo-game-editor/nsgo-game-editor", mode: 0o755, body: binary},
		{name: prefix + "usr/", typeflag: tar.TypeDir, mode: 0o755},
		{name: prefix + "usr/bin/", typeflag: tar.TypeDir, mode: 0o755},
		{name: prefix + "usr/bin/nsgo-game-editor", typeflag: tar.TypeSymlink, linkname: "/opt/nsgo-game-editor/nsgo-game-editor", mode: 0o777},
		{name: prefix + "usr/share/applications/dev.nsgo.editor.desktop", body: "[Desktop Entry]\nExec=/opt/nsgo-game-editor/nsgo-game-editor\n"},
	}
}

// realDeb builds a .deb laid out as nsgo build writes it: GNU tar headers, every name after ./, gzip at the best compression, a control member with a postinst script, and the payload of linuxPayload.
func realDeb(t *testing.T, postinst, binary string) []byte {
	control := gzipBytes(t, tarBytes(t, tar.FormatGNU,
		tarEntry{name: "./control", body: "Package: nsgo-game-editor\nVersion: 0.1.0\n"},
		tarEntry{name: "./md5sums", body: "0123  opt/nsgo-game-editor/nsgo-game-editor\n"},
		tarEntry{name: "./postinst", mode: 0o755, body: postinst},
	))
	data := gzipBytes(t, tarBytes(t, tar.FormatGNU, linuxPayload("./", binary)...))
	return arBytes(arMember{"debian-binary", []byte("2.0\n")}, arMember{"control.tar.gz", control}, arMember{"data.tar.gz", data})
}

// realArch builds the Arch package nsgo build writes: a gzip-compressed GNU tar with .PKGINFO first, the payload without a ./ prefix, and .MTREE last.
func realArch(t *testing.T, binary string) []byte {
	entries := append([]tarEntry{{name: ".PKGINFO", body: "pkgname = nsgo-game-editor\n"}}, linuxPayload("", binary)...)
	entries = append(entries, tarEntry{name: ".MTREE", body: string(gzipBytes(t, []byte("#mtree\n")))})
	return gzipBytes(t, tarBytes(t, tar.FormatGNU, entries...))
}

// unpackFindings unpacks path and returns the findings in its files and links.
func unpackFindings(t *testing.T, path string) []repocheck.Finding {
	t.Helper()
	pkg, err := Unpack(path)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(pkg.Dir)
	findings, _, err := scanDir(pkg.Dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range pkg.Links {
		findings = append(findings, repocheck.ScanLinkTarget(l.Name, l.Target)...)
	}
	return findings
}

// wantRefused asserts that unpacking path fails with a plain error, not ErrUnscannable, and that the error mentions want.
func wantRefused(t *testing.T, path, want string) {
	t.Helper()
	pkg, err := Unpack(path)
	if err == nil {
		os.RemoveAll(pkg.Dir)
		t.Fatalf("%s: unpacked, want a refusal mentioning %q", filepath.Base(path), want)
	}
	if errors.Is(err, ErrUnscannable) || !strings.Contains(err.Error(), want) {
		t.Fatalf("%s: %v, want a plain refusal mentioning %q", filepath.Base(path), err, want)
	}
}

// lowerLimits sets the unpack limits for one test.
func lowerLimits(t *testing.T, entrySize, totalSize int64, entries int) {
	saved := limits
	t.Cleanup(func() { limits = saved })
	limits.entrySize, limits.totalSize, limits.entries = entrySize, totalSize, entries
}

func TestRealLinuxPackagesPass(t *testing.T) {
	dir := t.TempDir()
	deb := writeFile(t, dir, "nsgo-game-editor-0.1.0-linux-x64.deb", realDeb(t, "#!/bin/sh\nupdate-desktop-database -q || true\n", editorBinary("")))
	arch := writeFile(t, dir, "nsgo-game-editor-0.1.0-linux-x64.pkg.tar.gz", realArch(t, editorBinary("")))
	zsync := writeFile(t, dir, "nsgo-game-editor-0.1.0-linux-x64.AppImage.zsync", []byte(zsyncHeader("nsgo-game-editor-0.1.0-linux-x64.AppImage")+zsyncBlocks()))
	for _, path := range []string{deb, arch, zsync} {
		if err := scanPath(path); err != nil {
			t.Errorf("%s: %v", filepath.Base(path), err)
		}
	}
	pkg, err := Unpack(deb)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(pkg.Dir)
	wantLink := Link{Name: "data.tar.gz/usr/bin/nsgo-game-editor", Target: "/opt/nsgo-game-editor/nsgo-game-editor"}
	if !slices.Equal(pkg.Links, []Link{wantLink}) {
		t.Errorf("links %v, want %v", pkg.Links, []Link{wantLink})
	}
	if _, err := os.Lstat(filepath.Join(pkg.Dir, "data.tar.gz", "usr", "bin", "nsgo-game-editor")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the usr/bin link was created on disk: %v", err)
	}
	for _, name := range []string{"control.tar.gz/postinst", "data.tar.gz/opt/nsgo-game-editor/nsgo-game-editor"} {
		if _, err := os.Stat(filepath.Join(pkg.Dir, filepath.FromSlash(name))); err != nil {
			t.Errorf("%s was not unpacked: %v", name, err)
		}
	}
}

func TestRealLinuxPackagesFindings(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]struct {
		data []byte
		rule string
	}{
		"in-postinst.deb":      {realDeb(t, "#!/bin/sh\ncd "+personalHome()+"src\n", editorBinary("")), "personal path"},
		"in-binary.deb":        {realDeb(t, "#!/bin/sh\n", editorBinary("key="+fakeAWSKey())), "AWS access key"},
		"in-binary.pkg.tar.gz": {realArch(t, editorBinary(fakeGitHubToken())), "GitHub token"},
	}
	for name, c := range cases {
		findings := unpackFindings(t, writeFile(t, dir, name, c.data))
		if len(findings) != 1 || findings[0].Rule != c.rule {
			t.Errorf("%s: findings %v, want one %s", name, findings, c.rule)
		}
	}
}

func TestBinaryFindingsSkipPersonalPaths(t *testing.T) {
	// A compiled binary can carry build paths, so only the secret rules run over binaries.
	path := writeFile(t, t.TempDir(), "x.tar", tarBytes(t, tar.FormatUnknown, tarEntry{name: "bin/editor", body: editorBinary(personalHome() + "go/src")}))
	if findings := unpackFindings(t, path); len(findings) != 0 {
		t.Errorf("findings %v, want none for a home path inside a binary", findings)
	}
}

func TestLinkTargetsAreScanned(t *testing.T) {
	dir := t.TempDir()
	symlink := writeFile(t, dir, "sym.tar.gz", gzipBytes(t, tarBytes(t, tar.FormatGNU,
		tarEntry{name: "./usr/bin/editor", typeflag: tar.TypeSymlink, linkname: personalHome() + "build/editor"})))
	hardlink := writeFile(t, dir, "hard.tar", tarBytes(t, tar.FormatUnknown,
		tarEntry{name: "a/editor", body: "x"},
		tarEntry{name: "b/editor", typeflag: tar.TypeLink, linkname: "a/editor"}))
	findings := unpackFindings(t, symlink)
	if len(findings) != 1 || findings[0].Rule != "personal path in link target" || findings[0].Path != "usr/bin/editor" {
		t.Errorf("symlink: findings %v, want the personal path in its target", findings)
	}
	pkg, err := Unpack(hardlink)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(pkg.Dir)
	if !slices.Equal(pkg.Links, []Link{{Name: "b/editor", Target: "a/editor"}}) {
		t.Errorf("hard link: links %v", pkg.Links)
	}
	if _, err := os.Lstat(filepath.Join(pkg.Dir, "b", "editor")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the hard link was created on disk: %v", err)
	}
}

func TestTarFormats(t *testing.T) {
	dir := t.TempDir()
	secret := tarEntry{name: "assets/keys.txt", body: "aws = " + fakeAWSKey() + "\n"}
	clean := tarEntry{name: "docs/readme.md", body: "# Editor\n"}
	for _, name := range []string{"pkg.tar", "pkg.tgz", "pkg.tar.gz"} {
		wrap := func(b []byte) []byte { return b }
		if name != "pkg.tar" {
			wrap = func(b []byte) []byte { return gzipBytes(t, b) }
		}
		if f := unpackFindings(t, writeFile(t, dir, "clean-"+name, wrap(tarBytes(t, tar.FormatUnknown, clean)))); len(f) != 0 {
			t.Errorf("clean %s: findings %v", name, f)
		}
		f := unpackFindings(t, writeFile(t, dir, "secret-"+name, wrap(tarBytes(t, tar.FormatUnknown, clean, secret))))
		if len(f) != 1 || f[0].Path != "assets/keys.txt" || f[0].Line != 1 {
			t.Errorf("secret %s: findings %v, want the key at assets/keys.txt:1", name, f)
		}
	}
}

func TestRefusesUnsafeTarEntries(t *testing.T) {
	dir := t.TempDir()
	for name, c := range map[string]struct {
		entry tarEntry
		want  string
	}{
		"traversal.tar": {tarEntry{name: "../evil.txt", body: "x"}, ".. segment"},
		"absolute.tar":  {tarEntry{name: "/etc/passwd", body: "x"}, "absolute path"},
		"control.tar":   {tarEntry{name: "bad\x01name", body: "x"}, "control character"},
		"fifo.tar":      {tarEntry{name: "pipe", typeflag: tar.TypeFifo}, "special file type"},
		"device.tar":    {tarEntry{name: "dev/sda", typeflag: tar.TypeBlock}, "special file type"},
	} {
		wantRefused(t, writeFile(t, dir, name, tarBytes(t, tar.FormatGNU, c.entry)), c.want)
	}
}

func TestRefusesUnsafeZipEntries(t *testing.T) {
	dir := t.TempDir()
	for name, c := range map[string]struct {
		entry zipEntry
		want  string
	}{
		"traversal.zip": {zipEntry{name: "a/../../evil.txt", body: "x"}, ".. segment"},
		"absolute.zip":  {zipEntry{name: "/etc/passwd", body: "x"}, "absolute path"},
		"control.zip":   {zipEntry{name: "bad\x01name", body: "x"}, "control character"},
		"backslash.zip": {zipEntry{name: `..\evil.txt`, body: "x"}, "backslash"},
	} {
		wantRefused(t, writeFile(t, dir, name, zipBytes(t, c.entry)), c.want)
	}
}

func TestZipSymlinksAreRecordedNotCreated(t *testing.T) {
	path := writeFile(t, t.TempDir(), "editor.zip", zipBytes(t,
		zipEntry{name: "app/editor", body: "x"},
		zipEntry{name: "app/escape", mode: os.ModeSymlink | 0o777, body: "../../../etc/passwd"},
		zipEntry{name: "app/home", mode: os.ModeSymlink | 0o777, body: personalHome() + "editor"},
	))
	pkg, err := Unpack(path)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(pkg.Dir)
	want := []Link{{Name: "app/escape", Target: "../../../etc/passwd"}, {Name: "app/home", Target: personalHome() + "editor"}}
	if !slices.Equal(pkg.Links, want) {
		t.Errorf("links %v, want %v", pkg.Links, want)
	}
	for _, name := range []string{"escape", "home"} {
		if _, err := os.Lstat(filepath.Join(pkg.Dir, "app", name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the %s link was created on disk: %v", name, err)
		}
	}
	findings := unpackFindings(t, path)
	if len(findings) != 1 || findings[0].Path != "app/home" {
		t.Errorf("findings %v, want the personal path in app/home's target", findings)
	}
}

func TestLimits(t *testing.T) {
	dir := t.TempDir()
	lowerLimits(t, 8, 12, 4)
	wantRefused(t, writeFile(t, dir, "entry.tar", tarBytes(t, tar.FormatUnknown, tarEntry{name: "big", body: "123456789"})), "over the 8-byte cap")
	wantRefused(t, writeFile(t, dir, "entry.zip", zipBytes(t, zipEntry{name: "big", body: "123456789"})), "over the 8-byte cap")
	wantRefused(t, writeFile(t, dir, "total.tar", tarBytes(t, tar.FormatUnknown,
		tarEntry{name: "a", body: "1234567"}, tarEntry{name: "b", body: "1234567"})), "over the 12-byte cap")
	wantRefused(t, writeFile(t, dir, "total.zip", zipBytes(t,
		zipEntry{name: "a", body: "1234567"}, zipEntry{name: "b", body: "1234567"})), "over the 12-byte cap")
	var many []tarEntry
	for i := range 5 {
		many = append(many, tarEntry{name: fmt.Sprintf("d%d/", i), typeflag: tar.TypeDir})
	}
	wantRefused(t, writeFile(t, dir, "count.tar", tarBytes(t, tar.FormatUnknown, many...)), "over 4 entries")
	if f := unpackFindings(t, writeFile(t, dir, "fits.tar", tarBytes(t, tar.FormatUnknown, tarEntry{name: "a", body: "12345678"}))); len(f) != 0 {
		t.Errorf("an entry at the cap: findings %v", f)
	}
}

func TestRefusesUndersizedEntry(t *testing.T) {
	// A tar header that declares more content than the archive holds must fail, not write a truncated file.
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Name: "big.bin", Size: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	tw.Write([]byte("short"))
	path := writeFile(t, t.TempDir(), "pkg.tar", buf.Bytes())
	if pkg, err := Unpack(path); err == nil {
		os.RemoveAll(pkg.Dir)
		t.Error("accepted an entry whose content is shorter than its header declares")
	}
}

func TestDebMembers(t *testing.T) {
	dir := t.TempDir()
	payload := tarBytes(t, tar.FormatGNU, tarEntry{name: "./usr/share/doc/readme", body: "token = \"" + fakeGitHubToken() + "\"\n"})
	// An uncompressed data member is valid Debian and is scanned.
	plain := writeFile(t, dir, "plain.deb", arBytes(arMember{"debian-binary", []byte("2.0\n")}, arMember{"data.tar", payload}))
	if f := unpackFindings(t, plain); len(f) == 0 {
		t.Error("plain data.tar: the token was not found")
	}
	// A compression the scanner cannot read fails the run rather than passing a package it never looked inside.
	for _, member := range []string{"data.tar.xz", "data.tar.zst", "data.tar.bz2"} {
		path := writeFile(t, dir, member+".deb", arBytes(arMember{"debian-binary", []byte("2.0\n")}, arMember{member, []byte("not gzip")}))
		wantRefused(t, path, "compression is not supported")
	}
	wantRefused(t, writeFile(t, dir, "nodata.deb", arBytes(arMember{"debian-binary", []byte("2.0\n")})), "no data.tar member")
	wantRefused(t, writeFile(t, dir, "notar.deb", []byte("PK\x03\x04")), "not an ar archive")
	truncated := realDeb(t, "#!/bin/sh\n", editorBinary(""))
	wantRefused(t, writeFile(t, dir, "truncated.deb", truncated[:len(truncated)-100]), "data.tar.gz")
}

// zsyncHeader is the text header nsgo build's zsync.go (nsgo v0.4.0) writes before the block checksums, ending with the blank line.
func zsyncHeader(url string) string {
	return "zsync: 0.6.2\nFilename: nsgo-game-editor-0.1.0-linux-x64.AppImage\nMTime: Sun, 29 Nov 2026 12:00:00 +0000\nBlocksize: 2048\nLength: 4096\nHash-Lengths: 1,4,16\nURL: " + url + "\nSHA-1: " + strings.Repeat("0a", 20) + "\n\n"
}

// zsyncBlocks stands in for the block checksums after the header: binary, and here holding a credential shape that must not be read as text.
func zsyncBlocks() string { return "\x00\x01\x02" + fakeAWSKey() + "\xff\x00" }

func TestZsync(t *testing.T) {
	dir := t.TempDir()
	header := zsyncHeader("nsgo-game-editor-0.1.0-linux-x64.AppImage")
	blocks := zsyncBlocks()
	if err := scanPath(writeFile(t, dir, "clean.AppImage.zsync", []byte(header+blocks))); err != nil {
		t.Errorf("clean zsync: %v", err)
	}
	dirty := zsyncHeader("file://"+personalHome()+"build/x.AppImage") + blocks
	findings, err := scanZsync(writeFile(t, dir, "dirty.AppImage.zsync", []byte(dirty)))
	if err != nil || len(findings) != 1 || findings[0].Rule != "personal path" || findings[0].Line != 7 {
		t.Errorf("dirty zsync: findings %v, error %v; want the personal path on line 7", findings, err)
	}
	for name, data := range map[string]string{
		"noblank.AppImage.zsync":  strings.TrimSuffix(header, "\n") + blocks,
		"notzsync.AppImage.zsync": "hello\n\n",
	} {
		if err := scanPath(writeFile(t, dir, name, []byte(data))); err == nil {
			t.Errorf("%s: passed, want an error", name)
		}
	}
}

func TestUnscannableFormatsScanTheirBytes(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"editor-macos-arm64.dmg", "editor-windows-x64-setup.exe", "editor-linux-x64.AppImage"} {
		clean := writeFile(t, dir, name, []byte("\x00\x01 compressed image \x00"))
		if _, err := Unpack(clean); !errors.Is(err, ErrUnscannable) {
			t.Errorf("%s: want ErrUnscannable, got %v", name, err)
		}
		if err := scanPath(clean); err != nil {
			t.Errorf("clean %s: %v", name, err)
		}
		dirty := writeFile(t, dir, "dirty-"+name, []byte("\x00\x01"+fakeAWSKey()+"\x00"))
		if err := scanPath(dirty); err == nil {
			t.Errorf("%s holding a fake cloud key passed", name)
		}
	}
}

func TestUnknownFormatFails(t *testing.T) {
	path := writeFile(t, t.TempDir(), "editor.rpm", []byte("x"))
	if err := scanPath(path); err == nil || !strings.Contains(err.Error(), "unknown package format") {
		t.Errorf("unknown format: %v", err)
	}
}

func TestAPKUnpacksAndScans(t *testing.T) {
	dir := t.TempDir()
	clean := writeFile(t, dir, "cave-run-0.1.0-android-arm64.apk", zipBytes(t,
		zipEntry{name: "AndroidManifest.xml", body: "\x03\x00\x08\x00binary-manifest"},
		zipEntry{name: "assets/level1.tmj", body: `{"width":40,"height":14}` + "\n"},
		zipEntry{name: "lib/arm64-v8a/libnsgo.so", body: "\x7fELF\x00\x01clean-so"},
	))
	if err := scanPath(clean); err != nil {
		t.Fatalf("clean apk: %v", err)
	}
	leaked := writeFile(t, dir, "cave-run-leaked-android-arm64.apk", zipBytes(t,
		zipEntry{name: "assets/config.txt", body: "key=" + fakeAWSKey() + "\n"},
	))
	if err := scanPath(leaked); err == nil {
		t.Fatal("apk with leaked secret passed")
	}
}

func TestStagingDirectory(t *testing.T) {
	// A staging directory stands in for the installer built from it: a macOS .app, the Windows app or the AppImage's tree.
	root := t.TempDir()
	app := filepath.Join(root, "NSGo Game Editor-0.1.0-macos_arm64", "NSGo Game Editor.app", "Contents")
	if err := os.MkdirAll(filepath.Join(app, "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, app, "Info.plist", []byte("<plist><dict><key>CFBundleName</key></dict></plist>\n"))
	writeFile(t, filepath.Join(app, "MacOS"), "editor", []byte(editorBinary("")))
	if err := os.Symlink("MacOS/editor", filepath.Join(app, "current")); err != nil {
		t.Fatal(err)
	}
	staging := filepath.Join(root, "NSGo Game Editor-0.1.0-macos_arm64")
	if err := scanPath(staging); err != nil {
		t.Fatalf("clean staging directory: %v", err)
	}
	writeFile(t, filepath.Join(app, "MacOS"), "helper", []byte(editorBinary("secret = \""+strings.Repeat("Zq9", 11)+"\"")))
	// A link in a staging directory has the target form of the system that built it: Windows reads a POSIX target back with backslashes, which is not a Windows home directory, so the Windows run uses a Windows home.
	home := personalHome()
	if runtime.GOOS == "windows" {
		home = `C:\` + `Users\alice\`
	}
	if err := os.Symlink(home+"Frameworks", filepath.Join(app, "Frameworks")); err != nil {
		t.Fatal(err)
	}
	findings, _, err := scanDir(staging)
	if err != nil {
		t.Fatal(err)
	}
	var rules []string
	for _, f := range findings {
		rules = append(rules, f.Path+" "+f.Rule)
	}
	want := []string{
		"NSGo Game Editor.app/Contents/Frameworks personal path in link target",
		"NSGo Game Editor.app/Contents/MacOS/helper secret assignment",
	}
	if !slices.Equal(rules, want) {
		t.Errorf("findings %q, want %q", rules, want)
	}
}

func TestLooseFiles(t *testing.T) {
	dir := t.TempDir()
	if err := scanPath(writeFile(t, dir, "install.sh", []byte("#!/bin/sh\necho install\n"))); err != nil {
		t.Errorf("clean install.sh: %v", err)
	}
	if err := scanPath(writeFile(t, dir, "install.ps1", []byte("cd C:\\"+"Users\\bob\\x\n"))); err == nil {
		t.Error("install.ps1 with a personal path passed")
	}
}

func TestCleanEntry(t *testing.T) {
	for name, bad := range map[string]string{
		"absolute path":   "/etc/passwd",
		".. segment":      "a/../../etc/passwd",
		"backslash":       `a\b`,
		"control char":    "bad\x01name",
		"empty":           "",
		"dot segment dot": "a/..",
	} {
		if err := cleanEntry(bad); err == nil {
			t.Errorf("%s: accepted %q", name, bad)
		}
	}
	for _, ok := range []string{"usr/bin/nsgo-game-editor", "./usr/bin/nsgo-game-editor", "./", ".PKGINFO"} {
		if err := cleanEntry(ok); err != nil {
			t.Errorf("refused %q: %v", ok, err)
		}
	}
}
