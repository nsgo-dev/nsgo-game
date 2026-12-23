package assetcheck

import (
	"io/fs"
	"path"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/cues"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

// checkCuesFiles parses and validates cue mapping files (cues.yaml / *.cues.yaml and
// any other YAML file whose top-level keys are version + cues), verifying cue syntax
// and that referenced particle and sound asset paths exist and parse.
func (c *checker) checkCuesFiles(cuesFiles, otherYAMLs []string) {
	seen := make(map[string]bool, len(cuesFiles))
	for _, p := range cuesFiles {
		clean := path.Clean(p)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		c.checkCueFile(p)
	}
	for _, p := range otherYAMLs {
		clean := path.Clean(p)
		if seen[clean] {
			continue
		}
		data, err := fs.ReadFile(c.fsys, p)
		if err != nil {
			continue
		}
		keys := yamlTopKeys(data)
		if keys["version"] && keys["cues"] && keysSubsetOf(keys, "version", "cues") {
			seen[clean] = true
			c.checkCueFile(p)
		}
	}
}

func (c *checker) checkCueFile(p string) {
	c.report.Cues++
	data, ok := c.readFile(p)
	if !ok {
		return
	}
	set, err := cues.Parse(data)
	if err != nil {
		if le, ok := loaderr.As(err); ok {
			msg := le.Problem
			if le.Field != "" {
				msg = le.Field + ": " + msg
			}
			c.problemAt(p, le.Line, le.Column, "%s", msg)
			return
		}
		c.yamlError(p, data, err)
		return
	}

	root := c.projectRoot(path.Dir(p))
	for i, cue := range set.Cues {
		base := loaderr.Path("cues", i)
		if cue.Particles != nil {
			fPath := loaderr.Join(base, "particles", "file")
			line, _ := loaderr.FindField(data, fPath)
			if target, ok := c.fileRef(p, line, root, cue.Particles.File, "cue particles"); ok {
				c.validateCueParticleAsset(target, root)
			}
		}
		if cue.Sound != nil {
			fPath := loaderr.Join(base, "sound", "file")
			line, _ := loaderr.FindField(data, fPath)
			if target, ok := c.fileRef(p, line, root, cue.Sound.File, "cue sound"); ok {
				c.validateCueSoundAsset(target, root)
			}
		}
	}
}

func (c *checker) validateCueParticleAsset(target, root string) {
	if c.checked[target] {
		return
	}
	lower := strings.ToLower(target)
	if strings.HasSuffix(lower, ".particles3d.yaml") || strings.HasSuffix(lower, ".particles3d.yml") {
		c.validateCueParticle3DAsset(target)
		return
	}
	c.checked[target] = true
	data, ok := c.readFile(target)
	if !ok {
		return
	}
	keys := yamlTopKeys(data)
	if keys["emitters"] || keys["emitters3d"] {
		eff, err := particles.UnmarshalEffectYAML(data)
		if err != nil {
			c.reportLoadErr(target, data, err)
			return
		}
		for i, em := range eff.Emitters {
			if em.File == "" {
				continue
			}
			line, _ := loaderr.FindField(data, loaderr.Path("emitters", i, "file"))
			if sub, ok := c.fileRef(target, line, root, em.File, "particle effect emitter"); ok {
				c.validateCueParticleAsset(sub, root)
			}
		}
		for i, em := range eff.Emitters3D {
			if em.File == "" {
				continue
			}
			line, _ := loaderr.FindField(data, loaderr.Path("emitters3d", i, "file"))
			if sub, ok := c.fileRef(target, line, root, em.File, "particle effect 3D emitter"); ok {
				c.validateCueParticle3DAsset(sub)
			}
		}
		return
	}
	if _, err := particles.UnmarshalConfigYAML(data); err != nil {
		// cuefx plays a file without a .particles3d.yaml suffix that is not a 2D emitter as a 3D one when it parses as one, so it is not broken.
		if _, err3D := particles.UnmarshalConfig3DYAMLWith(data, c.particles3DOptions(target)); err3D != nil {
			c.reportLoadErr(target, data, err)
		}
	}
}

// validateCueParticle3DAsset checks that target parses as a 3D particle emitter definition.
func (c *checker) validateCueParticle3DAsset(target string) {
	if c.checked[target] {
		return
	}
	c.checked[target] = true
	data, ok := c.readFile(target)
	if !ok {
		return
	}
	if _, err := particles.UnmarshalConfig3DYAMLWith(data, c.particles3DOptions(target)); err != nil {
		c.reportLoadErr(target, data, err)
	}
}

func (c *checker) validateCueSoundAsset(target, root string) {
	lower := strings.ToLower(target)
	if !strings.HasSuffix(lower, ".yaml") && !strings.HasSuffix(lower, ".yml") {
		return
	}
	if c.checked[target] {
		return
	}
	c.checked[target] = true
	data, ok := c.readFile(target)
	if !ok {
		return
	}
	snd, err := resource.ParseAs[*resource.Sound](data)
	if err != nil {
		c.reportLoadErr(target, data, err)
		return
	}
	for i, v := range snd.Variants {
		line, _ := loaderr.FindField(data, loaderr.Path("variants", i, "source"))
		c.fileRef(target, line, root, v.Source, "sound variant source")
	}
}

func (c *checker) reportLoadErr(file string, data []byte, err error) {
	if le, ok := loaderr.As(err); ok {
		msg := le.Problem
		if le.Field != "" {
			msg = le.Field + ": " + msg
		}
		c.problemAt(file, le.Line, le.Column, "%s", msg)
		return
	}
	c.yamlError(file, data, err)
}
