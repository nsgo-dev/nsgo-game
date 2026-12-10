# Effects chain feature example

This sample composes `postfx` effects into one chain and draws it on the CPU with `Chain.Reference`, which is what a headless test compares with a golden picture. It needs no assets. The [postfx guide](../../../docs/public/en/postfx.md) describes the chain, its uniforms and drawing it over the game view.

```go
chain := postfx.MustCompile(postfx.VignetteEffect(), postfx.FlashEffect())
frame := image.NewRGBA(image.Rect(0, 0, 64, 36)) // the game's pixels
got, err := chain.Reference(frame, 64, 36, []core.Uniforms{
	{"Strength": 0.8, "Radius": 0.5, "Softness": 0.4},
	{"Amount": 0.2},
})
```
