package sizecheck

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	// DefaultTopWasmPackages is the default number of largest Go packages reported by AttributeWasm.
	DefaultTopWasmPackages = 15
	// DefaultTopWasmSymbols is the default number of largest Go symbols reported by AttributeWasm.
	DefaultTopWasmSymbols = 10
)

// ErrNotWasm is returned by AttributeWasm when the input does not start with the WebAssembly binary magic header.
var ErrNotWasm = errors.New("sizecheck: input is not a WebAssembly binary")

// PackageSize reports the attributed WebAssembly code bytes and function count for one Go package.
type PackageSize struct {
	Package     string `json:"package"`
	CodeBytes   int64  `json:"code_bytes"`
	SymbolCount int    `json:"symbol_count"`
}

// SymbolSize reports the attributed WebAssembly code bytes for one function symbol.
type SymbolSize struct {
	Name      string `json:"name"`
	Package   string `json:"package"`
	CodeBytes int64  `json:"code_bytes"`
}

// PackageSizeDelta reports the byte change of one Go package against a baseline attribution.
type PackageSizeDelta struct {
	Package           string `json:"package"`
	CodeBytes         int64  `json:"code_bytes"`
	BaselineCodeBytes int64  `json:"baseline_code_bytes"`
	DeltaBytes        int64  `json:"delta_bytes"`
}

// SymbolSizeDelta reports the byte change of one function symbol against a baseline attribution.
type SymbolSizeDelta struct {
	Name              string `json:"name"`
	Package           string `json:"package"`
	CodeBytes         int64  `json:"code_bytes"`
	BaselineCodeBytes int64  `json:"baseline_code_bytes"`
	DeltaBytes        int64  `json:"delta_bytes"`
}

// WasmAttribution holds deterministic per-package and top-symbol code-size attribution parsed from a WebAssembly binary.
type WasmAttribution struct {
	// Source names how function symbols were recovered: "pclntab", "name_section", or "none".
	Source string `json:"source"`
	// TotalCodeBytes is the sum of defined function body sizes in the WASM code section.
	TotalCodeBytes int64 `json:"total_code_bytes"`
	// TotalDataBytes is the total payload length of the WASM data section.
	TotalDataBytes int64 `json:"total_data_bytes"`
	// TotalFunctions is the number of defined functions in the WASM code section.
	TotalFunctions int `json:"total_functions"`
	// TopPackages lists the largest packages sorted deterministically by CodeBytes descending, then Package ascending.
	TopPackages []PackageSize `json:"top_packages,omitempty"`
	// TopSymbols lists the largest symbols sorted deterministically by CodeBytes descending, then Name ascending.
	TopSymbols []SymbolSize `json:"top_symbols,omitempty"`
}

var (
	wasmMagicHeader = []byte{0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00}
	// Go 1.20+ pclntab magic header: 0xfffffff1, pad=0, pad=0, minLC=1 (wasm), ptrSize=8 (wasm).
	go120PclntabMagic = []byte{0xf1, 0xff, 0xff, 0xff, 0x00, 0x00, 0x01, 0x08}
)

type wasmDataSegment struct {
	addr int64
	data []byte
}

// AttributeWasm parses a WebAssembly module in pure Go and attributes function code bytes
// to Go packages and top symbols. It recovers unmangled Go symbol names from the embedded
// Go 1.20+ pclntab inside the WASM data section (which remains intact even in stripped
// `-ldflags="-s -w"` release builds), falling back to the WASM custom "name" section when
// no Go pclntab is present.
//
// If topPackages <= 0, DefaultTopWasmPackages is used; if topSymbols <= 0, DefaultTopWasmSymbols is used.
func AttributeWasm(wasm []byte, topPackages, topSymbols int) (WasmAttribution, error) {
	if len(wasm) < len(wasmMagicHeader) || !bytes.Equal(wasm[:len(wasmMagicHeader)], wasmMagicHeader) {
		return WasmAttribution{}, ErrNotWasm
	}
	if topPackages <= 0 {
		topPackages = DefaultTopWasmPackages
	}
	if topSymbols <= 0 {
		topSymbols = DefaultTopWasmSymbols
	}

	pos := len(wasmMagicHeader)
	var (
		importedFuncs int
		codeSizes     []int64
		totalCode     int64
		totalData     int64
		dataSegs      []wasmDataSegment
		nameSection   map[uint64]string
	)

	for pos < len(wasm) {
		secID := wasm[pos]
		pos++
		secLen, nextPos, err := readULEB128(wasm, pos)
		if err != nil {
			return WasmAttribution{}, fmt.Errorf("sizecheck: wasm section %d length: %w", secID, err)
		}
		if secLen > uint64(len(wasm)-nextPos) {
			return WasmAttribution{}, fmt.Errorf("sizecheck: wasm section %d truncated (need %d bytes, have %d)", secID, secLen, len(wasm)-nextPos)
		}
		secBody := wasm[nextPos : nextPos+int(secLen)]
		pos = nextPos + int(secLen)

		switch secID {
		case 0: // custom section
			if ns, ok := parseWasmNameSection(secBody); ok {
				nameSection = ns
			}
		case 2: // import section
			n, err := countWasmImportedFuncs(secBody)
			if err != nil {
				return WasmAttribution{}, fmt.Errorf("sizecheck: wasm import section: %w", err)
			}
			importedFuncs = n
		case 10: // code section
			sizes, total, err := parseWasmCodeSection(secBody)
			if err != nil {
				return WasmAttribution{}, fmt.Errorf("sizecheck: wasm code section: %w", err)
			}
			codeSizes = sizes
			totalCode = total
		case 11: // data section
			totalData = int64(len(secBody))
			segs, err := parseWasmDataSection(secBody)
			if err == nil {
				dataSegs = segs
			}
		}
	}

	attr := WasmAttribution{
		Source:         "none",
		TotalCodeBytes: totalCode,
		TotalDataBytes: totalData,
		TotalFunctions: len(codeSizes),
	}
	if len(codeSizes) == 0 {
		return attr, nil
	}

	var funcNames []string
	if names := extractPclntabFuncNames(dataSegs, len(wasm), len(codeSizes)); len(names) > 0 {
		attr.Source = "pclntab"
		funcNames = names
	} else if len(nameSection) > 0 {
		attr.Source = "name_section"
		funcNames = make([]string, len(codeSizes))
		for i := range codeSizes {
			if name, ok := nameSection[uint64(importedFuncs)+uint64(i)]; ok {
				funcNames[i] = name
			}
		}
	} else {
		return attr, nil
	}

	type pkgAgg struct {
		bytes int64
		count int
	}
	byPkg := make(map[string]*pkgAgg)
	syms := make([]SymbolSize, 0, len(codeSizes))

	for i, sz := range codeSizes {
		name := ""
		if i < len(funcNames) {
			name = funcNames[i]
		}
		if name == "" {
			name = fmt.Sprintf("<func#%d>", importedFuncs+i)
		}
		pkg := PackageFromSymbol(name)
		agg := byPkg[pkg]
		if agg == nil {
			agg = &pkgAgg{}
			byPkg[pkg] = agg
		}
		agg.bytes += sz
		agg.count++
		syms = append(syms, SymbolSize{Name: name, Package: pkg, CodeBytes: sz})
	}

	pkgs := make([]PackageSize, 0, len(byPkg))
	for pkg, agg := range byPkg {
		pkgs = append(pkgs, PackageSize{
			Package:     pkg,
			CodeBytes:   agg.bytes,
			SymbolCount: agg.count,
		})
	}
	slices.SortFunc(pkgs, func(a, b PackageSize) int {
		if a.CodeBytes != b.CodeBytes {
			if a.CodeBytes > b.CodeBytes {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Package, b.Package)
	})
	if len(pkgs) > topPackages {
		pkgs = pkgs[:topPackages]
	}

	slices.SortFunc(syms, func(a, b SymbolSize) int {
		if a.CodeBytes != b.CodeBytes {
			if a.CodeBytes > b.CodeBytes {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	if len(syms) > topSymbols {
		syms = syms[:topSymbols]
	}

	attr.TopPackages = pkgs
	attr.TopSymbols = syms
	return attr, nil
}

// PackageFromSymbol extracts the Go import path or runtime category from a Go symbol name.
func PackageFromSymbol(sym string) string {
	sym = strings.TrimSpace(sym)
	if sym == "" {
		return "<unknown>"
	}
	if strings.HasPrefix(sym, "type:") {
		return "type:"
	}
	if strings.HasPrefix(sym, "go:") {
		return "go:"
	}
	if strings.HasPrefix(sym, "<") {
		return "<unnamed>"
	}
	// Strip generic type arguments before scanning for path separators, because type arguments
	// can contain full import paths with slashes (e.g. slices.SortFunc[github.com/a/b.T]).
	head := sym
	if idx := strings.IndexByte(head, '['); idx >= 0 {
		head = head[:idx]
	}
	if head == "" {
		return "<unknown>"
	}
	lastSlash := strings.LastIndexByte(head, '/')
	rest := head
	prefixLen := 0
	if lastSlash >= 0 {
		rest = head[lastSlash+1:]
		prefixLen = lastSlash + 1
	}
	dot := strings.IndexByte(rest, '.')
	if dot <= 0 {
		return head
	}
	return head[:prefixLen+dot]
}

func computePackageDeltas(cur, base []PackageSize) []PackageSizeDelta {
	if len(cur) == 0 && len(base) == 0 {
		return nil
	}
	baseByPkg := make(map[string]int64, len(base))
	for _, p := range base {
		baseByPkg[p.Package] = p.CodeBytes
	}
	out := make([]PackageSizeDelta, 0, len(cur))
	for _, p := range cur {
		b := baseByPkg[p.Package]
		out = append(out, PackageSizeDelta{
			Package:           p.Package,
			CodeBytes:         p.CodeBytes,
			BaselineCodeBytes: b,
			DeltaBytes:        p.CodeBytes - b,
		})
	}
	return out
}

func computeSymbolDeltas(cur, base []SymbolSize) []SymbolSizeDelta {
	if len(cur) == 0 && len(base) == 0 {
		return nil
	}
	baseBySym := make(map[string]int64, len(base))
	for _, s := range base {
		baseBySym[s.Name] = s.CodeBytes
	}
	out := make([]SymbolSizeDelta, 0, len(cur))
	for _, s := range cur {
		b := baseBySym[s.Name]
		out = append(out, SymbolSizeDelta{
			Name:              s.Name,
			Package:           s.Package,
			CodeBytes:         s.CodeBytes,
			BaselineCodeBytes: b,
			DeltaBytes:        s.CodeBytes - b,
		})
	}
	return out
}

func readULEB128(data []byte, pos int) (uint64, int, error) {
	var val uint64
	var shift uint
	for {
		if pos >= len(data) {
			return 0, pos, errors.New("unexpected EOF in ULEB128")
		}
		b := data[pos]
		pos++
		if shift == 63 && b > 1 {
			return 0, pos, errors.New("ULEB128 overflow")
		}
		val |= uint64(b&0x7f) << shift
		if b&0x80 == 0 {
			return val, pos, nil
		}
		shift += 7
		if shift >= 64 {
			return 0, pos, errors.New("ULEB128 overflow")
		}
	}
}

func readSLEB128(data []byte, pos int) (int64, int, error) {
	var val int64
	var shift uint
	for {
		if pos >= len(data) {
			return 0, pos, errors.New("unexpected EOF in SLEB128")
		}
		b := data[pos]
		pos++
		if shift == 63 && b != 0x00 && b != 0x7f {
			return 0, pos, errors.New("SLEB128 overflow")
		}
		val |= int64(b&0x7f) << shift
		shift += 7
		if b&0x80 == 0 {
			if shift < 64 && (b&0x40) != 0 {
				val |= -(int64(1) << shift)
			}
			return val, pos, nil
		}
		if shift >= 64 {
			return 0, pos, errors.New("SLEB128 overflow")
		}
	}
}

func countWasmImportedFuncs(sec []byte) (int, error) {
	cnt, p, err := readULEB128(sec, 0)
	if err != nil {
		return 0, err
	}
	funcs := 0
	for range cnt {
		// module name
		ml, next, err := readULEB128(sec, p)
		if err != nil || ml > uint64(len(sec)-next) {
			return 0, errors.New("truncated import module name")
		}
		p = next + int(ml)
		// field name
		fl, next, err := readULEB128(sec, p)
		if err != nil || fl > uint64(len(sec)-next) {
			return 0, errors.New("truncated import field name")
		}
		p = next + int(fl)
		if p >= len(sec) {
			return 0, errors.New("truncated import descriptor")
		}
		kind := sec[p]
		p++
		switch kind {
		case 0x00: // func
			if _, p, err = readULEB128(sec, p); err != nil {
				return 0, err
			}
			funcs++
		case 0x01: // table: elemtype + limits
			if p >= len(sec) {
				return 0, errors.New("truncated table import")
			}
			p++
			if p, err = skipWasmLimits(sec, p); err != nil {
				return 0, err
			}
		case 0x02: // memory: limits
			if p, err = skipWasmLimits(sec, p); err != nil {
				return 0, err
			}
		case 0x03: // global: valtype + mutability
			if p+2 > len(sec) {
				return 0, errors.New("truncated global import")
			}
			p += 2
		case 0x04: // tag: attribute + typeidx
			if p >= len(sec) {
				return 0, errors.New("truncated tag import")
			}
			p++
			if _, p, err = readULEB128(sec, p); err != nil {
				return 0, err
			}
		default:
			return 0, fmt.Errorf("unknown import kind 0x%02x", kind)
		}
	}
	return funcs, nil
}

func skipWasmLimits(sec []byte, p int) (int, error) {
	if p >= len(sec) {
		return p, errors.New("truncated limits")
	}
	flags := sec[p]
	p++
	var err error
	if _, p, err = readULEB128(sec, p); err != nil {
		return p, err
	}
	if flags&0x01 != 0 {
		if _, p, err = readULEB128(sec, p); err != nil {
			return p, err
		}
	}
	return p, nil
}

func parseWasmCodeSection(sec []byte) ([]int64, int64, error) {
	cnt, p, err := readULEB128(sec, 0)
	if err != nil {
		return nil, 0, err
	}
	if cnt > uint64(len(sec)) {
		return nil, 0, fmt.Errorf("unreasonable function count %d", cnt)
	}
	sizes := make([]int64, 0, cnt)
	var total int64
	for range cnt {
		entryStart := p
		bodyLen, next, err := readULEB128(sec, p)
		if err != nil {
			return nil, 0, err
		}
		if bodyLen > uint64(len(sec)-next) {
			return nil, 0, errors.New("truncated function body")
		}
		p = next + int(bodyLen)
		sz := int64(p - entryStart)
		sizes = append(sizes, sz)
		total += sz
	}
	return sizes, total, nil
}

func parseWasmNameSection(sec []byte) (map[uint64]string, bool) {
	nameLen, p, err := readULEB128(sec, 0)
	if err != nil || nameLen > uint64(len(sec)-p) {
		return nil, false
	}
	if string(sec[p:p+int(nameLen)]) != "name" {
		return nil, false
	}
	p += int(nameLen)
	names := make(map[uint64]string)
	for p < len(sec) {
		subID := sec[p]
		p++
		subLen, next, err := readULEB128(sec, p)
		if err != nil || subLen > uint64(len(sec)-next) {
			break
		}
		sub := sec[next : next+int(subLen)]
		p = next + int(subLen)
		if subID != 1 { // subsection 1: function names
			continue
		}
		cnt, q, err := readULEB128(sub, 0)
		if err != nil {
			break
		}
		for range cnt {
			fidx, q2, err := readULEB128(sub, q)
			if err != nil {
				break
			}
			fnLen, q3, err := readULEB128(sub, q2)
			if err != nil || fnLen > uint64(len(sub)-q3) {
				break
			}
			names[fidx] = string(sub[q3 : q3+int(fnLen)])
			q = q3 + int(fnLen)
		}
	}
	return names, len(names) > 0
}

func parseWasmDataSection(sec []byte) ([]wasmDataSegment, error) {
	cnt, p, err := readULEB128(sec, 0)
	if err != nil {
		return nil, err
	}
	if cnt > uint64(len(sec)) {
		return nil, errors.New("unreasonable data segment count")
	}
	segs := make([]wasmDataSegment, 0, cnt)
	for range cnt {
		flags, next, err := readULEB128(sec, p)
		if err != nil {
			return nil, err
		}
		p = next
		switch flags {
		case 0: // active, memory 0
			if p >= len(sec) {
				return nil, errors.New("truncated data segment offset expr")
			}
			var addr int64
			switch sec[p] {
			case 0x41: // i32.const
				p++
				addr, p, err = readSLEB128(sec, p)
				if err != nil {
					return nil, err
				}
			case 0x42: // i64.const
				p++
				addr, p, err = readSLEB128(sec, p)
				if err != nil {
					return nil, err
				}
			default:
				return nil, fmt.Errorf("unsupported data offset opcode 0x%02x", sec[p])
			}
			if p >= len(sec) || sec[p] != 0x0b {
				return nil, errors.New("missing end opcode in data offset expr")
			}
			p++
			slen, next, err := readULEB128(sec, p)
			if err != nil || slen > uint64(len(sec)-next) {
				return nil, errors.New("truncated active data segment")
			}
			segs = append(segs, wasmDataSegment{addr: addr, data: sec[next : next+int(slen)]})
			p = next + int(slen)
		case 1: // passive
			slen, next, err := readULEB128(sec, p)
			if err != nil || slen > uint64(len(sec)-next) {
				return nil, errors.New("truncated passive data segment")
			}
			p = next + int(slen)
		default:
			return nil, fmt.Errorf("unsupported data segment flags %d", flags)
		}
	}
	return segs, nil
}

// extractPclntabFuncNames reconstructs the active WASM linear memory image (within a safe cap)
// and parses Go 1.20+ pclntab (magic 0xfffffff1) to recover the ordered list of Go function names.
func extractPclntabFuncNames(segs []wasmDataSegment, wasmLen, expectedFuncs int) []string {
	if len(segs) == 0 {
		return nil
	}
	maxCap := int64(wasmLen) * 4
	if maxCap < 16<<20 {
		maxCap = 16 << 20
	}
	if maxCap > 256<<20 {
		maxCap = 256 << 20
	}
	var maxEnd int64
	for _, s := range segs {
		if s.addr < 0 || s.addr > maxCap || int64(len(s.data)) > maxCap-s.addr {
			return nil
		}
		end := s.addr + int64(len(s.data))
		if end > maxEnd {
			maxEnd = end
		}
	}
	if maxEnd <= 0 {
		return nil
	}
	mem := make([]byte, maxEnd)
	for _, s := range segs {
		copy(mem[s.addr:], s.data)
	}
	return parseGo120PclntabFuncNames(mem, expectedFuncs)
}

func parseGo120PclntabFuncNames(mem []byte, expectedFuncs int) []string {
	// Search for a valid Go 1.20+ pclntab header (72 bytes: 8-byte magic/meta + eight uint64 offsets).
	// Requiring nfunc == expectedFuncs avoids false positives from magic bytes inside user data.
	offset := 0
	for {
		rel := bytes.Index(mem[offset:], go120PclntabMagic)
		if rel < 0 {
			return nil
		}
		idx := offset + rel
		offset = idx + 1
		if idx+72 > len(mem) {
			return nil
		}
		nfunc := binary.LittleEndian.Uint64(mem[idx+8:])
		funcnameOff := binary.LittleEndian.Uint64(mem[idx+32:])
		pclnOff := binary.LittleEndian.Uint64(mem[idx+64:])
		if nfunc == 0 || nfunc > 1<<20 {
			continue
		}
		if expectedFuncs > 0 && nfunc != uint64(expectedFuncs) {
			continue
		}
		if funcnameOff >= uint64(len(mem)-idx) || pclnOff >= uint64(len(mem)-idx) {
			continue
		}
		fnBase := idx + int(funcnameOff)
		pclnBase := idx + int(pclnOff)
		// functab holds nfunc entries of (entryOff uint32, funcOff uint32).
		if nfunc*8 > uint64(len(mem)-pclnBase) {
			continue
		}
		names := make([]string, 0, nfunc)
		valid := true
		for i := range nfunc {
			funcOff := binary.LittleEndian.Uint32(mem[pclnBase+int(i)*8+4:])
			// _func starts with entryOff (uint32) followed by nameOff (int32).
			if uint64(funcOff)+8 > uint64(len(mem)-pclnBase) {
				valid = false
				break
			}
			nameOff := int32(binary.LittleEndian.Uint32(mem[pclnBase+int(funcOff)+4:]))
			if nameOff < 0 || int(nameOff) >= len(mem)-fnBase {
				valid = false
				break
			}
			start := fnBase + int(nameOff)
			nul := bytes.IndexByte(mem[start:], 0)
			if nul < 0 {
				valid = false
				break
			}
			names = append(names, string(mem[start:start+nul]))
		}
		if valid && len(names) == int(nfunc) {
			return names
		}
	}
}
