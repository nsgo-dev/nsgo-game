//go:build !js

package client

import (
	"net/http"

	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime"
	"github.com/nsgo-dev/nsgo-game/pkg/online/wsclient"
)

func dialOptions(token string) wsclient.Options {
	opts := wsclient.Options{
		Protocols: []string{realtime.Subprotocol},
	}
	if token != "" {
		opts.Header = http.Header{
			"Authorization": []string{"Bearer " + token},
		}
	}
	return opts
}
