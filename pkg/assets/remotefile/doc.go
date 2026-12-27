// Package remotefile is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package remotefile downloads loose content-hashed files described by remote.yaml, verifies them and keeps them in a quota-bounded LRU cache, without pkg/assets: a program that shows the files its own way does not link the asset manager and the scene, tilemap and particle code it loads. Games that load through an assets.Manager use pkg/assets/remote, which attaches this package's Loader to it and adds DLC packs.
//
// Like pkg/assets/remote, it does not import net/http or crypto/tls on js/wasm: downloads go through the browser's fetch API.
package remotefile
