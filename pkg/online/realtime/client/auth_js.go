//go:build js && wasm

package client

import (
	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime"
	"github.com/nsgo-dev/nsgo-game/pkg/online/wsclient"
)

func dialOptions(token string) wsclient.Options {
	protos := []string{realtime.Subprotocol}
	if token != "" {
		protos = append(protos, realtime.EncodeAuthSubprotocol(token))
	}
	return wsclient.Options{
		Protocols: protos,
	}
}
