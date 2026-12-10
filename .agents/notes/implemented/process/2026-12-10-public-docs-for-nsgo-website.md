# Agent Note: Guides live in docs/public and nsgo-website publishes them

Status: implemented

## Problem

The repository carried its own website (`apps/website`) beside the guides, while nsgo-website already publishes NSGo's other projects from each repository's `docs/public/<lang>/`. The guides were one flat list of 194 pages per language with no reading order, so a newcomer had no path through them. A first rewrite into 21 short pages gave them a path but dropped most of what was documented, broke links from READMEs, templates and examples, and invented a `game.yaml` syntax the engine does not read.

## Decision

- `docs/public/{en,zh}/` holds every guide under its old file name, so nsgo-website's page addresses and links from code stay valid. Front matter carries `title`, `description`, `group` and `order`, and the body has no `#` heading, as nsgo-website draws the title itself.
- The order runs from setup to reference. `index.md` is the numbered path; a chapter page (`game-loop.md`, `input-and-audio.md`, `3d-scenes.md`, ...) opens each subject with the shortest working code and ends with a table of every guide in it. `package-catalog.md` holds the package table `index.md` used to start with, and `TestPackageCatalogsComplete` reads it there.
- `docs/public/schemas/` holds the JSON Schemas and OpenAPI files served at `https://nsgo.games/schemas/`. It has its own `go.mod` to stay out of the module zip, and `internal/ciscope` classifies it as code, since the full suite checks it against the Go packages.
- `apps/website` and its workflow are gone. The desktop apps' icon moved to `apps/editor/assets/icon.png`.
- The command reference's front matter is written by hand and `TestReference` generates the rest of the page. The launcher skips front matter when it shows a page's excerpt.

## Alternatives considered

- **Keep only the 21 short pages**: easy to read, but each package's behavior, limits and formats would be documented nowhere, and the tests that type-check guide samples and compare them with commands, tools and shortcuts would have had nothing to check.
- **Keep the 194 pages as they were, only moved**: loses nothing, but leaves a newcomer without an order.
- **Delete the schemas with the website**: YAML files that games and templates already hold name their `https://nsgo.games/schemas/` address, so editors would stop completing and checking them.

## Consequences

- **Benefits**: the guides cover what they covered before, in an order a newcomer can follow, and one site publishes them.
- **Costs and known limits**: nsgo-website serves the guides and schemas under `nsgo.dev/game/` (nsgo-dev/nsgo-website#41), reading the latest release, so they appear there with the first release that holds `docs/public/`. Doc comments and written files name `nsgo.games/docs/` and `nsgo.games/schemas/`: that domain keeps the old site's last deployment, whose schemas no longer update, until it is pointed at nsgo-website. The browser playground, package browser and API pages of the old site have no source here any more. Long reference pages, such as `editor.md` and `render3d.md`, are still single pages.

## Verification

- `internal/repocheck` checks the catalog, formats, schemas, guide samples, bilingual parity and the light lane's list; `internal/ciscope` tests that a schema change runs the full suite.
- `pkg/launcher/live_docs_internal_test.go` covers excerpts with and without front matter; `TestReference` covers the generated page.
