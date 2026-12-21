package assetcheck

import (
	"bufio"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/farming"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// checkCropsFiles parses and validates farming crops documents: the files named *.crops.yaml / *.crops.yml, and any other YAML file whose leading comments point at the crops schema, as farming.EncodeCrops writes it. A file named crops.yaml without that comment may be a game's own format, such as farm2d's, so its name alone does not make it one.
func (c *checker) checkCropsFiles(cropsFiles, otherYAMLs []string) {
	for _, p := range cropsFiles {
		c.checkCropsFile(p)
	}
	for _, p := range otherYAMLs {
		if c.declaresCropsSchema(p) {
			c.checkCropsFile(p)
		}
	}
}

// checkCropsFile parses and validates one crops document via farming.ParseCrops, reporting, for example, a crop whose frame count differs from its stage count at the line of its frames.
func (c *checker) checkCropsFile(p string) {
	c.report.Crops++
	data, ok := c.readFile(p)
	if !ok {
		return
	}
	if _, err := farming.ParseCrops(data); err != nil {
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

// declaresCropsSchema reports whether the comment lines before p's first YAML content include the yaml-language-server modeline naming farming.CropsSchemaURL. It reads only those leading lines.
func (c *checker) declaresCropsSchema(p string) bool {
	f, err := c.fsys.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "#") {
			return false
		}
		rest, ok := strings.CutPrefix(strings.TrimSpace(strings.TrimPrefix(line, "#")), "yaml-language-server:")
		if ok && strings.TrimSpace(rest) == "$schema="+farming.CropsSchemaURL {
			return true
		}
	}
	return false
}
