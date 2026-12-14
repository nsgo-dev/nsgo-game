//go:build js && wasm

package assets

import (
	"encoding/json"
	"io/fs"
	"syscall/js"
)

func safeJS(fn func()) (ok bool) {
	ok = true
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	fn()
	return ok
}

func webOverlayToken() string {
	var token string
	safeJS(func() {
		loc := js.Global().Get("location")
		if !loc.Truthy() {
			return
		}
		searchVal := loc.Get("search")
		if searchVal.Type() != js.TypeString {
			return
		}
		search := searchVal.String()
		if search == "" {
			return
		}
		params := js.Global().Get("URLSearchParams").New(search)
		v := params.Call("get", "overlay")
		if v.Type() == js.TypeString {
			token = v.String()
		}
	})
	if !isValidOverlayToken(token) {
		return ""
	}
	return token
}

func webOverlayHash() string {
	var hash string
	safeJS(func() {
		loc := js.Global().Get("location")
		if !loc.Truthy() {
			return
		}
		h := loc.Get("hash")
		if h.Type() == js.TypeString {
			hash = h.String()
		}
	})
	return hash
}

func stringifyJSValue(v js.Value) ([]byte, bool) {
	if !v.Truthy() {
		return nil, false
	}
	if v.Type() == js.TypeString {
		return []byte(v.String()), true
	}
	var raw string
	ok := safeJS(func() {
		res := js.Global().Get("JSON").Call("stringify", v)
		if res.Type() == js.TypeString {
			raw = res.String()
		}
	})
	if !ok || raw == "" {
		return nil, false
	}
	return []byte(raw), true
}

func readWindowOverlayRegistry(global js.Value, winName, token string) []byte {
	var entry js.Value
	if safeJS(func() {
		win := global.Get(winName)
		if !win.Truthy() || win.Equal(global) {
			return
		}
		if winName == "opener" && win.Get("closed").Bool() {
			return
		}
		reg := win.Get("__nsgoPlaygroundOverlays")
		if !reg.Truthy() {
			return
		}
		hasOwn := global.Get("Object").Get("prototype").Get("hasOwnProperty").Call("call", reg, token)
		if !hasOwn.Bool() {
			return
		}
		entry = reg.Get(token)
	}) && entry.Truthy() {
		if raw, ok := stringifyJSValue(entry); ok {
			return raw
		}
	}
	return nil
}

func readStorageOverlay(global js.Value, storageName, key string) []byte {
	var stored string
	if safeJS(func() {
		storage := global.Get(storageName)
		if !storage.Truthy() {
			return
		}
		item := storage.Call("getItem", key)
		if item.Type() == js.TypeString {
			stored = item.String()
		}
	}) && stored != "" {
		return []byte(stored)
	}
	return nil
}

func webOverlay(app string) fs.FS {
	global := js.Global()
	return resolveWebOverlay(app, webOverlaySources{
		direct: func() []byte {
			var direct js.Value
			if safeJS(func() { direct = global.Get("__nsgoPlaygroundOverlay") }) && direct.Truthy() {
				if raw, ok := stringifyJSValue(direct); ok {
					return raw
				}
			}
			return nil
		},
		token: webOverlayToken(),
		parentEntry: func(token string) []byte {
			return readWindowOverlayRegistry(global, "parent", token)
		},
		openerEntry: func(token string) []byte {
			return readWindowOverlayRegistry(global, "opener", token)
		},
		sessionStorage: func(key string) []byte {
			return readStorageOverlay(global, "sessionStorage", key)
		},
		localStorage: func(key string) []byte {
			return readStorageOverlay(global, "localStorage", key)
		},
		hash: webOverlayHash(),
	})
}

func reportWebOverlay(app string, applied []string, loadErr error) {
	status := buildWebOverlayStatus(app, webOverlayToken(), applied, loadErr)
	raw, err := json.Marshal(status)
	if err != nil {
		return
	}
	safeJS(func() {
		global := js.Global()
		obj := global.Get("JSON").Call("parse", string(raw))
		global.Set("__nsgoPlaygroundStatus", obj)

		parent := global.Get("parent")
		if !parent.Truthy() || parent.Equal(global) {
			return
		}
		loc := global.Get("location")
		if !loc.Truthy() {
			return
		}
		origin := loc.Get("origin").String()
		if origin == "" || origin == "null" {
			return
		}
		parent.Call("postMessage", obj, origin)
	})
}
