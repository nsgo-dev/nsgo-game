package editormcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
)

func mapAgentAction(a editor.AgentAction) Action {
	switch a {
	case editor.AgentRead:
		return ActionRead
	case editor.AgentEdit:
		return ActionEdit
	case editor.AgentCreate:
		return ActionCreate
	case editor.AgentDelete:
		return ActionDelete
	case editor.AgentRun:
		return ActionRun
	case editor.AgentCode:
		return ActionCode
	default:
		return ""
	}
}

func (s *Server) pluginMCPTool(pluginName string, pt editor.AgentTool) Tool {
	act := mapAgentAction(pt.Action)
	run := pt.Run
	return Tool{
		Name:        pt.Name,
		Title:       pt.Title,
		Description: pt.Description,
		InputSchema: slices.Clone(pt.InputSchema),
		Action:      act,
		DefaultOff:  act == ActionDelete,
		Destructive: act == ActionDelete,
		Handler: func(ctx context.Context, c *Call) (*Result, error) {
			var (
				res editor.AgentResult
				err error
			)
			if cerr := c.Editor(ctx, func(ed *editor.Editor) error {
				if ed == nil || !ed.PluginEnabled(pluginName) {
					return fmt.Errorf("editormcp: plugin %q is not enabled", pluginName)
				}
				res, err = run(ed, slices.Clone(c.Args))
				return err
			}); cerr != nil {
				return nil, cerr
			}
			return &Result{
				Text:       res.Text,
				Structured: res.Structured,
				PNG:        slices.Clone(res.PNG),
				Audio:      slices.Clone(res.Audio),
				AudioMIME:  res.AudioMIME,
			}, nil
		},
	}
}

// syncInitialPluginTools registers MCP tools for every plugin already active when New runs.
// Caller invokes syncTools afterwards.
func (s *Server) syncInitialPluginTools() {
	if s == nil || s.ed == nil {
		return
	}
	for _, name := range s.ed.ActivePlugins() {
		s.registerPluginTools(name)
	}
}

// onPluginLifecycle runs on the editor goroutine when a plugin turns on or off.
func (s *Server) onPluginLifecycle(name string, enabled bool) {
	if s == nil || s.isClosed() {
		return
	}
	if enabled {
		s.enablePluginTools(name)
		return
	}
	s.disablePluginTools(name)
}

func (s *Server) registerPluginTools(pluginName string) []Tool {
	if s == nil || s.ed == nil || pluginName == "" {
		return nil
	}
	pts := s.ed.PluginAgentTools(pluginName)
	cas := s.ed.PluginContextActions(pluginName)
	if len(pts) == 0 && len(cas) == 0 {
		return nil
	}
	var (
		addedNames []string
		addedTools []Tool
	)
	for _, pt := range pts {
		t := s.pluginMCPTool(pluginName, pt)
		stored, err := s.registerTool(t)
		if err != nil {
			continue
		}
		addedNames = append(addedNames, stored.Name)
		addedTools = append(addedTools, stored)
	}
	for _, ca := range cas {
		t := s.pluginContextActionMCPTool(pluginName, ca)
		stored, err := s.registerTool(t)
		if err != nil {
			continue
		}
		addedNames = append(addedNames, stored.Name)
		addedTools = append(addedTools, stored)
	}
	if len(addedNames) > 0 {
		s.mu.Lock()
		s.pluginTools[pluginName] = addedNames
		s.mu.Unlock()
	}
	return addedTools
}

const (
	pluginObjectActionSchema = `{"type":"object","additionalProperties":false,"properties":{` +
		`"id":{"type":"string","description":"Object ID to target; defaults to the selected object for read actions, or inside an agent turn the pinned selection for mutating actions"}}}`
	pluginComponentActionSchema = `{"type":"object","additionalProperties":false,"required":["component"],"properties":{` +
		`"id":{"type":"string","description":"Object ID to target; defaults to the selected object for read actions, or inside an agent turn the pinned selection for mutating actions"},` +
		`"component":{"type":"string","description":"Target component name on the object"}}}`
	pluginFileActionSchema = `{"type":"object","additionalProperties":false,"properties":{` +
		`"path":{"type":"string","description":"Project-relative file or directory path; defaults to the selected file"}}}`
	pluginLayerActionSchema = `{"type":"object","additionalProperties":false,"properties":{` +
		`"layer":{"type":"string","description":"Target layer name; defaults to the active layer"}}}`
)

func (s *Server) pluginContextActionMCPTool(pluginName string, ca editor.ContextAction) Tool {
	act := mapAgentAction(ca.Action)
	fullName := "plugin." + pluginName + "." + ca.ID
	title := ca.Label
	if title == "" {
		title = ca.ID
	}
	var schema []byte
	switch ca.Target {
	case editor.TargetObject:
		schema = []byte(pluginObjectActionSchema)
	case editor.TargetComponent:
		schema = []byte(pluginComponentActionSchema)
	case editor.TargetFile:
		schema = []byte(pluginFileActionSchema)
	case editor.TargetLayer:
		schema = []byte(pluginLayerActionSchema)
	}
	var targetFn func(args json.RawMessage, ed *editor.Editor) (editor.PermissionAction, string)
	if act != ActionRead {
		switch ca.Target {
		case editor.TargetFile:
			targetFn = func(args json.RawMessage, ed *editor.Editor) (editor.PermissionAction, string) {
				permAct, _ := mapToolAction(act)
				var in struct {
					Path string `json:"path"`
				}
				_ = json.Unmarshal(args, &in)
				raw := strings.TrimSpace(in.Path)
				if raw == "" && ed != nil {
					raw = ed.SelectedFile
				}
				if raw != "" && ed != nil {
					if root := projectRoot(ed); root != "" {
						if resolved, err := editor.ResolvePermissionFileTarget(root, raw); err == nil && resolved != "" {
							return permAct, resolved
						}
					}
				}
				return permAct, raw
			}
		case editor.TargetObject, editor.TargetComponent, editor.TargetLayer:
			if act == ActionEdit || act == ActionCreate || act == ActionDelete {
				targetFn = func(_ json.RawMessage, ed *editor.Editor) (editor.PermissionAction, string) {
					permAct, _ := mapToolAction(act)
					return permAct, openSceneTarget(ed)
				}
			}
		}
	}
	return Tool{
		Name:        fullName,
		Title:       title,
		Description: fmt.Sprintf("Run context action %q on %s.", title, ca.Target),
		InputSchema: schema,
		Action:      act,
		DefaultOff:  act == ActionDelete,
		Destructive: act == ActionDelete,
		Target:      targetFn,
		Handler: func(ctx context.Context, c *Call) (*Result, error) {
			var args struct {
				ID        string `json:"id"`
				Component string `json:"component"`
				Path      string `json:"path"`
				Layer     string `json:"layer"`
			}
			if err := c.Decode(&args); err != nil {
				return nil, fmt.Errorf("%s: %w", fullName, err)
			}
			switch ca.Target {
			case editor.TargetObject, editor.TargetComponent:
				return runPluginObjectOrComponentContextAction(ctx, c, pluginName, fullName, title, ca, args.ID, args.Component)
			case editor.TargetFile:
				return runPluginFileContextAction(ctx, c, pluginName, fullName, title, ca, args.Path)
			case editor.TargetLayer:
				return runPluginLayerContextAction(ctx, c, pluginName, fullName, title, ca, args.Layer)
			default:
				return nil, fmt.Errorf("%s: unsupported target %v", fullName, ca.Target)
			}
		},
	}
}

func runPluginObjectOrComponentContextAction(
	ctx context.Context,
	c *Call,
	pluginName, fullName, title string,
	ca editor.ContextAction,
	argID, argComponent string,
) (*Result, error) {
	if ca.Target == editor.TargetComponent {
		argComponent = strings.TrimSpace(argComponent)
		if argComponent == "" {
			return nil, fmt.Errorf("%s: component must not be empty", fullName)
		}
	}
	isRead := ca.Action == editor.AgentRead
	var resolved objectTarget
	committed := false
	if !isRead {
		var err error
		resolved, err = c.resolveObjectTarget(ctx, nonEmpty(argID), true)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", fullName, err)
		}
		if !c.onEditor {
			rollback, err := c.s.acquireObjectHolds(ctx, c.taskID, resolved.holdIDs())
			if err != nil {
				return nil, err
			}
			defer func() {
				if !committed {
					rollback()
				}
			}()
		}
	}
	var (
		ref       editor.ContextRef
		sceneFile string
		deleted   bool
	)
	err := c.Editor(ctx, func(ed *editor.Editor) error {
		if ed == nil || !ed.PluginEnabled(pluginName) {
			return fmt.Errorf("editormcp: plugin %q is not enabled", pluginName)
		}
		if ed.Doc == nil {
			return errors.New("no scene open")
		}
		id := argID
		if isRead {
			if id == "" {
				id = ed.SelectedID
			}
			if id == "" {
				return errors.New("no id was given and no object is selected")
			}
		} else {
			id = resolved.ids[0]
			sceneFile = sceneName(ed, projectRoot(ed))
			if ca.Action == editor.AgentEdit || ca.Action == editor.AgentCreate || ca.Action == editor.AgentDelete {
				if holdErr := sketchHoldEditError(ed, sceneFile); holdErr != nil {
					return holdErr
				}
			}
			if err := resolved.missing(ed, sceneFile); err != nil {
				return err
			}
			if ed.Playing() {
				return editor.ErrPlaying
			}
		}
		obj, layerName := ed.FindResolvedObject(id)
		if obj == nil {
			return fmt.Errorf("object %q not found", id)
		}
		if ca.Target == editor.TargetComponent {
			if obj.Components == nil {
				return fmt.Errorf("object %q has no component %q", id, argComponent)
			}
			if _, ok := obj.Components[argComponent]; !ok {
				return fmt.Errorf("object %q has no component %q", id, argComponent)
			}
		}
		ref = editor.ContextRef{
			ObjectID:  id,
			Layer:     layerName,
			Component: argComponent,
		}
		if ca.Applies != nil && !ca.Applies(ed, ref) {
			if ca.Target == editor.TargetComponent {
				return fmt.Errorf("context action %s does not apply to %s.%s", fullName, id, argComponent)
			}
			return fmt.Errorf("context action %s does not apply to %s", fullName, id)
		}
		if !isRead {
			if c.taskID != "" {
				c.s.captureTaskBeforeYAML(c.taskID, ed)
			}
			openedTurn := !ed.AgentTurnPending()
			if openedTurn {
				ed.BeginAgentTurn("Agent: " + title)
				defer ed.DiscardEmptyAgentTurn()
			}
			autoStep := !c.s.explicitStep
			if autoStep {
				ed.BeginAgentStep([]string{id}, title+" "+id)
				defer ed.EndAgentStep()
			}
		}
		if err := ca.Run(ed, ref); err != nil {
			return err
		}
		if ca.Action == editor.AgentDelete {
			afterObj, _ := ed.FindResolvedObject(id)
			deleted = afterObj == nil
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fullName, err)
	}
	committed = true
	if !isRead && c.taskID != "" {
		kind := "changed"
		if deleted {
			kind = "removed"
		}
		c.s.recordTaskObjectChange(c.taskID, sceneFile, ref.ObjectID, kind, title+" "+ref.ObjectID)
	}
	if ca.Target == editor.TargetComponent {
		return &Result{
			Text: fmt.Sprintf("Ran %s on %s (%s).", title, ref.ObjectID, ref.Component),
			Structured: map[string]any{
				"action":    fullName,
				"target":    "component",
				"id":        ref.ObjectID,
				"layer":     ref.Layer,
				"component": ref.Component,
				"ok":        true,
			},
		}, nil
	}
	return &Result{
		Text: fmt.Sprintf("Ran %s on %s.", title, ref.ObjectID),
		Structured: map[string]any{
			"action": fullName,
			"target": "object",
			"id":     ref.ObjectID,
			"layer":  ref.Layer,
			"ok":     true,
		},
	}, nil
}

func runPluginFileContextAction(
	ctx context.Context,
	c *Call,
	pluginName, fullName, title string,
	ca editor.ContextAction,
	argPath string,
) (*Result, error) {
	var ref editor.ContextRef
	err := c.Editor(ctx, func(ed *editor.Editor) error {
		if ed == nil || !ed.PluginEnabled(pluginName) {
			return fmt.Errorf("editormcp: plugin %q is not enabled", pluginName)
		}
		if ed.Project == nil || ed.ProjectPath == "" {
			return editor.ErrNoProject
		}
		if ca.Action != editor.AgentRead && ed.Playing() {
			return editor.ErrPlaying
		}
		filePath := strings.TrimSpace(argPath)
		if filePath == "" {
			filePath = ed.SelectedFile
		}
		if filePath == "" {
			return errors.New("no path was given and no file is selected")
		}
		if root := projectRoot(ed); root != "" {
			resolved, err := editor.ResolvePermissionFileTarget(root, filePath)
			if err != nil {
				return err
			}
			filePath = resolved
		}
		if filePath == "" {
			return errors.New("path must not be empty")
		}
		ref = editor.ContextRef{File: filePath}
		if ca.Applies != nil && !ca.Applies(ed, ref) {
			return fmt.Errorf("context action %s does not apply to %q", fullName, filePath)
		}
		return ca.Run(ed, ref)
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fullName, err)
	}
	return &Result{
		Text: fmt.Sprintf("Ran %s on %s.", title, ref.File),
		Structured: map[string]any{
			"action": fullName,
			"target": "file",
			"path":   ref.File,
			"ok":     true,
		},
	}, nil
}

func runPluginLayerContextAction(
	ctx context.Context,
	c *Call,
	pluginName, fullName, title string,
	ca editor.ContextAction,
	argLayer string,
) (*Result, error) {
	isRead := ca.Action == editor.AgentRead
	committed := false
	layerName := strings.TrimSpace(argLayer)
	if !isRead && !c.onEditor {
		if err := c.Editor(ctx, func(ed *editor.Editor) error {
			if ed == nil || !ed.PluginEnabled(pluginName) {
				return fmt.Errorf("editormcp: plugin %q is not enabled", pluginName)
			}
			if ed.Doc == nil {
				return errors.New("no scene open")
			}
			if layerName == "" {
				layerName = ed.ActiveLayer
			}
			if layerName == "" {
				return errors.New("no layer was given and no layer is active")
			}
			if !slices.ContainsFunc(ed.Layers(), func(l editor.LayerInfo) bool { return l.Name == layerName }) {
				return fmt.Errorf("layer %q not found", layerName)
			}
			return nil
		}); err != nil {
			return nil, fmt.Errorf("%s: %w", fullName, err)
		}
		rollback, err := c.s.acquireObjectHolds(ctx, c.taskID, []string{"layer:" + layerName})
		if err != nil {
			return nil, err
		}
		defer func() {
			if !committed {
				rollback()
			}
		}()
	}
	var ref editor.ContextRef
	err := c.Editor(ctx, func(ed *editor.Editor) error {
		if ed == nil || !ed.PluginEnabled(pluginName) {
			return fmt.Errorf("editormcp: plugin %q is not enabled", pluginName)
		}
		if ed.Doc == nil {
			return errors.New("no scene open")
		}
		if !isRead && ed.Playing() {
			return editor.ErrPlaying
		}
		if layerName == "" {
			layerName = ed.ActiveLayer
		}
		if layerName == "" {
			return errors.New("no layer was given and no layer is active")
		}
		if !slices.ContainsFunc(ed.Layers(), func(l editor.LayerInfo) bool { return l.Name == layerName }) {
			return fmt.Errorf("layer %q not found", layerName)
		}
		ref = editor.ContextRef{Layer: layerName}
		if ca.Applies != nil && !ca.Applies(ed, ref) {
			return fmt.Errorf("context action %s does not apply to layer %q", fullName, layerName)
		}
		if !isRead {
			sceneFile := sceneName(ed, projectRoot(ed))
			if ca.Action == editor.AgentEdit || ca.Action == editor.AgentCreate || ca.Action == editor.AgentDelete {
				if holdErr := sketchHoldEditError(ed, sceneFile); holdErr != nil {
					return holdErr
				}
			}
			if c.taskID != "" {
				c.s.captureTaskBeforeYAML(c.taskID, ed)
			}
			openedTurn := !ed.AgentTurnPending()
			if openedTurn {
				ed.BeginAgentTurn("Agent: " + title)
				defer ed.DiscardEmptyAgentTurn()
			}
			autoStep := !c.s.explicitStep
			if autoStep {
				ed.BeginAgentStep(nil, title+" "+layerName)
				defer ed.EndAgentStep()
			}
		}
		return ca.Run(ed, ref)
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fullName, err)
	}
	committed = true
	return &Result{
		Text: fmt.Sprintf("Ran %s on layer %s.", title, ref.Layer),
		Structured: map[string]any{
			"action": fullName,
			"target": "layer",
			"layer":  ref.Layer,
			"ok":     true,
		},
	}, nil
}

func (s *Server) enablePluginTools(pluginName string) {
	s.mu.Lock()
	_, already := s.pluginTools[pluginName]
	s.mu.Unlock()
	if already {
		s.disablePluginTools(pluginName)
	}
	addedTools := s.registerPluginTools(pluginName)
	if len(addedTools) == 0 {
		return
	}
	s.syncTools(true)
	if s.autoScope != nil && !s.autoScope.Disposed() {
		_ = s.registerPluginAutomation(pluginName, addedTools)
	}
}

func (s *Server) disablePluginTools(pluginName string) {
	s.disposePluginAutomation(pluginName)
	s.mu.Lock()
	names := s.pluginTools[pluginName]
	delete(s.pluginTools, pluginName)
	for _, name := range names {
		delete(s.tools, name)
	}
	s.mu.Unlock()
	if len(names) == 0 {
		return
	}
	s.syncTools(true)
}
