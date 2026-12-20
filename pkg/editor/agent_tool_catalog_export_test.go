package editor

// IsKnownBuiltInEditorTool reports whether name is in the built-in agent's per-task tool catalog, for tests in package editor_test that compare it with the tools editormcp registers.
func IsKnownBuiltInEditorTool(name string) bool {
	return knownBuiltInEditorTools[name]
}

// FilterToolSpecsForTask trims specs for task as the built-in agent does, without an editor's enabled-tool settings.
func FilterToolSpecsForTask(specs []AgentToolSpec, task AgentTaskKind) []AgentToolSpec {
	return filterToolSpecsForTask(nil, specs, task)
}
