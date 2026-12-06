# Starburst postfx.Over screenshots

| File | Kind | Author | License |
| --- | --- | --- | --- |
| `before.png` | Starburst `sprite.Batch` arena canvas during a Nova pulse before `postfx.Over` post-processing | NSGo Game contributors | [Apache-2.0](../../../LICENSE) |
| `after.png` | The same Starburst arena frame passed through its `postfx.Over` chain (`ShakeEffect` + `FlashEffect`) on Nova | NSGo Game contributors | [Apache-2.0](../../../LICENSE) |

`TestArenaPostFXOverScreenshots` in `examples/starburst` regenerates both PNGs deterministically: `(cd examples/starburst && UPDATE_POSTFX_SCREENSHOTS=1 go tool nsgo test . -- -run TestArenaPostFXOverScreenshots)`.
