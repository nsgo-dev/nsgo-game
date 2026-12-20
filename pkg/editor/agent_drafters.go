package editor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

const (
	defaultAgentDraftTimeout = 30 * time.Second
	maxAgentDraftReplyBytes  = 256 * 1024
	maxCommitDraftFiles      = 64
	maxCommitDraftDiffRunes  = 1200
)

var agentDraftSeq atomic.Uint64

// ErrNoAgentConnected is returned by the default agent drafters when no local MCP client,
// injected AgentRunner, or active built-in model connection is available.
var ErrNoAgentConnected = errors.New("editor: no agent connected")

// ErrMalformedAgentDraft is returned when an agent drafter replies with malformed or invalid JSON.
var ErrMalformedAgentDraft = errors.New("editor: malformed agent draft answer")

// WireDefaultAgentDrafters installs the default one-shot agent drafters for merge suggestions,
// commit messages, and natural-language automations on any nil hook. Each drafter routes through
// the editor's configured agent connection (CLI/MCP or built-in model runner) and returns
// ErrNoAgentConnected when no agent is connected so the UI falls back quietly to rule-based labels.
func (e *Editor) WireDefaultAgentDrafters() {
	if e == nil {
		return
	}
	if e.MergeSuggester == nil {
		e.MergeSuggester = e.AgentMergeSuggestion
	}
	if e.CommitMessageDrafter == nil {
		e.CommitMessageDrafter = e.AgentCommitDraft
	}
	if e.AutomationDrafter == nil {
		e.AutomationDrafter = e.AgentAutomationDraft
	}
}

func (e *Editor) draftFallbackNote(err error) string {
	if errors.Is(err, ErrMalformedAgentDraft) {
		return e.T("agentDraft.fallbackMalformed")
	}
	return e.T("agentDraft.fallbackFailed")
}

func (e *Editor) resolveDraftRouteAndRunner(task AgentTaskKind) (route AgentModelRoute, runner AgentRunner, agentName, model string, err error) {
	if e == nil {
		return AgentRouteNone, nil, "", "", ErrNoAgentConnected
	}
	if e.agent.mode == AgentModeNone || e.agent.offline || e.AgentWeeklyLimitReached() {
		return AgentRouteNone, nil, "", "", ErrNoAgentConnected
	}
	return e.resolveRouteAndRunnerOptions(task, false, true)
}

func (e *Editor) runOneShotAgentDraft(ctx context.Context, kind string, task AgentTaskKind, prompt string) (raw string, lastMessage string, agentName string, err error) {
	route, runner, agentName, model, err := e.resolveDraftRouteAndRunner(task)
	if err != nil {
		return "", "", "", err
	}

	if br, ok := runner.(*builtInAgentRunner); ok {
		// One-shot drafters only request a single JSON reply from potentially untrusted diffs,
		// scene YAML, or user words: never expose editor MCP tools or touch interactive thread history.
		br.tools = nil
		br.ephemeral = true
	}

	baseCtx := ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	var (
		runCtx context.Context
		cancel context.CancelFunc
	)
	if _, hasDeadline := baseCtx.Deadline(); !hasDeadline {
		runCtx, cancel = context.WithTimeout(baseCtx, defaultAgentDraftTimeout)
	} else {
		runCtx, cancel = context.WithCancel(baseCtx)
	}
	defer cancel()

	seq := agentDraftSeq.Add(1)
	threadID := fmt.Sprintf("draft-%s-%d", kind, seq)
	defer e.deleteBuiltInThreadHistory(threadID)

	agentKind := ExternalAgentAuto
	if !route.IsBuiltIn() {
		if c, ok := e.AgentPrimaryClient(); ok {
			agentKind = DetectExternalAgentKind(c.Name)
		}
	}

	req := AgentRequest{
		ThreadID:    threadID,
		Prompt:      prompt,
		ProjectRoot: e.agentProjectRoot(),
		ScenePath:   e.ScenePath,
		SelectedID:  e.SelectedID,
		AgentKind:   agentKind,
		// One-shot drafters are strictly read-only text generation.
		Permissions: AgentPermissions{},
		Task:        task,
		Route:       route,
		Model:       model,
	}

	var (
		mu       sync.Mutex
		combined strings.Builder
		lastMsg  string
		doneText string
		evErr    string
		tooLarge bool
	)
	runErr := runner.Run(runCtx, req, func(ev AgentEvent) {
		mu.Lock()
		defer mu.Unlock()
		if tooLarge {
			return
		}
		switch ev.Kind {
		case AgentEventMessage:
			if ev.Text != "" {
				if combined.Len()+len(ev.Text) > maxAgentDraftReplyBytes {
					tooLarge = true
					cancel()
					return
				}
				combined.WriteString(ev.Text)
				if strings.TrimSpace(ev.Text) != "" {
					lastMsg = ev.Text
				}
			}
		case AgentEventDone:
			if ev.Text != "" {
				if len(ev.Text) > maxAgentDraftReplyBytes {
					tooLarge = true
					cancel()
					return
				}
				doneText = ev.Text
			}
		case AgentEventError:
			if ev.Err != "" {
				evErr = ev.Err
			}
		}
	})
	if tooLarge {
		return "", "", agentName, fmt.Errorf("%w: reply exceeds %d bytes", ErrMalformedAgentDraft, maxAgentDraftReplyBytes)
	}
	if runErr != nil {
		return "", "", agentName, runErr
	}
	if evErr != "" {
		return "", "", agentName, errors.New(evErr)
	}

	reply := strings.TrimSpace(combined.String())
	if reply == "" {
		reply = strings.TrimSpace(doneText)
	}
	if reply == "" {
		return "", "", agentName, fmt.Errorf("%w: empty agent reply", ErrMalformedAgentDraft)
	}
	return reply, lastMsg, agentName, nil
}

func unwrapJSONCodeFence(s string) string {
	trimmed := strings.TrimSpace(s)
	if !strings.HasPrefix(trimmed, "```") || !strings.HasSuffix(trimmed, "```") {
		return trimmed
	}
	nl := strings.IndexByte(trimmed, '\n')
	if nl < 0 || nl+1 > len(trimmed)-3 {
		return trimmed
	}
	header := strings.TrimSpace(trimmed[3:nl])
	if header != "" && !strings.EqualFold(header, "json") {
		return trimmed
	}
	body := trimmed[nl+1 : len(trimmed)-3]
	return strings.TrimSpace(body)
}

func decodeStrictDraftJSONObject(raw string, dst any) error {
	if len(raw) > maxAgentDraftReplyBytes {
		return fmt.Errorf("%w: reply exceeds %d bytes", ErrMalformedAgentDraft, maxAgentDraftReplyBytes)
	}
	body := unwrapJSONCodeFence(raw)
	if !strings.HasPrefix(body, "{") || !strings.HasSuffix(body, "}") {
		return fmt.Errorf("%w: reply must be a single JSON object", ErrMalformedAgentDraft)
	}
	dec := json.NewDecoder(strings.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("%w: %v", ErrMalformedAgentDraft, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("%w: unexpected trailing data after JSON object", ErrMalformedAgentDraft)
	}
	return nil
}

func decodeAgentDraftReply[T any](raw, lastMessage string) (T, error) {
	var zero T
	var out T
	if err := decodeStrictDraftJSONObject(raw, &out); err == nil {
		return out, nil
	} else {
		// If a runner streamed multiple separate message blocks (e.g. a thought followed by JSON),
		// accept ONLY the final non-empty message block when it is itself a strict JSON object.
		candidate := strings.TrimSpace(lastMessage)
		if candidate != "" && candidate != raw {
			var alt T
			if altErr := decodeStrictDraftJSONObject(candidate, &alt); altErr == nil {
				return alt, nil
			}
		}
		return zero, err
	}
}

// --- 1. Merge conflict suggestion drafter ---

type mergeSuggestPromptPayload struct {
	ScenePath  string                 `json:"scenePath,omitempty"`
	Mine       MergeSideMeta          `json:"mine"`
	Theirs     MergeSideMeta          `json:"theirs"`
	Item       mergeSuggestPromptItem `json:"item"`
	AutoMerged []MergeAutoItem        `json:"autoMerged,omitempty"`
}

type mergeSuggestPromptItem struct {
	ID            string                      `json:"id"`
	Scope         string                      `json:"scope"`
	Layer         string                      `json:"layer,omitempty"`
	ObjectID      string                      `json:"objectId,omitempty"`
	Target        string                      `json:"target,omitempty"`
	Name          string                      `json:"name"`
	Kind          string                      `json:"kind"`
	Summary       string                      `json:"summary"`
	Conflicts     []sceneformat.MergeConflict `json:"conflicts"`
	BaseYAML      string                      `json:"baseYaml,omitempty"`
	MineYAML      string                      `json:"mineYaml,omitempty"`
	TheirsYAML    string                      `json:"theirsYaml,omitempty"`
	MineDeleted   bool                        `json:"mineDeleted,omitempty"`
	TheirsDeleted bool                        `json:"theirsDeleted,omitempty"`
}

type agentMergeSuggestionJSON struct {
	Meta      string            `json:"meta"`
	YAML      string            `json:"yaml"`
	Reason    string            `json:"reason"`
	Deleted   bool              `json:"deleted"`
	FieldSide map[string]string `json:"fieldSide"`
}

func marshalObjectYAML(obj *sceneformat.ObjectDoc) string {
	if obj == nil {
		return ""
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(obj); err != nil {
		return ""
	}
	_ = enc.Close()
	return strings.TrimSpace(buf.String())
}

func buildMergeSuggestPrompt(req MergeSuggestRequest) (string, error) {
	item := mergeSuggestPromptItem{
		ID:            req.Item.ID,
		Scope:         req.Item.Scope,
		Layer:         req.Item.Layer,
		ObjectID:      req.Item.ObjectID,
		Target:        req.Item.Target,
		Name:          req.Item.Name,
		Kind:          req.Item.Kind,
		Summary:       req.Item.Summary,
		Conflicts:     req.Item.Conflicts,
		MineDeleted:   req.Item.Mine.Deleted,
		TheirsDeleted: req.Item.Theirs.Deleted,
	}
	if req.Item.Scope == "object" {
		item.BaseYAML = marshalObjectYAML(req.Item.BaseObj)
		if req.Item.MineObj != nil {
			item.MineYAML = marshalObjectYAML(req.Item.MineObj)
		} else {
			item.MineYAML = req.Item.Mine.YAML
		}
		if req.Item.TheirsObj != nil {
			item.TheirsYAML = marshalObjectYAML(req.Item.TheirsObj)
		} else {
			item.TheirsYAML = req.Item.Theirs.YAML
		}
	} else {
		item.MineYAML = req.Item.Mine.YAML
		item.TheirsYAML = req.Item.Theirs.YAML
	}

	payload := mergeSuggestPromptPayload{
		ScenePath:  req.ScenePath,
		Mine:       req.Mine,
		Theirs:     req.Theirs,
		Item:       item,
		AutoMerged: req.AutoMerged,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return "Suggest a merge resolution for this NSGo scene conflict item. " +
		"Reply with a single JSON object and no other text matching: " +
		`{"meta":"short label","yaml":"resolved object YAML mapping (keep id unchanged) or empty when deleted is true","reason":"concise explanation","deleted":false,"fieldSide":{"field":"mine|theirs"}}.` +
		"\n\nRequest:\n" + string(raw), nil
}

// AgentMergeSuggestion sends a short one-shot request through the editor's configured agent route
// with req and parses a validated MergeSuggestion JSON answer. Returns ErrNoAgentConnected when no
// agent is connected and wraps ErrMalformedAgentDraft when the reply cannot be validated.
func (e *Editor) AgentMergeSuggestion(ctx context.Context, req MergeSuggestRequest) (MergeSuggestion, error) {
	prompt, err := buildMergeSuggestPrompt(req)
	if err != nil {
		return MergeSuggestion{}, err
	}
	raw, lastMsg, _, err := e.runOneShotAgentDraft(ctx, "merge", AgentTaskSceneEdit, prompt)
	if err != nil {
		return MergeSuggestion{}, err
	}
	return parseMergeSuggestAnswer(req, raw, lastMsg, e.objectParseOptions())
}

func parseMergeSuggestAnswer(req MergeSuggestRequest, raw, lastMsg string, opts sceneformat.ParseOptions) (MergeSuggestion, error) {
	ans, err := decodeAgentDraftReply[agentMergeSuggestionJSON](raw, lastMsg)
	if err != nil {
		return MergeSuggestion{}, err
	}
	reason := strings.TrimSpace(ans.Reason)
	if reason == "" {
		return MergeSuggestion{}, fmt.Errorf("%w: merge suggestion requires a non-empty reason", ErrMalformedAgentDraft)
	}
	fieldSide := make(map[string]MergeChoice, len(ans.FieldSide))
	for k, v := range ans.FieldSide {
		choice := MergeChoice(strings.TrimSpace(v))
		if choice != MergeChoiceMine && choice != MergeChoiceTheirs {
			return MergeSuggestion{}, fmt.Errorf("%w: invalid fieldSide %q=%q (want mine or theirs)", ErrMalformedAgentDraft, k, v)
		}
		fieldSide[k] = choice
	}
	meta := strings.TrimSpace(ans.Meta)
	yamlText := strings.TrimSpace(ans.YAML)
	if ans.Deleted {
		if meta == "" {
			meta = "deleted"
		}
		if yamlText == "" && req.Item.ObjectID != "" {
			yamlText = fmt.Sprintf("# %s deleted", req.Item.ObjectID)
		}
	} else if meta == "" {
		meta = "agent suggestion"
	}

	sug := MergeSuggestion{
		Meta:      meta,
		YAML:      yamlText,
		Reason:    reason,
		Deleted:   ans.Deleted,
		FieldSide: fieldSide,
	}
	if err := validateMergeSuggestion(&req.Item, &sug, req.MergedDoc, opts); err != nil {
		return MergeSuggestion{}, err
	}
	return sug, nil
}

func validateMergeSuggestion(item *MergeConflictItem, sug *MergeSuggestion, mergedDoc *sceneformat.SceneDoc, opts sceneformat.ParseOptions) error {
	if item == nil || sug == nil {
		return fmt.Errorf("%w: nil merge suggestion", ErrMalformedAgentDraft)
	}
	for k, choice := range sug.FieldSide {
		if choice != MergeChoiceMine && choice != MergeChoiceTheirs {
			return fmt.Errorf("%w: invalid fieldSide %q=%q", ErrMalformedAgentDraft, k, choice)
		}
	}
	if item.Scope != "object" {
		if strings.TrimSpace(sug.YAML) == "" && len(sug.FieldSide) == 0 && !sug.Deleted {
			return fmt.Errorf("%w: non-object merge suggestion requires yaml or fieldSide", ErrMalformedAgentDraft)
		}
		if strings.TrimSpace(sug.YAML) == "" && len(sug.FieldSide) > 0 {
			var lines []string
			for _, c := range item.Conflicts {
				pick := sug.FieldSide[c.Field]
				if pick == "" {
					pick = sug.FieldSide[nonEmpty(c.Field, c.Target, c.Scope)]
				}
				val := c.Ours
				if pick == MergeChoiceTheirs {
					val = c.Theirs
				}
				field := nonEmpty(c.Field, c.Target, c.Scope)
				lines = append(lines, fmt.Sprintf("%s: %s", field, formatScalar(val)))
			}
			sug.YAML = strings.Join(lines, "\n")
		}
		return nil
	}

	if sug.Deleted {
		sug.Object = nil
		if strings.TrimSpace(sug.YAML) == "" && item.ObjectID != "" {
			sug.YAML = fmt.Sprintf("# %s deleted", item.ObjectID)
		}
		return nil
	}

	if sug.Object == nil {
		if strings.TrimSpace(sug.YAML) == "" {
			return fmt.Errorf("%w: object merge suggestion requires yaml or deleted=true", ErrMalformedAgentDraft)
		}
		parsed, del, err := parseCustomObjectYAML(item, sug.YAML, mergedDoc, opts)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrMalformedAgentDraft, err)
		}
		if del || parsed == nil {
			return fmt.Errorf("%w: object yaml cannot be empty unless deleted is true", ErrMalformedAgentDraft)
		}
		sug.Object = parsed
	} else {
		if sug.Object.ID == "" {
			sug.Object.ID = item.ObjectID
		}
		if sug.Object.ID != item.ObjectID {
			return fmt.Errorf("%w: object id %q must stay %q", ErrMalformedAgentDraft, sug.Object.ID, item.ObjectID)
		}
	}

	if mergedDoc != nil && sug.Object != nil {
		if err := validateMergedObjectCandidate(mergedDoc, item, sug.Object, opts); err != nil {
			return fmt.Errorf("%w: %v", ErrMalformedAgentDraft, err)
		}
	}
	return nil
}

func validateMergedObjectCandidate(mergedDoc *sceneformat.SceneDoc, item *MergeConflictItem, obj *sceneformat.ObjectDoc, opts sceneformat.ParseOptions) error {
	doc := mergedDoc.Clone()
	replaced := replaceObjectInScene(doc, item.ObjectID, obj)
	if !replaced {
		layerName := nonEmpty(item.MineLayer, item.TheirsLayer, item.Layer)
		inserted := false
		for i := range doc.Layers {
			if doc.Layers[i].Name == layerName {
				doc.Layers[i].Objects = append(doc.Layers[i].Objects, *mergeCloneObjectDocPtr(obj))
				inserted = true
				break
			}
		}
		if !inserted && len(doc.Layers) > 0 {
			doc.Layers[0].Objects = append(doc.Layers[0].Objects, *mergeCloneObjectDocPtr(obj))
		}
	}
	return validateSceneWith(doc, opts)
}

func replaceObjectInScene(doc *sceneformat.SceneDoc, objectID string, replacement *sceneformat.ObjectDoc) bool {
	if doc == nil || replacement == nil {
		return false
	}
	for i := range doc.Layers {
		if replaceObjectInSlice(doc.Layers[i].Objects, objectID, replacement) {
			return true
		}
	}
	return false
}

func replaceObjectInSlice(objs []sceneformat.ObjectDoc, objectID string, replacement *sceneformat.ObjectDoc) bool {
	for i := range objs {
		if objs[i].ID == objectID {
			objs[i] = *mergeCloneObjectDocPtr(replacement)
			return true
		}
		if len(objs[i].Children) > 0 && replaceObjectInSlice(objs[i].Children, objectID, replacement) {
			return true
		}
	}
	return false
}

// --- 2. Commit message drafter ---

type commitDraftPromptPayload struct {
	Branch          string                  `json:"branch,omitempty"`
	HeadSHA         string                  `json:"headSha,omitempty"`
	Files           []commitDraftPromptFile `json:"files"`
	Reviews         int                     `json:"reviews,omitempty"`
	PlaytestSummary string                  `json:"playtestSummary,omitempty"`
	AgentRequests   int                     `json:"agentRequests,omitempty"`
	Checks          ChangesCheckStatus      `json:"checks"`
}

type commitDraftPromptFile struct {
	Path       string            `json:"path"`
	Status     ChangesFileStatus `json:"status"`
	Category   ChangesCategory   `json:"category"`
	PlusLines  int               `json:"plusLines,omitempty"`
	MinusLines int               `json:"minusLines,omitempty"`
	Detail     string            `json:"detail,omitempty"`
	Diff       string            `json:"diff,omitempty"`
}

type agentCommitDraftJSON struct {
	Summary     string `json:"summary"`
	Description string `json:"description"`
	Provenance  string `json:"provenance"`
	Attribution string `json:"attribution"`
}

func buildCommitDraftPrompt(req CommitDraftRequest) (string, error) {
	limit := min(len(req.Files), maxCommitDraftFiles)
	files := make([]commitDraftPromptFile, 0, limit)
	for i := 0; i < limit; i++ {
		f := req.Files[i]
		diffSnippet := ""
		if len(f.Diff) > 0 {
			var b strings.Builder
			for _, ln := range f.Diff {
				switch ln.Kind {
				case DiffLineAdd:
					b.WriteString("+")
				case DiffLineDel:
					b.WriteString("-")
				default:
					continue
				}
				b.WriteString(ln.Text)
				b.WriteByte('\n')
				if b.Len() >= maxCommitDraftDiffRunes {
					break
				}
			}
			diffSnippet = truncateRunes(strings.TrimSpace(b.String()), maxCommitDraftDiffRunes)
		}
		files = append(files, commitDraftPromptFile{
			Path:       f.Path,
			Status:     f.Status,
			Category:   f.Category,
			PlusLines:  f.PlusLines,
			MinusLines: f.MinusLines,
			Detail:     f.Detail,
			Diff:       diffSnippet,
		})
	}
	payload := commitDraftPromptPayload{
		Branch:          req.Branch,
		HeadSHA:         req.HeadSHA,
		Files:           files,
		Reviews:         req.Reviews,
		PlaytestSummary: req.PlaytestSummary,
		AgentRequests:   req.AgentRequests,
		Checks:          req.Checks,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return "Draft a concise Git commit message for these NSGo game changes. " +
		"Reply with a single JSON object and no other text matching: " +
		`{"summary":"one-line commit summary","description":"bullet points describing the changes","provenance":"optional short source label","attribution":"optional agent attribution line"}.` +
		"\n\nRequest:\n" + string(raw), nil
}

// AgentCommitDraft sends a short one-shot request through the editor's configured agent route
// with req and parses a validated CommitDraft JSON answer. Returns ErrNoAgentConnected when no
// agent is connected and wraps ErrMalformedAgentDraft when the reply cannot be validated.
func (e *Editor) AgentCommitDraft(ctx context.Context, req CommitDraftRequest) (CommitDraft, error) {
	if len(req.Files) == 0 {
		return CommitDraft{}, ErrNoAgentConnected
	}
	prompt, err := buildCommitDraftPrompt(req)
	if err != nil {
		return CommitDraft{}, err
	}
	raw, lastMsg, agentName, err := e.runOneShotAgentDraft(ctx, "commit", AgentTaskSceneEdit, prompt)
	if err != nil {
		return CommitDraft{}, err
	}
	return parseCommitDraftAnswer(req, agentName, raw, lastMsg)
}

func defaultAgentCommitProvenance(req CommitDraftRequest, agentName string) string {
	switch {
	case req.Reviews > 0 && req.PlaytestSummary != "":
		unit := "reviews"
		if req.Reviews == 1 {
			unit = "review"
		}
		return fmt.Sprintf("Drafted from %d %s and a playtest", req.Reviews, unit)
	case req.Reviews > 0:
		unit := "reviews"
		if req.Reviews == 1 {
			unit = "review"
		}
		return fmt.Sprintf("Drafted from %d %s", req.Reviews, unit)
	case req.PlaytestSummary != "":
		return "Drafted from a playtest"
	case strings.TrimSpace(agentName) != "":
		return fmt.Sprintf("Drafted by %s", strings.TrimSpace(agentName))
	default:
		return "Drafted by agent"
	}
}

func parseCommitDraftAnswer(req CommitDraftRequest, agentName, raw, lastMsg string) (CommitDraft, error) {
	ans, err := decodeAgentDraftReply[agentCommitDraftJSON](raw, lastMsg)
	if err != nil {
		return CommitDraft{}, err
	}
	summary := strings.TrimSpace(ans.Summary)
	draft := CommitDraft{
		Summary:     summary,
		Description: strings.TrimSpace(ans.Description),
		Provenance:  strings.TrimSpace(ans.Provenance),
		Attribution: strings.TrimSpace(ans.Attribution),
	}
	if err := validateCommitDraft(draft); err != nil {
		return CommitDraft{}, err
	}
	if draft.Provenance == "" {
		draft.Provenance = defaultAgentCommitProvenance(req, agentName)
	}
	if draft.Attribution == "" && req.AgentRequests > 0 {
		unit := "agent requests"
		if req.AgentRequests == 1 {
			unit = "agent request"
		}
		draft.Attribution = fmt.Sprintf("Made from %d %s, reviewed and kept", req.AgentRequests, unit)
	}
	return draft, nil
}

func validateCommitDraft(draft CommitDraft) error {
	summary := strings.TrimSpace(draft.Summary)
	if summary == "" {
		return fmt.Errorf("%w: commit draft requires a non-empty summary", ErrMalformedAgentDraft)
	}
	if strings.ContainsAny(summary, "\r\n\x00") {
		return fmt.Errorf("%w: commit summary must be a single line without NUL bytes", ErrMalformedAgentDraft)
	}
	if strings.IndexByte(draft.Description, 0) >= 0 {
		return fmt.Errorf("%w: commit description must not contain NUL bytes", ErrMalformedAgentDraft)
	}
	if strings.ContainsAny(draft.Provenance, "\r\n\x00") {
		return fmt.Errorf("%w: commit provenance must be a single line without NUL bytes", ErrMalformedAgentDraft)
	}
	if strings.ContainsAny(draft.Attribution, "\r\n\x00") {
		return fmt.Errorf("%w: commit attribution must be a single line without NUL bytes", ErrMalformedAgentDraft)
	}
	return nil
}

// --- 3. Automation rule drafter ---

type automationDraftPromptPayload struct {
	Words string `json:"words"`
}

type agentAutomationTriggerJSON struct {
	Event    string `json:"event"`
	Glob     string `json:"glob"`
	Kind     string `json:"kind"`
	Platform string `json:"platform"`
	Time     string `json:"time"`
}

type agentAutomationRuleJSON struct {
	ID          string                     `json:"id"`
	Name        string                     `json:"name"`
	Enabled     *bool                      `json:"enabled"`
	Trigger     agentAutomationTriggerJSON `json:"trigger"`
	Instruction string                     `json:"instruction"`
}

func buildAutomationDraftPrompt(words string) (string, error) {
	raw, err := json.Marshal(automationDraftPromptPayload{Words: strings.TrimSpace(words)})
	if err != nil {
		return "", err
	}
	return "Convert these words into one NSGo editor automation rule. " +
		"Reply with a single JSON object and no other text matching: " +
		`{"id":"lowercase-kebab-id","name":"short WHEN label","enabled":true,"trigger":{"event":"file_changed|review_kept|file_added|before_export|daily","glob":"optional project-relative glob (required for file_changed)","kind":"optional file kind for file_added (prefab|scene|tileset|cutscene|material|particles|rig|screen|datatable|script|asset|any)","platform":"optional platform for before_export (ios|android|web|macos|windows|linux)","time":"optional HH:MM for daily"},"instruction":"what the agent should do"}.` +
		" Omit or leave empty trigger fields that do not apply to the chosen trigger.event." +
		"\n\nRequest:\n" + string(raw), nil
}

// AgentAutomationDraft sends a short one-shot request through the editor's configured agent route
// with words and parses a validated AutomationRule JSON answer. Returns ErrNoAgentConnected when no
// agent is connected and wraps ErrMalformedAgentDraft when the reply cannot be validated.
func (e *Editor) AgentAutomationDraft(ctx context.Context, words string) (AutomationRule, error) {
	trimmed := strings.TrimSpace(words)
	if trimmed == "" {
		return AutomationRule{}, errors.New("editor: empty automation description")
	}
	prompt, err := buildAutomationDraftPrompt(trimmed)
	if err != nil {
		return AutomationRule{}, err
	}
	raw, lastMsg, _, err := e.runOneShotAgentDraft(ctx, "automation", AgentTaskSceneEdit, prompt)
	if err != nil {
		return AutomationRule{}, err
	}
	return parseAutomationDraftAnswer(raw, lastMsg)
}

func parseAutomationDraftAnswer(raw, lastMsg string) (AutomationRule, error) {
	ans, err := decodeAgentDraftReply[agentAutomationRuleJSON](raw, lastMsg)
	if err != nil {
		return AutomationRule{}, err
	}
	enabled := true
	if ans.Enabled != nil {
		enabled = *ans.Enabled
	}
	rule := AutomationRule{
		ID:      strings.TrimSpace(ans.ID),
		Name:    strings.TrimSpace(ans.Name),
		Enabled: enabled,
		Trigger: AutomationTrigger{
			Event:    AutomationTriggerKind(strings.TrimSpace(ans.Trigger.Event)),
			Glob:     strings.TrimSpace(ans.Trigger.Glob),
			Kind:     AutomationFileKind(strings.TrimSpace(ans.Trigger.Kind)),
			Platform: strings.TrimSpace(ans.Trigger.Platform),
			Time:     strings.TrimSpace(ans.Trigger.Time),
		},
		Instruction: strings.TrimSpace(ans.Instruction),
	}
	if err := validateAutomationRule(rule, "automations[0]"); err != nil {
		return AutomationRule{}, fmt.Errorf("%w: %v", ErrMalformedAgentDraft, err)
	}
	return rule, nil
}
