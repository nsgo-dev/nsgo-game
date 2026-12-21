# Agent Note: Enumerate a Yarn script's lines and options with Script.Lines

Status: implemented

## Problem

A parsed `dialogue.Script` exposed node names, headers, variable references and jumps, but its lines and choice options lived only in the unexported `lineStmt` and `choiceOption` AST types. The only way to see a line's speaker, text and `#line:` id was to play the script with a `Runner`, which visits one branch per playthrough, evaluates conditions, and resolves `{expr}` substitutions. Localization extraction, voice-over recording scripts and dialogue linters need every authored line without playing (#4148).

## Decision

`pkg/dialogue` exposes `ScriptLine{Node, Speaker, Text, LineID string; Tags []string; Option bool; Line int}` and `(*Script).Lines() []ScriptLine`. It walks the AST in the same order as `VarRefs` and `Jumps`: node declaration order, then statement order, recursing into every `<<if>>`/`<<elseif>>`/`<<else>>` branch and choice body without evaluating any condition. A choice option is listed before the statements of its own body, which is source order.

`ScriptLine.Text` is exactly the string a `Runner` passes to `Options.StringResolver` as the fallback: the speaker prefix, `#line:` id and `#tags` are already peeled off and `\#` and `\:` escapes resolved by the parser, while `{expr}` placeholders and their `\{`, `\}` and `\\` escapes stay as written because the runner resolves them only after the resolver. A tool's string table built from `Lines` therefore holds the same keys and fallbacks the runner asks for. Options carry `Speaker == ""` because the parser never splits a speaker off choice text. Each call returns a fresh slice with cloned `Tags`, so callers cannot mutate the shared, immutable `Script`.

This extends the read-only inspection surface started by [dialogue jump validation](2026-12-14-dialogue-jump-validation-3936.md).

## Alternatives considered

- Export the AST statement types: gives tools full structure, but freezes the parser's internal representation (conditions, command arguments, frames) as public API of a package other code depends on; a flat list of authored lines answers every use case in the issue.
- Walk every branch with a `Runner`: needs every choice and condition combination explored, cannot reach lines behind conditions whose variables a tool cannot set, and returns substituted text instead of the authored text a string table keys on.

## Consequences

- Localization, voice-over and lint tools can list every line, its id and speaker from a `.yarn` file alone, including lines in rarely reached branches.
- Adding a new statement type that carries displayed text requires extending `collectStmtLines` alongside `collectStmtVarRefs` and `walkStmtJumps`.
- Testing: `pkg/dialogue/lines_test.go` checks the exact list for a script with narration, speakers, tags, escapes, conditionals and nested choices, slice immutability and nil scripts, and plays every branch and choice with a `StringResolver` to confirm each fallback the runner resolves is a listed line with the same id, speaker and text and that every listed line is reachable; `ExampleScript_Lines` shows the API.
