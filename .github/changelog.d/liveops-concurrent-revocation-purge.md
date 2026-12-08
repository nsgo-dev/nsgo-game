### Fixed

- `liveops`: revoking analytics consent from several goroutines at once purges the provider exactly once instead of again for each revocation that raced with it (#3177).
