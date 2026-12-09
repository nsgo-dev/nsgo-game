# Agent Note: Locale-aware formatting and placeholder syntax contract

Status: implemented

## Problem

`pkg/l10n` interpolated parameters with Go defaults (`strconv.Itoa` and `fmt.Sprint`), leaving large numbers ungrouped (`1234567`), floats with English decimal points (`0.35`), and no standard way to format percentages, compact numbers (`12K`, `1.2万`), lists, durations, or native/localized language names for locale pickers. Earlier helper stubs in `pkg/l10n/format.go` hand-coded only a few European decimal/group rules and six self-names, lacked placeholder integration, had no native/Latin digit control, and did not catch mismatched or unknown placeholder styles in string tables.

## Decision

### Placeholder syntax contract (`pkg/l10n/placeholder.go`, `pkg/l10n/catalog.go`, `pkg/l10n/yaml.go`)

- **Backward-compatible plain placeholders**: `{name}` (no comma) preserves Go default formatting (`formatArgValue`) verbatim, so every existing string table and test produces byte-for-byte identical output. Escaped braces `{{` and `}}` remain literal braces.
- **Styled placeholders**: `{name, style}` and `{name, style, option}` format `Param(name, val)` according to the requested locale (falling back to the matched catalog locale when the requested locale is empty). Allowed styles are exactly:
  - `number` — CLDR decimal grouping/decimals; option accepts `0`–`15` decimal digits, `latin`, or `<n> latin`.
  - `integer` — CLDR integer grouping (0 decimals, rounding floats); option accepts `latin`.
  - `percent` — CLDR percentage formatting (`0.35` -> `35%`, `35 %`, `٣٥٪`); option accepts `0`–`15` decimal digits, `latin`, or `<n> latin`.
  - `compact` — CLDR short compact notation (`12K`, `1.2万`, `1,2 Mio.`); option accepts `0`–`15` decimal digits, `latin`, or `<n> latin`.
  - `list` — CLDR list joining for `[]string` / `[]any`; option accepts `and` (default) or `or`.
  - `duration` — CLDR narrow/short duration units for `time.Duration` (or numeric seconds); option accepts `latin`.
- **Native vs Latin digits**: styled numeric and duration formatters follow the locale's CLDR default numbering system (for example Arabic-Indic digits in `ar`). Authors opt into ASCII `0`–`9` digits via `l10n.LatinDigits()`, the `latin` placeholder option (`{gold, number, latin}`), or `Catalog.SetLatinDigits(true)`.
- **Strict validation and cross-locale auditing**:
  - `ValidateStringTable` (used by `ParseYAML`, `EncodeYAML`, `LoadYAML`, and `ApplyStringTable`) refuses unknown styles and invalid options with `*loaderr.Error` field paths (`strings.<key>` / `plurals.<key>.<cat>`).
  - `CheckPlaceholderStyles` and `pkg/tooling/assetcheck` (`game check`) refuse keys whose placeholder **style** (plain vs one of the six styles) differs between locales or across forms of the same plural key, while intentionally allowing per-locale style **options** (such as `{gold, number, latin}` in `ar` alongside `{gold, number}` in `en`, or locale-specific decimal precision).
  - `StripPlaceholders`, `PseudoLocale`, and `ValidatePlaceholders` handle styled placeholders consistently (canonicalizing whitespace inside `{name, style[, option]}` in `ValidatePlaceholders`).

### Data sourcing split (`golang.org/x/text` + `tools/cldrformat`)

- **Numbers, integers, and percents** (`pkg/l10n/format.go`): backed directly by `golang.org/x/text/message` and `golang.org/x/text/number` (using `-u-nu-latn` when `LatinDigits()` is active).
- **Compact numbers, lists, durations, and language display names** (`tools/cldrformat`, `pkg/l10n/format_cldr_gen.go`): `golang.org/x/text` v0.44.0 does not implement compact decimals, list patterns, or duration units, and importing `golang.org/x/text/language/display` unconditionally links ~2.46 MiB raw (~865 KiB gzipped) of cross-language tables via its package `init()` even when only `display.Self` is referenced. Rather than hand-writing tables or regressing WebAssembly/Android AAB binary budgets, `tools/cldrformat` mirrors [CLDR 48.2 integer cardinal plural rules](../../implemented/bug-fix/2026-11-28-l10n-cldr-plural-rules.md) by parsing SHA-256-pinned Unicode CLDR 48.2 `common/main/*.xml` files for 20 major game locales plus `root` (verified with `go run ./cldrformat -check`) into zero-init fixed-size arrays (`cldrCompactRules`, `cldrListAndRules`, `cldrListOrRules`, `cldrDurationLocaleRules`, `cldrSelfLanguageNames`, `cldrLanguageNames`). Any locale or magnitude lacking a CLDR compact rule (such as thousands in `de`, or unlisted locales) falls back to plain locale grouping via `FormatNumber`.
- **`SettingsMenu` integration** (`pkg/gameui/gamewidget/settings_menu.go`): `defaultLocales` fills empty `SettingsLocale.Label` entries with `l10n.LanguageName(tag)` so language pickers display each language in its own name without requiring callers to supply labels by hand. Because `LanguageName` only references `cldrSelfLanguageNames` (21 strings) and not `cldrLanguageNames`, Go's linker strips the cross-language matrix from binaries that never call `LanguageNameIn`.

## Alternatives considered

1. **Import `golang.org/x/text/language/display` for `LanguageName` and `LanguageNameIn`.**
   - Strongest argument: zero generated language-name tables and coverage for ~260 CLDR locales out of the box.
   - Rejected after measuring Cave Run's WebAssembly and Android AAB release builds: `display`'s generated `tables.go` initializes `langHeaders`, `scriptHeaders`, and `regionHeaders` from package-level slice variables inside `display.init()`, preventing Go's linker from dead-code-eliminating them even when only `display.Self` is called. That added +2.46 MiB raw / +865 KiB gzipped to Cave Run's `.wasm` and ~800 KiB compressed to its Android AAB, blowing past both size budgets. Extracting the language names from the same SHA-256-pinned CLDR 48.2 XML files in `tools/cldrformat` costs ~4 KB raw (~1.5 KB gzipped) and keeps both budgets green.
2. **Fall back to plain grouping for every locale in `FormatCompact` until `golang.org/x/text/number` implements compact formatting.**
   - Strongest argument: zero generated CLDR files in `pkg/l10n`.
   - Rejected because `golang.org/x/text` has had compact formatting as an unimplemented TODO for years, leaving `{rate, compact}` unable to produce `12K` or `1.2万` for any locale. Generating compact, list, duration, and language-name tables from the same pinned CLDR 48.2 release as `tools/cldrplurals` avoids hand-written tables while still falling back to plain grouping whenever a locale or magnitude has no compact rule.
3. **Treat placeholder option differences (`{gold, number}` vs `{gold, number, latin}`) as errors in `game check`.**
   - Strongest argument: forces identical placeholder tokens across every locale.
   - Rejected because games using bitmap fonts without Arabic-Indic or Devanagari digits legitimately add `, latin` only in locales whose default numbering system is non-Latin; enforcing matching styles catches real translator errors (`number` vs `percent` or plain) without blocking per-locale digit overrides.
4. **Keep positional `decimals int` on `FormatNumber` and `FormatPercent`.**
   - Strongest argument: preserves the earlier unreleased stub signature.
   - Rejected because callers need both optional decimal precision (defaulting to natural CLDR decimals when omitted) and the `LatinDigits()` toggle; variadic `NumberOption` matches the documented `FormatNumber("de", 0.35, l10n.Decimals(2))` design cleanly and `pkg/l10n` is experimental.

## Consequences

- **Benefits**: Full CLDR number/percent/native-digit formatting across all `x/text` locales, authentic CLDR 48.2 compact/list/duration formatting and self/localized language names with safe fallbacks, strict YAML schema validation, `game check` diagnostics for cross-locale placeholder style drift, and Cave Run WebAssembly/Android AAB release builds stay within size budgets. Existing `{name}` tables remain 100% unchanged.
- **Costs**: `pkg/l10n` now depends on `golang.org/x/text` (`language`, `message`, `number`), which was already a direct root dependency, and adds a compact zero-init generated CLDR 48.2 table (`format_cldr_gen.go`) maintained by `tools/cldrformat`. Language display names cover the 20 pinned CLDR 48.2 game locales (`ar`, `de`, `en`, `es`, `fr`, `hi`, `id`, `it`, `ja`, `ko`, `nl`, `pl`, `pt`, `ru`, `th`, `tr`, `uk`, `vi`, `zh`/`zh-Hans`, `zh-Hant`) and fall back to the normalized BCP-47 tag for unlisted locales.
