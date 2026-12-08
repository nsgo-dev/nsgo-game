//go:build js || wasm

package launcher

func defaultHooks() Hooks {
	return Hooks{}
}
