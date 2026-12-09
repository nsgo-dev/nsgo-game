### Added

- `resource`: `KindSchema(kind, opts)` returns the JSON Schema of one built-in resource kind as a standalone root schema with its own definitions, so a tool that knows a file is a `material` validates it with errors about that kind's fields instead of a `oneOf` mismatch against every kind; `Schema` builds its arms from it, and `resource.v1.json` is unchanged (#3791).
