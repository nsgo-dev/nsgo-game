# Lens shift scene camera propagation

Scene camera documents now preserve optional lens shift values through validation, merge, clone, and runtime camera construction. This keeps the projection fields added by #3279 usable from scene files and cutscene cameras; omitted values retain zero-shift behavior.
