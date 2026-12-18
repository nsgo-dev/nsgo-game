//go:build !js

package loadtest

import (
	"context"
	"crypto/ecdh"
	"fmt"
	"net/url"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func defaultDial(ctx context.Context, target, cfgUDPPubKey string, udpKey *ecdh.PublicKey, opts netplay.DialOptions) (netplay.Transport, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	u, err := url.Parse(target)
	if err != nil {
		return nil, fmt.Errorf("loadtest: parse target %q: %w", target, err)
	}
	switch u.Scheme {
	case "ws", "wss":
		tx, err := netplay.DialWebSocketWith(target, opts)
		if err != nil {
			return nil, err
		}
		if ctx.Err() != nil {
			_ = tx.Close()
			return nil, ctx.Err()
		}
		return tx, nil
	case "udp":
		key := udpKey
		if key == nil {
			hexKey := u.Query().Get("pubkey")
			if hexKey == "" {
				hexKey = cfgUDPPubKey
			}
			if hexKey == "" {
				return nil, fmt.Errorf("loadtest: udp target %q requires udpPublicKey, ?pubkey=<hex>, or Options.UDPPublicKey", target)
			}
			key, err = ParseUDPPublicKey(hexKey)
			if err != nil {
				return nil, fmt.Errorf("loadtest: %w", err)
			}
		}
		tx, err := netplay.DialUDPWith(u.Host, key, opts)
		if err != nil {
			return nil, err
		}
		if ctx.Err() != nil {
			_ = tx.Close()
			return nil, ctx.Err()
		}
		return tx, nil
	default:
		return nil, fmt.Errorf("loadtest: unsupported target scheme %q", u.Scheme)
	}
}
