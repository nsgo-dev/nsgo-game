package editormcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
)

// ToolTemplatesList lists the project templates the Start Screen offers, described by their template.yaml manifests.
const ToolTemplatesList = "templates_list"

// TemplateInfo is one template in a templates_list result.
type TemplateInfo struct {
	// Name is the value game new -template takes.
	Name string `json:"name"`
	// Title is the card's title.
	Title string `json:"title"`
	// Summary is the one-line description.
	Summary string `json:"summary"`
	// Genre, Dimension and Orientation are the manifest's values.
	Genre       string `json:"genre,omitempty"`
	Dimension   string `json:"dimension"`
	Orientation string `json:"orientation,omitempty"`
	// Inputs are the input devices the template supports.
	Inputs []string `json:"inputs,omitempty"`
	// PlayersMin and PlayersMax are the fewest and most players, 0 when the manifest gives none.
	PlayersMin int `json:"playersMin,omitempty"`
	PlayersMax int `json:"playersMax,omitempty"`
	// Default marks the template game new starts from without -template.
	Default bool `json:"default,omitempty"`
}

// TemplatesList is a templates_list result; MCP structured content is an object, so the list is its one field.
type TemplatesList struct {
	// Templates are the matching templates in the Start Screen's order, empty when none match.
	Templates []TemplateInfo `json:"templates"`
}

// templatesListArgs are the filters templates_list takes; an empty filter keeps every template.
type templatesListArgs struct {
	Dimension   string `json:"dimension"`
	Genre       string `json:"genre"`
	Orientation string `json:"orientation"`
	Input       string `json:"input"`
	Players     int    `json:"players"`
}

func templateTools() []Tool {
	return []Tool{{
		Name:        ToolTemplatesList,
		Title:       "List project templates",
		Description: "List the project templates game new and the editor Start Screen offer, each with its title, summary, genre, dimension, orientation, inputs and player range from its template.yaml. Every filter given must match: players keeps the templates whose player range includes that count.",
		InputSchema: []byte(`{"type":"object","additionalProperties":false,"properties":{"dimension":{"type":"string","enum":["2d","3d"]},"genre":{"type":"string","description":"A genre such as puzzle, platformer or co-op"},"orientation":{"type":"string","enum":["landscape","portrait","any"]},"input":{"type":"string","enum":["keyboard","gamepad","touch","mouse"]},"players":{"type":"integer","minimum":1}}}`),
		Action:      ActionRead,
		Handler:     templatesList,
	}}
}

// templatesList is the templates_list tool.
func templatesList(ctx context.Context, c *Call) (*Result, error) {
	var args templatesListArgs
	if err := c.Decode(&args); err != nil {
		return nil, fmt.Errorf("%s: %w", ToolTemplatesList, err)
	}
	if args.Players < 0 {
		return nil, fmt.Errorf("%s: players is %d, want at least 1", ToolTemplatesList, args.Players)
	}
	var tmpls []editor.ProjectTemplate
	if err := c.Editor(ctx, func(ed *editor.Editor) error {
		tmpls = ed.ProjectTemplates()
		return nil
	}); err != nil {
		return nil, err
	}
	out := TemplatesList{Templates: []TemplateInfo{}}
	for _, t := range tmpls {
		if args.matches(t) {
			out.Templates = append(out.Templates, TemplateInfo{
				Name: t.Name, Title: t.DisplayTitle(), Summary: t.Summary,
				Genre: t.Genre, Dimension: t.EffectiveDimension(), Orientation: t.Orientation,
				Inputs: slices.Clone(t.Inputs), PlayersMin: t.PlayersMin, PlayersMax: t.PlayersMax,
				Default: t.Default,
			})
		}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ToolTemplatesList, err)
	}
	return &Result{Text: string(b), Structured: out}, nil
}

// matches reports whether t passes every filter a sets.
func (a templatesListArgs) matches(t editor.ProjectTemplate) bool {
	switch {
	case a.Dimension != "" && t.EffectiveDimension() != a.Dimension,
		a.Genre != "" && t.Genre != a.Genre,
		a.Orientation != "" && t.Orientation != a.Orientation,
		a.Input != "" && !slices.Contains(t.Inputs, a.Input),
		a.Players > 0 && (t.PlayersMin > a.Players || t.PlayersMax < a.Players):
		return false
	}
	return true
}
