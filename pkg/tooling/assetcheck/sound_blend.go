package assetcheck

import (
	"io/fs"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

// checkSoundBlendFile validates a *.soundblend.yaml / *.soundblend.yml file with resource.ParseAs[*resource.SoundBlend], reporting the first problem at its line. checkRefs checks that each layer's source exists.
func (c *checker) checkSoundBlendFile(p string) {
	data, err := fs.ReadFile(c.fsys, p)
	if err != nil {
		c.problem(p, 0, "%v", unwrapPathError(err))
		return
	}
	if _, err := resource.ParseAs[*resource.SoundBlend](data); err != nil {
		if le, ok := loaderr.As(err); ok {
			c.problemAt(p, le.Line, le.Column, "%s", le.Problem)
			return
		}
		c.problem(p, 0, "%v", err)
	}
}
