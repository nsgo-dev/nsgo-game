package assetcheck

import (
	"errors"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"go.yaml.in/yaml/v3"
)

// chunks checks the chunk files of the streamed tilemap tm (sceneformat.TilemapDoc.Chunks) at steps, whose YAML tileset tileset is at tilesetPath: its chunks dir must be a folder, a tile layer with no folder in it is a warning, and every chunk file in a layer's folder must load, hold the chunk its name gives, of the tilemap's chunk size, and place only tiles and alternatives the tileset has.
func (s *sceneCheck) chunks(tm *sceneformat.TilemapDoc, tileset *tilemap.TilesetDoc, tilesetPath string, steps ...string) {
	c := tm.Chunks
	line := s.line(append(steps, "chunks", "dir")...)
	dir, err := resolve(s.project, c.Dir)
	if err != nil {
		s.problem(s.path, line, "chunks dir %v", err)
		return
	}
	info, err := fs.Stat(s.fsys, dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		s.problem(s.path, line, "chunks dir %q: %v%s", c.Dir, errNotFound, s.movedHint(s.project, dir, errNotFound))
		return
	case err != nil:
		s.problem(s.path, line, "chunks dir %q: %v", c.Dir, unwrapPathError(err))
		return
	case !info.IsDir():
		s.problem(s.path, line, "chunks dir %q is not a folder", c.Dir)
		return
	}
	format := tilemap.ChunkFormatYAML
	if c.EffectiveFormat() == sceneformat.ChunkFormatJSON {
		format = tilemap.ChunkFormatJSON
	}
	for i := range tm.TileLayers {
		name := tm.TileLayers[i].Name
		layerDir := path.Join(dir, name)
		entries, err := fs.ReadDir(s.fsys, layerDir)
		if errors.Is(err, fs.ErrNotExist) {
			s.warning(s.path, s.line(append(steps, "tileLayers", strconv.Itoa(i), "name")...), "tile layer %q has no folder in chunks dir %q, so it streams no tiles", name, c.Dir)
			continue
		}
		if err != nil {
			s.problem(s.path, line, "chunks dir %q tile layer %q: %v", c.Dir, name, unwrapPathError(err))
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			coord, ok := chunkFileCoord(e.Name(), format)
			if !ok {
				continue
			}
			s.checkChunkFile(path.Join(layerDir, e.Name()), coord, c.Size, format, tileset, tm.TilesetFile, tilesetPath)
		}
	}
}

// chunkFileCoord returns the chunk coordinates a chunk file named name holds in format, as tilemap.ChunkFileName names it, or false when name is not such a file.
func chunkFileCoord(name string, format tilemap.ChunkFormat) (tilemap.ChunkCoord, bool) {
	ext := ".yaml"
	if format == tilemap.ChunkFormatJSON {
		ext = ".json"
	}
	rest, ok := strings.CutPrefix(name, "chunk_")
	if !ok {
		return tilemap.ChunkCoord{}, false
	}
	if rest, ok = strings.CutSuffix(rest, ext); !ok {
		return tilemap.ChunkCoord{}, false
	}
	xs, ys, ok := strings.Cut(rest, "_")
	if !ok {
		return tilemap.ChunkCoord{}, false
	}
	x, xerr := strconv.Atoi(xs)
	y, yerr := strconv.Atoi(ys)
	coord := tilemap.ChunkCoord{X: x, Y: y}
	// Only the canonical name, with no sign or leading zeros, is the file a stream reads.
	if xerr != nil || yerr != nil || tilemap.ChunkFileName(coord, format) != name {
		return tilemap.ChunkCoord{}, false
	}
	return coord, true
}

// checkChunkFile checks the chunk file at p, named for the chunk at coord of size tiles in format: it must load, hold that chunk at that size, and place only tiles and alternatives tileset (the YAML tileset tilesetFile names, at tilesetPath) has.
func (c *checker) checkChunkFile(p string, coord tilemap.ChunkCoord, size int, format tilemap.ChunkFormat, tileset *tilemap.TilesetDoc, tilesetFile, tilesetPath string) {
	data, ok := c.readFile(p)
	if !ok {
		return
	}
	ch, err := tilemap.DecodeChunk(data, format)
	if err != nil {
		c.yamlError(p, data, err)
		return
	}
	// JSON is YAML, so the YAML tree locates the fields of either encoding.
	var root yaml.Node
	_ = yaml.Unmarshal(data, &root)
	lines := yamlLineCount(data)
	line := func(steps ...string) int { return min(yamlLine(&root, steps), lines) }
	if ch.Coord != coord {
		c.problem(p, line("x"), "chunk file holds chunk (%d, %d), but its name says (%d, %d)", ch.Coord.X, ch.Coord.Y, coord.X, coord.Y)
		return
	}
	if ch.Size != size {
		c.problem(p, line("size"), "chunk size %d is not the scene's chunks size %d", ch.Size, size)
		return
	}
	for i, gid := range ch.Tiles {
		id := gid & tilemap.TileIDMask
		if id == 0 {
			continue
		}
		if !tileset.HasTile(int(id - 1)) {
			c.problem(p, line("runs"), "chunk row %d column %d places tile %d, but tileset %q (%s) has %d tiles", i/size, i%size, id-1, tilesetFile, tilesetPath, tileset.Count())
			return
		}
		if alt := ch.Alts[i]; alt > 0 && !tileset.HasAlternative(int(id-1), alt) {
			c.problem(p, line("alts"), "chunk row %d column %d places tile %d alternative %d, which tileset %q (%s) does not define", i/size, i%size, id-1, alt, tilesetFile, tilesetPath)
			return
		}
	}
}
