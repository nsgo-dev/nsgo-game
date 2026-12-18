package editormcp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
)

const (
	// ToolAssetGenerate requests candidate assets from a configured MCP generator server.
	ToolAssetGenerate = "asset_generate"
	// ToolAssetCandidates lists active generated asset requests, candidates, style checks, and recommendation status.
	ToolAssetCandidates = "asset_candidates"
	// ToolAssetVary requests variations of an existing generated candidate.
	ToolAssetVary = "asset_vary"
	// ToolAssetRecommend marks one candidate as recommended with a reason on the Generated Assets card without picking it.
	ToolAssetRecommend = "asset_recommend"
)

var assetGenerateSchema = []byte(`{"type":"object","additionalProperties":false,"required":["target","prompt"],"properties":{"target":{"type":"string","minLength":1},"prompt":{"type":"string","minLength":1},"generator":{"type":"string"},"kind":{"type":"string","enum":["images","sound","textures","models","animation","tiles"]},"count":{"type":"integer","minimum":1,"maximum":16},"references":{"type":"array","items":{"type":"string"}}}}`)
var assetCandidatesSchema = []byte(`{"type":"object","additionalProperties":false,"properties":{"requestId":{"type":"string"}}}`)
var assetVarySchema = []byte(`{"type":"object","additionalProperties":false,"required":["requestId","candidateId"],"properties":{"requestId":{"type":"string","minLength":1},"candidateId":{"type":"string","minLength":1}}}`)
var assetRecommendSchema = []byte(`{"type":"object","additionalProperties":false,"required":["requestId","candidateId","reason"],"properties":{"requestId":{"type":"string","minLength":1},"candidateId":{"type":"string","minLength":1},"reason":{"type":"string","minLength":1,"maxLength":500}}}`)

type assetStyleCheckSummary struct {
	Pass    bool   `json:"pass"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Detail  string `json:"detail,omitempty"`
}

type assetCandidateSummary struct {
	ID                   string                   `json:"id"`
	Seed                 *int64                   `json:"seed,omitempty"`
	MimeType             string                   `json:"mimeType,omitempty"`
	Width                int                      `json:"width,omitempty"`
	Height               int                      `json:"height,omitempty"`
	DurationSeconds      float64                  `json:"durationSeconds,omitempty"`
	Triangles            int                      `json:"triangles,omitempty"`
	Textures             int                      `json:"textures,omitempty"`
	Animations           []string                 `json:"animations,omitempty"`
	Files                []string                 `json:"files,omitempty"`
	Recommended          bool                     `json:"recommended,omitempty"`
	RecommendationReason string                   `json:"recommendationReason,omitempty"`
	Checks               []assetStyleCheckSummary `json:"checks,omitempty"`
}

type assetGenerateResult struct {
	RequestID        string                  `json:"requestId"`
	Kind             string                  `json:"kind"`
	Target           string                  `json:"target"`
	Candidate        []string                `json:"candidates"`
	CandidateDetails []assetCandidateSummary `json:"candidateDetails,omitempty"`
	Note             string                  `json:"note"`
}

type assetCandidateRequestSummary struct {
	ID                string                  `json:"id"`
	Target            string                  `json:"target"`
	Kind              string                  `json:"kind"`
	Status            string                  `json:"status"`
	PickedCandidateID string                  `json:"pickedCandidateId,omitempty"`
	Candidates        []string                `json:"candidates"`
	CandidateDetails  []assetCandidateSummary `json:"candidateDetails,omitempty"`
}

type assetRecommendResult struct {
	RequestID   string `json:"requestId"`
	CandidateID string `json:"candidateId"`
	Reason      string `json:"reason"`
	Note        string `json:"note"`
}

func assetGenerationTools() []Tool {
	return []Tool{
		{Name: ToolAssetGenerate, Title: "Generate asset candidates", Description: "Ask a configured generator for image, sound, texture, 3D model, animation, or tileset candidates. Returns candidate IDs, style-check results, and preview thumbnails. Respects the Art and audio privacy switch. Picking stays person-only.", InputSchema: assetGenerateSchema, Action: ActionRun, Handler: assetGenerate},
		{Name: ToolAssetCandidates, Title: "List generated candidates", Description: "List active generated asset requests, candidate IDs, style-check results, and recommendation status. Picking remains person-only.", InputSchema: assetCandidatesSchema, Action: ActionRead, Handler: assetCandidates},
		{Name: ToolAssetVary, Title: "Vary an asset candidate", Description: "Ask the configured generator for variations of a candidate, returning updated style checks and thumbnails. Picking remains person-only.", InputSchema: assetVarySchema, Action: ActionRun, Handler: assetVary},
		{Name: ToolAssetRecommend, Title: "Recommend an asset candidate", Description: "Mark one generated candidate as recommended with a reason shown on its Generated Assets card. Does not pick or write any file; picking remains strictly person-only.", InputSchema: assetRecommendSchema, Action: ActionEdit, Handler: assetRecommend},
	}
}

func summarizeCandidate(target string, c editor.GeneratedCandidate) assetCandidateSummary {
	var checks []assetStyleCheckSummary
	if len(c.Checks) > 0 {
		checks = make([]assetStyleCheckSummary, len(c.Checks))
		for i, chk := range c.Checks {
			checks[i] = assetStyleCheckSummary{
				Pass:    chk.Pass,
				Title:   chk.Title,
				Summary: chk.Summary,
				Detail:  chk.Detail,
			}
		}
	}
	var files []string
	if len(c.ExtraFiles) > 0 {
		files = make([]string, 0, 1+len(c.ExtraFiles))
		files = append(files, target)
		for _, ef := range c.ExtraFiles {
			files = append(files, ef.Path)
		}
	}
	var seed *int64
	if c.Seed != nil {
		v := *c.Seed
		seed = &v
	}
	return assetCandidateSummary{
		ID:                   c.ID,
		Seed:                 seed,
		MimeType:             c.MimeType,
		Width:                c.Width,
		Height:               c.Height,
		DurationSeconds:      c.Duration.Seconds(),
		Triangles:            c.ModelTriangles,
		Textures:             c.ModelTextures,
		Animations:           append([]string(nil), c.ModelAnimations...),
		Files:                files,
		Recommended:          c.Recommended,
		RecommendationReason: c.RecommendationReason,
		Checks:               checks,
	}
}

func buildCandidateThumbnailSheet(req *editor.AssetGenerationRequest) []byte {
	if req == nil || len(req.Candidates) == 0 {
		return nil
	}
	imgs := make([]image.Image, 0, len(req.Candidates))
	items := make([]assetReadItem, 0, len(req.Candidates))
	for _, c := range req.Candidates {
		if c.Pixels == nil {
			continue
		}
		imgs = append(imgs, c.Pixels)
		items = append(items, assetReadItem{Label: c.ID, Path: req.TargetPath, Width: c.Width, Height: c.Height})
	}
	if len(imgs) == 0 {
		return nil
	}
	sheet := contactSheet(imgs, items, assetReadDefaultEdge)
	var buf bytes.Buffer
	if err := png.Encode(&buf, sheet); err != nil {
		return nil
	}
	return buf.Bytes()
}

func buildAssetGenerateResult(req *editor.AssetGenerationRequest, summaryText string) *Result {
	ids := make([]string, len(req.Candidates))
	details := make([]assetCandidateSummary, len(req.Candidates))
	for i, c := range req.Candidates {
		ids[i] = c.ID
		details[i] = summarizeCandidate(req.TargetPath, c)
	}
	return &Result{
		Text: summaryText,
		Structured: assetGenerateResult{
			RequestID:        req.ID,
			Kind:             string(req.Kind),
			Target:           req.TargetPath,
			Candidate:        ids,
			CandidateDetails: details,
			Note:             "recommendation only; picking is person-only",
		},
		PNG: buildCandidateThumbnailSheet(req),
	}
}

func assetGenerate(ctx context.Context, c *Call) (*Result, error) {
	var a struct {
		Target     string                    `json:"target"`
		Prompt     string                    `json:"prompt"`
		Generator  string                    `json:"generator"`
		Kind       editor.AssetGeneratorKind `json:"kind"`
		Count      int                       `json:"count"`
		References []string                  `json:"references"`
	}
	if err := c.Decode(&a); err != nil {
		return nil, err
	}
	if a.Target == "" || a.Prompt == "" {
		return nil, errors.New("asset_generate: target and prompt are required")
	}
	var req *editor.AssetGenerationRequest
	if err := c.Editor(ctx, func(ed *editor.Editor) error {
		var err error
		req, err = ed.GenerateAsset(ctx, editor.GenerateAssetParams{
			TargetPath: a.Target,
			Prompt:     a.Prompt,
			Generator:  a.Generator,
			Kind:       a.Kind,
			Count:      a.Count,
			References: a.References,
		})
		return err
	}); err != nil {
		return nil, err
	}
	return buildAssetGenerateResult(req, fmt.Sprintf("Generated %d %s candidates for %s. The person must pick a candidate before it enters the project.", len(req.Candidates), req.Kind, req.TargetPath)), nil
}

func assetCandidates(ctx context.Context, c *Call) (*Result, error) {
	var a struct {
		RequestID string `json:"requestId"`
	}
	if err := c.Decode(&a); err != nil {
		return nil, err
	}
	var requests []editor.AssetGenerationRequest
	if err := c.Editor(ctx, func(ed *editor.Editor) error { requests = ed.GeneratedAssetRequests(); return nil }); err != nil {
		return nil, err
	}
	out := make([]assetCandidateRequestSummary, 0, len(requests))
	var thumb []byte
	for i := range requests {
		req := &requests[i]
		if a.RequestID != "" && req.ID != a.RequestID {
			continue
		}
		ids := make([]string, len(req.Candidates))
		details := make([]assetCandidateSummary, len(req.Candidates))
		for j, cand := range req.Candidates {
			ids[j] = cand.ID
			details[j] = summarizeCandidate(req.TargetPath, cand)
		}
		out = append(out, assetCandidateRequestSummary{
			ID:                req.ID,
			Target:            req.TargetPath,
			Kind:              string(req.Kind),
			Status:            string(req.Status),
			PickedCandidateID: req.PickedCandidateID,
			Candidates:        ids,
			CandidateDetails:  details,
		})
		if a.RequestID != "" && thumb == nil {
			thumb = buildCandidateThumbnailSheet(req)
		}
	}
	return &Result{
		Text:       fmt.Sprintf("Found %d generated request(s). Picking remains person-only.", len(out)),
		Structured: out,
		PNG:        thumb,
	}, nil
}

func assetVary(ctx context.Context, c *Call) (*Result, error) {
	var a struct {
		RequestID   string `json:"requestId"`
		CandidateID string `json:"candidateId"`
	}
	if err := c.Decode(&a); err != nil {
		return nil, err
	}
	var req *editor.AssetGenerationRequest
	if err := c.Editor(ctx, func(ed *editor.Editor) error {
		var err error
		req, err = ed.VaryGeneratedCandidate(ctx, a.RequestID, a.CandidateID)
		return err
	}); err != nil {
		return nil, err
	}
	return buildAssetGenerateResult(req, fmt.Sprintf("Generated %d variations for %s. The person must pick a candidate before it enters the project.", len(req.Candidates), req.TargetPath)), nil
}

func assetRecommend(ctx context.Context, c *Call) (*Result, error) {
	var a struct {
		RequestID   string `json:"requestId"`
		CandidateID string `json:"candidateId"`
		Reason      string `json:"reason"`
	}
	if err := c.Decode(&a); err != nil {
		return nil, err
	}
	if a.RequestID == "" || a.CandidateID == "" || a.Reason == "" {
		return nil, errors.New("asset_recommend: requestId, candidateId, and reason are required")
	}
	if err := c.Editor(ctx, func(ed *editor.Editor) error {
		return ed.RecommendGeneratedCandidate(a.RequestID, a.CandidateID, a.Reason)
	}); err != nil {
		return nil, err
	}
	return &Result{
		Text: fmt.Sprintf("Marked candidate %s of %s as recommended. Only the person can pick a candidate into the project.", a.CandidateID, a.RequestID),
		Structured: assetRecommendResult{
			RequestID:   a.RequestID,
			CandidateID: a.CandidateID,
			Reason:      a.Reason,
			Note:        "recommendation only; picking is person-only",
		},
	}, nil
}
