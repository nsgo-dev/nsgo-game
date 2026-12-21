//go:build !js

package netplay

import (
	"context"
	"errors"
)

// WebRTCSupported reports whether the browser WebRTC RTCPeerConnection API is available (always false on native targets, which use DialP2P for direct UDP NAT traversal).
func WebRTCSupported() bool {
	return false
}

// DialWebRTC returns ErrWebRTCUnavailable on native builds unless cfg.RelayFallback is configured, in which case it opens the relay fallback transport directly so cross-target code can share one call site.
func DialWebRTC(ctx context.Context, cfg WebRTCConfig) (*WebRTCTransport, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if cfg.RelayFallback != nil {
		relay, err := cfg.RelayFallback(ctx)
		if err != nil {
			return nil, err
		}
		if relay == nil {
			return nil, errors.New("net: relay fallback returned nil Transport")
		}
		return newWebRTCTransportWithRelay(cfg, relay), nil
	}
	return nil, ErrWebRTCUnavailable
}
