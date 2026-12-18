package portmap_test

import (
	"context"
	"fmt"
	"net/netip"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/portmap"
)

// provider stands in for a UPnP, NAT-PMP or PCP implementation; a real one sends the request to the gateway.
type provider struct{}

func (provider) Open(context.Context, portmap.Request) (portmap.Mapping, error) {
	return gatewayMapping{}, nil
}

type gatewayMapping struct{}

func (gatewayMapping) External() netip.AddrPort   { return netip.MustParseAddrPort("203.0.113.7:7777") }
func (gatewayMapping) Protocol() portmap.Protocol { return portmap.UDP }
func (gatewayMapping) InternalPort() uint16       { return 7777 }
func (gatewayMapping) Renew(context.Context) error {
	return nil
}
func (gatewayMapping) Close() error { return nil }

// SetProvider installs the protocol implementation Open uses; Open validates the request and asks that provider for the mapping.
func ExampleOpen() {
	portmap.SetProvider(provider{})
	defer portmap.SetProvider(nil)

	m, err := portmap.Open(context.Background(), portmap.Request{
		Protocol:     portmap.UDP,
		InternalPort: 7777,
		Lifetime:     time.Hour,
		Description:  "game server",
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer m.Close()
	fmt.Println(m.External(), m.InternalPort())
	// Output: 203.0.113.7:7777 7777
}
