//go:build !ios && !android && !js

package editor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/internal/acp"
)

// acpProtocolVersion is the Agent Client Protocol version the runner speaks.
const acpProtocolVersion = 1

// acpCancelGrace is how long a cancelled turn waits for the agent to answer session/prompt with the cancelled stop reason before the runner stops the agent process.
const acpCancelGrace = 10 * time.Second

// acpExitGrace is how long the runner waits for an agent to exit after it closes the agent's stdin before it stops the process.
const acpExitGrace = 3 * time.Second

// ACPAgentRunner runs an Agent Client Protocol agent over JSON-RPC on stdio.
type ACPAgentRunner struct {
	// Definitions optionally replaces the built-in table; Run uses its acp rows in order. Without it Run tries the built-in acp rows that are not ExplicitOnly.
	Definitions []AgentDefinition
	// Command starts an agent with the row's binary as written. Nil looks the binary up like the claude and codex CLIs and uses exec.CommandContext. The context passed to it outlives a cancelled turn long enough for the agent to receive session/cancel.
	Command func(context.Context, string, ...string) *exec.Cmd
	// stderrLog, when set, tees the agent process's stderr into a diagnostics stream.
	stderrLog io.Writer
}

type acpBootstrapError struct{ err error }

func (e *acpBootstrapError) Error() string { return e.err.Error() }
func (e *acpBootstrapError) Unwrap() error { return e.err }

// Run sends req to the first agent of the runner's definitions (the built-in ones that are not ExplicitOnly when Definitions is empty) that speaks the Agent Client Protocol and reports its progress to emit. An agent that fails before its prompt is sent is retried with its fallback arguments and then the next ACP definition; any other error ends the turn, so a turn is never sent twice.
func (r *ACPAgentRunner) Run(ctx context.Context, req AgentRequest, emit func(AgentEvent)) error {
	if err := validateCLISessionID(req.SessionID); err != nil {
		return err
	}
	if err := validateCLIModelValue("model", req.Model); err != nil {
		return err
	}
	if err := validateCLIModelValue("reasoning effort", req.ReasoningEffort); err != nil {
		return err
	}
	defs := r.Definitions
	if len(defs) == 0 {
		for _, def := range BuiltinAgentDefinitions() {
			if !def.ExplicitOnly {
				defs = append(defs, def)
			}
		}
	}
	var last error
	for _, def := range defs {
		if def.Adapter != AgentAdapterACP {
			continue
		}
		argsSets := append([][]string{def.ACPArgs}, def.ACPFallbacks...)
		for _, args := range argsSets {
			if err := ctx.Err(); err != nil {
				return err
			}
			err := r.runDefinition(ctx, def, args, req, emit)
			if err == nil {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var bootstrap *acpBootstrapError
			if !errors.As(err, &bootstrap) {
				return err
			}
			last = err
		}
	}
	if last != nil {
		return last
	}
	return errors.New("agent runner: no ACP agent configured")
}

// acpInitializeResult is the part of the initialize response the runner reads.
type acpInitializeResult struct {
	ProtocolVersion   int `json:"protocolVersion"`
	AgentCapabilities struct {
		LoadSession         bool `json:"loadSession"`
		SessionCapabilities struct {
			Resume *json.RawMessage `json:"resume"`
		} `json:"sessionCapabilities"`
	} `json:"agentCapabilities"`
}

// acpSessionResult is the part of a session/new, session/load or session/resume response the runner reads.
type acpSessionResult struct {
	SessionID     string                   `json:"sessionId"`
	ConfigOptions []acpSessionConfigOption `json:"configOptions"`
	// Models is the older model list Gemini CLI still sends instead of a model config option.
	Models *struct {
		AvailableModels []struct {
			ModelID string `json:"modelId"`
		} `json:"availableModels"`
	} `json:"models"`
}

type acpSessionConfigOption struct {
	ID       string          `json:"id"`
	Category string          `json:"category"`
	Type     string          `json:"type"`
	Options  json.RawMessage `json:"options"`
}

// offers reports whether a select option lists value, in either the ungrouped or the grouped form.
func (o acpSessionConfigOption) offers(value string) bool {
	if o.Type != "select" {
		return false
	}
	var entries []struct {
		Value   string `json:"value"`
		Options []struct {
			Value string `json:"value"`
		} `json:"options"`
	}
	if json.Unmarshal(o.Options, &entries) != nil {
		return false
	}
	for _, entry := range entries {
		if entry.Value == value {
			return true
		}
		for _, nested := range entry.Options {
			if nested.Value == value {
				return true
			}
		}
	}
	return false
}

func (r *ACPAgentRunner) runDefinition(ctx context.Context, def AgentDefinition, args []string, req AgentRequest, emit func(AgentEvent)) error {
	command := r.Command
	bin := def.Binary
	if command == nil {
		command = exec.CommandContext
		resolved, ok := resolveLocalAgentBinary(def.Binary)
		if !ok {
			return &acpBootstrapError{fmt.Errorf("%s CLI not found in PATH or standard install locations: install %s or connect an agent", def.Binary, def.Label)}
		}
		bin = resolved
	}
	args = slices.Clone(args)
	if def.ModelFlag != "" && req.Model != "" {
		args = append(args, def.ModelFlag, req.Model)
	}
	cwd, err := filepath.Abs(req.ProjectRoot)
	if err != nil {
		return &acpBootstrapError{fmt.Errorf("acp: project root: %w", err)}
	}
	// The process outlives ctx: a cancelled turn sends session/cancel and waits for the agent's answer before the process is stopped.
	procCtx, stopProc := context.WithCancel(context.Background())
	defer stopProc()
	cmd := command(procCtx, bin, args...)
	if req.ProjectRoot != "" {
		cmd.Dir = cwd
	}
	if cmd.Env == nil {
		cmd.Env = acpAgentEnv(bin, req.TaskID)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return &acpBootstrapError{fmt.Errorf("acp: stdout pipe: %w", err)}
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return &acpBootstrapError{fmt.Errorf("acp: stdin pipe: %w", err)}
	}
	stderr := &cappedBuffer{limit: maxCLISstderrBytes}
	cmd.Stderr = teeWriter(stderr, r.stderrLog)
	if err := cmd.Start(); err != nil {
		return &acpBootstrapError{fmt.Errorf("acp: start %s: %w", def.Binary, err)}
	}
	defer func() {
		_ = stdin.Close()
		waited := make(chan struct{})
		go func() { _ = cmd.Wait(); close(waited) }()
		select {
		case <-waited:
		case <-time.After(acpExitGrace):
			stopProc()
			<-waited
		}
	}()
	// withStderr adds what the agent wrote to stderr to an error, which is where agents explain a failed start.
	withStderr := func(err error) error {
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			return fmt.Errorf("%w: %s", err, detail)
		}
		return err
	}

	client := acp.New(stdout, stdin)
	turn := &acpTurn{client: client, emit: emit}
	initialize := map[string]any{"protocolVersion": acpProtocolVersion, "clientInfo": map[string]any{"name": "nsgo-game-editor", "version": "1"}, "clientCapabilities": map[string]any{}}
	raw, err := client.Initialize(ctx, initialize, turn.handle)
	if err != nil {
		return &acpBootstrapError{withStderr(err)}
	}
	var init acpInitializeResult
	if err := json.Unmarshal(raw, &init); err != nil {
		return &acpBootstrapError{fmt.Errorf("acp: decode initialize: %w", err)}
	}
	if init.ProtocolVersion != acpProtocolVersion {
		return &acpBootstrapError{fmt.Errorf("acp: %s speaks protocol version %d, the editor speaks %d", def.Label, init.ProtocolVersion, acpProtocolVersion)}
	}

	servers := acpMCPServers(req.MCPServers, req.TaskID)
	var session acpSessionResult
	sessionID := ""
	if req.SessionID != "" {
		params := map[string]any{"sessionId": req.SessionID, "cwd": cwd, "mcpServers": servers}
		switch {
		case init.AgentCapabilities.SessionCapabilities.Resume != nil:
			raw, err = client.SessionResume(ctx, params, turn.handle)
		case init.AgentCapabilities.LoadSession:
			// session/load replays the session as session/update notifications, which the thread already shows.
			turn.replaying = true
			raw, err = client.SessionLoad(ctx, params, turn.handle)
			turn.replaying = false
		default:
			err = errors.New("acp: agent resumes no sessions")
		}
		if err == nil && json.Unmarshal(raw, &session) == nil {
			sessionID = req.SessionID
		} else if ctx.Err() != nil {
			return ctx.Err()
		}
		// A session the agent cannot continue, such as one another agent started, gives way to a new one.
	}
	if sessionID == "" {
		raw, err = client.SessionNew(ctx, map[string]any{"cwd": cwd, "mcpServers": servers}, turn.handle)
		if err != nil {
			return &acpBootstrapError{withStderr(err)}
		}
		session = acpSessionResult{}
		if err := json.Unmarshal(raw, &session); err != nil || session.SessionID == "" {
			return &acpBootstrapError{fmt.Errorf("acp: session/new returned no sessionId")}
		}
		sessionID = session.SessionID
	}
	turn.sessionID = sessionID
	emit(AgentEvent{Kind: AgentEventSession, SessionID: sessionID})

	if req.Model != "" && def.ModelFlag == "" {
		if err := setACPModel(ctx, client, turn, sessionID, session, req.Model); err != nil {
			return err
		}
	}
	if req.ReasoningEffort != "" {
		for _, option := range session.ConfigOptions {
			if option.Category == "thought_level" && option.offers(req.ReasoningEffort) {
				if _, err := client.SessionSetConfigOption(ctx, map[string]any{"sessionId": sessionID, "configId": option.ID, "value": req.ReasoningEffort}, turn.handle); err != nil {
					return err
				}
				break
			}
		}
	}

	// The prompt's own context ends acpCancelGrace after ctx does, so the agent can answer session/cancel with the cancelled stop reason first.
	promptCtx, stopPrompt := context.WithCancel(context.Background())
	defer stopPrompt()
	promptDone := make(chan struct{})
	defer close(promptDone)
	go func() {
		select {
		case <-ctx.Done():
			_ = client.Cancel(map[string]any{"sessionId": sessionID})
			select {
			case <-time.After(acpCancelGrace):
				stopPrompt()
			case <-promptDone:
			}
		case <-promptDone:
		}
	}()
	promptParams := map[string]any{"sessionId": sessionID, "prompt": []map[string]any{{"type": "text", "text": RenderAgentModelInput(req).FullPrompt}}}
	result, err := client.Prompt(promptCtx, promptParams, turn.handle)
	turn.flush()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return withStderr(err)
	}
	var done struct {
		StopReason string `json:"stopReason"`
		Usage      *struct {
			InputTokens  int `json:"inputTokens"`
			OutputTokens int `json:"outputTokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(result, &done); err != nil {
		return fmt.Errorf("acp: decode session/prompt result: %w", err)
	}
	if done.Usage != nil && (done.Usage.InputTokens > 0 || done.Usage.OutputTokens > 0) {
		emit(AgentEvent{Kind: AgentEventUsage, InputTokens: done.Usage.InputTokens, OutputTokens: done.Usage.OutputTokens})
	}
	if text := acpStopReasonMessage(done.StopReason); text != "" {
		emit(AgentEvent{Kind: AgentEventMessage, Text: text})
	}
	emit(AgentEvent{Kind: AgentEventDone})
	return nil
}

// setACPModel picks model for the session through its model config option, or through session/set_model when the agent lists models the older way. A model the agent does not offer is left alone, so the agent keeps its own default rather than failing the turn.
func setACPModel(ctx context.Context, client *acp.Client, turn *acpTurn, sessionID string, session acpSessionResult, model string) error {
	for _, option := range session.ConfigOptions {
		if option.Category == "model" && option.offers(model) {
			_, err := client.SessionSetConfigOption(ctx, map[string]any{"sessionId": sessionID, "configId": option.ID, "value": model}, turn.handle)
			return err
		}
	}
	if session.Models != nil {
		for _, m := range session.Models.AvailableModels {
			if m.ModelID == model {
				_, err := client.SessionSetModel(ctx, map[string]any{"sessionId": sessionID, "modelId": model}, turn.handle)
				return err
			}
		}
	}
	return nil
}

// acpStopReasonMessage returns the message a turn that ended for reason shows, or "" for a turn the agent finished.
func acpStopReasonMessage(reason string) string {
	switch reason {
	case "", "end_turn":
		return ""
	case "max_tokens":
		return "The agent reached its output limit before it finished. Continue to resume this turn."
	case "max_turn_requests":
		return "The agent reached its limit of model requests for one turn. Continue to resume this turn."
	case "cancelled":
		return "The agent stopped this turn. Continue to resume it."
	case "refusal":
		return "The agent refused this request."
	default:
		return fmt.Sprintf("The agent stopped (%s). Continue to resume this turn.", reason)
	}
}

// acpTurn maps one turn's ACP messages to AgentEvents and answers the agent's requests.
type acpTurn struct {
	client    *acp.Client
	emit      func(AgentEvent)
	sessionID string
	// replaying is set while session/load replays history the thread already shows.
	replaying bool
	// message collects agent_message_chunk text until the message ends.
	message strings.Builder
}

// flush emits the message collected so far.
func (t *acpTurn) flush() {
	if t.message.Len() == 0 {
		return
	}
	t.emit(AgentEvent{Kind: AgentEventMessage, Text: t.message.String()})
	t.message.Reset()
}

// acpUpdate is the part of a session/update notification's update the runner reads.
type acpUpdate struct {
	SessionUpdate string `json:"sessionUpdate"`
	Content       struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	ToolCallID string `json:"toolCallId"`
	Title      string `json:"title"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Entries    []struct {
		Content string `json:"content"`
	} `json:"entries"`
}

// handle answers the agent's requests and maps its session/update notifications to events.
func (t *acpTurn) handle(n acp.Notification) error {
	if n.IsRequest() {
		if n.Method != "session/request_permission" {
			return t.client.Respond(n.ID, nil, &acp.RPCError{Code: acp.CodeMethodNotFound, Message: "method not found: " + n.Method})
		}
		var permission acp.PermissionRequest
		if err := json.Unmarshal(n.Params, &permission); err != nil {
			return fmt.Errorf("acp: decode session/request_permission: %w", err)
		}
		option, err := acp.ChoosePermission(permission, editorMCPServerName)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(permission.Options, func(o acp.PermissionOption) bool { return o.OptionID == option && o.Kind == "allow_once" }) {
			t.flush()
			t.emit(AgentEvent{Kind: AgentEventStep, StepID: permission.ToolCall.ToolCallID, StepTitle: permission.ToolCall.Title, ToolName: permission.ToolCall.Name, StepStatus: AgentStepDenied})
		}
		return t.client.Respond(n.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": option}}, nil)
	}
	if n.Method != "session/update" || t.replaying {
		return nil
	}
	var note struct {
		SessionID string    `json:"sessionId"`
		Update    acpUpdate `json:"update"`
	}
	if err := json.Unmarshal(n.Params, &note); err != nil {
		return fmt.Errorf("acp: decode session/update: %w", err)
	}
	if t.sessionID != "" && note.SessionID != "" && note.SessionID != t.sessionID {
		return nil
	}
	update := note.Update
	switch update.SessionUpdate {
	case "agent_message_chunk":
		if update.Content.Type == "text" {
			t.message.WriteString(update.Content.Text)
		}
	case "plan":
		t.flush()
		steps := make([]string, 0, len(update.Entries))
		for _, entry := range update.Entries {
			steps = append(steps, entry.Content)
		}
		if len(steps) > 0 {
			// A message event without text carries the plan without adding a step to the turn.
			t.emit(AgentEvent{Kind: AgentEventMessage, PlannedSteps: steps})
		}
	case "tool_call", "tool_call_update":
		status := acpToolStepStatus(update.Status)
		if update.SessionUpdate == "tool_call_update" && update.Status == "" && update.Title == "" {
			return nil
		}
		t.flush()
		t.emit(AgentEvent{Kind: AgentEventStep, StepID: update.ToolCallID, StepTitle: update.Title, ToolName: update.Name, StepStatus: status})
	}
	return nil
}

// acpToolStepStatus maps an ACP tool call status to a step status.
func acpToolStepStatus(status string) AgentStepStatus {
	switch status {
	case "completed":
		return AgentStepDone
	case "failed":
		return AgentStepFailed
	default:
		return AgentStepRunning
	}
}

// acpAgentEnv is the agent process's environment: the editor's, with the binary's directory and the standard tool directories on PATH and NSGO_EDITOR_TASK_ID set to taskID (and removed when it is empty).
func acpAgentEnv(bin, taskID string) []string {
	env := enrichedAgentEnv(os.Environ(), bin)
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok && k == "NSGO_EDITOR_TASK_ID" {
			continue
		}
		out = append(out, kv)
	}
	if taskID != "" {
		out = append(out, "NSGO_EDITOR_TASK_ID="+taskID)
	}
	return out
}

// acpMCPServers returns the session's MCP servers in ACP's stdio form: the editor's own server, then the enabled servers from Settings › Tools. ACP requires args and env on every stdio server, so both are always arrays. The project's .mcp.json is never read.
func acpMCPServers(servers []AgentMCPServer, taskID string) []map[string]any {
	cmd, args := EditorMCPServerCommand()
	editorEnv := []map[string]string{}
	if taskID != "" {
		editorEnv = append(editorEnv, map[string]string{"name": "NSGO_EDITOR_TASK_ID", "value": taskID})
	}
	out := []map[string]any{{"name": editorMCPServerName, "command": cmd, "args": args, "env": editorEnv}}
	seen := map[string]bool{editorMCPServerName: true}
	for _, server := range servers {
		if seen[server.Name] || !server.IsEnabled() || strings.TrimSpace(server.Command) == "" || !validLocalAgentServerName(server.Name) {
			continue
		}
		seen[server.Name] = true
		serverArgs := server.Args
		if serverArgs == nil {
			serverArgs = []string{}
		}
		out = append(out, map[string]any{"name": server.Name, "command": server.Command, "args": serverArgs, "env": []map[string]string{}})
	}
	return out
}
