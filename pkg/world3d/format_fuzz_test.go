package world3d_test

import (
	"encoding/binary"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func FuzzLoadMeshLibraryFromGLTF(f *testing.F) {
	gltfSample := []byte(`{"asset":{"version":"2.0"},"meshes":[{"name":"floor","primitives":[{"attributes":{"POSITION":0},"material":0}]}],"accessors":[{"componentType":5126,"count":4,"type":"VEC3","min":[-1,0,-1],"max":[1,0.2,1]}],"nodes":[{"name":"tile_floor","mesh":0}]}`)
	f.Add(gltfSample)
	// Also seed a minimal valid GLB wrapping the JSON chunk.
	paddedLen := (len(gltfSample) + 3) &^ 3
	glb := make([]byte, 20+paddedLen)
	binary.LittleEndian.PutUint32(glb[0:4], 0x46546C67)
	binary.LittleEndian.PutUint32(glb[4:8], 2)
	binary.LittleEndian.PutUint32(glb[8:12], uint32(len(glb)))
	binary.LittleEndian.PutUint32(glb[12:16], uint32(paddedLen))
	binary.LittleEndian.PutUint32(glb[16:20], 0x4E4F534A)
	copy(glb[20:], gltfSample)
	for i := 20 + len(gltfSample); i < len(glb); i++ {
		glb[i] = ' '
	}
	f.Add(glb)
	f.Add([]byte(`{"asset":{"version":"2.0"}}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(``))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzztest.CheckAlloc(t, "LoadMeshLibraryFromGLTF", len(data), fuzztest.DefaultAllocMult, fuzztest.DefaultAllocFloor, func() {
			_, _ = world3d.LoadMeshLibraryFromGLTF(data)
		})
	})
}

func FuzzParseGridMap(f *testing.F) {
	fuzztest.SeedGlob(f, "testdata/dungeon.gridmap.yaml")
	f.Add([]byte(""))
	f.Add([]byte("version: 1\ncellSize: [2, 2, 2]\n"))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzztest.RoundTripYAML(
			t,
			"ParseGridMap",
			data,
			fuzztest.DefaultAllocMult,
			fuzztest.DefaultAllocFloor,
			world3d.ParseGridMap,
			world3d.EncodeGridMap,
		)
	})
}

func FuzzParseTerrain(f *testing.F) {
	fuzztest.SeedGlob(f, "testdata/alpine.terrain.yaml")
	f.Add([]byte(""))
	f.Add([]byte("version: 1\n"))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzztest.RoundTripYAML(
			t,
			"ParseTerrain",
			data,
			fuzztest.DefaultAllocMult,
			fuzztest.DefaultAllocFloor,
			world3d.ParseTerrain,
			world3d.EncodeTerrain,
		)
	})
}

func FuzzParseFoliage(f *testing.F) {
	fuzztest.SeedGlob(f, "testdata/meadow.foliage.yaml")
	f.Add([]byte(""))
	f.Add([]byte("version: 1\n"))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzztest.RoundTripYAML(
			t,
			"ParseFoliage",
			data,
			fuzztest.DefaultAllocMult,
			fuzztest.DefaultAllocFloor,
			world3d.ParseFoliage,
			world3d.EncodeFoliage,
		)
	})
}
