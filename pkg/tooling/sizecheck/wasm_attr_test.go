package sizecheck

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func appendULEB128(dst []byte, v uint64) []byte {
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if v != 0 {
			b |= 0x80
		}
		dst = append(dst, b)
		if v == 0 {
			return dst
		}
	}
}

func appendSLEB128(dst []byte, v int64) []byte {
	for {
		b := byte(v & 0x7f)
		v >>= 7
		more := !((v == 0 && b&0x40 == 0) || (v == -1 && b&0x40 != 0))
		if more {
			b |= 0x80
		}
		dst = append(dst, b)
		if !more {
			return dst
		}
	}
}

func appendWasmSection(dst []byte, id byte, payload []byte) []byte {
	dst = append(dst, id)
	dst = appendULEB128(dst, uint64(len(payload)))
	return append(dst, payload...)
}

func buildSyntheticGoPclntab(funcNames []string) []byte {
	var fnTab bytes.Buffer
	nameOffsets := make([]int32, len(funcNames))
	for i, name := range funcNames {
		nameOffsets[i] = int32(fnTab.Len())
		fnTab.WriteString(name)
		fnTab.WriteByte(0)
	}
	const headerSize = 72
	funcnameOff := uint64(headerSize)
	pclnOff := funcnameOff + uint64(fnTab.Len())
	// Align pclnOff to 8 bytes.
	if rem := pclnOff % 8; rem != 0 {
		pclnOff += 8 - rem
	}
	nfunc := uint64(len(funcNames))
	functabSize := nfunc * 8
	// Each _func record is 8 bytes: entryOff(uint32), nameOff(int32).
	totalSize := pclnOff + functabSize + nfunc*8
	buf := make([]byte, totalSize)
	copy(buf[:8], go120PclntabMagic)
	binary.LittleEndian.PutUint64(buf[8:], nfunc)
	binary.LittleEndian.PutUint64(buf[32:], funcnameOff)
	binary.LittleEndian.PutUint64(buf[64:], pclnOff)
	copy(buf[funcnameOff:], fnTab.Bytes())
	for i := range funcNames {
		entryOff := uint32(0x1000 + i)
		funcOff := uint32(functabSize) + uint32(i*8)
		binary.LittleEndian.PutUint32(buf[pclnOff+uint64(i)*8:], entryOff)
		binary.LittleEndian.PutUint32(buf[pclnOff+uint64(i)*8+4:], funcOff)
		binary.LittleEndian.PutUint32(buf[pclnOff+uint64(funcOff):], entryOff)
		binary.LittleEndian.PutUint32(buf[pclnOff+uint64(funcOff)+4:], uint32(nameOffsets[i]))
	}
	return buf
}

func buildSyntheticWasmWithPclntab(t *testing.T, syms []struct {
	name     string
	bodySize int
}) []byte {
	t.Helper()
	var mod []byte
	mod = append(mod, wasmMagicHeader...)

	// Code section (id 10).
	var codeSec []byte
	codeSec = appendULEB128(codeSec, uint64(len(syms)))
	for _, s := range syms {
		body := bytes.Repeat([]byte{0x01}, s.bodySize)
		codeSec = appendULEB128(codeSec, uint64(len(body)))
		codeSec = append(codeSec, body...)
	}
	mod = appendWasmSection(mod, 10, codeSec)

	// Data section (id 11): split pclntab into two active segments with a zero gap
	// (mimicking Go's wasm linker zero-compression).
	names := make([]string, len(syms))
	for i, s := range syms {
		names[i] = s.name
	}
	pcln := buildSyntheticGoPclntab(names)
	const baseAddr = int64(4096)
	split := len(pcln) / 2

	var dataSec []byte
	dataSec = appendULEB128(dataSec, 2)
	// Segment 0
	dataSec = appendULEB128(dataSec, 0)
	dataSec = append(dataSec, 0x41)
	dataSec = appendSLEB128(dataSec, baseAddr)
	dataSec = append(dataSec, 0x0b)
	dataSec = appendULEB128(dataSec, uint64(split))
	dataSec = append(dataSec, pcln[:split]...)
	// Segment 1
	dataSec = appendULEB128(dataSec, 0)
	dataSec = append(dataSec, 0x41)
	dataSec = appendSLEB128(dataSec, baseAddr+int64(split))
	dataSec = append(dataSec, 0x0b)
	dataSec = appendULEB128(dataSec, uint64(len(pcln)-split))
	dataSec = append(dataSec, pcln[split:]...)

	mod = appendWasmSection(mod, 11, dataSec)
	return mod
}

func buildSyntheticWasmWithNameSection(t *testing.T, importedFuncs int, syms []struct {
	name     string
	bodySize int
}) []byte {
	t.Helper()
	var mod []byte
	mod = append(mod, wasmMagicHeader...)

	// Import section (id 2).
	if importedFuncs > 0 {
		var impSec []byte
		impSec = appendULEB128(impSec, uint64(importedFuncs))
		for i := range importedFuncs {
			modName := "gojs"
			fieldName := "f" + strings.Repeat("x", i)
			impSec = appendULEB128(impSec, uint64(len(modName)))
			impSec = append(impSec, modName...)
			impSec = appendULEB128(impSec, uint64(len(fieldName)))
			impSec = append(impSec, fieldName...)
			impSec = append(impSec, 0x00) // func import
			impSec = appendULEB128(impSec, 0)
		}
		mod = appendWasmSection(mod, 2, impSec)
	}

	// Code section (id 10).
	var codeSec []byte
	codeSec = appendULEB128(codeSec, uint64(len(syms)))
	for _, s := range syms {
		body := bytes.Repeat([]byte{0x01}, s.bodySize)
		codeSec = appendULEB128(codeSec, uint64(len(body)))
		codeSec = append(codeSec, body...)
	}
	mod = appendWasmSection(mod, 10, codeSec)

	// Custom "name" section (id 0), subsection 1 (function names).
	var sub []byte
	sub = appendULEB128(sub, uint64(len(syms)))
	for i, s := range syms {
		sub = appendULEB128(sub, uint64(importedFuncs+i))
		sub = appendULEB128(sub, uint64(len(s.name)))
		sub = append(sub, s.name...)
	}
	var custom []byte
	custom = appendULEB128(custom, 4)
	custom = append(custom, "name"...)
	custom = append(custom, 1) // subsection 1
	custom = appendULEB128(custom, uint64(len(sub)))
	custom = append(custom, sub...)
	mod = appendWasmSection(mod, 0, custom)
	return mod
}

func TestPackageFromSymbol(t *testing.T) {
	cases := map[string]string{
		"runtime.mallocgc": "runtime",
		"main.main":        "main",
		"github.com/nsgo-dev/nsgo-game/pkg/render3d.(*ClusterGrid).AssignLights":       "github.com/nsgo-dev/nsgo-game/pkg/render3d",
		"encoding/json/v2.(*SemanticError).Error":                                      "encoding/json/v2",
		"go.yaml.in/yaml/v3.(*Decoder).Decode":                                         "go.yaml.in/yaml/v3",
		"slices.SortFunc[go.shape.[]github.com/nsgo-dev/nsgo-game/pkg/render3d.Light]": "slices",
		"github.com/nsgo-dev/nsgo-game/pkg/entities.(*Set[github.com/a/b.C]).Add":      "github.com/nsgo-dev/nsgo-game/pkg/entities",
		"type:.eq.github.com/nsgo-dev/nsgo-game/pkg/render3d.Mesh":                     "type:",
		"go:buildid": "go:",
		"github.com/nsgo-dev/nsgo-game/pkg/render3d.init.func1":           "github.com/nsgo-dev/nsgo-game/pkg/render3d",
		"github.com/nsgo-dev/nsgo-game/pkg/render3d.(*Grid).Assign.func1": "github.com/nsgo-dev/nsgo-game/pkg/render3d",
		"[foo]":     "<unknown>",
		"<func#12>": "<unnamed>",
		"":          "<unknown>",
	}
	for sym, want := range cases {
		if got := PackageFromSymbol(sym); got != want {
			t.Errorf("PackageFromSymbol(%q) = %q, want %q", sym, got, want)
		}
	}
}

func TestAttributeWasmPclntabAndNameSection(t *testing.T) {
	syms := []struct {
		name     string
		bodySize int
	}{
		{"runtime.mallocgc", 400},
		{"github.com/nsgo-dev/nsgo-game/pkg/render3d.AssignLights", 300},
		{"github.com/nsgo-dev/nsgo-game/pkg/render3d.NewClusterGrid", 200},
		{"github.com/nsgo-dev/nsgo-game/pkg/gltf.Load", 500},
		{"main.main", 100},
	}

	// Stripped Go WASM via pclntab.
	wasmPcln := buildSyntheticWasmWithPclntab(t, syms)
	attr, err := AttributeWasm(wasmPcln, 3, 2)
	if err != nil {
		t.Fatalf("AttributeWasm(pclntab): %v", err)
	}
	if attr.Source != "pclntab" || attr.TotalFunctions != 5 {
		t.Fatalf("unexpected attr header: %+v", attr)
	}
	if len(attr.TopPackages) != 3 {
		t.Fatalf("TopPackages len = %d, want 3: %+v", len(attr.TopPackages), attr.TopPackages)
	}
	// render3d has (300+2)+(200+2)=504 bytes, gltf has 500+2=502 bytes, runtime has 400+2=402 bytes.
	if attr.TopPackages[0].Package != "github.com/nsgo-dev/nsgo-game/pkg/render3d" || attr.TopPackages[0].SymbolCount != 2 {
		t.Fatalf("top package[0] = %+v, want render3d (2 syms)", attr.TopPackages[0])
	}
	if attr.TopPackages[1].Package != "github.com/nsgo-dev/nsgo-game/pkg/gltf" {
		t.Fatalf("top package[1] = %+v, want gltf", attr.TopPackages[1])
	}
	if attr.TopPackages[2].Package != "runtime" {
		t.Fatalf("top package[2] = %+v, want runtime", attr.TopPackages[2])
	}
	if len(attr.TopSymbols) != 2 || attr.TopSymbols[0].Name != "github.com/nsgo-dev/nsgo-game/pkg/gltf.Load" {
		t.Fatalf("TopSymbols = %+v", attr.TopSymbols)
	}

	// Fallback to custom "name" section with imported functions offset.
	wasmName := buildSyntheticWasmWithNameSection(t, 3, syms)
	attrName, err := AttributeWasm(wasmName, 10, 10)
	if err != nil {
		t.Fatalf("AttributeWasm(name_section): %v", err)
	}
	if attrName.Source != "name_section" || len(attrName.TopPackages) != 4 || attrName.TopPackages[0].Package != "github.com/nsgo-dev/nsgo-game/pkg/render3d" {
		t.Fatalf("unexpected name_section attr: %+v", attrName)
	}

	// Non-WASM input returns ErrNotWasm.
	if _, err := AttributeWasm([]byte("not-wasm"), 10, 10); !errors.Is(err, ErrNotWasm) {
		t.Fatalf("non-wasm err = %v, want ErrNotWasm", err)
	}

	// Truncated section returns an error.
	bad := append([]byte{}, wasmMagicHeader...)
	bad = append(bad, 10, 50, 1, 2) // claims 50 bytes, only 2 present
	if _, err := AttributeWasm(bad, 10, 10); err == nil {
		t.Fatal("expected error for truncated wasm section")
	}
}

func TestAttributeWasmEdgeCasesAndSecurityGuards(t *testing.T) {
	// Crafted i64.const math.MaxInt64 active data segment must not overflow or panic.
	t.Run("i64 MaxInt64 data segment does not panic", func(t *testing.T) {
		var mod []byte
		mod = append(mod, wasmMagicHeader...)
		var codeSec []byte
		codeSec = appendULEB128(codeSec, 1)
		codeSec = appendULEB128(codeSec, 2)
		codeSec = append(codeSec, 0x01, 0x0b)
		mod = appendWasmSection(mod, 10, codeSec)

		var dataSec []byte
		dataSec = appendULEB128(dataSec, 1)
		dataSec = appendULEB128(dataSec, 0) // active
		dataSec = append(dataSec, 0x42)     // i64.const
		dataSec = appendSLEB128(dataSec, math.MaxInt64)
		dataSec = append(dataSec, 0x0b) // end
		dataSec = appendULEB128(dataSec, 8)
		dataSec = append(dataSec, go120PclntabMagic...)
		mod = appendWasmSection(mod, 11, dataSec)

		attr, err := AttributeWasm(mod, 10, 10)
		if err != nil {
			t.Fatalf("AttributeWasm(MaxInt64 data): %v", err)
		}
		if attr.Source != "none" || attr.TotalFunctions != 1 {
			t.Fatalf("unexpected attr = %+v", attr)
		}
	})

	// LEB128 10th-byte overflow rejection and valid 64-bit boundary values.
	t.Run("LEB128 overflow and boundary values", func(t *testing.T) {
		maxU := appendULEB128(nil, math.MaxUint64)
		if v, _, err := readULEB128(maxU, 0); err != nil || v != math.MaxUint64 {
			t.Fatalf("readULEB128(MaxUint64) = %d, %v", v, err)
		}
		badU := append(bytes.Repeat([]byte{0xff}, 9), 0x02)
		if _, _, err := readULEB128(badU, 0); err == nil {
			t.Fatal("expected ULEB128 overflow error for 10th byte 0x02")
		}
		maxS := appendSLEB128(nil, math.MaxInt64)
		if v, _, err := readSLEB128(maxS, 0); err != nil || v != math.MaxInt64 {
			t.Fatalf("readSLEB128(MaxInt64) = %d, %v", v, err)
		}
		minS := appendSLEB128(nil, math.MinInt64)
		if v, _, err := readSLEB128(minS, 0); err != nil || v != math.MinInt64 {
			t.Fatalf("readSLEB128(MinInt64) = %d, %v", v, err)
		}
		for _, b10 := range []byte{0x01, 0x7e, 0x80} {
			badS := append(bytes.Repeat([]byte{0x80}, 9), b10)
			if _, _, err := readSLEB128(badS, 0); err == nil {
				t.Errorf("expected SLEB128 overflow error for 10th byte 0x%02x", b10)
			}
		}
	})

	// Empty code section returns Source="none" with 0 functions.
	t.Run("empty code section", func(t *testing.T) {
		var mod []byte
		mod = append(mod, wasmMagicHeader...)
		mod = appendWasmSection(mod, 10, []byte{0x00})
		attr, err := AttributeWasm(mod, 10, 10)
		if err != nil {
			t.Fatalf("AttributeWasm(empty code): %v", err)
		}
		if attr.Source != "none" || attr.TotalFunctions != 0 || attr.TotalCodeBytes != 0 {
			t.Fatalf("unexpected empty code attr: %+v", attr)
		}
	})

	// Deterministic tie-breaking on equal CodeBytes for packages and symbols.
	t.Run("deterministic tie-breaking", func(t *testing.T) {
		syms := []struct {
			name     string
			bodySize int
		}{
			{"pkg/z.Fn", 100},
			{"pkg/a.Fn", 100},
			{"pkg/m.Fn", 100},
		}
		mod := buildSyntheticWasmWithPclntab(t, syms)
		attr, err := AttributeWasm(mod, 10, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(attr.TopPackages) != 3 || attr.TopPackages[0].Package != "pkg/a" || attr.TopPackages[1].Package != "pkg/m" || attr.TopPackages[2].Package != "pkg/z" {
			t.Fatalf("package tie-breaking not alphabetical: %+v", attr.TopPackages)
		}
		if len(attr.TopSymbols) != 3 || attr.TopSymbols[0].Name != "pkg/a.Fn" || attr.TopSymbols[1].Name != "pkg/m.Fn" || attr.TopSymbols[2].Name != "pkg/z.Fn" {
			t.Fatalf("symbol tie-breaking not alphabetical: %+v", attr.TopSymbols)
		}
	})

	// Embedded pclntab magic whose nfunc does not match code section count is ignored.
	t.Run("mismatched pclntab nfunc is ignored", func(t *testing.T) {
		var mod []byte
		mod = append(mod, wasmMagicHeader...)
		var codeSec []byte
		codeSec = appendULEB128(codeSec, 2)
		for range 2 {
			codeSec = appendULEB128(codeSec, 4)
			codeSec = append(codeSec, 0x01, 0x01, 0x01, 0x0b)
		}
		mod = appendWasmSection(mod, 10, codeSec)

		fakePcln := buildSyntheticGoPclntab([]string{"fake.OnlyOne"})
		var dataSec []byte
		dataSec = appendULEB128(dataSec, 1)
		dataSec = appendULEB128(dataSec, 0)
		dataSec = append(dataSec, 0x41)
		dataSec = appendSLEB128(dataSec, 1024)
		dataSec = append(dataSec, 0x0b)
		dataSec = appendULEB128(dataSec, uint64(len(fakePcln)))
		dataSec = append(dataSec, fakePcln...)
		mod = appendWasmSection(mod, 11, dataSec)

		attr, err := AttributeWasm(mod, 10, 10)
		if err != nil {
			t.Fatal(err)
		}
		if attr.Source != "none" {
			t.Fatalf("expected mismatched pclntab to be ignored (Source=none), got %+v", attr)
		}
	})

	// Truncated import, code, and malformed name/data sections.
	t.Run("truncated sections", func(t *testing.T) {
		truncImport := appendWasmSection(append([]byte{}, wasmMagicHeader...), 2, []byte{0x01, 0x05, 'a'})
		if _, err := AttributeWasm(truncImport, 10, 10); err == nil {
			t.Error("expected error on truncated import section")
		}
		truncCode := appendWasmSection(append([]byte{}, wasmMagicHeader...), 10, []byte{0x01, 0x10, 0x00})
		if _, err := AttributeWasm(truncCode, 10, 10); err == nil {
			t.Error("expected error on truncated code section")
		}
		var mod []byte
		mod = append(mod, wasmMagicHeader...)
		mod = appendWasmSection(mod, 10, []byte{0x01, 0x01, 0x0b})
		mod = appendWasmSection(mod, 0, []byte{0x04, 'n', 'a', 'm', 'e', 0x01, 0x20, 0x01})
		if attr, err := AttributeWasm(mod, 10, 10); err != nil || attr.Source != "none" {
			t.Errorf("truncated name section = %+v, %v; want Source=none, nil", attr, err)
		}
		var modData []byte
		modData = append(modData, wasmMagicHeader...)
		modData = appendWasmSection(modData, 10, []byte{0x01, 0x01, 0x0b})
		modData = appendWasmSection(modData, 11, []byte{0x01, 0x00, 0x41})
		if attr, err := AttributeWasm(modData, 10, 10); err != nil || attr.Source != "none" {
			t.Errorf("truncated data section = %+v, %v; want Source=none, nil", attr, err)
		}
	})
}

func TestBrotliBudgetMiniGameCapAndAttributionDeltas(t *testing.T) {
	payload := bytes.Repeat([]byte("wasm-brotli-section-payload-0123456789abcdef"), 512)
	m, err := MeasureWasm(payload)
	if err != nil {
		t.Fatalf("MeasureWasm: %v", err)
	}
	if m.BrotliBytes <= 0 || m.BrotliBytes >= m.RawBytes {
		t.Fatalf("BrotliBytes = %d, expected between 1 and %d", m.BrotliBytes, m.RawBytes)
	}

	// Brotli budget violation.
	rep := EvaluateBudget(BudgetFile{
		Target:         "./internal/sizeprobe3d",
		MaxRawBytes:    m.RawBytes + 1024,
		MaxGzipBytes:   m.GzipBytes + 1024,
		MaxBrotliBytes: m.BrotliBytes - 1,
	}, m)
	if rep.Passed() || !strings.Contains(FormatBudgetReport(rep), "brotli wasm size") {
		t.Fatalf("expected brotli violation, got:\n%s", FormatBudgetReport(rep))
	}

	// Mini-game main-package cap violation on WASM budget.
	mgRep := EvaluateBudget(BudgetFile{
		Target:               "template/tap2d/template",
		MaxRawBytes:          m.RawBytes + 1024,
		MaxGzipBytes:         m.GzipBytes + 1024,
		MaxMiniGameMainBytes: m.BrotliBytes - 1,
	}, m)
	if mgRep.Passed() || !strings.Contains(FormatBudgetReport(mgRep), "mini-game main-package cap") {
		t.Fatalf("expected mini-game main-package cap violation, got:\n%s", FormatBudgetReport(mgRep))
	}

	// Attribution delta in Markdown and baseline report loading.
	base := WasmBaseline{
		Measured: Measurement{RawBytes: 10000, GzipBytes: 4000, BrotliBytes: 3000},
		Attribution: &WasmAttribution{
			Source:         "pclntab",
			TotalCodeBytes: 5000,
			TotalFunctions: 2,
			TopPackages:    []PackageSize{{Package: "pkg/a", CodeBytes: 3000, SymbolCount: 1}},
			TopSymbols:     []SymbolSize{{Name: "pkg/a.Foo", Package: "pkg/a", CodeBytes: 3000}},
		},
	}
	cur := EvaluateBudget(BudgetFile{
		Target:         "./internal/sizeprobe3d",
		MaxRawBytes:    20000,
		MaxGzipBytes:   10000,
		MaxBrotliBytes: 8000,
	}, Measurement{RawBytes: 12000, GzipBytes: 4500, BrotliBytes: 3500})
	cur.Attribution = &WasmAttribution{
		Source:         "pclntab",
		TotalCodeBytes: 6000,
		TotalFunctions: 3,
		TopPackages: []PackageSize{
			{Package: "pkg/a", CodeBytes: 3500, SymbolCount: 1},
			{Package: "pkg/b", CodeBytes: 2500, SymbolCount: 2},
		},
		TopSymbols: []SymbolSize{{Name: "pkg/a.Foo", Package: "pkg/a", CodeBytes: 3500}},
	}
	compared := CompareWasmReport(cur, base)
	if compared.Delta == nil || compared.Delta.BrotliBytes != 500 || len(compared.Delta.Packages) != 2 || compared.Delta.Packages[0].DeltaBytes != 500 {
		t.Fatalf("unexpected delta: %+v", compared.Delta)
	}
	md := FormatWasmMarkdownReport(compared)
	for _, want := range []string{
		"| Brotli `.wasm.br` |",
		"### Top Go Packages",
		"`pkg/a`",
		"+500 B (+16.67%)",
		"`pkg/b`",
		"### Top Symbols",
		"`pkg/a.Foo`",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q:\n%s", want, md)
		}
	}

	dir := t.TempDir()
	baseFile := filepath.Join(dir, "base.json")
	if err := os.WriteFile(baseFile, []byte(`{"kind":"wasm","measured":{"raw_bytes":10000,"gzip_bytes":4000,"brotli_bytes":3000},"attribution":{"source":"pclntab","total_code_bytes":5000,"total_functions":2,"top_packages":[{"package":"pkg/a","code_bytes":3000,"symbol_count":1}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadWasmBaselineReport(baseFile)
	if err != nil {
		t.Fatalf("LoadWasmBaselineReport: %v", err)
	}
	if loaded.Measured.BrotliBytes != 3000 || loaded.Attribution == nil || len(loaded.Attribution.TopPackages) != 1 {
		t.Fatalf("unexpected loaded baseline report: %+v", loaded)
	}
}
