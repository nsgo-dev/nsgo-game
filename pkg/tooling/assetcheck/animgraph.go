package assetcheck

import (
	"path"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

// checkAnimGraph validates a *.animgraph.yaml / *.animgraph.yml 3D animation graph:
// - strict resource YAML schema and parameter/state/layer consistency,
// - referenced glTF/GLB model exists and loads,
// - every referenced clip exists in the model, every bone mask names bones in the model's skin, and every transition condition compiles against declared parameters.
func (c *checker) checkAnimGraph(p string) {
	c.report.AnimGraphs++
	data, ok := c.readFile(p)
	if !ok {
		return
	}
	ag, err := resource.ParseAs[*resource.AnimGraph](data)
	if err != nil {
		if le, ok := loaderr.As(err); ok {
			c.problemAt(p, le.Line, le.Column, "%s", le.Problem)
			return
		}
		c.yamlError(p, data, err)
		return
	}
	projRoot := c.projectRoot(path.Dir(p))
	modelLine, _ := loaderr.FindField(data, "model")
	modelPath, ok := c.fileRef(p, modelLine, projRoot, ag.Model, "model")
	if !ok {
		return
	}
	doc := c.loadModel(modelPath)
	if doc == nil {
		return
	}
	if _, err := anim3d.ParseGraph(data, doc); err != nil {
		if le, ok := loaderr.As(err); ok {
			c.problemAt(p, le.Line, le.Column, "%s", le.Problem)
			return
		}
		c.problem(p, 0, "%v", err)
	}
}
