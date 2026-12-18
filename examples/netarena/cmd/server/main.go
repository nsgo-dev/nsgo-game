//go:build !js

// Command server runs the netarena dedicated server over WebSocket and/or UDP.
// Each transport is driven by a gameserver.Host that admits peers into rooms and
// starts one fixed-step arena match per active room at run time.
//
//	go run ./cmd/server -ws :8443 -udp :8444 -metrics :8081
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nsgo-dev/nsgo-game/examples/netarena/arena"
	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func main() {
	wsAddr := flag.String("ws", ":8443", "WebSocket listen address (empty disables WebSocket)")
	udpAddr := flag.String("udp", ":8444", "UDP listen address (empty disables UDP)")
	metricsAddr := flag.String("metrics", "", "HTTP listen address for /healthz, /readyz, and /metrics (empty disables HTTP health endpoint)")
	tokenPrefix := flag.String("token-prefix", "", "optional required handshake token prefix for Auth.Verify (empty allows any client)")
	roomSize := flag.Int("room-size", 4, "maximum players per room")
	rate := flag.Int("rate", arena.DefaultTickRate, "fixed match tick rate in Hz")
	idle := flag.Duration("idle", 2*time.Minute, "stop an empty room's match after this duration")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	logger := log.New(os.Stderr, "netarena-server: ", 0)
	if err := runWithOptions(ctx, *wsAddr, *udpAddr, *metricsAddr, *tokenPrefix, arena.ServerConfig{
		RoomCapacity: *roomSize,
		TickRate:     *rate,
		IdleTimeout:  *idle,
	}, logger); err != nil {
		logger.Fatalf("exit: %v", err)
	}
}

func run(ctx context.Context, wsAddr, udpAddr string, cfg arena.ServerConfig, logger *log.Logger) error {
	return runWithOptions(ctx, wsAddr, udpAddr, "", "", cfg, logger)
}

func runWithOptions(ctx context.Context, wsAddr, udpAddr, metricsAddr, tokenPrefix string, cfg arena.ServerConfig, logger *log.Logger) error {
	if wsAddr == "" && udpAddr == "" {
		return errors.New("at least one of -ws or -udp must be set")
	}

	auth := netplay.Auth{}
	if tokenPrefix != "" {
		auth.Verify = func(_ netplay.PeerID, token []byte) error {
			if !strings.HasPrefix(string(token), tokenPrefix) {
				return errors.New("invalid token prefix")
			}
			return nil
		}
	}

	var servers []*arena.Server
	var closers []func() error

	var health *gameserver.Health
	if metricsAddr != "" {
		health = gameserver.NewHealth(
			func() bool { return true },
			func() gameserver.Metrics {
				var total gameserver.Metrics
				for _, srv := range servers {
					m := srv.Metrics()
					total.Peers += m.Peers
					total.Rooms += m.Rooms
					total.BytesIn += m.BytesIn
					total.BytesOut += m.BytesOut
				}
				return total
			},
		)
	}

	if wsAddr != "" {
		ws, err := netplay.ListenWebSocket(wsAddr, 1, auth)
		if err != nil {
			return fmt.Errorf("listen websocket %s: %w", wsAddr, err)
		}
		logger.Printf("listening on ws://%s", ws.Addr())
		wsCfg := cfg
		wsCfg.Health = health
		wsCfg.TransportName = "ws"
		servers = append(servers, arena.NewServer(ws, wsCfg))
		closers = append(closers, ws.Close)
	}
	if udpAddr != "" {
		udp, err := netplay.ListenUDPServer(udpAddr, 1, auth)
		if err != nil {
			for _, closeFn := range closers {
				_ = closeFn()
			}
			return fmt.Errorf("listen udp %s: %w", udpAddr, err)
		}
		logger.Printf("listening on udp://%s (pubkey=%s)", udp.Addr(), hex.EncodeToString(udp.PublicKey().Bytes()))
		udpCfg := cfg
		udpCfg.Health = health
		udpCfg.TransportName = "udp"
		servers = append(servers, arena.NewServer(udp, udpCfg))
		closers = append(closers, udp.Close)
	}

	var httpSrv *http.Server
	if metricsAddr != "" {
		ln, err := net.Listen("tcp", metricsAddr)
		if err != nil {
			for _, closeFn := range closers {
				_ = closeFn()
			}
			return fmt.Errorf("listen metrics %s: %w", metricsAddr, err)
		}
		httpSrv = &http.Server{Handler: health, ReadHeaderTimeout: 5 * time.Second}
		logger.Printf("listening on http://%s/metrics", ln.Addr())
		go func() {
			if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Printf("metrics server error: %v", err)
			}
		}()
		closers = append(closers, func() error {
			shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			return httpSrv.Shutdown(shutCtx)
		})
	}

	defer func() {
		for _, closeFn := range closers {
			_ = closeFn()
		}
	}()

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	errCh := make(chan error, len(servers))
	var wg sync.WaitGroup
	for _, srv := range servers {
		wg.Add(1)
		go func(s *arena.Server) {
			defer wg.Done()
			if err := s.Run(runCtx); err != nil {
				errCh <- err
				cancel()
			}
		}(srv)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			return err
		}
	}
	return nil
}
