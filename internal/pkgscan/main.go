package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/repocheck"
)

// looseExtensions are the files shipped beside the packages that are plain text, not archives: the install scripts, the checksums, the update manifest and its notes, and the legacy appcasts.
var looseExtensions = []string{".sha256", ".sh", ".ps1", ".md", ".xml", ".yaml"}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./internal/pkgscan <package, loose file or staging directory>...")
		os.Exit(2)
	}
	failed := false
	for _, arg := range os.Args[1:] {
		if err := scanPath(arg); err != nil {
			failed = true
			fmt.Fprintf(os.Stderr, "%s: %v\n", arg, err)
		}
	}
	if failed {
		os.Exit(1)
	}
}

// scanPath scans one argument: a staging directory, a loose text file, an AppImage's zsync control file, or a package. A package the standard library cannot unpack (a disk image, an installer, an AppImage) has the secret rules run over its bytes, and its contents are covered by scanning the staging directory it was built from; an unknown format and every other error fail the run.
func scanPath(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		findings, c, err := scanDir(path)
		if err != nil {
			return err
		}
		return report(path, findings, "staging directory, "+coverage(c))
	}
	base := filepath.Base(path)
	switch {
	case slices.Contains(looseExtensions, strings.ToLower(filepath.Ext(base))):
		findings, err := scanLoose(path)
		if err != nil {
			return err
		}
		return report(path, findings, "")
	case strings.HasSuffix(base, ".zsync"):
		findings, err := scanZsync(path)
		if err != nil {
			return err
		}
		return report(path, findings, "zsync header")
	}
	pkg, err := Unpack(path)
	if errors.Is(err, ErrUnscannable) {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return report(path, repocheck.ScanBinary(base, data), "bytes only, not unpacked; scan the staging directory for its contents")
	}
	if err != nil {
		return err
	}
	defer os.RemoveAll(pkg.Dir)
	findings, c, err := scanDir(pkg.Dir)
	if err != nil {
		return err
	}
	for _, l := range pkg.Links {
		findings = append(findings, repocheck.ScanLinkTarget(l.Name, l.Target)...)
	}
	c.Links += len(pkg.Links)
	return report(path, findings, coverage(c))
}

// coverage says how the files of a package or staging directory were scanned, so the log shows that binaries got only the secret rules and links only the personal path rule over their targets.
func coverage(c repocheck.Coverage) string {
	return fmt.Sprintf("%d text files with every rule, %d binary files with the secret rules only, %d links by target only", c.Text, c.Binary, c.Links)
}

// scanDir walks a directory, without following symbolic links, and applies the shipped-file rules to every file and link in it: text rules to text, secret rules to the printable bytes of binaries, the personal path rule to link targets.
func scanDir(dir string) ([]repocheck.Finding, repocheck.Coverage, error) {
	var names []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		names = append(names, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, repocheck.Coverage{}, err
	}
	slices.Sort(names)
	return repocheck.ScanShippedFiles(os.DirFS(dir), names)
}

// scanLoose applies the same rules to one loose file, such as an install script shipped beside the packages.
func scanLoose(path string) ([]repocheck.Finding, error) {
	dir, base := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	findings, _, err := repocheck.ScanShippedFiles(os.DirFS(dir), []string{base})
	return findings, err
}

// maxZsyncHeader caps the text header of a zsync control file, which is a handful of short lines.
const maxZsyncHeader = 64 << 10

// scanZsync applies the text rules to the header of an AppImage's zsync control file, the lines up to the first blank line; the block checksums after it are binary and cannot carry text a person wrote. A file with no blank line within the cap is refused rather than passed, since then it is not the format nsgo build writes.
func scanZsync(path string) ([]repocheck.Finding, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReader(io.LimitReader(f, maxZsyncHeader))
	var header bytes.Buffer
	for {
		line, err := r.ReadBytes('\n')
		if bytes.Equal(line, []byte("\n")) {
			break
		}
		if err != nil {
			return nil, errors.New("no blank line ending a zsync header")
		}
		if bytes.IndexByte(line, 0) >= 0 {
			return nil, errors.New("zsync header holds a NUL byte")
		}
		header.Write(line)
	}
	if !bytes.HasPrefix(header.Bytes(), []byte("zsync: ")) {
		return nil, errors.New("not a zsync control file")
	}
	return repocheck.ScanText(filepath.Base(path), header.Bytes()), nil
}

// report prints the findings for one argument and returns an error when there are any; how, when set, says what of it was scanned.
func report(path string, findings []repocheck.Finding, how string) error {
	name := filepath.Base(path)
	if len(findings) == 0 {
		if how != "" {
			fmt.Printf("%s: clean (%s)\n", name, how)
		} else {
			fmt.Printf("%s: clean\n", name)
		}
		return nil
	}
	for _, f := range findings {
		fmt.Fprintf(os.Stderr, "%s: %s\n", name, f)
	}
	return fmt.Errorf("%d private finding(s); rotate real credentials first, then fix the package", len(findings))
}
