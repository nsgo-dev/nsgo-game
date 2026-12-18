package editormcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/playtest"
	"github.com/nsgo-dev/nsgo/core"
)

// ServerName is the name the editor's server gives clients when they connect.
const ServerName = "nsgo-game-editor"

// instructions is what the server tells clients when they connect.
const instructions = `Reads and edits the game project open in the NSGo Game Editor, as the person using the editor does: through the same editor commands as its inspector, scene tree and viewport, so every edit is one undo step the person can see and take back.

Before every request, read project_context (or resources editor://context, editor://brief, and editor://rules) so your edits follow the game brief (brief.yaml) and project rules (AGENTS.md). Propose edits to either file through brief_edit or rules_edit so they go through review like any other change.

Start with selection_get for what the person has selected and the scene open in the editor, and scene_read for any scene, prefab, data or project file, with line numbers. Change the open scene with scene_edit: add, move, set and remove objects, components and properties, all of one call kept as one undo step or, when the editor refuses any of them, none at all. Edits stay unsaved in the editor until the person saves. viewport_image is a PNG of the viewport, game_check runs the checks of the Problems panel over the project including unsaved open documents, and problem_propose_fix proposes a fix for a problem without applying it.

Resources editor://scene, editor://selection, editor://brief, editor://rules, and editor://context hold the open scene, selection, game brief, project rules, and combined agent context; subscribe to them to hear of each change, whose _meta says whether the person or the agent made it.`

// Action is what a tool does to the project, which the editor's permission rules decide on: reading changes nothing, editing changes files the person can review and undo, and running starts work such as a check or a playtest.
type Action string

// The actions a tool takes.
const (
	// ActionRead reads the project or the editor's state and changes nothing.
	ActionRead Action = "read"
	// ActionEdit changes the open project through editor commands.
	ActionEdit Action = "edit"
	// ActionCreate creates new files in the open project.
	ActionCreate Action = "create"
	// ActionDelete deletes files from the open project.
	ActionDelete Action = "delete"
	// ActionRun runs work over the project, such as game check, playtests, or shell commands.
	ActionRun Action = "run"
	// ActionCode changes Go source files in the open project.
	ActionCode Action = "code"
)

// Valid reports whether a is one of the recognized tool actions.
func (a Action) Valid() bool {
	switch a {
	case ActionRead, ActionEdit, ActionCreate, ActionDelete, ActionRun, ActionCode:
		return true
	default:
		return false
	}
}

// Tool is one tool of the editor's server: the five this package adds (scene_read, scene_edit, selection_get, viewport_image and game_check) and those other parts of the editor add with Server.AddTool, so that every editor action with a button or a shortcut has a tool.
type Tool struct {
	// Name is the tool's MCP name, such as scene_read: letters, digits, '_', '-' and '.', unique on the server.
	Name string
	// Title is a short human-readable name, such as "Read a file".
	Title string
	// Description says what the tool does, for the agent.
	Description string
	// InputSchema is the JSON Schema of the tool's arguments, an object schema; nil takes any object.
	InputSchema json.RawMessage
	// Action is what the tool does to the project. It must be set to a valid Action; AddTool refuses tools with an empty or unrecognized Action so no tool can silently bypass permission enforcement.
	Action Action
	// Target optionally derives the permission action and project-relative file path or run target from args and ed before permission rules are evaluated. When nil, the server infers the target from common argument fields (file, path, from, command) or the open scene.
	Target func(args json.RawMessage, ed *editor.Editor) (editor.PermissionAction, string)
	// targets optionally derives multiple permission checks for built-in tools that touch more than one file or action (such as refactor_rename or merge_finish).
	targets func(args json.RawMessage, ed *editor.Editor) []editor.PermissionRequest
	// DefaultOff marks a tool that starts switched off in Settings › Tools (such as game_delete_file)
	// and is not offered to connected agents until the person explicitly turns it on.
	DefaultOff bool
	// Destructive marks a tool that removes files or data so MCP annotations reflect it accurately.
	Destructive bool
	// Handler runs the tool on a goroutine of the server, never the editor's: it reaches the editor through Call.Editor, which runs a function on the editor's goroutine, so it may wait for work the editor does elsewhere, such as a project check, without stopping the editor.
	Handler func(ctx context.Context, c *Call) (*Result, error)
}

// Call is one call of a tool: its arguments and the server it runs on.
type Call struct {
	// Args is the call's JSON object of arguments.
	Args json.RawMessage
	s    *Server
	// onEditor reports that the call runs on the editor's goroutine already, as an automation tool's handler does.
	onEditor bool
	// session and taskID identify the calling MCP session and its bound background task, if any.
	session *mcp.ServerSession
	taskID  string
}

// Editor runs fn on the editor's goroutine and returns its error; see Server.Editor.
func (c *Call) Editor(ctx context.Context, fn func(ed *editor.Editor) error) error {
	if c.onEditor {
		return c.s.asAgent(ctx, fn)
	}
	return c.s.Editor(ctx, fn)
}

// Decode decodes the call's arguments into v, refusing a field v does not have, so a misspelled argument is an error the agent reads rather than one silently dropped.
func (c *Call) Decode(v any) error {
	return decodeArgs(c.Args, v)
}

// SaveWarning is attached to tool results while the editor's automatic saving is failing,
// so the agent does not build on edits that are not on disk.
type SaveWarning struct {
	// Message is the human-readable warning appended to tool text output.
	Message string `json:"message"`
	// Error is the editor's current save error message.
	Error string `json:"error"`
	// File is the scene or project path that failed to save, when known.
	File string `json:"file,omitempty"`
}

// saveWarningError wraps a tool error with an active editor save failure warning.
type saveWarningError struct {
	err     error
	warning *SaveWarning
}

func (e *saveWarningError) Error() string { return e.err.Error() }
func (e *saveWarningError) Unwrap() error { return e.err }

// Result is what a tool returns: text for the agent, an optional JSON value with the same facts for programs, and an optional PNG.
type Result struct {
	// Text is what the agent reads.
	Text string
	// Structured is a JSON-encodable value with what Text says, or nil.
	Structured any
	// PNG is an image the tool returns, such as viewport_image's, or nil.
	PNG []byte
	// Images holds optional additional PNG images returned alongside PNG (for example per-pass target thumbnails from game_frame_capture).
	Images [][]byte
	// Audio is an optional audio payload.
	Audio []byte
	// AudioMIME is the MIME type of Audio. It defaults to audio/wav.
	AudioMIME string
	// SaveWarning is populated by Server when the editor's automatic saving is currently failing.
	SaveWarning *SaveWarning
}

// Options configure a Server.
type Options struct {
	// Run hands fn to the editor's goroutine and returns at once, as core.Scope.Post does for an editor shown in a window; the server waits for fn to run. When nil, the server routes tool calls and session notifications through the editor's single headless executor (Editor.PostOrRunHeadless), serialized with Editor.Post and Editor.RunHeadless and drained by Editor.AttachScope; callers driving a scope-less Editor directly while the server is active must wrap their editor calls in Editor.RunHeadless.
	Run func(fn func())
	// RunPlaytest optionally overrides how game_playtest executes a playtest request, for tests or in-process runners. When nil, game_playtest runs `go tool nsgo test` in the project root.
	RunPlaytest func(ctx context.Context, req PlaytestRunRequest) (*playtest.Report, error)
	// OnPermissionAsk is invoked when a tool call matches an Ask rule. When nil (or returning PermissionAnswerPending), the server queues the pending request on the Editor and returns a *PermissionError with Decision == editor.PermissionAsk without invoking the tool handler.
	OnPermissionAsk func(ctx context.Context, eval editor.PermissionEvaluation) (PermissionPromptAnswer, error)
	// OnPermissionDecision, when non-nil, is called with every permission evaluation produced for a mutating or running tool call (Allow, Ask, or Deny).
	OnPermissionDecision func(eval editor.PermissionEvaluation)
}

// Server is the editor's MCP server. It serves the project open in an Editor on the project's local endpoint (Open), or on any MCP transport (Connect), with a registry of tools that the editor's parts join (AddTool), and a stream of changes to the open scene and the selection as resource notifications.
type Server struct {
	ed             *editor.Editor
	run            func(func())
	runPlaytest    func(ctx context.Context, req PlaytestRunRequest) (*playtest.Report, error)
	onPermAsk      func(ctx context.Context, eval editor.PermissionEvaluation) (PermissionPromptAnswer, error)
	onPermDecision func(eval editor.PermissionEvaluation)
	sdk            *mcp.Server

	mu              sync.Mutex
	tools           map[string]Tool
	pluginTools     map[string][]string
	lastPermEval    editor.PermissionEvaluation
	hasLastPermEval bool
	advertised      map[string]bool
	disabled        map[string]bool
	nextReviewID    int
	playtestReviews []storedPlaytestReview
	// subs holds the resource URIs each session subscribes to. A session that ends without unsubscribing is dropped the next time changed looks (subscribed), so its subscriptions stop costing the editor anything.
	subs map[*mcp.ServerSession]map[string]bool
	// listener and root are the endpoint Open serves on and the project root it belongs to.
	listener net.Listener
	root     string
	openErr  error
	conns    map[net.Conn]struct{}
	// directSessions holds sessions opened by Connect or ConnectTask after the SDK finishes binding them.
	directSessions map[*mcp.ServerSession]struct{}
	// sessions tracks active MCP client sessions for Connect dialog & status chip reporting.
	sessions      map[*mcp.ServerSession]trackedSession
	nextSessionID int
	projectGen    uint64
	closed        bool
	done          chan struct{}
	ctx           context.Context
	cancel        context.CancelFunc
	// wg tracks the goroutines serving connections and sending notifications.
	wg sync.WaitGroup

	// The rest belong to the editor's goroutine.
	agent            int
	explicitStep     bool
	activeWorkCount  int
	unsub            func()
	unsubPlugin      func()
	autoScope        *core.Scope
	autoPluginScopes map[string]*core.Scope
	opened           bool
	// projectPath is the editor's ProjectPath when follow last looked, so a change elsewhere does not search for the project again.
	projectPath string
	stream      changeStream

	// pending holds the resource notices not sent yet, by URI, and wake tells the sender there are some.
	pendingMu sync.Mutex
	pending   map[string]mcp.Meta
	wake      chan struct{}
	holds     *objectHoldManager
	// writeRequests holds the requestIds the write tools have seen, and writeRequestOrder the completed ones oldest first; both are guarded by mu.
	writeRequests     map[string]*writeRequest
	writeRequestOrder []string
}

type trackedSession struct {
	info         editor.AgentClientInfo
	fromEndpoint bool
	gen          uint64
}

// New returns a server for ed with the built-in tools. Call it on the editor's goroutine (the one Options.Run hands functions to, or inside Editor.RunHeadless when Options.Run is nil).
func New(ed *editor.Editor, opts Options) *Server {
	srvCtx, srvCancel := context.WithCancel(context.Background())
	s := &Server{
		ed:             ed,
		run:            opts.Run,
		runPlaytest:    opts.RunPlaytest,
		onPermAsk:      opts.OnPermissionAsk,
		onPermDecision: opts.OnPermissionDecision,
		tools:          map[string]Tool{},
		pluginTools:    map[string][]string{},
		advertised:     map[string]bool{},
		disabled:       map[string]bool{},
		subs:           map[*mcp.ServerSession]map[string]bool{},
		conns:          map[net.Conn]struct{}{},
		directSessions: map[*mcp.ServerSession]struct{}{},
		sessions:       map[*mcp.ServerSession]trackedSession{},
		done:           make(chan struct{}),
		ctx:            srvCtx,
		cancel:         srvCancel,
		pending:        map[string]mcp.Meta{},
		wake:           make(chan struct{}, 1),
		holds:          newObjectHoldManager(),
		writeRequests:  map[string]*writeRequest{},
	}
	s.sdk = mcp.NewServer(&mcp.Implementation{Name: ServerName, Title: "NSGo Game Editor"}, &mcp.ServerOptions{
		Instructions:       instructions,
		InitializedHandler: s.initialized,
		SubscribeHandler:   s.subscribe,
		UnsubscribeHandler: s.unsubscribe,
		Capabilities: &mcp.ServerCapabilities{
			Tools:     &mcp.ToolCapabilities{ListChanged: true},
			Resources: &mcp.ResourceCapabilities{Subscribe: true, ListChanged: true},
		},
	})
	s.sdk.AddReceivingMiddleware(gateMCPApps)
	s.sdk.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "tools/call" {
				if callReq, ok := req.(*mcp.CallToolRequest); ok && callReq != nil && callReq.Params != nil {
					if s.isRegisteredAndDisabled(callReq.Params.Name) {
						r := &mcp.CallToolResult{}
						r.SetError(toolDisabledError(callReq.Params.Name))
						return r, nil
					}
				}
			}
			return next(ctx, method, req)
		}
	})
	s.sdk.AddReceivingMiddleware(gateMCPApps)
	for _, t := range builtinTools() {
		if _, err := s.registerTool(t); err != nil {
			panic(err)
		}
	}
	s.addResources()
	s.stream.reset(ed, s)
	s.unsub = ed.Subscribe(s.changed)
	s.unsubPlugin = ed.SubscribePluginLifecycle(s.onPluginLifecycle)
	s.syncInitialPluginTools()
	if ed.AgentReconnectProbe == nil {
		ed.AgentReconnectProbe = s.probeClient
	}
	ed.SetTaskHoldReleaseHook(s.ReleaseTaskHolds)
	ed.SetTaskReviewSnapshotHook(s.TaskReviewSnapshot)
	if ed.SyncMCPConfig == nil {
		ed.SyncMCPConfig = func(root string, servers []editor.AgentMCPServer, removed []string) error {
			_, err := InstallWithServers(root, servers, removed...)
			return err
		}
	}
	if ed.AgentTools == nil {
		ed.AgentTools = &serverToolExecutor{s: s}
	}
	s.syncTools(true)
	s.wg.Add(1)
	go s.sendNotices()
	return s
}

type serverToolExecutor struct {
	s *Server
}

func (e *serverToolExecutor) Instructions() string {
	if e == nil || e.s == nil || e.s.isClosed() {
		return ""
	}
	return instructions
}

func (e *serverToolExecutor) ListTools(_ context.Context) ([]editor.AgentToolSpec, error) {
	if e == nil || e.s == nil || e.s.isClosed() {
		return nil, errors.New("editormcp: the editor's server is closed")
	}
	tools := e.s.Tools()
	out := make([]editor.AgentToolSpec, 0, len(tools))
	for _, t := range tools {
		if !e.s.isToolEnabled(t.Name) {
			continue
		}
		out = append(out, editor.AgentToolSpec{
			Name:        t.Name,
			Title:       t.Title,
			Description: t.Description,
			InputSchema: slices.Clone(t.InputSchema),
		})
	}
	return out, nil
}

func (e *serverToolExecutor) CallTool(ctx context.Context, name string, args json.RawMessage) (editor.AgentToolCallResult, error) {
	if e == nil || e.s == nil || e.s.isClosed() {
		return editor.AgentToolCallResult{}, errors.New("editormcp: the editor's server is closed")
	}
	e.s.mu.Lock()
	t, ok := e.s.tools[name]
	e.s.mu.Unlock()
	if !ok {
		return editor.AgentToolCallResult{
			Text:    fmt.Sprintf("unknown editor MCP tool %q", name),
			IsError: true,
		}, nil
	}
	res, err := e.s.call(ctx, t, args, false)
	if err != nil {
		return editor.AgentToolCallResult{
			Text:    err.Error(),
			IsError: true,
		}, nil
	}
	if res == nil {
		return editor.AgentToolCallResult{}, nil
	}
	return editor.AgentToolCallResult{
		Text: res.Text,
		PNG:  slices.Clone(res.PNG),
	}, nil
}

// AddTool adds t to the server, which tells connected clients the tool list changed. It refuses a tool without a name or a handler, with an invalid input schema, or with a name already on the server.
func (s *Server) AddTool(t Tool) error {
	if _, err := s.registerTool(t); err != nil {
		return err
	}
	s.syncTools(false)
	return nil
}

func (s *Server) registerTool(t Tool) (Tool, error) {
	if t.Name == "" || !validToolName(t.Name) {
		return Tool{}, fmt.Errorf("editormcp: tool name %q must be 1 to 128 letters, digits, '_', '-' or '.'", t.Name)
	}
	if t.Handler == nil {
		return Tool{}, fmt.Errorf("editormcp: tool %s needs a handler", t.Name)
	}
	if !t.Action.Valid() {
		return Tool{}, fmt.Errorf("editormcp: tool %s must specify a valid action (read, edit, create, delete, run, or code), got %q", t.Name, t.Action)
	}
	schema := t.InputSchema
	if len(schema) == 0 {
		schema = json.RawMessage(`{"type":"object"}`)
	}
	var obj map[string]json.RawMessage
	var typ string
	if err := json.Unmarshal(schema, &obj); err != nil || obj == nil {
		return Tool{}, fmt.Errorf("editormcp: tool %s: input schema must be a JSON Schema object with type \"object\"", t.Name)
	}
	if rawType, ok := obj["type"]; !ok || json.Unmarshal(rawType, &typ) != nil || typ != "object" {
		return Tool{}, fmt.Errorf("editormcp: tool %s: input schema must be a JSON Schema object with type \"object\"", t.Name)
	}
	t.InputSchema = slices.Clone(schema)
	s.mu.Lock()
	if _, dup := s.tools[t.Name]; dup {
		s.mu.Unlock()
		return Tool{}, fmt.Errorf("editormcp: tool %s is already on the server", t.Name)
	}
	s.tools[t.Name] = t
	s.mu.Unlock()
	return t, nil
}

// RemoveTool removes the tool named name, if the server has it, which tells connected clients the tool list changed.
func (s *Server) RemoveTool(name string) {
	s.mu.Lock()
	_, ok := s.tools[name]
	delete(s.tools, name)
	s.mu.Unlock()
	if ok {
		s.syncTools(false)
	}
}

// Tools returns the server's tools sorted by name.
func (s *Server) Tools() []Tool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Tool, 0, len(s.tools))
	for _, name := range slices.Sorted(maps.Keys(s.tools)) {
		out = append(out, s.tools[name])
	}
	return out
}

// Editor runs fn on the editor's goroutine with the editor and returns fn's error, waiting until fn has run. Edits fn makes through the editor's methods count as the agent's in the change stream. When ctx ends before fn starts, fn does not run and Editor returns ctx's error; once fn has started, Editor waits for it. A panic in fn comes back as an error.
func (s *Server) Editor(ctx context.Context, fn func(ed *editor.Editor) error) error {
	const (
		pending int32 = iota
		started
		abandoned
	)
	var state atomic.Int32
	done := make(chan error, 1)
	if s.run == nil {
		if s.ed == nil {
			return s.asAgent(ctx, fn)
		}
		if s.isClosed() {
			return errors.New("editormcp: the editor's server is closed")
		}
		callCtx, cancelCall := context.WithCancel(ctx)
		stopCancel := context.AfterFunc(s.ctx, cancelCall)
		defer func() {
			stopCancel()
			cancelCall()
		}()
		var callErr error
		err := s.ed.RunHeadlessContext(callCtx, func() {
			callErr = s.asAgent(ctx, fn)
		})
		if err != nil {
			if s.isClosed() && ctx.Err() == nil {
				return errors.New("editormcp: the editor's server is closed")
			}
			return err
		}
		return callErr
	}
	s.run(func() {
		if !state.CompareAndSwap(pending, started) {
			return
		}
		done <- s.asAgent(ctx, fn)
	})
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		if state.CompareAndSwap(pending, abandoned) {
			return ctx.Err()
		}
		return <-done
	case <-s.done:
		if state.CompareAndSwap(pending, abandoned) {
			return errors.New("editormcp: the editor's server is closed")
		}
		return <-done
	}
}

// toolCallKey keys the toolCall in the context of a tool call, whose change notices wait for the whole call to end (endToolCall) rather than for each of its runs on the editor's goroutine.
type toolCallKey struct{}

// toolCall is one running tool call.
type toolCall struct {
	// ended is set when the call has returned, so work it started that outlives it, with its context, sends its notices at once again.
	ended atomic.Bool
}

// inToolCall reports whether ctx belongs to a tool call that has not ended.
func inToolCall(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	tc, ok := ctx.Value(toolCallKey{}).(*toolCall)
	return ok && !tc.ended.Load()
}

// beginToolCall marks ctx as a tool call's. It returns a nil toolCall when ctx already belongs to a running one, as for a tool another tool calls.
func beginToolCall(ctx context.Context) (context.Context, *toolCall) {
	if inToolCall(ctx) {
		return ctx, nil
	}
	tc := &toolCall{}
	return context.WithValue(ctx, toolCallKey{}, tc), tc
}

// endToolCall ends tc and sends the notices it queued. On the editor's goroutine it leaves them to the agent's run it is nested in, if any; off it, the call's runs there have all ended.
func (s *Server) endToolCall(tc *toolCall, onEditor bool) {
	tc.ended.Store(true)
	if onEditor && s.agent > 0 {
		return
	}
	s.flushNotices()
}

// asAgent runs fn as the agent's, recovering a panic as an error. The notices fn's changes queue are sent when it ends, or, when ctx belongs to a tool call, when the call ends.
func (s *Server) asAgent(ctx context.Context, fn func(ed *editor.Editor) error) (err error) {
	s.agent++
	if s.ed != nil {
		s.ed.EnterAgentContext()
	}
	defer func() {
		if s.ed != nil {
			s.ed.LeaveAgentContext()
		}
		s.agent--
		if s.agent == 0 && !inToolCall(ctx) {
			s.flushNotices()
		}
		if failure := recover(); failure != nil {
			err = fmt.Errorf("editormcp: %v", failure)
		}
	}()
	return s.ed.WithAgentActor(func() error {
		return s.ed.RunAsAgent(func() error {
			return fn(s.ed)
		})
	})
}

// BeginStep marks objectIDs as currently touched by the agent's active step with the pill label activity
// until EndStep is called or the next BeginStep moves the agent onto different objects. While a step is
// active, manual edits to those objects are refused in the editor while MCP tool edits remain allowed.
func (s *Server) BeginStep(ctx context.Context, objectIDs []string, activity string) error {
	return s.Editor(ctx, func(ed *editor.Editor) error {
		s.explicitStep = true
		ed.BeginAgentStep(objectIDs, activity)
		return nil
	})
}

// EndStep releases any objects marked by BeginStep so manual edits to them are allowed again.
func (s *Server) EndStep(ctx context.Context) error {
	return s.Editor(ctx, func(ed *editor.Editor) error {
		s.explicitStep = false
		ed.EndAgentStep()
		return nil
	})
}

// beginBackgroundWork increments the editor-goroutine refcount for long-running read/check/playtest
// MCP tools so concurrent tools show working state without clobbering each other on completion.
func (s *Server) beginBackgroundWork(ed *editor.Editor, activity string) {
	s.activeWorkCount++
	if !s.explicitStep {
		ed.SetAgentState(editor.AgentStateWorking, activity)
	}
}

// endBackgroundWork decrements the refcount started by beginBackgroundWork and clears the working
// header pill only when no other background tool or explicit step remains active.
func (s *Server) endBackgroundWork(ed *editor.Editor) {
	if s.activeWorkCount > 0 {
		s.activeWorkCount--
	}
	if s.activeWorkCount == 0 && !s.explicitStep {
		ed.EndAgentStep()
	}
}

// Connect serves one MCP session on t until the client disconnects or the server closes, as Open does for each client of the endpoint and as a test or an in-process agent does with mcp.NewInMemoryTransports. It returns net.ErrClosed if shutdown wins the connection race.
func (s *Server) Connect(ctx context.Context, t mcp.Transport) (*mcp.ServerSession, error) {
	return s.connect(ctx, t, "")
}

func (s *Server) connect(ctx context.Context, t mcp.Transport, taskID string) (*mcp.ServerSession, error) {
	if s.isClosed() {
		return nil, net.ErrClosed
	}
	ss, err := s.sdk.Connect(ctx, t, nil)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = ss.Close()
		s.dropSession(ss)
		return nil, net.ErrClosed
	}
	s.directSessions[ss] = struct{}{}
	s.wg.Add(1)
	s.mu.Unlock()
	s.BindSessionTask(ss, taskID)
	info := s.registerOrUpdateSession(ss, "in-memory", false)
	s.notifyEditor(func(ed *editor.Editor) {
		ed.NotifyAgentMCPConnected(info)
	})
	go func() {
		defer s.wg.Done()
		_ = ss.Wait()
		s.dropSession(ss)
	}()
	return ss, nil
}

// Clients returns the MCP clients currently attached to the server.
func (s *Server) Clients() []editor.AgentClientInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]editor.AgentClientInfo, 0, len(s.sessions))
	for _, ts := range s.sessions {
		out = append(out, ts.info)
	}
	return out
}

func (s *Server) initialized(_ context.Context, req *mcp.InitializedRequest) {
	if req == nil || req.Session == nil {
		return
	}
	info := s.registerOrUpdateSession(req.Session, "", false)
	s.notifyEditor(func(ed *editor.Editor) {
		ed.NotifyAgentMCPConnected(info)
	})
}

func (s *Server) registerOrUpdateSession(ss *mcp.ServerSession, defaultTransport string, fromEndpoint bool) editor.AgentClientInfo {
	name, title, version := "", "", ""
	if p := ss.InitializeParams(); p != nil && p.ClientInfo != nil {
		name = p.ClientInfo.Name
		title = p.ClientInfo.Title
		version = p.ClientInfo.Version
	}
	transport := defaultTransport
	if transport == "" {
		transport = "stdio"
	}
	// Proxy encodes its downstream stdio transport (and optional background task ID) in ClientInfo.Version when connecting over the local Unix socket.
	var boundTaskID string
	if strings.HasPrefix(version, proxyTaskVersionPrefix) {
		if candidate := strings.TrimSpace(strings.TrimPrefix(version, proxyTaskVersionPrefix)); validProxyTaskID(candidate) {
			boundTaskID = candidate
		}
		transport = "stdio"
	} else if title == proxyStdioMarker || version == proxyStdioMarker {
		transport = "stdio"
		title = ""
	}
	if boundTaskID != "" {
		s.BindSessionTask(ss, boundTaskID)
	}
	display := title
	if display == "" {
		display = editor.FriendlyAgentName(name)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.sessions[ss]; ok {
		if name != "" {
			existing.info.Name = name
			existing.info.DisplayName = display
		}
		if defaultTransport != "" && existing.info.Transport == "" {
			existing.info.Transport = defaultTransport
		}
		if title == "" && (version == proxyStdioMarker || strings.HasPrefix(version, proxyTaskVersionPrefix)) {
			existing.info.Transport = "stdio"
		}
		if fromEndpoint {
			existing.fromEndpoint = true
		}
		s.sessions[ss] = existing
		return existing.info
	}
	s.nextSessionID++
	id := ss.ID()
	if id == "" {
		id = fmt.Sprintf("mcp-%d", s.nextSessionID)
	}
	info := editor.AgentClientInfo{
		ID:          id,
		Name:        name,
		DisplayName: display,
		Transport:   transport,
	}
	s.sessions[ss] = trackedSession{
		info:         info,
		fromEndpoint: fromEndpoint,
		gen:          s.projectGen,
	}
	return info
}

func (s *Server) dropSession(ss *mcp.ServerSession) {
	s.unbindSessionTask(ss)
	s.mu.Lock()
	ts, ok := s.sessions[ss]
	delete(s.sessions, ss)
	delete(s.directSessions, ss)
	closed := s.closed
	staleProject := ts.fromEndpoint && ts.gen != s.projectGen
	s.mu.Unlock()
	if !ok || closed || staleProject {
		return
	}
	s.notifyEditor(func(ed *editor.Editor) {
		ed.NotifyAgentMCPDisconnected(ts.info.ID, "")
	})
}

func (s *Server) probeClient(ctx context.Context) (editor.AgentClientInfo, error) {
	s.mu.Lock()
	var target *mcp.ServerSession
	var info editor.AgentClientInfo
	for ss, ts := range s.sessions {
		target, info = ss, ts.info
		break
	}
	s.mu.Unlock()
	if target == nil {
		return editor.AgentClientInfo{}, ErrNoEditor
	}
	if err := target.Ping(ctx, nil); err != nil {
		return editor.AgentClientInfo{}, err
	}
	return info, nil
}

func (s *Server) isClosed() bool {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	return closed
}

func (s *Server) notifyEditor(fn func(ed *editor.Editor)) {
	if s.ed == nil || fn == nil || s.isClosed() {
		return
	}
	if s.run != nil {
		s.run(func() {
			if s.isClosed() {
				return
			}
			fn(s.ed)
		})
		return
	}
	_ = s.ed.PostOrRunHeadless(s.ctx, func() {
		if s.isClosed() {
			return
		}
		fn(s.ed)
	})
}

// Open starts serving on the endpoint of the project open in the editor (Endpoint) and moves to the new project's endpoint whenever the editor opens another, until Close. Call it on the editor's goroutine. Without a project it serves nothing until one opens. It returns the error opening the endpoint, such as ErrInUse when another editor has the same project open, which Status reports too.
func (s *Server) Open() error {
	s.opened = true
	s.follow()
	_, err := s.Status()
	return err
}

// Status returns the endpoint the server listens on, empty when it serves none, and why it does not when opening it failed.
func (s *Server) Status() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener == nil {
		return "", s.openErr
	}
	return s.listener.Addr().String(), nil
}

// follow serves on the open project's endpoint, closing the one of a project the editor no longer has open and the connections its clients made.
func (s *Server) follow() {
	if !s.opened {
		return
	}
	s.projectPath = s.ed.ProjectPath
	root := ""
	if s.ed.ProjectPath != "" {
		if r, err := ProjectRoot(s.ed.ProjectPath); err == nil {
			root = r
		}
	}
	s.mu.Lock()
	if s.closed || (root == s.root && (s.listener != nil || s.openErr != nil)) {
		s.mu.Unlock()
		return
	}
	old := s.listener
	s.listener, s.root, s.openErr = nil, root, nil
	// Every client of the endpoint came for the project the editor no longer has open, and must not edit the next one.
	s.projectGen++
	for ss, ts := range s.sessions {
		if ts.fromEndpoint {
			delete(s.sessions, ss)
		}
	}
	stale := slices.Collect(maps.Keys(s.conns))
	s.mu.Unlock()
	if old != nil {
		closeListener(old)
	}
	for _, c := range stale {
		_ = c.Close()
	}
	if root == "" {
		return
	}
	l, err := Listen(root)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		if l != nil {
			closeListener(l)
		}
		return
	}
	if err != nil {
		s.openErr = err
		return
	}
	s.listener = l
	s.wg.Add(1)
	go s.accept(l)
}

// closeListener stops l and removes its socket file.
func closeListener(l net.Listener) {
	path := l.Addr().String()
	_ = l.Close()
	if filepath.IsAbs(path) {
		_ = os.Remove(path)
	}
}

// accept serves each client of l until l closes.
func (s *Server) accept(l net.Listener) {
	defer s.wg.Done()
	for {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		s.conns[conn] = struct{}{}
		s.wg.Add(1)
		s.mu.Unlock()
		go s.serveConn(conn)
	}
}

// serveConn serves one MCP session on conn.
func (s *Server) serveConn(conn net.Conn) {
	defer s.wg.Done()
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
		_ = conn.Close()
	}()
	ss, err := s.sdk.Connect(context.Background(), &mcp.IOTransport{Reader: conn, Writer: conn}, nil)
	if err != nil {
		return
	}
	info := s.registerOrUpdateSession(ss, "unix", true)
	s.notifyEditor(func(ed *editor.Editor) {
		ed.NotifyAgentMCPConnected(info)
	})
	_ = ss.Wait()
	s.dropSession(ss)
}

// Close stops serving: it closes the endpoint and every session, removes the socket file and stops following the editor. Call it on the editor's goroutine; the editor stays as it is.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	l := s.listener
	s.listener = nil
	conns := slices.Collect(maps.Keys(s.conns))
	// The SDK publishes sessions before Connect finishes binding them. Close
	// endpoint sockets directly and close only fully bound direct sessions.
	direct := slices.Collect(maps.Keys(s.directSessions))
	close(s.done)
	s.cancel()
	s.mu.Unlock()
	if l != nil {
		closeListener(l)
	}
	for _, c := range conns {
		_ = c.Close()
	}
	for _, ss := range direct {
		_ = ss.Close()
	}
	s.wg.Wait()
	if s.unsub != nil {
		s.unsub()
		s.unsub = nil
	}
	if s.unsubPlugin != nil {
		s.unsubPlugin()
		s.unsubPlugin = nil
	}
	s.disposeAllPluginAutomation()
	s.autoScope = nil
	s.autoPluginScopes = nil
	if s.ed != nil {
		s.ed.SetTaskHoldReleaseHook(nil)
		s.ed.SetTaskReviewSnapshotHook(nil)
		s.ed.CancelAgentReconnect()
		s.ed.AgentReconnectProbe = nil
		if exec, ok := s.ed.AgentTools.(*serverToolExecutor); ok && exec.s == s {
			s.ed.AgentTools = nil
		}
	}
	return nil
}

// handler adapts t to the SDK's tool handler: a tool's error is a tool result the agent reads, never a protocol error.
func (s *Server) handler(t Tool) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var sess *mcp.ServerSession
		var rawArgs json.RawMessage
		if req != nil {
			// GetSession is the SDK's canonical accessor. The request's Session field
			// is not populated for every transport, which would skip per-client
			// capability gates such as MCP Apps widget metadata.
			sess, _ = req.GetSession().(*mcp.ServerSession)
			if sess == nil {
				sess = req.Session
			}
			if req.Params != nil {
				rawArgs = req.Params.Arguments
			}
		}
		isTaskSession := s.sessionTaskID(sess) != ""
		if t.Action == ActionEdit && !isTaskSession {
			s.notifyEditor(func(ed *editor.Editor) {
				ed.PrepareExternalAgentBaseline()
			})
		}
		res, managed, err := s.callWithSessionManaged(ctx, t, rawArgs, false, sess)
		if !isTaskSession && !managed && t.Name != ToolPlanPropose && t.Name != ToolPlanStepUpdate {
			clientName := ""
			if sess != nil {
				s.mu.Lock()
				if ts, ok := s.sessions[sess]; ok {
					clientName = ts.info.DisplayName
				}
				s.mu.Unlock()
			}
			stepTitle := t.Title
			if stepTitle == "" {
				stepTitle = t.Name
			}
			callSummary := formatMCPCallSummary(t.Name, rawArgs, stepTitle)
			errText := formatMCPErrorSummary(err)
			s.notifyEditor(func(ed *editor.Editor) {
				ed.RecordAgentToolCall(editor.AgentToolCallRecord{
					ClientName:  clientName,
					ToolName:    t.Name,
					StepTitle:   stepTitle,
					CallSummary: callSummary,
					ErrorText:   errText,
					IsError:     err != nil,
				})
			})
		} else if !isTaskSession && managed && t.Name != ToolAgentReportStep && t.Name != ToolPlanPropose && t.Name != ToolPlanStepUpdate {
			stepTitle := t.Title
			if stepTitle == "" {
				stepTitle = t.Name
			}
			callSummary := formatMCPCallSummary(t.Name, rawArgs, stepTitle)
			errText := formatMCPErrorSummary(err)
			s.notifyEditor(func(ed *editor.Editor) {
				if ed.AgentStopped() || !ed.HasActiveLiveAgentRequest() {
					return
				}
				ed.RecordAgentToolCall(editor.AgentToolCallRecord{
					ToolName:    t.Name,
					StepTitle:   stepTitle,
					CallSummary: callSummary,
					ErrorText:   errText,
					IsError:     err != nil,
				})
			})
		}
		return withMCPAppsWidget(t.Name, sdkResult(res, err), sess), nil
	}
}

func truncateMCPSummary(s string, maxRunes int) string {
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i] + "…"
		}
		count++
	}
	return s
}

func formatMCPCallSummary(toolName string, rawArgs json.RawMessage, fallback string) string {
	if toolName != ToolSceneEdit || len(rawArgs) == 0 {
		return truncateMCPSummary(fallback, 200)
	}
	var args sceneEditArgs
	if err := json.Unmarshal(rawArgs, &args); err != nil || len(args.Edits) == 0 {
		return truncateMCPSummary(fallback, 200)
	}
	e := args.Edits[0]
	switch e.Op {
	case "add_component":
		if e.ID != "" && e.Component != "" {
			return truncateMCPSummary(fmt.Sprintf("add %s.%s", e.ID, e.Component), 200)
		}
	case "remove_component":
		if e.ID != "" && e.Component != "" {
			return truncateMCPSummary(fmt.Sprintf("remove %s.%s", e.ID, e.Component), 200)
		}
	case "set":
		if e.ID != "" && len(e.Fields) > 0 {
			k := sortedKeys(e.Fields)[0]
			v := strings.TrimSpace(string(e.Fields[k]))
			if e.Component != "" {
				return truncateMCPSummary(fmt.Sprintf("set %s.%s.%s: %s", e.ID, e.Component, k, v), 200)
			}
			return truncateMCPSummary(fmt.Sprintf("set %s.%s: %s", e.ID, k, v), 200)
		}
	case "move":
		if e.ID != "" && e.X != nil && e.Y != nil {
			return truncateMCPSummary(fmt.Sprintf("move %s to (%g, %g)", e.ID, *e.X, *e.Y), 200)
		}
	case "add":
		var obj struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(e.Object, &obj)
		if obj.ID != "" {
			return truncateMCPSummary(fmt.Sprintf("add %s", obj.ID), 200)
		}
	case "remove":
		if e.ID != "" {
			return truncateMCPSummary(fmt.Sprintf("remove %s", e.ID), 200)
		}
	}
	if e.Op != "" && e.ID != "" {
		return truncateMCPSummary(fmt.Sprintf("%s %s", e.Op, e.ID), 200)
	}
	return truncateMCPSummary(fallback, 200)
}

func formatMCPErrorSummary(err error) string {
	if err == nil {
		return ""
	}
	if edErr, ok := errors.AsType[*EditError](err); ok && strings.TrimSpace(edErr.Problem) != "" {
		return truncateMCPSummary(strings.TrimSpace(edErr.Problem), 512)
	}
	return truncateMCPSummary(strings.TrimSpace(err.Error()), 512)
}

// call runs t with args after checking the editor's permission rules, recovering a panic as an error; onEditor says the caller is on the editor's goroutine.
func (s *Server) call(ctx context.Context, t Tool, args json.RawMessage, onEditor bool) (res *Result, err error) {
	res, _, err = s.callWithSessionManaged(ctx, t, args, onEditor, nil)
	return res, err
}

func (s *Server) callWithSessionManaged(ctx context.Context, t Tool, args json.RawMessage, onEditor bool, session *mcp.ServerSession) (res *Result, managed bool, err error) {
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage(`{}`)
	}
	defer func() {
		if failure := recover(); failure != nil {
			res, err = nil, fmt.Errorf("editormcp: tool %s failed: %v", t.Name, failure)
		}
	}()
	if !s.isToolEnabled(t.Name) {
		return nil, false, toolDisabledError(t.Name)
	}
	ctx, tc := beginToolCall(ctx)
	if tc != nil {
		defer s.endToolCall(tc, onEditor)
	}
	res, managed, err = s.runManagedToolCall(ctx, t, args, onEditor, session)
	if warn := s.saveFailureWarning(ctx, onEditor); warn != nil {
		if err != nil {
			err = &saveWarningError{err: err, warning: warn}
		} else {
			if res == nil {
				res = &Result{}
			}
			res.SaveWarning = warn
			if res.Text != "" {
				if !strings.HasSuffix(res.Text, "\n") {
					res.Text += "\n"
				}
				res.Text += warn.Message
			} else {
				res.Text = warn.Message
			}
		}
	}
	return res, managed, err
}

func (s *Server) saveFailureWarning(ctx context.Context, onEditor bool) *SaveWarning {
	if s == nil || s.ed == nil {
		return nil
	}
	var st editor.SaveStatus
	read := func(ed *editor.Editor) error {
		st = ed.SaveStatus()
		return nil
	}
	var err error
	if onEditor {
		err = s.asAgent(ctx, read)
	} else {
		err = s.Editor(ctx, read)
	}
	if err != nil || st.Kind != editor.SaveStatusFailed {
		return nil
	}
	msg := "Warning: edits are not on disk — " + st.ErrorMessage
	if st.TargetPath != "" {
		msg += " (" + st.TargetPath + ")"
	}
	msg += ". Do not build on these edits until saving succeeds."
	return &SaveWarning{
		Message: msg,
		Error:   st.ErrorMessage,
		File:    st.TargetPath,
	}
}

// sdkTool is t as the SDK lists it.
func sdkTool(t Tool) *mcp.Tool {
	readOnly := t.Action == ActionRead
	destructive := t.Destructive || t.Action == ActionDelete
	return &mcp.Tool{
		Name:        t.Name,
		Title:       t.Title,
		Description: t.Description,
		InputSchema: t.InputSchema,
		Annotations: &mcp.ToolAnnotations{Title: t.Title, ReadOnlyHint: readOnly, DestructiveHint: &destructive, IdempotentHint: readOnly},
		Meta:        mcp.Meta{"nsgo.dev/action": string(t.Action)},
	}
}

// sdkResult is a tool's result or error as the SDK returns it.
func sdkResult(res *Result, err error) *mcp.CallToolResult {
	if err != nil {
		var warn *SaveWarning
		if sw, ok := errors.AsType[*saveWarningError](err); ok {
			warn = sw.warning
			err = sw.err
		}
		r := &mcp.CallToolResult{}
		if d, ok := errors.AsType[*EditError](err); ok {
			r.StructuredContent = map[string]any{"error": d}
		} else if y, ok := errors.AsType[*YouOnlyError](err); ok {
			r.StructuredContent = map[string]any{"error": y}
		} else if p, ok := errors.AsType[*PermissionError](err); ok {
			r.StructuredContent = map[string]any{"error": p}
		}
		r.SetError(err)
		if warn != nil {
			r.Content = append(r.Content, &mcp.TextContent{Text: warn.Message})
			r.Meta = mcp.Meta{
				"nsgo.dev/editsNotOnDisk": true,
				"nsgo.dev/saveError":      warn.Error,
				"nsgo.dev/saveWarning":    warn.Message,
			}
		}
		return r
	}
	if res == nil {
		res = &Result{}
	}
	r := &mcp.CallToolResult{Content: []mcp.Content{}}
	if res.Text != "" {
		r.Content = append(r.Content, &mcp.TextContent{Text: res.Text})
	}
	if res.PNG != nil {
		r.Content = append(r.Content, &mcp.ImageContent{Data: res.PNG, MIMEType: "image/png"})
	}
	for _, img := range res.Images {
		if len(img) > 0 {
			r.Content = append(r.Content, &mcp.ImageContent{Data: img, MIMEType: "image/png"})
		}
	}
	if res.Audio != nil {
		mime := res.AudioMIME
		if mime == "" {
			mime = "audio/wav"
		}
		r.Content = append(r.Content, &mcp.AudioContent{Data: res.Audio, MIMEType: mime})
	}
	if res.Structured != nil {
		r.StructuredContent = res.Structured
	}
	if res.SaveWarning != nil {
		r.Meta = mcp.Meta{
			"nsgo.dev/editsNotOnDisk": true,
			"nsgo.dev/saveError":      res.SaveWarning.Error,
			"nsgo.dev/saveWarning":    res.SaveWarning.Message,
		}
	}
	return r
}

// validToolName reports whether name is a tool name MCP allows.
func validToolName(name string) bool {
	if len(name) > 128 {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
		default:
			return false
		}
	}
	return true
}

// decodeArgs decodes the JSON object args into v, refusing unknown fields and trailing data.
func decodeArgs(args json.RawMessage, v any) error {
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("arguments: %v", err)
	}
	if dec.More() {
		return errors.New("arguments: more than one JSON value")
	}
	return nil
}
