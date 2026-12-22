package assetcheck

import (
	"path"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/pkg/voxel"
	"go.yaml.in/yaml/v3"
)

// checkVoxelWorld checks the voxel world at p: that voxel.Parse parses and validates it, and that each material file its materials list names, relative to the world file, exists and holds a valid material whose textures exist and decode.
func (c *checker) checkVoxelWorld(p string) {
	c.report.VoxelWorlds++
	data, ok := c.readFile(p)
	if !ok {
		return
	}
	doc, err := voxel.Parse(data)
	if err != nil {
		c.yamlError(p, data, err)
		return
	}
	if len(doc.Materials) == 0 {
		return
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		c.yamlError(p, data, err) // voxel.Parse read it, so this does not happen.
		return
	}
	s := &sceneCheck{checker: c, path: p, root: &root, lines: yamlLineCount(data), project: c.projectRoot(path.Dir(p))}
	for i, m := range doc.Materials {
		mp, ok := c.fileRef(p, s.line("materials", strconv.Itoa(i), "path"), path.Dir(p), m.Path, "voxel material")
		if ok {
			s.materialFile(mp)
		}
	}
}
