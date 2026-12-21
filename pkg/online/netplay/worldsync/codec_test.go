package worldsync

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestDecodeWireFrameRejectsMalformedPayloads(t *testing.T) {
	valid := encodeWireFrame(wireFrame{
		tableHash: 0x1122334455667788,
		components: []wireComponent{
			{name: "health", data: []byte(`{"hp":10}`)},
		},
	})
	if _, err := decodeWireFrame(valid); err != nil {
		t.Fatalf("valid frame failed: %v", err)
	}

	dup := encodeWireFrame(wireFrame{
		tableHash: 0x1122334455667788,
		components: []wireComponent{
			{name: "aim", data: []byte(`{"yaw":1}`)},
			{name: "aim", data: []byte(`{"yaw":2}`)},
		},
	})

	oversizedCount := make([]byte, 0, 20)
	oversizedCount = append(oversizedCount, frameMagic0, frameMagic1)
	oversizedCount = binary.LittleEndian.AppendUint64(oversizedCount, 1)
	oversizedCount = append(oversizedCount, frameHasComponents)
	oversizedCount = binary.AppendUvarint(oversizedCount, maxFrameComponents+1)

	oversizedCompLen := make([]byte, 0, 24)
	oversizedCompLen = append(oversizedCompLen, frameMagic0, frameMagic1)
	oversizedCompLen = binary.LittleEndian.AppendUint64(oversizedCompLen, 1)
	oversizedCompLen = append(oversizedCompLen, frameHasComponents)
	oversizedCompLen = binary.AppendUvarint(oversizedCompLen, 1)
	oversizedCompLen = append(oversizedCompLen, 0) // flags
	oversizedCompLen = binary.AppendUvarint(oversizedCompLen, 1)
	oversizedCompLen = append(oversizedCompLen, 'a')
	oversizedCompLen = binary.AppendUvarint(oversizedCompLen, 1<<20)

	cases := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"truncated header", valid[:5]},
		{"bad magic", append([]byte{'X', 0x01}, valid[2:]...)},
		{"unknown frame flags", func() []byte {
			b := append([]byte(nil), valid...)
			b[10] = 0x80
			return b
		}()},
		{"trailing bytes", append(append([]byte(nil), valid...), 0xff)},
		{"truncated component data", valid[:len(valid)-2]},
		{"duplicate component names", dup},
		{"oversized component count", oversizedCount},
		{"oversized component length", oversizedCompLen},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := decodeWireFrame(tc.data); !errors.Is(err, ErrMalformedPayload) {
				t.Fatalf("decodeWireFrame(%s) err = %v, want ErrMalformedPayload", tc.name, err)
			}
		})
	}
}

func TestLayoutFloatCodecsRejectNonFiniteAndOutOfRangeQuant(t *testing.T) {
	type vec3 struct {
		X, Y, Z float32
	}

	rawVec3, ok := layoutCodecFromField[vec3](netplay.LayoutField{Name: "pos", Type: "vec3"})
	if !ok {
		t.Fatal("expected vec3 layout codec")
	}

	// Reject NaN and Inf on Encode.
	for _, bad := range []vec3{
		{X: float32(math.NaN())},
		{Y: float32(math.Inf(1))},
		{Z: float32(math.Inf(-1))},
	} {
		if _, err := rawVec3.Encode(bad); !errors.Is(err, ErrMalformedPayload) {
			t.Fatalf("rawVec3.Encode(%+v) err = %v, want ErrMalformedPayload", bad, err)
		}
	}

	// Reject NaN and Inf on Decode.
	for _, bits := range []uint32{math.Float32bits(float32(math.NaN())), math.Float32bits(float32(math.Inf(1))), math.Float32bits(float32(math.Inf(-1)))} {
		var payload [12]byte
		binary.LittleEndian.PutUint32(payload[0:4], bits)
		if _, err := rawVec3.Decode(payload[:]); !errors.Is(err, ErrMalformedPayload) {
			t.Fatalf("rawVec3.Decode(0x%08x) err = %v, want ErrMalformedPayload", bits, err)
		}
	}

	// Reject out-of-range high bits in quantized payload (12-bit value packed in 2 bytes).
	minV, maxV := -100.0, 100.0
	qScalar, ok := layoutCodecFromField[float32](netplay.LayoutField{
		Name:  "yaw",
		Type:  "f32",
		Quant: &netplay.LayoutQuantization{Min: &minV, Max: &maxV, Bits: 12},
	})
	if !ok {
		t.Fatal("expected quantized f32 codec")
	}
	var highBits [2]byte
	binary.LittleEndian.PutUint16(highBits[:], 0xFFFF) // exceeds 12 bits (4095)
	if _, err := qScalar.Decode(highBits[:]); !errors.Is(err, ErrMalformedPayload) {
		t.Fatalf("qScalar.Decode(0xFFFF) err = %v, want ErrMalformedPayload", err)
	}
	// Truncated quantized payload rejected.
	if _, err := qScalar.Decode([]byte{0x01}); !errors.Is(err, ErrMalformedPayload) {
		t.Fatalf("qScalar.Decode(truncated) err = %v, want ErrMalformedPayload", err)
	}

	// Bit-packed vec3 (10-bit = 30 bits = 4 bytes) rejects non-zero padding in low 2 bits.
	qVec3, ok := layoutCodecFromField[vec3](netplay.LayoutField{
		Name:  "pos10",
		Type:  "vec3",
		Quant: &netplay.LayoutQuantization{Min: &minV, Max: &maxV, Bits: 10},
	})
	if !ok {
		t.Fatal("expected quantized vec3 codec")
	}
	encodedVec3, err := qVec3.Encode(vec3{X: 10, Y: -20, Z: 30})
	if err != nil {
		t.Fatal(err)
	}
	if len(encodedVec3) != 4 {
		t.Fatalf("bit-packed 10-bit vec3 len = %d, want 4", len(encodedVec3))
	}
	badPad := append([]byte(nil), encodedVec3...)
	badPad[3] |= 0x01 // non-zero padding bit
	if _, err := qVec3.Decode(badPad); !errors.Is(err, ErrMalformedPayload) {
		t.Fatalf("qVec3.Decode(non-zero padding) err = %v, want ErrMalformedPayload", err)
	}

	// Smallest-three quat (default 12-bit = 38 bits = 5 bytes) rejects non-finite, wrong len, and non-zero padding.
	type quat4 struct {
		X, Y, Z, W float32
	}
	qQuat, ok := layoutCodecFromField[quat4](netplay.LayoutField{Name: "rot", Type: "quat"})
	if !ok {
		t.Fatal("expected smallest-three quat codec")
	}
	if _, err := qQuat.Encode(quat4{X: float32(math.NaN()), W: 1}); !errors.Is(err, ErrMalformedPayload) {
		t.Fatalf("qQuat.Encode(NaN) err = %v, want ErrMalformedPayload", err)
	}
	encQ, err := qQuat.Encode(quat4{X: 0, Y: 0, Z: 0, W: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(encQ) != 5 {
		t.Fatalf("default 12-bit smallest-three quat len = %d, want 5", len(encQ))
	}
	badQPad := append([]byte(nil), encQ...)
	badQPad[4] |= 0x01 // non-zero padding bit
	if _, err := qQuat.Decode(badQPad); !errors.Is(err, ErrMalformedPayload) {
		t.Fatalf("qQuat.Decode(non-zero padding) err = %v, want ErrMalformedPayload", err)
	}

	// WireFormatV2 ordinal frame rejects duplicate and out-of-range ordinals.
	dupOrd := encodeWireFrame(wireFrame{
		version:   WireFormatV2,
		tableHash: 0x1122334455667788,
		components: []wireComponent{
			{ordinal: 0, data: []byte{1}},
			{ordinal: 0, data: []byte{2}},
		},
	})
	if _, err := decodeWireFrame(dupOrd); !errors.Is(err, ErrMalformedPayload) {
		t.Fatalf("v2 duplicate ordinal err = %v, want ErrMalformedPayload", err)
	}
	var outFrame wireFrame
	outOfRange := encodeWireFrame(wireFrame{
		version:   WireFormatV2,
		tableHash: 0x1122334455667788,
		components: []wireComponent{
			{ordinal: 3, data: []byte{1}},
		},
	})
	specs := []*syncedComponent{{name: "a", ordinal: 0}}
	if err := decodeWireFrameInto(outOfRange, &outFrame, specs, nil, nil, nil, true); !errors.Is(err, ErrMalformedPayload) {
		t.Fatalf("v2 out-of-range ordinal err = %v, want ErrMalformedPayload", err)
	}
}

func TestBlendFloat64AndSlerpQuatEdgeCases(t *testing.T) {
	// NaN / Inf safety in linear & angle blending.
	if v := blendFloat64(math.NaN(), 10, 0.5, false); v != 10 {
		t.Fatalf("blendFloat64(NaN, 10) = %v, want 10", v)
	}
	if v := blendFloat64(5, math.Inf(1), 0.5, false); v != 5 {
		t.Fatalf("blendFloat64(5, +Inf) = %v, want 5", v)
	}
	if v := blendFloat64(math.NaN(), math.Inf(-1), 0.5, false); v != 0 {
		t.Fatalf("blendFloat64(NaN, -Inf) = %v, want 0", v)
	}
	if v := blendFloat64(1, 3, math.NaN(), false); v != 1 {
		t.Fatalf("blendFloat64(alpha=NaN) = %v, want 1", v)
	}
	if v := blendFloat64(1, 3, -5, false); v != 1 {
		t.Fatalf("blendFloat64(alpha=-5) = %v, want 1", v)
	}
	if v := blendFloat64(1, 3, 5, false); v != 3 {
		t.Fatalf("blendFloat64(alpha=5) = %v, want 3", v)
	}

	// Shortest-arc quaternion slerp including antipodal hemisphere flip and NaN handling.
	type quat struct {
		X, Y, Z, W float32
	}
	slerp := buildDefaultInterpolator[quat](InterpolateSlerp)
	if slerp == nil {
		t.Fatal("expected slerp interpolator for 4-float struct")
	}
	// Identity (0,0,0,1) to 90deg around Z (0,0,sin(45),cos(45)) negated (-0,-0,-sin(45),-cos(45)).
	a := quat{0, 0, 0, 1}
	s45 := float32(math.Sin(math.Pi / 4))
	c45 := float32(math.Cos(math.Pi / 4))
	bNeg := quat{0, 0, -s45, -c45}
	mid := slerp(a, bNeg, 0.5)
	wantSin := math.Sin(math.Pi / 8)
	wantCos := math.Cos(math.Pi / 8)
	if math.Abs(float64(mid.Z)-wantSin) > 1e-4 || math.Abs(float64(mid.W)-wantCos) > 1e-4 {
		t.Fatalf("slerp midpoint = %+v, want Z=%v W=%v", mid, wantSin, wantCos)
	}
	// NaN quaternion falls back to finite peer without producing NaN.
	safe := slerp(quat{X: float32(math.NaN())}, a, 0.5)
	if math.IsNaN(float64(safe.X)) || safe.W != 1 {
		t.Fatalf("slerp(NaN, identity) = %+v, want identity", safe)
	}
}

func TestWorldMirrorRejectsMalformedJSONOnInterpolatedComponent(t *testing.T) {
	type pos struct {
		X float32 `json:"x"`
		Y float32 `json:"y"`
	}

	cases := []struct {
		name string
		json string
	}{
		{"invalid syntax", `{"x":`},
		{"null into struct", `null`},
		{"unknown JSON field", `{"x":1,"y":2,"extra":99}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
			srvTx := hub.AddPeer(1)
			cliTx := hub.AddPeer(2)

			cliWorld := entities.NewWorld()
			if err := entities.RegisterCodec[pos](cliWorld, "pos"); err != nil {
				t.Fatal(err)
			}
			prefab := entities.NewPrefab("unit")
			entities.With(prefab, pos{X: 1, Y: 2})

			mirror, err := NewWorldMirror(netplay.NewClientWorld(cliTx, 1), cliWorld, ReplicatorConfig{
				Prefabs: map[uint16]*entities.Prefab{1: prefab},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer mirror.Close()
			if err := Sync[pos](mirror, Always, Interpolate[pos]()); err != nil {
				t.Fatal(err)
			}

			badProps := encodeWireFrame(wireFrame{
				tableHash: mirror.TableHash(),
				components: []wireComponent{
					{name: "pos", binary: false, data: []byte(tc.json)},
				},
			})

			srvNet := netplay.NewServerWorld(srvTx)
			srvNet.Spawn(netplay.EntityState{
				ComponentState: netplay.ComponentState{
					Kind:  1,
					Props: badProps,
				},
			})
			_ = srvNet.Step(1)
			hub.Advance(time.Millisecond)

			if err := mirror.Poll(); err == nil {
				t.Fatalf("expected error for malformed JSON %q on interpolated component", tc.json)
			}
			if mirror.Count() != 0 || cliWorld.Count() != 0 {
				t.Fatalf("malformed JSON leaked entity: mirror=%d world=%d", mirror.Count(), cliWorld.Count())
			}
		})
	}
}
