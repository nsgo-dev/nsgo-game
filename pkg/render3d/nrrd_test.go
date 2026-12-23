package render3d_test

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func gzipBytes(t testing.TB, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeNRRDVolumeBytes(t testing.TB, nrrdType, encoding, endian string, nx, ny, nz int, rawPayload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "NRRD0004\n# test volume\ntype: %s\ndimension: 3\nsizes: %d %d %d\n", nrrdType, nx, ny, nz)
	if endian != "" {
		fmt.Fprintf(&buf, "endian: %s\n", endian)
	}
	fmt.Fprintf(&buf, "encoding: %s\n", encoding)
	fmt.Fprintf(&buf, "space: left-posterior-superior\n")
	fmt.Fprintf(&buf, "space origin: (10.5,-20,30.25)\n")
	fmt.Fprintf(&buf, "space directions: (0.5,0,0) (0,2.0,0) (0,0,1.5)\n")
	fmt.Fprintf(&buf, "modality:=CT\n\n")
	if encoding == "gzip" || encoding == "gz" {
		buf.Write(gzipBytes(t, rawPayload))
	} else {
		buf.Write(rawPayload)
	}
	return buf.Bytes()
}

func TestLoadNRRDTypesEncodingsAndGPUUpload(t *testing.T) {
	// 2x2x2 volume (8 voxels: values 0..7)
	t.Run("raw_uint8_and_metadata", func(t *testing.T) {
		raw := []byte{0, 32, 64, 96, 128, 160, 192, 255}
		data := makeNRRDVolumeBytes(t, "uint8", "raw", "", 2, 2, 2, raw)
		vol, err := render3d.LoadNRRDBytes(data)
		if err != nil {
			t.Fatalf("LoadNRRDBytes(uint8 raw): %v", err)
		}
		if err := vol.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		if vol.Version != 4 || vol.Sizes != [3]int{2, 2, 2} || vol.Type != render3d.NRRDUint8 {
			t.Fatalf("unexpected header: %+v", vol)
		}
		if vol.Space != "left-posterior-superior" || !vol.HasSpaceOrigin || vol.SpaceOrigin != [3]float64{10.5, -20, 30.25} {
			t.Errorf("unexpected space metadata: space=%q origin=%v", vol.Space, vol.SpaceOrigin)
		}
		if vol.Spacings != [3]float64{0.5, 2.0, 1.5} {
			t.Errorf("Spacings = %v, want [0.5 2.0 1.5]", vol.Spacings)
		}
		if vol.Metadata["modality"] != "CT" {
			t.Errorf("Metadata[modality] = %q, want CT", vol.Metadata["modality"])
		}
		if vol.At(1, 1, 1) != 255 || vol.At(0, 0, 0) != 0 || vol.MinValue != 0 || vol.MaxValue != 255 {
			t.Errorf("unexpected voxel values: min=%v max=%v corner=%v", vol.MinValue, vol.MaxValue, vol.At(1, 1, 1))
		}
		// Trilinear sample at volume center should average all 8 corners.
		mid := vol.SampleTrilinear(0.5, 0.5, 0.5)
		wantMid := float32(0+32+64+96+128+160+192+255) / 8.0
		if !(math.Abs(float64(mid-wantMid)) <= 1e-3) {
			t.Errorf("SampleTrilinear(0.5,0.5,0.5) = %v, want %v", mid, wantMid)
		}
		r8, err := vol.ToR8(0, 0)
		if err != nil || !bytes.Equal(r8, raw) {
			t.Errorf("ToR8 mismatch: got %v want %v err=%v", r8, raw, err)
		}
		r16f, err := vol.ToR16F()
		if err != nil || len(r16f) != 16 {
			t.Errorf("ToR16F len=%d err=%v", len(r16f), err)
		}
		r32f, err := vol.ToR32F()
		if err != nil || len(r32f) != 32 {
			t.Errorf("ToR32F len=%d err=%v", len(r32f), err)
		}
		grid, err := vol.ToDensityGrid(0, 255)
		if err != nil || grid.NX != 2 || grid.NY != 2 || grid.NZ != 2 || grid.Density[7] != 1 {
			t.Errorf("ToDensityGrid unexpected: %+v err=%v", grid, err)
		}
	})

	t.Run("gzip_int16_big_endian_and_float32_little_endian", func(t *testing.T) {
		var raw16 bytes.Buffer
		vals16 := []int16{-1000, -500, 0, 250, 500, 1000, 2000, 3000}
		for _, v := range vals16 {
			_ = binary.Write(&raw16, binary.BigEndian, v)
		}
		data16 := makeNRRDVolumeBytes(t, "short", "gzip", "big", 2, 2, 2, raw16.Bytes())
		vol16, err := render3d.LoadNRRD(bytes.NewReader(data16))
		if err != nil {
			t.Fatalf("LoadNRRD(int16 gzip big): %v", err)
		}
		if vol16.MinValue != -1000 || vol16.MaxValue != 3000 || vol16.At(0, 0, 0) != -1000 || vol16.At(1, 1, 1) != 3000 {
			t.Errorf("int16 values unexpected: min=%v max=%v data=%v", vol16.MinValue, vol16.MaxValue, vol16.Data)
		}

		var rawF32 bytes.Buffer
		valsF := []float32{0.0, 0.25, 0.5, 0.75, 1.0, 1.5, 2.0, 4.0}
		for _, v := range valsF {
			_ = binary.Write(&rawF32, binary.LittleEndian, v)
		}
		dataF := makeNRRDVolumeBytes(t, "float", "gz", "little", 2, 2, 2, rawF32.Bytes())
		volF, err := render3d.LoadNRRDBytes(dataF)
		if err != nil {
			t.Fatalf("LoadNRRDBytes(float32 gz): %v", err)
		}
		if volF.At(1, 1, 1) != 4.0 || volF.At(1, 0, 0) != 0.25 {
			t.Errorf("float32 values unexpected: %v", volF.Data)
		}
	})

	t.Run("ascii_and_additional_scalar_types", func(t *testing.T) {
		ascii := "NRRD0001\ntype: uint16\ndimension: 3\nsizes: 2 1 2\nencoding: ascii\nspacings: 1.0 2.0 3.0\n\n10 20\n30 40\n"
		vol, err := render3d.LoadNRRDBytes([]byte(ascii))
		if err != nil {
			t.Fatalf("LoadNRRDBytes(ascii): %v", err)
		}
		if vol.At(0, 0, 0) != 10 || vol.At(1, 0, 1) != 40 || vol.Spacings != [3]float64{1, 2, 3} {
			t.Errorf("ascii volume unexpected: %+v", vol)
		}

		// float64 + int32 + uint32 + int8 smoke checks.
		var raw64 bytes.Buffer
		_ = binary.Write(&raw64, binary.LittleEndian, float64(123.5))
		v64, err := render3d.LoadNRRDBytes(makeNRRDVolumeBytes(t, "double", "raw", "little", 1, 1, 1, raw64.Bytes()))
		if err != nil || v64.At(0, 0, 0) != 123.5 {
			t.Fatalf("float64 NRRD failed: vol=%+v err=%v", v64, err)
		}
	})

	t.Run("detached_nhdr_and_singleton_4d", func(t *testing.T) {
		nhdr := "NRRD0004\ntype: uint8\ndimension: 4\nsizes: 1 2 2 2\nencoding: raw\ndata file: voxels.raw\n"
		raw := []byte{1, 2, 3, 4, 5, 6, 7, 8}
		fsys := fstest.MapFS{
			"vol/scan.nhdr":  {Data: []byte(nhdr)},
			"vol/voxels.raw": {Data: raw},
		}
		vol, err := render3d.LoadNRRDFS(fsys, "vol/scan.nhdr")
		if err != nil {
			t.Fatalf("LoadNRRDFS: %v", err)
		}
		if vol.Sizes != [3]int{2, 2, 2} || vol.At(1, 1, 1) != 8 {
			t.Errorf("detached 4D singleton volume unexpected: sizes=%v data=%v", vol.Sizes, vol.Data)
		}
	})

	t.Run("space_directions_with_spaces_and_trilinear_edge_cases", func(t *testing.T) {
		hdr := "NRRD0004\ntype: uint8\ndimension: 3\nsizes: 1 1 1\nencoding: raw\nspace: RAS\nspace directions: (1.5, 0, 0) (0, 2.5, 0) (0, 0, 3.5)\n\n\x2a"
		vol, err := render3d.LoadNRRDBytes([]byte(hdr))
		if err != nil {
			t.Fatalf("LoadNRRDBytes(spaced tuples): %v", err)
		}
		if !vol.HasSpaceDirs || vol.Spacings != [3]float64{1.5, 2.5, 3.5} {
			t.Errorf("spaced directions unexpected: has=%v spacings=%v dirs=%v", vol.HasSpaceDirs, vol.Spacings, vol.SpaceDirections)
		}
		if got := vol.SampleTrilinear(0.5, 0.5, 0.5); got != 42 {
			t.Errorf("1x1x1 SampleTrilinear = %v, want 42", got)
		}
		if got := vol.SampleTrilinear(float32(math.NaN()), float32(math.NaN()), float32(math.NaN())); got != 42 {
			t.Errorf("1x1x1 SampleTrilinear(NaN) = %v, want 42", got)
		}

		// Overflowing manually constructed volume must report VoxelCount() == 0 without panicking.
		ovfVol := &render3d.NRRDVolume{Sizes: [3]int{1_000_000, 1_000_000, 1_000_000}}
		if vc := ovfVol.VoxelCount(); vc != 0 {
			t.Errorf("overflow VoxelCount() = %d, want 0", vc)
		}
		if got := ovfVol.SampleTrilinear(0.5, 0.5, 0.5); got != 0 {
			t.Errorf("overflow SampleTrilinear = %v, want 0", got)
		}
	})

	t.Run("upload_gpu_texture3d", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth32Float)
		defer sr.Close()
		dev := sr.Device()

		raw := []byte{0, 64, 128, 192, 255, 200, 100, 50}
		vol, err := render3d.LoadNRRDBytes(makeNRRDVolumeBytes(t, "uint8", "raw", "", 2, 2, 2, raw))
		if err != nil {
			t.Fatal(err)
		}

		texR8, err := render3d.UploadNRRDTexture3D(nil, dev, vol, render3d.NRRDUploadOptions{Label: "test.nrrd.r8"})
		if err != nil {
			t.Fatalf("UploadNRRDTexture3D(R8): %v", err)
		}
		defer texR8.Close()
		if !texR8.Valid() {
			t.Fatal("uploaded R8 3D texture is not valid")
		}

		tex16F, err := render3d.UploadNRRDTexture3D(nil, dev, vol, render3d.NRRDUploadOptions{
			Label:  "test.nrrd.rgba16f",
			Format: gpu.FormatRGBA16Float,
		})
		if err != nil {
			t.Fatalf("UploadNRRDTexture3D(RGBA16Float): %v", err)
		}
		defer tex16F.Close()

		if dev.SupportsFormat(gpu.FormatR32Float) {
			tex32F, err := render3d.UploadNRRDTexture3D(nil, dev, vol, render3d.NRRDUploadOptions{
				Label:  "test.nrrd.r32f",
				Format: gpu.FormatR32Float,
			})
			if err != nil {
				t.Fatalf("UploadNRRDTexture3D(R32Float): %v", err)
			}
			defer tex32F.Close()
		}

		if _, err := render3d.UploadNRRDTexture3D(nil, nil, vol, render3d.NRRDUploadOptions{}); err == nil {
			t.Fatal("expected error for nil device")
		}
	})
}

func TestLoadNRRDRejectsMalformedAndAdversarial(t *testing.T) {
	t.Run("bad_magic_and_missing_fields", func(t *testing.T) {
		if _, err := render3d.LoadNRRDBytes([]byte("NOTNRRD\n\n")); !errors.Is(err, render3d.ErrInvalidNRRD) {
			t.Fatalf("expected ErrInvalidNRRD, got %v", err)
		}
		if _, err := render3d.LoadNRRD(nil); !errors.Is(err, render3d.ErrInvalidNRRD) {
			t.Fatalf("expected ErrInvalidNRRD on nil reader, got %v", err)
		}
		// Multi-byte raw missing endian.
		noEndian := "NRRD0004\ntype: int16\ndimension: 3\nsizes: 2 2 2\nencoding: raw\n\n" + strings.Repeat("\x00", 16)
		if _, err := render3d.LoadNRRDBytes([]byte(noEndian)); !errors.Is(err, render3d.ErrInvalidNRRD) {
			t.Fatalf("expected ErrInvalidNRRD for missing endian, got %v", err)
		}
	})

	t.Run("overflow_dimensions_rejected_before_alloc", func(t *testing.T) {
		ovf := "NRRD0004\ntype: float\ndimension: 3\nsizes: 1000000 1000000 1000000\nendian: little\nencoding: raw\n\n"
		if _, err := render3d.LoadNRRDBytes([]byte(ovf)); !errors.Is(err, render3d.ErrInvalidNRRD) {
			t.Fatalf("expected ErrInvalidNRRD for overflow dimensions, got %v", err)
		}
	})

	t.Run("non_singleton_4d_rejected", func(t *testing.T) {
		bad4d := "NRRD0004\ntype: uint8\ndimension: 4\nsizes: 3 2 2 2\nencoding: raw\n\n" + strings.Repeat("\x00", 24)
		if _, err := render3d.LoadNRRDBytes([]byte(bad4d)); !errors.Is(err, render3d.ErrInvalidNRRD) {
			t.Fatalf("expected ErrInvalidNRRD for multi-channel 4D, got %v", err)
		}
	})

	t.Run("gzip_bomb_rejected", func(t *testing.T) {
		// Declare 1x1x1 uint8 (1 byte expected), supply gzip expanding to 1 MiB.
		bombRaw := make([]byte, 1<<20)
		data := makeNRRDVolumeBytes(t, "uint8", "gzip", "", 1, 1, 1, bombRaw)
		if _, err := render3d.LoadNRRDBytes(data); !errors.Is(err, render3d.ErrInvalidNRRD) {
			t.Fatalf("expected ErrInvalidNRRD for gzip bomb, got %v", err)
		}
	})

	t.Run("truncated_huge_volumes_bounded_alloc", func(t *testing.T) {
		rawHdr := []byte("NRRD0004\ntype: uint8\ndimension: 3\nsizes: 300 300 300\nencoding: raw\n\n\x01\x02")
		fuzztest.CheckAlloc(t, "LoadNRRDBytes/raw", len(rawHdr), 1024, 1<<20, func() {
			if _, err := render3d.LoadNRRDBytes(rawHdr); !errors.Is(err, render3d.ErrInvalidNRRD) {
				t.Errorf("expected ErrInvalidNRRD for truncated raw, got %v", err)
			}
		})

		gzHdr := append([]byte("NRRD0004\ntype: uint8\ndimension: 3\nsizes: 300 300 300\nencoding: gzip\n\n"), gzipBytes(t, []byte{1, 2, 3})...)
		fuzztest.CheckAlloc(t, "LoadNRRDBytes/gzip", len(gzHdr), 1024, 1<<20, func() {
			if _, err := render3d.LoadNRRDBytes(gzHdr); !errors.Is(err, render3d.ErrInvalidNRRD) {
				t.Errorf("expected ErrInvalidNRRD for truncated gzip, got %v", err)
			}
		})

		asciiHdr := []byte("NRRD0004\ntype: uint8\ndimension: 3\nsizes: 300 300 300\nencoding: ascii\n\n1 2 3\n")
		fuzztest.CheckAlloc(t, "LoadNRRDBytes/ascii", len(asciiHdr), 1024, 1<<20, func() {
			if _, err := render3d.LoadNRRDBytes(asciiHdr); !errors.Is(err, render3d.ErrInvalidNRRD) {
				t.Errorf("expected ErrInvalidNRRD for truncated ascii, got %v", err)
			}
		})
	})

	t.Run("detached_traversal_and_no_fs_rejected", func(t *testing.T) {
		nhdr := "NRRD0004\ntype: uint8\ndimension: 3\nsizes: 1 1 1\nencoding: raw\ndata file: ../../secret.raw\n"
		if _, err := render3d.LoadNRRDBytes([]byte(nhdr)); !errors.Is(err, render3d.ErrInvalidNRRD) {
			t.Fatalf("expected ErrInvalidNRRD when detached file loaded without fs.FS, got %v", err)
		}
		fsys := fstest.MapFS{"dir/scan.nhdr": {Data: []byte(nhdr)}}
		if _, err := render3d.LoadNRRDFS(fsys, "dir/scan.nhdr"); !errors.Is(err, render3d.ErrInvalidNRRD) || !strings.Contains(err.Error(), "escapes") {
			t.Fatalf("expected path traversal rejection, got %v", err)
		}
	})
}

func FuzzLoadNRRD(f *testing.F) {
	f.Add(makeNRRDVolumeBytes(f, "uint8", "raw", "", 2, 2, 2, []byte{0, 1, 2, 3, 4, 5, 6, 7}))
	f.Add(makeNRRDVolumeBytes(f, "uint8", "gzip", "", 2, 2, 2, []byte{0, 1, 2, 3, 4, 5, 6, 7}))
	f.Add([]byte("NRRD0001\ntype: float\ndimension: 3\nsizes: 1 1 2\nencoding: ascii\n\n1.0 2.0\n"))
	f.Add([]byte{})
	f.Add([]byte("NRRD0004\ntype: float\ndimension: 3\nsizes: 999999 999999 999999\nendian: little\nencoding: gzip\n\n"))

	f.Fuzz(func(t *testing.T, data []byte) {
		var (
			vol *render3d.NRRDVolume
			err error
		)
		fuzztest.CheckAlloc(t, "LoadNRRDBytes", len(data), 1024, 16<<20, func() {
			vol, err = render3d.LoadNRRDBytes(data)
		})
		if err != nil {
			return
		}
		if vol == nil {
			t.Fatal("LoadNRRDBytes returned nil volume with nil error")
		}
		if err := vol.Validate(); err != nil {
			t.Fatalf("LoadNRRDBytes returned invalid volume: %v", err)
		}
	})
}
