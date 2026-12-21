package dialogue

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/expr"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// Branching dialogue script runtime using the Yarn Spinner (.yarn) format.
//
// Format decision: Yarn Spinner (.yarn) over compiled ink JSON.
//
//   - Single-file human-authorable without an external compiler: Yarn scripts are plain text authored directly in the repo and parsed by ParseYarn in pure Go, whereas ink's runtime format requires compiling .ink sources through the external C# inklecate compiler to JSON.
//   - First-class localization hooks: Yarn's native #line:<id> tags attach stable string-table keys directly to lines and choices, pairing cleanly with StringResolver without coupling dialogue to a specific l10n package.
//   - Direct gameplay commands: <<command arg1 arg2>> maps one-to-one onto typed Event messages published on a flow.Bus (and/or Options.OnCommand), keeping narrative scripts decoupled from game systems.
//   - Deterministic and isolated: zero goroutines, zero wall-clock reads, zero package-level state, and serializable State for save games.

// DefaultMaxStepsPerContinue is the default upper bound on internal statements
// (assignments, branches, jumps, commands) executed in a single Start, Continue,
// or Choose call before returning ErrStepLimitExceeded.
const DefaultMaxStepsPerContinue = 1024

var (
	// ErrNilScript is returned when starting a Runner with a nil script.
	ErrNilScript = errors.New("dialogue: nil script")
	// ErrUnknownNode is returned when starting a Runner at, or parsing a <<jump>> to, a node not present in the script.
	ErrUnknownNode = errors.New("dialogue: unknown node")
	// ErrInvalidChoice is returned when Choose receives an out-of-range option index.
	ErrInvalidChoice = errors.New("dialogue: invalid choice index")
	// ErrChoiceUnavailable is returned when Choose selects an option whose <<if>> guard evaluated false.
	ErrChoiceUnavailable = errors.New("dialogue: choice is unavailable")
	// ErrNoPendingChoice is returned when Choose is called while no choice menu is active.
	ErrNoPendingChoice = errors.New("dialogue: no pending choices")
	// ErrChoiceRequired is returned when Continue is called while a choice menu is awaiting Choose.
	ErrChoiceRequired = errors.New("dialogue: waiting for Choose")
	// ErrStepLimitExceeded is returned when execution exceeds MaxStepsPerContinue without yielding a line, choice, or end.
	ErrStepLimitExceeded = errors.New("dialogue: step limit exceeded")
)

// Script is a parsed Yarn Spinner script containing one or more named nodes.
// A parsed Script is immutable and safe to share across multiple Runners.
type Script struct {
	nodes     map[string]*dialogueNode
	nodeOrder []string
}

// Nodes returns the script's node titles in declaration order.
func (s *Script) Nodes() []string {
	if s == nil {
		return nil
	}
	return slices.Clone(s.nodeOrder)
}

// HasNode reports whether the script contains a node with the given title.
func (s *Script) HasNode(title string) bool {
	if s == nil {
		return false
	}
	_, ok := s.nodes[title]
	return ok
}

// NodeHeaders returns a copy of the header metadata declared on the named node,
// or nil if the node does not exist.
func (s *Script) NodeHeaders(title string) map[string]string {
	if s == nil {
		return nil
	}
	n, ok := s.nodes[title]
	if !ok {
		return nil
	}
	return maps.Clone(n.headers)
}

// Event is published onto a flow.Bus (via flow.Publish) and/or passed to Options.OnCommand whenever a script executes a game command such as <<give_item key 1>> or <<play_sfx chime>>.
type Event struct {
	Command string
	Args    []string
	Node    string
}

// StringResolver resolves localized text for a dialogue line or choice.
//
// It receives the #line:<id> identifier (empty if untagged), the raw source text
// from the Yarn script as fallback, and a snapshot of the runner's variables.
// Any remaining {expr} placeholders in the returned string are interpolated by
// the runner using its current variables.
type StringResolver func(lineID, fallback string, vars map[string]any) string

// StepKind identifies what a Step produced.
type StepKind int

const (
	// StepEnded indicates the dialogue reached the end of a node, hit <<stop>>, or has not started.
	StepEnded StepKind = iota
	// StepLine indicates a single spoken or narrated line is ready to display.
	StepLine
	// StepChoices indicates one or more player choices are awaiting Choose.
	StepChoices
	// StepWaiting indicates an invoked flow.Commands list is still running and needs UpdateCommands(dt).
	StepWaiting
)

// String returns a human-readable name for the StepKind.
func (k StepKind) String() string {
	switch k {
	case StepEnded:
		return "ended"
	case StepLine:
		return "line"
	case StepChoices:
		return "choices"
	case StepWaiting:
		return "waiting"
	default:
		return fmt.Sprintf("StepKind(%d)", int(k))
	}
}

// Line holds a resolved dialogue line produced by a Runner.
type Line struct {
	Speaker string
	Text    string
	LineID  string
	Tags    []string
}

// Choice holds one option presented at a StepChoices step.
type Choice struct {
	Index     int
	Text      string
	LineID    string
	Available bool
	Tags      []string
}

// Step is the result of Start, Continue, or Choose on a Runner.
type Step struct {
	Kind    StepKind
	Line    Line
	Choices []Choice
}

// VarRef describes one variable reference found in a parsed Script,
// used by static checks (such as game check) to verify variable names against vars.yaml.
type VarRef struct {
	// Name is the variable name without any leading '$'.
	Name string
	// Line is the 1-based line number in the Yarn source where the reference appears.
	Line int
	// Node is the title of the dialogue node containing the reference.
	Node string
	// Write reports whether the reference assigns to the variable (<<set>> or <<declare>>).
	Write bool
	// Declare reports whether the reference is a <<declare>> statement.
	Declare bool
}

// VarRefs returns all variable references in s in source order (by node declaration order
// and statement order), including <<set>>, <<declare>>, <<if>>/<<elseif>>, choice guards,
// {expr} interpolations, and $var command arguments.
func (s *Script) VarRefs() []VarRef {
	if s == nil {
		return nil
	}
	var refs []VarRef
	for _, title := range s.nodeOrder {
		n := s.nodes[title]
		collectStmtVarRefs(title, n.body, &refs)
	}
	return refs
}

func collectStmtVarRefs(node string, stmts []dialogueStmt, out *[]VarRef) {
	var names []string
	appendRead := func(line int) {
		for _, name := range names {
			*out = append(*out, VarRef{Name: name, Line: line, Node: node})
		}
		names = names[:0]
	}
	for _, stmt := range stmts {
		switch st := stmt.(type) {
		case lineStmt:
			collectInterpolationVars(st.text, &names)
			appendRead(st.line)
		case choiceGroupStmt:
			for _, opt := range st.choices {
				collectExprVars(opt.cond, &names)
				collectInterpolationVars(opt.text, &names)
				appendRead(opt.line)
				collectStmtVarRefs(node, opt.body, out)
			}
		case ifStmt:
			for _, br := range st.branches {
				collectExprVars(br.cond, &names)
				appendRead(br.line)
				collectStmtVarRefs(node, br.body, out)
			}
		case setStmt:
			*out = append(*out, VarRef{
				Name:    st.varName,
				Line:    st.line,
				Node:    node,
				Write:   true,
				Declare: st.onlyIfUnset,
			})
			collectExprVars(st.expr, &names)
			appendRead(st.line)
		case commandStmt:
			for _, arg := range st.args {
				if arg.isVar {
					names = append(names, arg.raw)
				} else {
					collectInterpolationVars(arg.raw, &names)
				}
			}
			appendRead(st.line)
		}
	}
}

// JumpRef describes one <<jump>> statement found in a parsed Script,
// used by static checks and tools to build the node graph or check reachability.
type JumpRef struct {
	// From is the title of the dialogue node containing the <<jump>>.
	From string
	// Target is the title of the node named by <<jump>>.
	Target string
	// Line is the 1-based line number in the Yarn source where the <<jump>> appears.
	Line int
}

// Jumps returns all <<jump>> statements in s in source order (by node declaration order
// and statement order), including jumps inside <<if>>/<<elseif>>/<<else>> branches
// and choice bodies.
func (s *Script) Jumps() []JumpRef {
	if s == nil {
		return nil
	}
	var refs []JumpRef
	s.walkJumps(func(ref JumpRef) bool {
		refs = append(refs, ref)
		return true
	})
	return refs
}

func (s *Script) walkJumps(visit func(JumpRef) bool) {
	for _, title := range s.nodeOrder {
		if !walkStmtJumps(title, s.nodes[title].body, visit) {
			return
		}
	}
}

func walkStmtJumps(from string, stmts []dialogueStmt, visit func(JumpRef) bool) bool {
	for _, stmt := range stmts {
		switch st := stmt.(type) {
		case jumpStmt:
			if !visit(JumpRef{From: from, Target: st.target, Line: st.line}) {
				return false
			}
		case choiceGroupStmt:
			for _, opt := range st.choices {
				if !walkStmtJumps(from, opt.body, visit) {
					return false
				}
			}
		case ifStmt:
			for _, br := range st.branches {
				if !walkStmtJumps(from, br.body, visit) {
					return false
				}
			}
		}
	}
	return true
}

// ScriptLine describes one dialogue line or choice option as authored in a parsed Script, used by tools such as string-table extraction, voice-over scripts and linters that need every line without running the script.
type ScriptLine struct {
	// Node is the title of the dialogue node containing the line.
	Node string
	// Speaker is the name before the line's "Speaker:" prefix, or "" for narration and for options.
	Speaker string
	// Text is the authored text a Runner passes to Options.StringResolver as the fallback: speaker prefix, #line: id and #tags removed and \# and \: escapes resolved, with {expr} interpolations and the \{, \} and \\ escapes they honor left as written.
	Text string
	// LineID is the id from the line's #line: tag, or "" when it has none.
	LineID string
	// Tags are the line's # tags other than #line:, without the leading '#', in source order.
	Tags []string
	// Option reports whether the line is a choice option (-> text) rather than a spoken or narrated line.
	Option bool
	// Line is the 1-based line number in the Yarn source where the line appears.
	Line int
}

// Lines returns every dialogue line and choice option in s in source order (by node declaration order and statement order), including those inside <<if>>/<<elseif>>/<<else>> branches and choice bodies, without evaluating any condition.
func (s *Script) Lines() []ScriptLine {
	if s == nil {
		return nil
	}
	var lines []ScriptLine
	for _, title := range s.nodeOrder {
		collectStmtLines(title, s.nodes[title].body, &lines)
	}
	return lines
}

func collectStmtLines(node string, stmts []dialogueStmt, out *[]ScriptLine) {
	for _, stmt := range stmts {
		switch st := stmt.(type) {
		case lineStmt:
			*out = append(*out, ScriptLine{
				Node:    node,
				Speaker: st.speaker,
				Text:    st.text,
				LineID:  st.lineID,
				Tags:    slices.Clone(st.tags),
				Line:    st.line,
			})
		case choiceGroupStmt:
			for _, opt := range st.choices {
				*out = append(*out, ScriptLine{
					Node:   node,
					Text:   opt.text,
					LineID: opt.lineID,
					Tags:   slices.Clone(opt.tags),
					Option: true,
					Line:   opt.line,
				})
				collectStmtLines(node, opt.body, out)
			}
		case ifStmt:
			for _, br := range st.branches {
				collectStmtLines(node, br.body, out)
			}
		}
	}
}

// Options configures a Runner.
type Options struct {
	// Vars, if non-nil, is the shared project variable store that this runner reads and writes
	// instead of its private map. When Vars is set, <<declare>> and <<set>> of an undeclared
	// variable return an error wrapping flow.ErrUndeclaredVar, and assignments enforce declared kinds and ranges.
	Vars *flow.Vars
	// Bus, if non-nil, receives a Event via flow.Publish for every game command.
	Bus *flow.Bus
	// OnCommand, if non-nil, is invoked for every game command after Bus delivery.
	OnCommand func(Event)
	// StringResolver, if non-nil, resolves localized text for dialogue lines and choices.
	StringResolver StringResolver
	// Funcs registers game functions callable from Yarn expressions (<<if>>, <<elseif>>,
	// <<set>>, <<declare>>, choice guards, and {expr} interpolations) alongside the built-in
	// visited and visited_count functions and pkg/expr's math builtins.
	Funcs map[string]expr.Func
	// MaxStepsPerContinue caps internal statements per Start, Continue, or Choose call
	// to guard against infinite <<jump>> loops. Defaults to DefaultMaxStepsPerContinue.
	MaxStepsPerContinue int
	// Commands, if non-nil, is a resumable command interpreter used by <<run listName>>
	// and <<call cmdName key=value...>> script commands.
	Commands *flow.Commands
	// CommandLists registers named flow command lists runnable from Yarn scripts via <<run listName>>.
	CommandLists map[string][]flow.EventCommand
}

// State is a JSON-serializable snapshot of a Runner's variables and node visit counts for save/load persistence.
type State struct {
	Vars    map[string]any `json:"vars,omitempty"`
	Visited map[string]int `json:"visited,omitempty"`
}

// --- AST ---

type dialogueNode struct {
	title   string
	headers map[string]string
	body    []dialogueStmt
}

type dialogueStmt interface {
	isDialogueStmt()
}

type lineStmt struct {
	line    int
	speaker string
	text    string
	lineID  string
	tags    []string
}

func (lineStmt) isDialogueStmt() {}

type choiceOption struct {
	line   int
	text   string
	lineID string
	tags   []string
	cond   *dialogueExpr
	body   []dialogueStmt
}

type choiceGroupStmt struct {
	choices []choiceOption
}

func (choiceGroupStmt) isDialogueStmt() {}

type ifBranch struct {
	line int
	cond *dialogueExpr // nil for <<else>>
	body []dialogueStmt
}

type ifStmt struct {
	branches []ifBranch
}

func (ifStmt) isDialogueStmt() {}

type setStmt struct {
	line        int
	varName     string
	op          string // "=", "+=", "-=", "*=", "/="
	expr        *dialogueExpr
	onlyIfUnset bool
}

func (setStmt) isDialogueStmt() {}

type jumpStmt struct {
	line   int
	target string
}

func (jumpStmt) isDialogueStmt() {}

type stopStmt struct{}

func (stopStmt) isDialogueStmt() {}

type commandArg struct {
	raw    string
	isVar  bool
	quoted bool
}

type commandStmt struct {
	line int
	name string
	args []commandArg
}

func (commandStmt) isDialogueStmt() {}

// --- Yarn Parser ---

type rawLine struct {
	num  int
	text string
}

type bodyLine struct {
	num    int
	indent int
	text   string
}

// ParseYarn parses Yarn Spinner (.yarn) source text into a reusable Script and
// validates that every <<jump>> targets a node declared in the script.
//
// Supported syntax:
//   - Node headers (title: ..., custom key: value) delimited by --- and ===
//   - Comments starting with //
//   - Dialogue lines: [Speaker: ]Text [#line:id] [#tag ...] with {expr} interpolation
//   - Branching choices: -> Option text [<<if cond>>] [#line:id] [#tag ...] with indented bodies
//   - Conditionals: <<if expr>> / <<elseif expr>> / <<else>> / <<endif>>
//   - Variables: <<set $var = expr>> (plus to, +=, -=, *=, /=) and <<declare $var = expr>>
//   - Control flow: <<jump NodeTitle>> and <<stop>>
//   - Game commands: <<command arg1 "quoted arg" $var {$expr}>>
//
// Its errors are *loaderr.Error values that give the line of the problem and how to fix it; a caller that read src from a file names it with loaderr.WithFile. Unknown <<jump>> targets wrap ErrUnknownNode.
func ParseYarn(src string) (*Script, error) {
	script, err := parseYarn(src)
	return script, loaderr.Locate(err, "", nil, fixYarn)
}

// fixYarn is the fix for a Yarn script error; the problem says what is wrong on the line.
const fixYarn = "correct the Yarn script on this line; https://nsgo.games/docs/dialogue/ lists the syntax ParseYarn reads"

// yarnError reports a problem on line of a Yarn script, with the message format formats with args.
func yarnError(line int, format string, args ...any) *loaderr.Error {
	e := loaderr.Errorf("", fixYarn, format, args...)
	e.Line = line
	return e
}

func parseYarn(src string) (*Script, error) {
	normalized := strings.ReplaceAll(src, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")

	script := &Script{
		nodes: make(map[string]*dialogueNode),
	}

	const (
		stateOutside = iota
		stateHeaders
		stateBody
	)

	state := stateOutside
	var curHeaders map[string]string
	var curTitle string
	var curStartLine int
	var curBody []rawLine

	for idx, raw := range lines {
		lineNum := idx + 1
		trimmed := strings.TrimSpace(raw)

		switch state {
		case stateOutside:
			if trimmed == "" || strings.HasPrefix(trimmed, "//") {
				continue
			}
			if trimmed == "---" {
				return nil, yarnError(lineNum, "unexpected '---' before node headers")
			}
			if trimmed == "===" {
				return nil, yarnError(lineNum, "unexpected '===' outside node")
			}
			curHeaders = make(map[string]string)
			curTitle = ""
			curStartLine = lineNum
			curBody = nil
			state = stateHeaders
			k, v, err := parseHeaderLine(trimmed, lineNum)
			if err != nil {
				return nil, err
			}
			curHeaders[k] = v
			if k == "title" {
				curTitle = v
			}

		case stateHeaders:
			if trimmed == "" || strings.HasPrefix(trimmed, "//") {
				continue
			}
			if trimmed == "---" {
				if curTitle == "" {
					return nil, yarnError(lineNum, "node starting at line %d is missing a 'title' header", curStartLine)
				}
				if _, exists := script.nodes[curTitle]; exists {
					return nil, yarnError(lineNum, "duplicate node title %q", curTitle)
				}
				state = stateBody
				continue
			}
			if trimmed == "===" {
				return nil, yarnError(lineNum, "unexpected '===' before '---' in node %q", curTitle)
			}
			k, v, err := parseHeaderLine(trimmed, lineNum)
			if err != nil {
				return nil, err
			}
			curHeaders[k] = v
			if k == "title" {
				curTitle = v
			}

		case stateBody:
			if trimmed == "===" {
				stmts, err := parseNodeBody(curBody)
				if err != nil {
					return nil, err
				}
				script.nodes[curTitle] = &dialogueNode{
					title:   curTitle,
					headers: curHeaders,
					body:    stmts,
				}
				script.nodeOrder = append(script.nodeOrder, curTitle)
				state = stateOutside
				continue
			}
			curBody = append(curBody, rawLine{num: lineNum, text: raw})
		}
	}

	if state == stateHeaders {
		return nil, yarnError(curStartLine, "unterminated node headers (missing '---')")
	}
	if state == stateBody {
		return nil, yarnError(curStartLine, "unterminated node %q (missing '===')", curTitle)
	}
	if len(script.nodeOrder) == 0 {
		return nil, yarnError(1, "script contains no nodes; add one as title: Start, then ---, its lines, then ===")
	}
	var jumpErr error
	script.walkJumps(func(ref JumpRef) bool {
		if !script.HasNode(ref.Target) {
			e := yarnError(ref.Line, "<<jump>> in node %q targets unknown node %q", ref.From, ref.Target)
			e.Err = ErrUnknownNode
			jumpErr = e
			return false
		}
		return true
	})
	if jumpErr != nil {
		return nil, jumpErr
	}
	return script, nil
}

func parseHeaderLine(trimmed string, lineNum int) (string, string, error) {
	colon := strings.IndexByte(trimmed, ':')
	if colon <= 0 {
		return "", "", yarnError(lineNum, "invalid header %q (expected 'key: value')", trimmed)
	}
	key := strings.ToLower(strings.TrimSpace(trimmed[:colon]))
	val := strings.TrimSpace(stripLineComment(trimmed[colon+1:]))
	if key == "" {
		return "", "", yarnError(lineNum, "empty header key")
	}
	if key == "title" && val == "" {
		return "", "", yarnError(lineNum, "empty node title")
	}
	return key, val, nil
}

func measureIndent(s string) int {
	indent := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ':
			indent++
		case '\t':
			indent += 4
		default:
			return indent
		}
	}
	return indent
}

// stripLineComment strips an unescaped // comment outside string literals.
// Patterns like http:// or https:// (where // immediately follows ':') are preserved.
func stripLineComment(s string) string {
	var inQuote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuote != 0 {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == inQuote {
				inQuote = 0
			}
			continue
		}
		if c == '\\' && i+1 < len(s) {
			i++
			continue
		}
		if c == '"' || c == '\'' {
			// Only enter quote mode inside commands <<...>> or expressions {...};
			// plain dialogue lines frequently contain apostrophes like "I'm" or "don't".
			if isInsideBrackets(s, i) {
				inQuote = c
			}
			continue
		}
		if c == '/' && i+1 < len(s) && s[i+1] == '/' {
			if i > 0 && s[i-1] == ':' {
				continue
			}
			return strings.TrimRightFunc(s[:i], unicode.IsSpace)
		}
	}
	return strings.TrimRightFunc(s, unicode.IsSpace)
}

func isInsideBrackets(s string, pos int) bool {
	inCmd := false
	braceDepth := 0
	for i := 0; i < pos; i++ {
		if s[i] == '\\' && i+1 < pos {
			i++
			continue
		}
		if !inCmd && s[i] == '<' && i+1 < len(s) && s[i+1] == '<' {
			inCmd = true
			i++
			continue
		}
		if inCmd && s[i] == '>' && i+1 < len(s) && s[i+1] == '>' {
			inCmd = false
			i++
			continue
		}
		if s[i] == '{' {
			braceDepth++
		} else if s[i] == '}' && braceDepth > 0 {
			braceDepth--
		}
	}
	return inCmd || braceDepth > 0
}

func parseNodeBody(rawLines []rawLine) ([]dialogueStmt, error) {
	var blines []bodyLine
	for _, rl := range rawLines {
		indent := measureIndent(rl.text)
		cleaned := strings.TrimSpace(stripLineComment(rl.text))
		if cleaned == "" {
			continue
		}
		blines = append(blines, bodyLine{
			num:    rl.num,
			indent: indent,
			text:   cleaned,
		})
	}

	idx := 0
	stmts, closeKw, err := parseBlock(blines, &idx, 0, false)
	if err != nil {
		return nil, err
	}
	if closeKw != "" {
		line := 0
		if idx < len(blines) {
			line = blines[idx].num
		}
		return nil, yarnError(line, "unexpected <<%s>>", closeKw)
	}
	return stmts, nil
}

func parseBlock(lines []bodyLine, idx *int, minIndent int, stopOnIfControl bool) ([]dialogueStmt, string, error) {
	var stmts []dialogueStmt

	for *idx < len(lines) {
		ln := lines[*idx]
		if ln.indent < minIndent {
			break
		}

		// Command statement: << ... >>
		if strings.HasPrefix(ln.text, "<<") {
			if !strings.HasSuffix(ln.text, ">>") || len(ln.text) < 4 {
				return nil, "", yarnError(ln.num, "unclosed command %q", ln.text)
			}
			inner := strings.TrimSpace(ln.text[2 : len(ln.text)-2])
			if inner == "" {
				return nil, "", yarnError(ln.num, "empty command")
			}
			kw, rest := splitFirstWord(inner)
			switch kw {
			case "elseif", "else", "endif":
				if !stopOnIfControl {
					return nil, "", yarnError(ln.num, "unexpected <<%s>> without matching <<if>>", kw)
				}
				return stmts, kw, nil
			case "if":
				ifStmtNode, err := parseIfBlock(lines, idx, minIndent)
				if err != nil {
					return nil, "", err
				}
				stmts = append(stmts, ifStmtNode)
			case "set":
				st, err := parseSetCommand(rest, false, ln.num)
				if err != nil {
					return nil, "", err
				}
				*idx++
				stmts = append(stmts, st)
			case "declare":
				st, err := parseSetCommand(rest, true, ln.num)
				if err != nil {
					return nil, "", err
				}
				*idx++
				stmts = append(stmts, st)
			case "jump":
				target := strings.TrimSpace(rest)
				if target == "" || strings.ContainsAny(target, " \t") {
					return nil, "", yarnError(ln.num, "<<jump>> expects a single target node name, got %q", rest)
				}
				*idx++
				stmts = append(stmts, jumpStmt{line: ln.num, target: target})
			case "stop":
				if strings.TrimSpace(rest) != "" {
					return nil, "", yarnError(ln.num, "<<stop>> takes no arguments")
				}
				*idx++
				stmts = append(stmts, stopStmt{})
			default:
				args, err := parseCommandArgs(rest, ln.num)
				if err != nil {
					return nil, "", err
				}
				*idx++
				stmts = append(stmts, commandStmt{line: ln.num, name: kw, args: args})
			}
			continue
		}

		// Choice group: consecutive '->' lines at the same indent.
		if strings.HasPrefix(ln.text, "->") {
			choiceIndent := ln.indent
			var group choiceGroupStmt
			for *idx < len(lines) && lines[*idx].indent == choiceIndent && strings.HasPrefix(lines[*idx].text, "->") {
				cln := lines[*idx]
				opt, err := parseChoiceHeader(strings.TrimSpace(cln.text[2:]), cln.num)
				if err != nil {
					return nil, "", err
				}
				*idx++
				body, _, err := parseBlock(lines, idx, choiceIndent+1, false)
				if err != nil {
					return nil, "", err
				}
				opt.body = body
				group.choices = append(group.choices, opt)
			}
			stmts = append(stmts, group)
			continue
		}

		// Plain or speaker dialogue line.
		st, err := parseDialogueLine(ln.text, ln.num)
		if err != nil {
			return nil, "", err
		}
		*idx++
		stmts = append(stmts, st)
	}

	return stmts, "", nil
}

func parseIfBlock(lines []bodyLine, idx *int, minIndent int) (ifStmt, error) {
	openLine := lines[*idx]
	openInner := strings.TrimSpace(openLine.text[2 : len(openLine.text)-2])
	_, condSrc := splitFirstWord(openInner)
	if strings.TrimSpace(condSrc) == "" {
		return ifStmt{}, yarnError(openLine.num, "<<if>> requires a condition")
	}
	cond, err := parseDialogueExpr(condSrc)
	if err != nil {
		return ifStmt{}, yarnError(openLine.num, "invalid <<if>> condition: %w", err)
	}
	*idx++

	var res ifStmt
	seenElse := false

	body, closeKw, err := parseBlock(lines, idx, minIndent, true)
	if err != nil {
		return ifStmt{}, err
	}
	res.branches = append(res.branches, ifBranch{line: openLine.num, cond: cond, body: body})

	for {
		if closeKw == "" {
			return ifStmt{}, yarnError(openLine.num, "unclosed <<if>> (missing <<endif>>)")
		}
		ctrlLine := lines[*idx]
		ctrlInner := strings.TrimSpace(ctrlLine.text[2 : len(ctrlLine.text)-2])
		_, ctrlRest := splitFirstWord(ctrlInner)
		*idx++

		switch closeKw {
		case "endif":
			if strings.TrimSpace(ctrlRest) != "" {
				return ifStmt{}, yarnError(ctrlLine.num, "<<endif>> takes no arguments")
			}
			return res, nil
		case "elseif":
			if seenElse {
				return ifStmt{}, yarnError(ctrlLine.num, "<<elseif>> cannot appear after <<else>>")
			}
			if strings.TrimSpace(ctrlRest) == "" {
				return ifStmt{}, yarnError(ctrlLine.num, "<<elseif>> requires a condition")
			}
			ec, err := parseDialogueExpr(ctrlRest)
			if err != nil {
				return ifStmt{}, yarnError(ctrlLine.num, "invalid <<elseif>> condition: %w", err)
			}
			b, nextKw, err := parseBlock(lines, idx, minIndent, true)
			if err != nil {
				return ifStmt{}, err
			}
			res.branches = append(res.branches, ifBranch{line: ctrlLine.num, cond: ec, body: b})
			closeKw = nextKw
		case "else":
			if seenElse {
				return ifStmt{}, yarnError(ctrlLine.num, "duplicate <<else>>")
			}
			if strings.TrimSpace(ctrlRest) != "" {
				return ifStmt{}, yarnError(ctrlLine.num, "<<else>> takes no arguments")
			}
			seenElse = true
			b, nextKw, err := parseBlock(lines, idx, minIndent, true)
			if err != nil {
				return ifStmt{}, err
			}
			res.branches = append(res.branches, ifBranch{line: ctrlLine.num, cond: nil, body: b})
			closeKw = nextKw
		}
	}
}

func parseSetCommand(rest string, onlyIfUnset bool, lineNum int) (setStmt, error) {
	rest = strings.TrimSpace(rest)
	if !strings.HasPrefix(rest, "$") {
		return setStmt{}, yarnError(lineNum, "expected '$var' in assignment, got %q", rest)
	}
	i := 1
	for i < len(rest) {
		r, size := utf8.DecodeRuneInString(rest[i:])
		if i == 1 {
			if !unicode.IsLetter(r) && r != '_' {
				break
			}
		} else if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			break
		}
		i += size
	}
	if i == 1 {
		return setStmt{}, yarnError(lineNum, "invalid variable name in %q", rest)
	}
	varName := rest[1:i]
	afterVar := strings.TrimSpace(rest[i:])

	var op string
	var exprSrc string
	switch {
	case strings.HasPrefix(afterVar, "+="):
		op, exprSrc = "+=", afterVar[2:]
	case strings.HasPrefix(afterVar, "-="):
		op, exprSrc = "-=", afterVar[2:]
	case strings.HasPrefix(afterVar, "*="):
		op, exprSrc = "*=", afterVar[2:]
	case strings.HasPrefix(afterVar, "/="):
		op, exprSrc = "/=", afterVar[2:]
	case strings.HasPrefix(afterVar, "="):
		op, exprSrc = "=", afterVar[1:]
	case strings.HasPrefix(afterVar, "to") && (len(afterVar) == 2 || unicode.IsSpace(rune(afterVar[2]))):
		op, exprSrc = "=", afterVar[2:]
	default:
		return setStmt{}, yarnError(lineNum, "expected assignment operator after $%s", varName)
	}

	if onlyIfUnset && op != "=" {
		return setStmt{}, yarnError(lineNum, "<<declare>> only supports '=' assignment")
	}

	exprSrc = strings.TrimSpace(exprSrc)
	if exprSrc == "" {
		return setStmt{}, yarnError(lineNum, "missing value expression for $%s", varName)
	}
	expr, err := parseDialogueExpr(exprSrc)
	if err != nil {
		return setStmt{}, yarnError(lineNum, "invalid expression for $%s: %w", varName, err)
	}
	return setStmt{
		line:        lineNum,
		varName:     varName,
		op:          op,
		expr:        expr,
		onlyIfUnset: onlyIfUnset,
	}, nil
}

func parseCommandArgs(src string, lineNum int) ([]commandArg, error) {
	var args []commandArg
	i := 0
	n := len(src)
	for i < n {
		for i < n && unicode.IsSpace(rune(src[i])) {
			i++
		}
		if i >= n {
			break
		}
		if src[i] == '"' || src[i] == '\'' {
			quote := src[i]
			i++
			var sb strings.Builder
			closed := false
			for i < n {
				c := src[i]
				if c == '\\' && i+1 < n {
					next := src[i+1]
					switch next {
					case 'n':
						sb.WriteByte('\n')
					case 't':
						sb.WriteByte('\t')
					case 'r':
						sb.WriteByte('\r')
					default:
						sb.WriteByte(next)
					}
					i += 2
					continue
				}
				if c == quote {
					i++
					closed = true
					break
				}
				sb.WriteByte(c)
				i++
			}
			if !closed {
				return nil, yarnError(lineNum, "unterminated quoted argument in command")
			}
			val := sb.String()
			if err := validateInterpolations(val); err != nil {
				return nil, yarnError(lineNum, "%w", err)
			}
			args = append(args, commandArg{raw: val, quoted: true})
			continue
		}

		// Unquoted token: may contain { ... } with spaces inside.
		start := i
		braceDepth := 0
		var inQuote byte
		for i < n {
			c := src[i]
			if braceDepth > 0 {
				if inQuote != 0 {
					if c == '\\' && i+1 < n {
						i += 2
						continue
					}
					if c == inQuote {
						inQuote = 0
					}
					i++
					continue
				}
				if c == '"' || c == '\'' {
					inQuote = c
					i++
					continue
				}
				if c == '{' {
					braceDepth++
				} else if c == '}' {
					braceDepth--
				}
				i++
				continue
			}
			if unicode.IsSpace(rune(c)) {
				break
			}
			if c == '{' {
				braceDepth++
			}
			i++
		}
		if braceDepth != 0 {
			return nil, yarnError(lineNum, "unclosed '{' in command argument")
		}
		tok := src[start:i]
		if isSimpleVarToken(tok) {
			args = append(args, commandArg{raw: tok[1:], isVar: true})
		} else {
			if err := validateInterpolations(tok); err != nil {
				return nil, yarnError(lineNum, "%w", err)
			}
			args = append(args, commandArg{raw: tok})
		}
	}
	return args, nil
}

func isSimpleVarToken(tok string) bool {
	if len(tok) < 2 || tok[0] != '$' {
		return false
	}
	for i := 1; i < len(tok); {
		r, size := utf8.DecodeRuneInString(tok[i:])
		if i == 1 {
			if !unicode.IsLetter(r) && r != '_' {
				return false
			}
		} else if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			return false
		}
		i += size
	}
	return true
}

func findCommandClose(s string, start int) int {
	var inQuote byte
	for i := start; i < len(s); i++ {
		c := s[i]
		if inQuote != 0 {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == inQuote {
				inQuote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			inQuote = c
			continue
		}
		if c == '>' && i+1 < len(s) && s[i+1] == '>' {
			return i
		}
	}
	return -1
}

func parseChoiceHeader(s string, lineNum int) (choiceOption, error) {
	var cond *dialogueExpr
	// Extract optional inline <<if ...>> anywhere on the choice line.
	if openIdx := strings.Index(s, "<<"); openIdx >= 0 {
		closeIdx := findCommandClose(s, openIdx+2)
		if closeIdx < 0 {
			return choiceOption{}, yarnError(lineNum, "unclosed '<<' in choice option")
		}
		inner := strings.TrimSpace(s[openIdx+2 : closeIdx])
		kw, condSrc := splitFirstWord(inner)
		if kw != "if" || strings.TrimSpace(condSrc) == "" {
			return choiceOption{}, yarnError(lineNum, "choice option only supports <<if expr>> guard, got <<%s>>", inner)
		}
		var err error
		cond, err = parseDialogueExpr(condSrc)
		if err != nil {
			return choiceOption{}, yarnError(lineNum, "invalid choice <<if>> condition: %w", err)
		}
		before := strings.TrimRightFunc(s[:openIdx], unicode.IsSpace)
		after := strings.TrimLeftFunc(s[closeIdx+2:], unicode.IsSpace)
		if before != "" && after != "" {
			s = before + " " + after
		} else {
			s = before + after
		}
		if strings.Contains(s, "<<") {
			return choiceOption{}, yarnError(lineNum, "multiple inline commands on a single choice option")
		}
	}

	text, lineID, tags := extractLineMetadata(s)
	if text == "" {
		return choiceOption{}, yarnError(lineNum, "empty choice text")
	}
	if err := validateInterpolations(text); err != nil {
		return choiceOption{}, yarnError(lineNum, "%w", err)
	}
	return choiceOption{
		line:   lineNum,
		text:   text,
		lineID: lineID,
		tags:   tags,
		cond:   cond,
	}, nil
}

func parseDialogueLine(s string, lineNum int) (lineStmt, error) {
	body, lineID, tags := extractLineMetadata(s)
	speaker, text := splitSpeaker(body)
	if err := validateInterpolations(text); err != nil {
		return lineStmt{}, yarnError(lineNum, "%w", err)
	}
	return lineStmt{
		line:    lineNum,
		speaker: speaker,
		text:    text,
		lineID:  lineID,
		tags:    tags,
	}, nil
}

// extractLineMetadata peels trailing #line:<id> and #tag metadata tokens off a line.
// Escaped \# sequences remain in the text as literal '#'.
func extractLineMetadata(s string) (text, lineID string, tags []string) {
	s = strings.TrimSpace(s)
	// Peel trailing whitespace-delimited #tags from the right.
	var revTags []string
	cur := s
	for {
		cur = strings.TrimRightFunc(cur, unicode.IsSpace)
		if cur == "" {
			break
		}
		// Find last whitespace boundary (or start of string).
		lastSpace := strings.LastIndexFunc(cur, unicode.IsSpace)
		token := cur[lastSpace+1:]
		if !strings.HasPrefix(token, "#") || len(token) == 1 {
			break
		}
		revTags = append(revTags, token[1:])
		if lastSpace < 0 {
			cur = ""
			break
		}
		cur = cur[:lastSpace]
	}

	// Restore left-to-right tag order.
	for i := len(revTags) - 1; i >= 0; i-- {
		tag := revTags[i]
		if strings.HasPrefix(tag, "line:") {
			lineID = tag[len("line:"):]
		} else {
			tags = append(tags, tag)
		}
	}

	text = strings.ReplaceAll(strings.TrimSpace(cur), `\#`, "#")
	return text, lineID, tags
}

// splitSpeaker separates an optional "Speaker: text" prefix.
// Escaped colons (\:) prevent speaker splitting.
func splitSpeaker(s string) (speaker, text string) {
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			continue
		}
		if s[i] == '{' {
			break
		}
		if s[i] == ':' {
			// Require whitespace or end-of-line after ':' so "12:30" or "https://..." is not a speaker.
			if i+1 < len(s) && !unicode.IsSpace(rune(s[i+1])) {
				break
			}
			cand := strings.TrimSpace(s[:i])
			if isValidSpeakerName(cand) {
				rest := strings.TrimSpace(s[i+1:])
				return cand, strings.ReplaceAll(rest, `\:`, ":")
			}
			break
		}
	}
	return "", strings.ReplaceAll(s, `\:`, ":")
}

func isValidSpeakerName(s string) bool {
	if s == "" {
		return false
	}
	first := true
	for _, r := range s {
		if first {
			first = false
			if !unicode.IsLetter(r) && r != '_' {
				return false
			}
			continue
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != ' ' && r != '_' && r != '-' && r != '.' && r != '\'' {
			return false
		}
	}
	return true
}

func splitFirstWord(s string) (word, rest string) {
	s = strings.TrimSpace(s)
	for i, r := range s {
		if unicode.IsSpace(r) {
			return s[:i], strings.TrimSpace(s[i:])
		}
	}
	return s, ""
}

// --- Runtime ---

type execFrame struct {
	stmts []dialogueStmt
	index int
}

// Runner executes a parsed Script step by step.
//
// It maintains variables, node visit counts, and the active execution stack without goroutines or global state. Game commands execute synchronously and publish typed Event values on Options.Bus when configured.
type Runner struct {
	script         *Script
	opts           Options
	vars           map[string]any
	visited        map[string]int
	currentNode    string
	frames         []execFrame
	pendingChoices []Choice
	pendingOptions []choiceOption
	activeCmds     *flow.Commands
	ownedCmds      *flow.Commands
}

// NewRunner creates a runner for script with the given options.
func NewRunner(script *Script, opts Options) *Runner {
	if opts.MaxStepsPerContinue <= 0 {
		opts.MaxStepsPerContinue = DefaultMaxStepsPerContinue
	}
	return &Runner{
		script:  script,
		opts:    opts,
		vars:    make(map[string]any),
		visited: make(map[string]int),
	}
}

// Start begins executing the script at the named node and advances until the
// first line, choice menu, or end of dialogue.
func (r *Runner) Start(node string) (Step, error) {
	if r.script == nil {
		return Step{}, ErrNilScript
	}
	n, ok := r.script.nodes[node]
	if !ok {
		return Step{}, fmt.Errorf("%w: %q", ErrUnknownNode, node)
	}
	r.frames = []execFrame{{stmts: n.body}}
	r.pendingChoices = nil
	r.pendingOptions = nil
	r.activeCmds = nil
	r.currentNode = node
	r.visited[node]++
	return r.advance()
}

// Continue advances an active dialogue to the next line, choice menu, or end.
// Calling Continue while a choice menu is awaiting Choose returns ErrChoiceRequired.
func (r *Runner) Continue() (Step, error) {
	if len(r.pendingChoices) > 0 {
		return Step{}, ErrChoiceRequired
	}
	if r.activeCmds != nil && r.activeCmds.Running() {
		return Step{Kind: StepWaiting}, nil
	}
	r.activeCmds = nil
	if len(r.frames) == 0 {
		return Step{Kind: StepEnded}, nil
	}
	return r.advance()
}

// Ended reports whether the runner has finished executing its current node and has no pending choices or command lists.
func (r *Runner) Ended() bool {
	return r == nil || (len(r.frames) == 0 && len(r.pendingChoices) == 0 && (r.activeCmds == nil || !r.activeCmds.Running()))
}

// WaitingCommands reports whether the runner is paused waiting for a flow.Commands list started by <<run ...>>.
func (r *Runner) WaitingCommands() bool {
	return r != nil && r.activeCmds != nil && r.activeCmds.Running()
}

// UpdateCommands advances an active command list started by <<run ...>> by dt.
// When the command list completes, it advances the dialogue and returns the next Step and completed=true.
func (r *Runner) UpdateCommands(dt time.Duration) (Step, bool, error) {
	if !r.WaitingCommands() {
		return Step{}, false, nil
	}
	idle, err := r.activeCmds.Update(dt)
	if err != nil {
		r.activeCmds = nil
		return Step{}, true, err
	}
	if !idle {
		return Step{Kind: StepWaiting}, false, nil
	}
	r.activeCmds = nil
	step, err := r.Continue()
	return step, true, err
}

// DialogueStep wraps a [Runner.Start] call on node as a [flow.Step] for [flow.Commands] `run: {dialogue}` commands.
// The step starts node on its first Update (passing the initial Step to onStep if non-nil) and completes when r.Ended() becomes true.
func DialogueStep(r *Runner, node string, onStep func(Step)) flow.Step {
	return &dialogueFlowStep{runner: r, node: node, onStep: onStep}
}

type dialogueFlowStep struct {
	runner  *Runner
	node    string
	onStep  func(Step)
	started bool
	done    bool
}

func (s *dialogueFlowStep) Update(dt time.Duration) (time.Duration, bool) {
	if s.done || s.runner == nil {
		s.done = true
		return dt, true
	}
	if !s.started {
		s.started = true
		step, err := s.runner.Start(s.node)
		if err != nil {
			s.done = true
			return dt, true
		}
		if s.onStep != nil {
			s.onStep(step)
		}
		if s.runner.Ended() {
			s.done = true
			return dt, true
		}
		return 0, false
	}
	if s.runner.WaitingCommands() {
		step, completed, err := s.runner.UpdateCommands(dt)
		if err != nil {
			s.done = true
			return 0, true
		}
		if completed && s.onStep != nil {
			s.onStep(step)
		}
	}
	if s.runner.Ended() {
		s.done = true
		return 0, true
	}
	return 0, false
}

func (s *dialogueFlowStep) Cancel() {
	s.done = true
	s.onStep = nil
}

// Choose selects optionIndex from the active StepChoices step and advances to
// the next line, choice menu, or end of dialogue.
func (r *Runner) Choose(optionIndex int) (Step, error) {
	if len(r.pendingChoices) == 0 {
		return Step{}, ErrNoPendingChoice
	}
	if optionIndex < 0 || optionIndex >= len(r.pendingChoices) {
		return Step{}, fmt.Errorf("%w: %d (count %d)", ErrInvalidChoice, optionIndex, len(r.pendingChoices))
	}
	if !r.pendingChoices[optionIndex].Available {
		return Step{}, fmt.Errorf("%w: option %d", ErrChoiceUnavailable, optionIndex)
	}
	body := r.pendingOptions[optionIndex].body
	r.pendingChoices = nil
	r.pendingOptions = nil
	if len(body) > 0 {
		r.frames = append(r.frames, execFrame{stmts: body})
	}
	return r.advance()
}

// CurrentNode returns the title of the currently executing node, or "" when ended.
func (r *Runner) CurrentNode() string {
	return r.currentNode
}

// SetVar sets a dialogue variable. A leading '$' is optional and normalized away.
// When Options.Vars is configured, SetVar writes through to that shared store;
// otherwise numeric Go types are normalized to float64 in the runner's private map.
func (r *Runner) SetVar(name string, val any) {
	if r.opts.Vars != nil {
		_ = r.opts.Vars.SetFromExpr(name, val)
		return
	}
	if r.vars == nil {
		r.vars = make(map[string]any)
	}
	r.vars[normalizeVarName(name)] = normalizeDialogueValue(val)
}

// Var returns the current value of name (leading '$' optional) and whether it is set.
// When Options.Vars is configured, Var reads from that shared store.
func (r *Runner) Var(name string) (any, bool) {
	if r.opts.Vars != nil {
		return r.opts.Vars.Get(name)
	}
	if r.vars == nil {
		return nil, false
	}
	v, ok := r.vars[normalizeVarName(name)]
	return v, ok
}

// Vars returns a shallow copy of all currently set dialogue variables (keys without leading '$').
// When Options.Vars is configured, Vars returns a snapshot of that shared store.
func (r *Runner) Vars() map[string]any {
	if r.opts.Vars != nil {
		return r.opts.Vars.Map()
	}
	out := make(map[string]any, len(r.vars))
	maps.Copy(out, r.vars)
	return out
}

// Visited returns how many times the named node has been entered via Start or <<jump>>.
func (r *Runner) Visited(node string) int {
	if r.visited == nil {
		return 0
	}
	return r.visited[node]
}

// State returns a serializable snapshot of the runner's variables and visit counts.
func (r *Runner) State() State {
	visited := make(map[string]int, len(r.visited))
	maps.Copy(visited, r.visited)
	return State{
		Vars:    r.Vars(),
		Visited: visited,
	}
}

// LoadState restores variables and visit counts from a previously saved State.
func (r *Runner) LoadState(state State) {
	if r.opts.Vars != nil {
		// Sorted so the store's OnChange listeners see the restored variables in a deterministic order.
		for _, k := range slices.Sorted(maps.Keys(state.Vars)) {
			_ = r.opts.Vars.SetFromExpr(k, state.Vars[k])
		}
	} else {
		r.vars = make(map[string]any, len(state.Vars))
		for k, v := range state.Vars {
			r.vars[normalizeVarName(k)] = normalizeDialogueValue(v)
		}
	}
	r.visited = make(map[string]int, len(state.Visited))
	maps.Copy(r.visited, state.Visited)
}

func normalizeVarName(name string) string {
	return strings.TrimPrefix(name, "$")
}

func (r *Runner) env() *exprEnv {
	return &exprEnv{
		store:   r.opts.Vars,
		vars:    r.vars,
		visited: r.visited,
		funcs:   r.opts.Funcs,
	}
}

func (r *Runner) resolveAndInterpolate(lineID, rawText string) (string, error) {
	text := rawText
	if r.opts.StringResolver != nil {
		text = r.opts.StringResolver(lineID, rawText, r.Vars())
	}
	return interpolateText(text, r.env())
}

func (r *Runner) advance() (Step, error) {
	limit := r.opts.MaxStepsPerContinue
	if limit <= 0 {
		limit = DefaultMaxStepsPerContinue
	}
	steps := 0

	for len(r.frames) > 0 {
		top := &r.frames[len(r.frames)-1]
		if top.index >= len(top.stmts) {
			r.frames = r.frames[:len(r.frames)-1]
			continue
		}

		steps++
		if steps > limit {
			r.frames = nil
			r.pendingChoices = nil
			r.pendingOptions = nil
			node := r.currentNode
			r.currentNode = ""
			return Step{}, fmt.Errorf("%w: exceeded %d steps in node %q", ErrStepLimitExceeded, limit, node)
		}

		stmt := top.stmts[top.index]
		top.index++

		switch st := stmt.(type) {
		case lineStmt:
			text, err := r.resolveAndInterpolate(st.lineID, st.text)
			if err != nil {
				return Step{}, err
			}
			return Step{
				Kind: StepLine,
				Line: Line{
					Speaker: st.speaker,
					Text:    text,
					LineID:  st.lineID,
					Tags:    slices.Clone(st.tags),
				},
			}, nil

		case choiceGroupStmt:
			choices := make([]Choice, len(st.choices))
			anyAvailable := false
			env := r.env()
			for i, opt := range st.choices {
				avail := true
				if opt.cond != nil {
					v, err := opt.cond.evalCond(env)
					if err != nil {
						return Step{}, err
					}
					avail = v
				}
				if avail {
					anyAvailable = true
				}
				text, err := r.resolveAndInterpolate(opt.lineID, opt.text)
				if err != nil {
					return Step{}, err
				}
				choices[i] = Choice{
					Index:     i,
					Text:      text,
					LineID:    opt.lineID,
					Available: avail,
					Tags:      slices.Clone(opt.tags),
				}
			}
			// If no choice is currently available, skip the menu so dialogue does not deadlock.
			if !anyAvailable {
				continue
			}
			r.pendingChoices = choices
			r.pendingOptions = st.choices
			return Step{
				Kind:    StepChoices,
				Choices: slices.Clone(choices),
			}, nil

		case ifStmt:
			env := r.env()
			for _, br := range st.branches {
				matched := true
				if br.cond != nil {
					v, err := br.cond.evalCond(env)
					if err != nil {
						return Step{}, err
					}
					matched = v
				}
				if matched {
					if len(br.body) > 0 {
						r.frames = append(r.frames, execFrame{stmts: br.body})
					}
					break
				}
			}

		case setStmt:
			if r.opts.Vars != nil {
				if !r.opts.Vars.Has(st.varName) {
					return Step{}, fmt.Errorf("%w: $%s", flow.ErrUndeclaredVar, st.varName)
				}
				if st.onlyIfUnset {
					// Declared in the shared store, which already holds its default or current value.
					continue
				}
			} else if st.onlyIfUnset {
				if _, exists := r.vars[st.varName]; exists {
					continue
				}
			}
			env := r.env()
			val, err := st.expr.eval(env)
			if err != nil {
				return Step{}, err
			}
			var next any
			if st.op == "=" {
				next = val
			} else {
				cur := env.lookup(st.varName)
				switch st.op {
				case "+=":
					_, lStr := cur.(string)
					_, rStr := val.(string)
					if lStr || rStr {
						next = formatDialogueValue(cur) + formatDialogueValue(val)
					} else {
						ln, err := toDialogueNumber(cur)
						if err != nil {
							return Step{}, err
						}
						rn, err := toDialogueNumber(val)
						if err != nil {
							return Step{}, err
						}
						next = ln + rn
					}
				case "-=":
					ln, err := toDialogueNumber(cur)
					if err != nil {
						return Step{}, err
					}
					rn, err := toDialogueNumber(val)
					if err != nil {
						return Step{}, err
					}
					next = ln - rn
				case "*=":
					ln, err := toDialogueNumber(cur)
					if err != nil {
						return Step{}, err
					}
					rn, err := toDialogueNumber(val)
					if err != nil {
						return Step{}, err
					}
					next = ln * rn
				case "/=":
					ln, err := toDialogueNumber(cur)
					if err != nil {
						return Step{}, err
					}
					rn, err := toDialogueNumber(val)
					if err != nil {
						return Step{}, err
					}
					if rn == 0 {
						return Step{}, fmt.Errorf("dialogue: division by zero in $%s /=", st.varName)
					}
					next = ln / rn
				}
			}
			if r.opts.Vars != nil {
				if err := r.opts.Vars.SetFromExpr(st.varName, next); err != nil {
					return Step{}, err
				}
			} else {
				r.SetVar(st.varName, next)
			}

		case jumpStmt:
			target, ok := r.script.nodes[st.target]
			if !ok {
				return Step{}, fmt.Errorf("%w: %q", ErrUnknownNode, st.target)
			}
			r.frames = []execFrame{{stmts: target.body}}
			r.currentNode = st.target
			r.visited[st.target]++

		case stopStmt:
			r.frames = nil
			r.pendingChoices = nil
			r.pendingOptions = nil
			r.currentNode = ""
			return Step{Kind: StepEnded}, nil

		case commandStmt:
			env := r.env()
			args := make([]string, len(st.args))
			for i, a := range st.args {
				if a.isVar {
					args[i] = formatDialogueValue(env.lookup(a.raw))
				} else {
					s, err := interpolateText(a.raw, env)
					if err != nil {
						return Step{}, err
					}
					args[i] = s
				}
			}
			ev := Event{
				Command: st.name,
				Args:    args,
				Node:    r.currentNode,
			}
			if r.opts.Bus != nil {
				flow.Publish(r.opts.Bus, ev)
			}
			if r.opts.OnCommand != nil {
				r.opts.OnCommand(ev)
			}
			if waiting, err := r.runFlowCommand(ev); err != nil {
				return Step{}, err
			} else if waiting {
				return Step{Kind: StepWaiting}, nil
			}
		}
	}

	r.currentNode = ""
	return Step{Kind: StepEnded}, nil
}

func (r *Runner) commandInterpreter() *flow.Commands {
	if r.opts.Commands != nil {
		return r.opts.Commands
	}
	if len(r.opts.CommandLists) == 0 {
		return nil
	}
	if r.ownedCmds == nil {
		r.ownedCmds = flow.NewCommands(flow.CommandsOptions{
			Vars:  r.opts.Vars,
			Lists: r.opts.CommandLists,
			Funcs: r.opts.Funcs,
		})
	}
	return r.ownedCmds
}

func (r *Runner) runFlowCommand(ev Event) (bool, error) {
	cmds := r.commandInterpreter()
	if cmds == nil {
		return false, nil
	}
	switch ev.Command {
	case "run":
		if len(ev.Args) == 0 || strings.TrimSpace(ev.Args[0]) == "" {
			return false, fmt.Errorf("dialogue: <<run>> requires a command list name")
		}
		listName := ev.Args[0]
		if list, ok := r.opts.CommandLists[listName]; ok {
			if err := cmds.Start(list); err != nil {
				return false, err
			}
		} else if err := cmds.StartList(listName); err != nil {
			return false, err
		}
		idle, err := cmds.Update(0)
		if err != nil {
			return false, err
		}
		if !idle {
			r.activeCmds = cmds
			return true, nil
		}
		return false, nil

	case "call":
		if len(ev.Args) == 0 || strings.TrimSpace(ev.Args[0]) == "" {
			return false, fmt.Errorf("dialogue: <<call>> requires a command name")
		}
		callArgs, err := parseDialogueCallArgs(ev.Args[1:])
		if err != nil {
			return false, err
		}
		if err := cmds.Start([]flow.EventCommand{{Call: &flow.CallCommand{Name: ev.Args[0], Args: callArgs}}}); err != nil {
			return false, err
		}
		idle, err := cmds.Update(0)
		if err != nil {
			return false, err
		}
		if !idle {
			r.activeCmds = cmds
			return true, nil
		}
		return false, nil
	}
	return false, nil
}

func parseDialogueCallArgs(rawArgs []string) (map[string]any, error) {
	if len(rawArgs) == 0 {
		return nil, nil
	}
	out := make(map[string]any, len(rawArgs))
	for _, a := range rawArgs {
		k, v, ok := strings.Cut(a, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, fmt.Errorf("dialogue: <<call>> argument %q must be key=value", a)
		}
		out[k] = parseDialogueCallValue(v)
	}
	return out, nil
}

func parseDialogueCallValue(v string) any {
	switch v {
	case "true":
		return true
	case "false":
		return false
	}
	if iv, err := strconv.Atoi(v); err == nil {
		return iv
	}
	if fv, err := strconv.ParseFloat(v, 64); err == nil && !math.IsNaN(fv) && !math.IsInf(fv, 0) {
		return fv
	}
	return v
}
