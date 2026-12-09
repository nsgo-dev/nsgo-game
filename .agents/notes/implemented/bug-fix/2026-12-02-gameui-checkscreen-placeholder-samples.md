# Agent Note: CheckScreen template placeholder expansion and sample widths

Status: implemented

## Problem

`gameui.CheckScreen` measured localized text templates verbatim, including raw `{placeholder}` names (`pkg/gameui/gamewidget/screen_check.go`). This broke overflow checks in both directions (#2937): a short placeholder such as `"{name} · {score}"` hid overflow once a 20-character player name was substituted at runtime, while a long placeholder identifier such as `"{extremely_long_placeholder_identifier_for_score}"` or styled token such as `"{gold, number, 2 latin}"` triggered a false `text_overflow`. `widestPluralForm` also picked the widest raw plural template before substitution, which could select the wrong branch when a shorter raw branch carried a wide placeholder.

## Decision

`CheckScreen` expands localization templates once per `(locale, key)` through `templateExpander` (`pkg/gameui/gamewidget/screen_check_template.go`) before both `BuildScreen` layout and `MeasureScreenText` overflow checks, and `widestPluralForm` expands every non-empty CLDR plural form before choosing the widest one.

- **Sample lookup contract:** `ScreenCheckOptions.Samples` supplies sample text with explicit precedence for placeholder `name` inside localization key `key`:
  1. `Samples[key + "." + name]` (per-key placeholder override, preserving localized surrounding text in every locale);
  2. `Samples[name]` (global placeholder sample);
  3. `ScreenCheckOptions.PlaceholderSample`, falling back to `DefaultPlaceholderSample` (`"WWWWWW"`) when empty.
  An explicit `""` entry in `Samples` is honored rather than falling back.
- **`pkg/l10n` template fidelity:** The expander mirrors `pkg/l10n`'s template syntax: plain `{name}`, styled `{name, style[, option]}` (`number`, `integer`, `percent`, `compact`, `list`, `duration`), inline ICU `{n, plural, [offset:N] ...}` (resolving `#` against the enclosing plural variable `n` and choosing the widest expanded branch), inline ICU `{g, select, ...}` (preserving enclosing plural `#` scope and choosing the widest expanded branch), same-locale `{@other.key}` references with cycle/depth/expansion guards, and top-level `{{`/`}}` literal brace escapes. Unmatched, empty (`{}`), or non-template braces are preserved verbatim without recording placeholders or failing layout checks.
- **Diagnostics:** When an overflowing node's expanded text involved one or more placeholders, the `IssueTextOverflow` message appends the deduplicated placeholder list with values (and `(default)` when filled from the fallback sample), keeping non-template overflow messages byte-identical.

Related note: [gameui screen files YAML](../../implemented/feature/2026-11-25-gameui-screen-files-yaml.md) (partially extended; its `CheckScreen` behavior remains intact and now expands templates before measuring).

## Alternatives considered

- **Allowing bare `Samples[key]` to replace an entire message string:** Rejected because message keys and placeholder names share the same flat map namespace (for example a message key `"score"` vs a `{score}` placeholder on another node), and replacing a whole key string discards per-locale surrounding text (`en` vs `de`/`zh`) and bypasses `widestPluralForm`. Per-key `"<key>.<placeholder>"` overrides disambiguate keys cleanly without losing localization coverage.
- **Keeping a 20-character default fallback sample:** Rejected because multi-placeholder HUD strings such as `"HP: {hp}/{max_hp}"` would falsely overflow typical boxes when callers run `game check` without explicit `Samples`. A 6-character wide-glyph default (`"WWWWWW"`) prevents long identifier names from causing false overflows while still flagging undersized boxes, and callers can widen it globally via `PlaceholderSample` or per placeholder via `Samples`.
- **Reusing `l10n.Catalog.Format` directly inside `CheckScreen`:** Rejected because `Catalog.Format` evaluates only one plural/select branch for a concrete argument value, fails to substitute unsampled placeholders with a uniform fallback width, and does not report which placeholders contributed to the winning expanded string.

## Consequences

- **Benefits:** `CheckScreen` and `game check` catch runtime template overflows when worst-case `Samples` are supplied, eliminate false `text_overflow` reports from long placeholder names or styled `l10n` tokens, pick the genuinely widest expanded CLDR/ICU plural and select branch, and tell authors which placeholders and sample values caused an overflow. `ScreenCheckOptions` stays 100% backward-compatible with zero API breaks.
- **Costs:** `pkg/gameui` maintains a lightweight template scanner matching `pkg/l10n`'s grammar; if `pkg/l10n` adds a new placeholder style or inline block construct in the future, `screen_check_template.go` should be updated alongside it. `game check` runs with `DefaultPlaceholderSample` until project-level sample configuration is added if ever needed.
