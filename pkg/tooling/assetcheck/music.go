package assetcheck

import (
	"io/fs"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

// checkMusicFile validates *.music.yaml / *.music.yml files with resource.ParseAs[*resource.Music].
// Referenced audio source and stem paths are checked for existence (with moved-file hints) by checkRefs.
func (c *checker) checkMusicFile(p string) {
	c.report.Music++
	data, err := fs.ReadFile(c.fsys, p)
	if err != nil {
		c.problem(p, 0, "%v", unwrapPathError(err))
		return
	}
	if _, err := resource.ParseAs[*resource.Music](data); err != nil {
		if le, ok := loaderr.As(err); ok {
			c.problemAt(p, le.Line, le.Column, "%s", le.Problem)
			return
		}
		c.problem(p, 0, "%v", err)
	}
}
