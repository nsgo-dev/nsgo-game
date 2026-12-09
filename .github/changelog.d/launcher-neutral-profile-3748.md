### Fixed

- `launcher`: a new launcher no longer starts with a built-in personal name and email as the profile. The profile starts empty and is filled from the detected Git identity, a `launcher.yaml` that still holds the old built-in values is treated as empty, and saving an empty name clears it instead of restoring the old default (#3748).
