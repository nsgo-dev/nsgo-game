# Agent Note: Launcher starts with no profile instead of a built-in person

Status: implemented
Archived: 2026-12-27

## Problem

`DefaultConfig()` in `pkg/launcher/config.go` set `ProfileName` and `ProfileEmail` to one real person's name and email, `SaveProfile()` fell back to that name when the draft was empty, and identity detection only replaced the profile when it still equalled those exact literals. A user with no detectable Git identity therefore started with someone else's name, email and avatar letter, and every `launcher.yaml` written by those versions persisted the values (nsgo-dev/game#3748).

## Decision

- `DefaultConfig()` leaves `ProfileName` and `ProfileEmail` empty. An empty value means "not set".
- `New` fills an empty name or email from `Hooks.DetectIdentity`; a value the developer set is never overwritten.
- `forgetLegacyDefaultProfile` clears a name or email that still equals the old built-in value before detection runs, so configs written by earlier versions behave like fresh ones. `legacyDefaultProfileName` / `legacyDefaultProfileEmail` exist only for this migration and must not be used as defaults again.
- `SaveProfile()` stores the trimmed draft as is; an empty draft clears the name.
- The UI renders the profile through `profileDisplayName` (a localized "未设置名称" / "No name set" label for an empty name) and `profileInitial` (no avatar letter for an empty name), replacing five copies of an `initial := "H"` fallback.
- Seeded sample projects list "NSGo Game contributors" as the developer, and the `launcher.yaml` fixture and the File Formats examples use a neutral sample name and an `example.com` address.

## Alternatives considered

- **Replace the literals with a neutral placeholder name** such as "Developer" stored in the config: simplest diff, but a placeholder persisted into `launcher.yaml` is indistinguishable from a name the developer chose, which recreates the magic-literal comparison in identity detection. Empty plus a display-time label keeps "not set" explicit.
- **No migration for existing configs**: avoids keeping the old values in the source, but every existing install would keep showing another person's profile until the developer edits it by hand.

## Consequences

- New and migrated installs show the developer's own Git identity, or a neutral label until one is set.
- The old name and email remain in `config.go` as migration constants; they can be removed once configs from launchers before this change no longer need migrating.
- A developer whose real Git name happens to equal the old built-in name gets it cleared once and refilled from detection, which yields the same value.
- `profile_test.go` covers the empty default, detection, the legacy migration with and without an identity, preserving an edited profile, and saving an empty name.
