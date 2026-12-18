package assetcheck

import (
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/spawn"
)

// checkSpawnFile parses and validates one *.spawn.yaml / *.spawn.yml file via pkg/spawn.
func (c *checker) checkSpawnFile(p string) {
	c.report.Spawns++
	data, ok := c.readFile(p)
	if !ok {
		return
	}
	if _, err := spawn.Parse(data); err != nil {
		if le, ok := loaderr.As(err); ok {
			msg := le.Problem
			if le.Field != "" {
				msg = le.Field + ": " + msg
			}
			c.problemAt(p, le.Line, le.Column, "%s", msg)
			return
		}
		c.yamlError(p, data, err)
	}
}
