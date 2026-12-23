package assetcheck

import (
	"bytes"
	"path"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"go.yaml.in/yaml/v3"
)

// checkSceneLightmapSidecar checks a scene's baked *.lightmaps.yaml sidecar (explicit via SceneDoc.Lightmaps
// or discovered beside the scene at render3d.LightmapSidecarPath) against resolvedScene's lightmap hash.
func (s *sceneCheck) checkSceneLightmapSidecar(resolvedScene *sceneformat.SceneDoc) {
	if s.doc == nil {
		return
	}
	if s.doc.Lightmaps != "" {
		p, ok := s.fileRef(s.path, s.line("lightmaps"), s.project, s.doc.Lightmaps, "lightmaps")
		if !ok {
			return
		}
		s.checkLightmapSidecar(p, resolvedScene)
		return
	}
	candidate := render3d.LightmapSidecarPath(s.path)
	if s.refs != nil && s.refs.Exists(candidate) {
		s.checkLightmapSidecar(candidate, resolvedScene)
	}
}

// checkLightmapSidecar parses and validates the *.lightmaps.yaml sidecar at p, checks every atlas,
// optional directional atlas, UV2 .bin buffer, and probeGrid reference, and when resolvedScene is
// non-nil reports a stale sidecar when sidecar.SceneHash does not match sceneformat.LightmapSceneHash.
func (c *checker) checkLightmapSidecar(p string, resolvedScene *sceneformat.SceneDoc) {
	if c.lightmaps[p] {
		return
	}
	c.lightmaps[p] = true
	data, ok := c.readFile(p)
	if !ok {
		return
	}
	doc, err := render3d.ParseLightmapSidecar(data)
	if err != nil {
		c.yamlError(p, data, err)
		return
	}
	var root yaml.Node
	_ = yaml.Unmarshal(data, &root)
	proj := c.projectRoot(path.Dir(p))

	if resolvedScene != nil {
		wantHash := sceneformat.LightmapSceneHash(resolvedScene)
		if doc.SceneHash != wantHash {
			c.problem(p, yamlLine(&root, []string{"sceneHash"}), "stale lightmap sidecar: sceneHash %q does not match current scene %q; rerun game bake lightmaps", doc.SceneHash, wantHash)
		}
	}

	if doc.ProbeGrid != "" {
		line := yamlLine(&root, []string{"probeGrid"})
		if gp, ok := c.fileRef(p, line, proj, doc.ProbeGrid, "light probe grid"); ok && !c.probeGrids[gp] {
			c.probeGrids[gp] = true
			if gdata, ok := c.readFile(gp); ok {
				if _, err := render3d.ParseLightProbeGrid(gdata); err != nil {
					c.yamlError(gp, gdata, err)
				}
			}
		}
	}

	for i, a := range doc.Atlases {
		ai := strconv.Itoa(i)
		pathLine := yamlLine(&root, []string{"atlases", ai, "path"})
		isHDR := a.Encoding == "hdr" || strings.EqualFold(path.Ext(a.Path), ".hdr") || strings.EqualFold(path.Ext(a.Path), ".pic")
		if isHDR {
			if ap, ok := c.fileRef(p, pathLine, proj, a.Path, "lightmap atlas"); ok && !c.hdrs[ap] {
				c.hdrs[ap] = true
				if adata, ok := c.readFile(ap); ok {
					hdrImg, err := render3d.DecodeHDR(bytes.NewReader(adata))
					if err != nil {
						c.problem(ap, 0, "%v", err)
					} else if hdrImg.Width != a.Width || hdrImg.Height != a.Height {
						c.problem(p, pathLine, "lightmap atlas %q is %dx%d, does not match declared %dx%d", a.Path, hdrImg.Width, hdrImg.Height, a.Width, a.Height)
					}
				}
			}
		} else {
			if img := c.imageRef(p, pathLine, proj, a.Path, "lightmap atlas"); img != nil && img.sized {
				if img.width != a.Width || img.height != a.Height {
					c.problem(p, pathLine, "lightmap atlas %q is %dx%d, does not match declared %dx%d", a.Path, img.width, img.height, a.Width, a.Height)
				}
			}
		}
		if a.DirectionalPath != "" {
			dirLine := yamlLine(&root, []string{"atlases", ai, "directionalPath"})
			if img := c.imageRef(p, dirLine, proj, a.DirectionalPath, "lightmap directional atlas"); img != nil && img.sized {
				if img.width != a.Width || img.height != a.Height {
					c.problem(p, dirLine, "lightmap directional atlas %q is %dx%d, does not match declared %dx%d", a.DirectionalPath, img.width, img.height, a.Width, a.Height)
				}
			}
		}
		if a.ShadowmaskPath != "" {
			smLine := yamlLine(&root, []string{"atlases", ai, "shadowmaskPath"})
			if img := c.imageRef(p, smLine, proj, a.ShadowmaskPath, "lightmap shadowmask atlas"); img != nil && img.sized {
				if img.width != a.Width || img.height != a.Height {
					c.problem(p, smLine, "lightmap shadowmask atlas %q is %dx%d, does not match declared %dx%d", a.ShadowmaskPath, img.width, img.height, a.Width, a.Height)
				}
			}
		}
	}

	uv2Cache := make(map[string][]byte)
	for i, o := range doc.Objects {
		if o.UV2.Source != render3d.LightmapUV2Bin {
			continue
		}
		oi := strconv.Itoa(i)
		bufLine := yamlLine(&root, []string{"objects", oi, "uv2", "buffer"})
		bp, ok := c.fileRef(p, bufLine, proj, o.UV2.Buffer, "lightmap uv2 buffer")
		if !ok {
			continue
		}
		raw, cached := uv2Cache[bp]
		if !cached {
			var readOK bool
			raw, readOK = c.readFile(bp)
			if !readOK {
				continue
			}
			uv2Cache[bp] = raw
		}
		if _, err := render3d.DecodeUV2Buffer(raw, o.UV2.ByteOffset, o.UV2.VertexCount); err != nil {
			c.problem(p, bufLine, "object %q uv2 buffer %q: %v", o.Object, o.UV2.Buffer, err)
		}
	}
}
