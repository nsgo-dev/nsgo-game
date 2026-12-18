package assetbuild

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/projectwalk"
	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

type dataTableInput struct {
	rel  string
	sub  string
	rt   *datatable.RowType
	data []byte
}

func (b *Builder) dataTables(dt project.DataTableTarget) (prepared, error) {
	if b.DataTables == nil {
		return prepared{}, errors.New("no data table row types registered; run through the project's editor command (`game generate editor` and register row types in editorcmd.Options.DataTables)")
	}
	side, err := datatable.ParseSide(dt.Side)
	if err != nil {
		return prepared{}, err
	}
	inDir := path.Clean(dt.In)
	outDir := path.Clean(dt.Out)
	if !fs.ValidPath(inDir) {
		return prepared{}, fmt.Errorf("invalid dataTables input path %q", dt.In)
	}
	if !fs.ValidPath(outDir) || outDir == "." {
		return prepared{}, fmt.Errorf("invalid dataTables output path %q", dt.Out)
	}

	rootDir, err := os.OpenRoot(b.Root)
	if err != nil {
		return prepared{}, err
	}
	defer func() { _ = rootDir.Close() }()

	info, err := rootDir.Stat(inDir)
	if err != nil {
		return prepared{}, err
	}
	if !info.IsDir() {
		return prepared{}, fmt.Errorf("%s is not a directory", dt.In)
	}

	var files []dataTableInput
	err = fs.WalkDir(rootDir.FS(), inDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != inDir && projectwalk.SkipDir(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || importsettings.IsSidecar(d.Name()) {
			return nil
		}
		ext := strings.ToLower(path.Ext(p))
		if ext != ".yaml" && ext != ".yml" {
			return nil
		}
		rt := b.DataTables.Match(p)
		if rt == nil {
			return fmt.Errorf("%s matches no registered data table row type; register its row type in DataTables so nothing ships unfiltered", p)
		}
		data, err := rootDir.ReadFile(p)
		if err != nil {
			return err
		}
		sub := p
		if inDir != "." {
			sub = strings.TrimPrefix(p, inDir+"/")
		}
		files = append(files, dataTableInput{
			rel:  p,
			sub:  sub,
			rt:   rt,
			data: data,
		})
		return nil
	})
	if err != nil {
		return prepared{}, err
	}
	if len(files) == 0 {
		return prepared{}, fmt.Errorf("no .yaml or .yml data tables found in %s", dt.In)
	}
	slices.SortFunc(files, func(a, b dataTableInput) int {
		return strings.Compare(a.rel, b.rel)
	})

	k, err := newKeyer(b, KindDataTable, dt)
	if err != nil {
		return prepared{}, err
	}
	for _, f := range files {
		k.input(f.rel, f.data)
		// Include the matched row type's columns (and any nested struct columns) and sides in the
		// cache key so changing a struct's side tags rebuilds the stripped output even when the
		// canonical YAML is unchanged.
		hashDataTableRowType(&k.buf, f.rel, "", f.rt, make(map[reflect.Type]bool))
	}

	return prepared{key: k.key(), build: func(root string) ([]string, []string, error) {
		type renderedTable struct {
			relOut string
			data   []byte
		}
		// Validate and strip every table before writing anything so a failing table
		// never leaves partial outputs on disk.
		rendered := make([]renderedTable, 0, len(files))
		for _, f := range files {
			doc, err := datatable.ParseDocument(f.rel, f.data)
			if err != nil {
				return nil, nil, err
			}
			if err := f.rt.ValidateDocument(f.rel, doc); err != nil {
				var ce *datatable.CellError
				if errors.As(err, &ce) {
					line := doc.CellLine(ce.Row-1, ce.Field)
					if line == 0 {
						line = doc.RowLine(ce.Row - 1)
					}
					return nil, nil, &loaderr.Error{
						File:    f.rel,
						Line:    line,
						Problem: ce.Error(),
						Err:     ce,
					}
				}
				return nil, nil, err
			}
			filtered, err := doc.MarshalSide(f.rt, side)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", f.rel, err)
			}
			rendered = append(rendered, renderedTable{
				relOut: path.Join(outDir, f.sub),
				data:   filtered,
			})
		}

		outRoot, err := os.OpenRoot(root)
		if err != nil {
			return nil, nil, err
		}
		defer func() { _ = outRoot.Close() }()

		outs := make([]string, 0, len(rendered))
		for _, item := range rendered {
			if err := writeFileRootAtomic(outRoot, item.relOut, item.data); err != nil {
				return nil, nil, err
			}
			outs = append(outs, under(root, item.relOut))
		}
		return outs, nil, nil
	}}, nil
}

func hashDataTableRowType(w io.Writer, rel, prefix string, rt *datatable.RowType, seen map[reflect.Type]bool) {
	if rt == nil {
		return
	}
	if t := rt.Type(); t != nil {
		if seen[t] {
			return
		}
		seen[t] = true
	}
	for _, col := range rt.Columns() {
		colPath := col.Name
		if prefix != "" {
			colPath = prefix + "." + col.Name
		}
		typeName := ""
		if col.Type != nil {
			typeName = col.Type.String()
		}
		fmt.Fprintf(w, "column %q %q %s %s %s %t %q %t %q %t\n",
			rel, colPath, col.Side, col.Kind, col.ElemKind, col.Nullable, typeName, col.Key, col.Ref, col.TextKey)
		hashDataTableFieldType(w, rel, colPath, col.Type, seen)
	}
}

func hashDataTableFieldType(w io.Writer, rel, prefix string, t reflect.Type, seen map[reflect.Type]bool) {
	for t != nil {
		if seen[t] {
			return
		}
		switch t.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Map:
			seen[t] = true
			t = t.Elem()
		case reflect.Struct:
			subRT, err := datatable.RowTypeOf(t)
			if err != nil {
				seen[t] = true
				return
			}
			hashDataTableRowType(w, rel, prefix, subRT, seen)
			return
		default:
			return
		}
	}
}

// writeFileRootAtomic creates parent directories and atomically writes data to rel inside
// outRoot via a dot-prefixed sibling temp file and Rename, refusing escaping symlinks and
// symlink destination files.
func writeFileRootAtomic(outRoot *os.Root, rel string, data []byte) error {
	rel = path.Clean(rel)
	if !fs.ValidPath(rel) || rel == "." {
		return fmt.Errorf("invalid output path %q", rel)
	}
	dir := path.Dir(rel)
	if dir != "." {
		if err := outRoot.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if info, err := outRoot.Lstat(rel); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to overwrite symlink %s", rel)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	var (
		tmpRel string
		f      *os.File
	)
	for range 16 {
		var suffix [8]byte
		if _, err := rand.Read(suffix[:]); err != nil {
			return err
		}
		name := ".tmp-" + path.Base(rel) + "-" + hex.EncodeToString(suffix[:])
		cand := name
		if dir != "." {
			cand = path.Join(dir, name)
		}
		opened, err := outRoot.OpenFile(cand, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		tmpRel = cand
		f = opened
		break
	}
	if f == nil {
		return fmt.Errorf("create temp file for %s: exhausted retries", rel)
	}

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = outRoot.Remove(tmpRel)
		return err
	}
	if err := f.Close(); err != nil {
		_ = outRoot.Remove(tmpRel)
		return err
	}
	if err := outRoot.Rename(tmpRel, rel); err != nil {
		_ = outRoot.Remove(tmpRel)
		return err
	}
	return nil
}

// extraDataTables returns the slash-separated paths of any .yaml or .yml files under outDir
// that outputs does not list, sorted. A missing folder has none.
func (b *Builder) extraDataTables(outDir string, outputs []string) ([]string, error) {
	outDir = path.Clean(outDir)
	if !fs.ValidPath(outDir) || outDir == "." {
		return nil, nil
	}
	rootDir, err := os.OpenRoot(b.Root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rootDir.Close() }()

	if _, err := rootDir.Stat(outDir); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}

	var extra []string
	err = fs.WalkDir(rootDir.FS(), outDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != outDir && strings.HasPrefix(d.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		ext := strings.ToLower(path.Ext(p))
		if ext != ".yaml" && ext != ".yml" {
			return nil
		}
		if !slices.Contains(outputs, p) {
			extra = append(extra, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(extra)
	return extra, nil
}
