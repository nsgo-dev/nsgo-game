# Fix fixture paths under trimpath

Tests and generators used `runtime.Caller` as a source of repository paths. Go's `-trimpath` intentionally replaces those paths with module-relative names, causing missing fixtures or silently skipped pixelfx parity tests. Package tests already run from their package directory, while generators are documented to run from the repository root, so stable working-directory paths are the correct contract. Pixelfx tests additionally walk upward from the working directory to support effect subpackages.

Rejected deriving the module root from `runtime.Caller`: it has the same trimpath failure mode and would require environment-specific heuristics.
