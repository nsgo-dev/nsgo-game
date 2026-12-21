### Fixed

- `placeholder`: the prompt glyph set keys gamepad entries by the tokens bindings resolve to (`left_shoulder`, `dpad_up`, ...), adds Xbox, PlayStation and Nintendo shoulder and trigger prompts, and names its icons as `input.DefaultPromptTable` does, so `PromptForBindings` finds a prompt for every gamepad button and every default prompt icon has an atlas frame (#4138).
