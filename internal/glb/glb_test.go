package glb_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/glb"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestEncodeAndWritePadding(t *testing.T) {
	jsonChunk := []byte(`{"asset":{"version":"2.0"}}`) // 27 bytes -> 1 space pad -> 28 bytes
	binChunk := []byte{1, 2, 3, 4, 5}                  // 5 bytes -> 3 zero pads -> 8 bytes

	origJSON := bytes.Clone(jsonChunk)
	origBIN := bytes.Clone(binChunk)

	out, err := glb.Encode(jsonChunk, binChunk)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(jsonChunk, origJSON) || !bytes.Equal(binChunk, origBIN) {
		t.Fatal("Encode mutated input slices")
	}

	wantLen := glb.HeaderLen + glb.ChunkHdrLen + 28 + glb.ChunkHdrLen + 8
	if len(out) != wantLen {
		t.Fatalf("len(out) = %d, want %d", len(out), wantLen)
	}
	if got := binary.LittleEndian.Uint32(out[0:4]); got != glb.Magic {
		t.Fatalf("magic = 0x%x, want 0x%x", got, glb.Magic)
	}
	if got := binary.LittleEndian.Uint32(out[4:8]); got != glb.Version2 {
		t.Fatalf("version = %d, want %d", got, glb.Version2)
	}
	if got := binary.LittleEndian.Uint32(out[8:12]); int(got) != wantLen {
		t.Fatalf("totalLen = %d, want %d", got, wantLen)
	}
	if got := binary.LittleEndian.Uint32(out[12:16]); got != 28 {
		t.Fatalf("jsonLen = %d, want 28", got)
	}
	if got := binary.LittleEndian.Uint32(out[16:20]); got != glb.ChunkJSON {
		t.Fatalf("jsonType = 0x%x, want 0x%x", got, glb.ChunkJSON)
	}
	if out[20+27] != ' ' {
		t.Fatalf("json pad byte = 0x%x, want 0x20", out[20+27])
	}
	binOff := 20 + 28
	if got := binary.LittleEndian.Uint32(out[binOff : binOff+4]); got != 8 {
		t.Fatalf("binLen = %d, want 8", got)
	}
	if got := binary.LittleEndian.Uint32(out[binOff+4 : binOff+8]); got != glb.ChunkBIN {
		t.Fatalf("binType = 0x%x, want 0x%x", got, glb.ChunkBIN)
	}
	if !bytes.Equal(out[binOff+8:], []byte{1, 2, 3, 4, 5, 0, 0, 0}) {
		t.Fatalf("bin payload = %v, want [1 2 3 4 5 0 0 0]", out[binOff+8:])
	}

	var buf bytes.Buffer
	if err := glb.Write(&buf, jsonChunk, binChunk); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if !bytes.Equal(buf.Bytes(), out) {
		t.Fatal("Write output differs from Encode")
	}
}

func TestEncodeJSONOnlyOmitsBINChunk(t *testing.T) {
	jsonChunk := []byte(`{"asset":{"version":"2.0"},"scene":0,"scenes":[{}]}`)
	out, err := glb.Encode(jsonChunk, nil)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	doc, err := gltf.Load(out, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if doc.Asset.Version != "2.0" {
		t.Fatalf("version = %q, want 2.0", doc.Asset.Version)
	}
	wantJSONLen := len(jsonChunk) + (4-len(jsonChunk)%4)%4
	wantLen := glb.HeaderLen + glb.ChunkHdrLen + wantJSONLen
	if len(out) != wantLen {
		t.Fatalf("len(out) = %d, want %d (no BIN chunk)", len(out), wantLen)
	}
}

func TestWriteErrors(t *testing.T) {
	if err := glb.Write(nil, []byte(`{}`), nil); err == nil {
		t.Fatal("Write(nil) succeeded, want error")
	}
	var buf bytes.Buffer
	if err := glb.Write(&buf, nil, nil); err == nil {
		t.Fatal("Write(empty JSON) succeeded, want error")
	}
	if _, err := glb.Encode(nil, nil); err == nil {
		t.Fatal("Encode(empty JSON) succeeded, want error")
	}
	if err := glb.Write(shortWriter{}, []byte(`{}`), nil); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("Write(shortWriter) = %v, want io.ErrShortWrite", err)
	}
	if err := glb.Write(zeroWriter{}, []byte(`{}`), nil); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("Write(zeroWriter) = %v, want io.ErrShortWrite", err)
	}
	wantErr := errors.New("boom")
	if err := glb.Write(errWriter{err: wantErr}, []byte(`{}`), []byte{1}); !errors.Is(err, wantErr) {
		t.Fatalf("Write(errWriter) = %v, want %v", err, wantErr)
	}
}

func TestBufferBuilderAccessorsAndAlignment(t *testing.T) {
	var bb glb.BufferBuilder
	negZero := float32(math.Copysign(0, -1))
	tAcc := bb.AddScalars([]float32{negZero, 0.5, 1.0}, 0, true)
	pAcc := bb.AddVec3([]math3d.Vec3{{X: -1, Y: 2, Z: negZero}, {X: 3, Y: -4, Z: 5}}, glb.TargetArrayBuffer, true)
	uvAcc := bb.AddVec2([]math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 0}}, glb.TargetArrayBuffer)
	qAcc := bb.AddQuats([]math3d.Quat{{X: 0, Y: 0, Z: 0, W: 1}}, 0)
	i32Acc := bb.AddIndicesUint32([]uint32{0, 1, 2})
	i16Acc := bb.AddIndicesCompact([]uint32{0, 1, 2}, 3)

	accs := bb.Accessors()
	bvs := bb.BufferViews()
	if len(accs) != 6 || len(bvs) != 6 {
		t.Fatalf("got %d accessors and %d bufferViews, want 6 each", len(accs), len(bvs))
	}
	if accs[tAcc].Min[0] != 0 || math.Signbit(float64(accs[tAcc].Min[0])) || accs[tAcc].Max[0] != 1 {
		t.Fatalf("scalar bounds = %v..%v, want +0..1", accs[tAcc].Min, accs[tAcc].Max)
	}
	if bvs[tAcc].Target != 0 || bvs[qAcc].Target != 0 {
		t.Fatalf("animation bufferViews must omit target, got %d and %d", bvs[tAcc].Target, bvs[qAcc].Target)
	}
	if accs[pAcc].Min[0] != -1 || accs[pAcc].Min[1] != -4 || accs[pAcc].Max[0] != 3 || accs[pAcc].Max[2] != 5 {
		t.Fatalf("vec3 bounds = %v..%v", accs[pAcc].Min, accs[pAcc].Max)
	}
	if accs[uvAcc].Type != "VEC2" || accs[qAcc].Type != "VEC4" {
		t.Fatalf("unexpected types: %s, %s", accs[uvAcc].Type, accs[qAcc].Type)
	}
	if accs[i32Acc].ComponentType != glb.ComponentUnsignedInt || accs[i16Acc].ComponentType != glb.ComponentUnsignedShort {
		t.Fatalf("unexpected index component types: %d, %d", accs[i32Acc].ComponentType, accs[i16Acc].ComponentType)
	}
	for i, bv := range bvs {
		if bv.ByteOffset%4 != 0 {
			t.Errorf("bufferView %d offset %d is not 4-byte aligned", i, bv.ByteOffset)
		}
	}
	if len(bb.Bytes())%4 != 0 {
		t.Fatalf("buffer length %d is not 4-byte aligned", len(bb.Bytes()))
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) {
	if len(p) > 0 {
		return len(p) - 1, nil
	}
	return 0, nil
}

type zeroWriter struct{}

func (zeroWriter) Write([]byte) (int, error) { return 0, nil }

type errWriter struct{ err error }

func (w errWriter) Write([]byte) (int, error) { return 0, w.err }
