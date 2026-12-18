package assetcheck

import (
	"fmt"
	"math"
	"path"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/wire"
)

type parsedWireFile struct {
	path   string
	data   []byte
	schema *wire.Schema
}

type wireModuleOrigin struct {
	spec wire.ModuleSpec
	file string
}

type wireIDOrigin struct {
	file   string
	module string
}

type wireMsgOrigin struct {
	file string
	name string
}

// checkWireFiles parses and validates every *.wire.yaml / *.wire.yml file, then checks
// cross-file module ranges, retired IDs, and duplicate message IDs within each project root.
func (c *checker) checkWireFiles(files []string) {
	byRoot := make(map[string][]parsedWireFile)
	var roots []string

	for _, p := range files {
		c.report.WireSchemas++
		data, ok := c.readFile(p)
		if !ok {
			continue
		}
		s, err := wire.Parse(data)
		if err != nil {
			if le, ok := loaderr.As(err); ok {
				msg := le.Problem
				if le.Field != "" {
					msg = le.Field + ": " + msg
				}
				c.problemAt(p, le.Line, le.Column, "%s", msg)
				continue
			}
			c.yamlError(p, data, err)
			continue
		}
		dir := path.Dir(p)
		for i, imp := range s.Imports {
			line, _ := loaderr.FindField(data, loaderr.Path("imports", i))
			c.fileRef(p, line, dir, imp, "wire schema import")
		}
		root := c.projectRoot(dir)
		if _, seen := byRoot[root]; !seen {
			roots = append(roots, root)
		}
		byRoot[root] = append(byRoot[root], parsedWireFile{path: p, data: data, schema: s})
	}

	slices.Sort(roots)
	for _, root := range roots {
		c.checkWireProject(byRoot[root])
	}
}

func (c *checker) checkWireProject(files []parsedWireFile) {
	modules := make(map[string]wireModuleOrigin)
	var modOrder []string
	retiredByID := make(map[uint64]wireIDOrigin)

	for _, f := range files {
		if f.schema.Module == nil {
			continue
		}
		mod := *f.schema.Module
		if prev, ok := modules[mod.Name]; ok {
			if prev.spec.Base != mod.Base || prev.spec.Span() != mod.Span() {
				line, col := loaderr.FindField(f.data, "module.base")
				c.problemAt(f.path, line, col, "module %q range %s conflicts with %s declared in %s",
					mod.Name, formatWireModuleRange(mod), formatWireModuleRange(prev.spec), prev.file)
			}
		} else {
			for _, otherName := range modOrder {
				other := modules[otherName]
				if mod.Overlaps(other.spec) {
					line, col := loaderr.FindField(f.data, "module.base")
					c.problemAt(f.path, line, col, "module %q range %s overlaps module %q range %s declared in %s",
						mod.Name, formatWireModuleRange(mod), otherName, formatWireModuleRange(other.spec), other.file)
				}
			}
			modules[mod.Name] = wireModuleOrigin{spec: mod, file: f.path}
			modOrder = append(modOrder, mod.Name)
		}

		for i, rid := range f.schema.Retired {
			if prev, dup := retiredByID[rid]; dup {
				line, col := loaderr.FindField(f.data, loaderr.Path("retired", i))
				c.problemAt(f.path, line, col, "duplicate retired message ID %d (already retired in %s)", rid, prev.file)
				continue
			}
			retiredByID[rid] = wireIDOrigin{file: f.path, module: mod.Name}
		}
	}

	msgByID := make(map[uint64]wireMsgOrigin)
	for _, f := range files {
		for i, m := range f.schema.Messages {
			if m.ID == 0 {
				continue
			}
			field := loaderr.Join(loaderr.Path("messages", i), "id")
			if orig, isRetired := retiredByID[m.ID]; isRetired {
				line, col := loaderr.FindField(f.data, field)
				c.problemAt(f.path, line, col, "message %q reuses retired message ID %d (retired in %s)", m.Name, m.ID, orig.file)
				continue
			}
			if prev, dup := msgByID[m.ID]; dup {
				line, col := loaderr.FindField(f.data, field)
				c.problemAt(f.path, line, col, "duplicate message ID %d on %q (already used by %q in %s)", m.ID, m.Name, prev.name, prev.file)
				continue
			}
			msgByID[m.ID] = wireMsgOrigin{file: f.path, name: m.Name}
		}
	}
}

func formatWireModuleRange(m wire.ModuleSpec) string {
	span := m.Span()
	if span > math.MaxUint64-m.Base {
		return fmt.Sprintf("[%d, %d]", m.Base, uint64(math.MaxUint64))
	}
	return fmt.Sprintf("[%d, %d)", m.Base, m.Base+span)
}
