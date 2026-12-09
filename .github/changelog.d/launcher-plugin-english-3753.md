### Added

- `launcher`: plugin contributions take optional English text (`NameEN`, `DescriptionEN`, `TitleEN`, `SubtitleEN`, `LabelEN`), and `launcher-plugin.yaml` accepts the matching optional `nameEN`, `descriptionEN`, `titleEN`, `subtitleEN` and `labelEN` keys under `manifestVersion: 1`, shown when the launcher is in English and falling back to the default text when empty (#3753).

### Fixed

- `launcher`: with English selected, the built-in and catalog plugins show English names, descriptions, sidebar views, command palette entries, project actions and settings, and the command palette's own entries are no longer Chinese (#3753).
