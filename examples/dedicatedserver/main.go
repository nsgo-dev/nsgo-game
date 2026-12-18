//go:build !js

// Command dedicatedserver runs one fixed-step match in a plain Go process. Build it with `go build ./examples/dedicatedserver`; it needs no NSGo app, window or cgo.
//
//	dedicatedserver init -config server.yaml   # write the default configuration
//	dedicatedserver serve -config server.yaml  # listen, run the match, and serve health
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "init":
		err = runInit(os.Args[2:])
	case "serve":
		err = runServeCommand(os.Args[2:])
	case "help", "-h", "--help":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "dedicatedserver: unknown command %q\n", os.Args[1])
		usage()
		os.Exit(2)
	}
	if err != nil {
		log.Fatalf("dedicatedserver: %v", err)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, "usage: dedicatedserver <init|serve> [flags]\n\nRun 'dedicatedserver init -h' or 'dedicatedserver serve -h' for the flags.\n")
}

// runInit writes the default server.yaml to -config, refusing to replace an existing file unless -force is set.
func runInit(args []string) error {
	fs := flag.NewFlagSet("dedicatedserver init", flag.ContinueOnError)
	path := fs.String("config", "server.yaml", "where to write the configuration")
	force := fs.Bool("force", false, "replace an existing file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if _, err := os.Stat(*path); err == nil && !*force {
		return fmt.Errorf("%s already exists; pass -force to replace it", *path)
	}
	cfg := gameserver.DefaultConfig()
	data, err := cfg.Marshal()
	if err != nil {
		return err
	}
	if err := os.WriteFile(*path, data, 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %s\n", *path)
	return nil
}

// runServeCommand reads -config and serves until interrupted. The first SIGINT/SIGTERM starts an ordered drain; a second skips straight to canceling the runner and disconnecting remaining peers. On Unix, SIGUSR2 starts a replacement process on the inherited listeners, stops accepting once the replacement is ready, and drains active rooms before exiting.
func runServeCommand(args []string) error {
	fs := flag.NewFlagSet("dedicatedserver serve", flag.ContinueOnError)
	path := fs.String("config", "server.yaml", "where to read the configuration")
	if err := fs.Parse(args); err != nil {
		return err
	}
	data, err := os.ReadFile(*path)
	if err != nil {
		return err
	}
	cfg, err := gameserver.ParseConfig(data)
	if err != nil {
		return err
	}
	logger := log.New(os.Stderr, "dedicatedserver: ", 0)
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	upgradeSigCh, stopUpgrade := notifyUpgrade()
	defer stopUpgrade()

	serveCtx, cancelServe := context.WithCancel(context.Background())
	defer cancelServe()
	drainCtx, cancelDrain := context.WithCancel(context.Background())
	defer cancelDrain()

	upgradeCh := make(chan struct{}, 1)
	var inDrain atomic.Bool

	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case sig := <-sigCh:
				if inDrain.Swap(true) {
					logger.Printf("received second %s, skipping drain wait", sig)
					cancelDrain()
					return
				}
				logger.Printf("received %s, draining (send again to stop immediately)", sig)
				cancelServe()
			case <-upgradeSigCh:
				if inDrain.Load() {
					continue
				}
				select {
				case upgradeCh <- struct{}{}:
				default:
				}
			case <-done:
				return
			}
		}
	}()

	return serveWithOptions(serveCtx, drainCtx, cfg, serveOptions{
		logger:       logger,
		configBase:   filepath.Dir(*path),
		upgradeCh:    upgradeCh,
		onDrainStart: func() { inDrain.Store(true) },
	})
}

// peerTransport is the part of netplay's server transports this command drives.
type peerTransport interface {
	gameserver.DrainTransport
	Addr() net.Addr
	NextEvent() (netplay.PeerEvent, bool)
	Recv() (netplay.Packet, bool)
	Send(to netplay.PeerID, ch netplay.Channel, payload []byte) error
}

type serveOptions struct {
	logger            *log.Logger
	configBase        string
	drainDeadline     time.Duration
	upgradeCh         <-chan struct{}
	upgradeTimeout    time.Duration
	upgradeExecutable string
	upgradeArgs       []string
	upgradeEnv        []string
	onListen          func(wsAddr, udpAddr, healthAddr string)
	onAdminListen     func(adminAddr string)
	onDrainStart      func()
	onDrainStep       func(step gameserver.DrainStep, took time.Duration, err error)
	onUpgradeResult   func(err error)
}

// listener is one transport with its own peers, admission guard and room seats: the WebSocket and UDP servers assign PeerIDs independently, so their guards and room maps cannot be shared.
type listener struct {
	name  string
	srv   peerTransport
	guard *gameserver.Guard
	rooms map[netplay.PeerID]*gameserver.Room
}

// serve starts the listeners, the health endpoint and the match the config describes, and drains cleanly when ctx is cancelled.
func serve(ctx context.Context, cfg *gameserver.Config, logger *log.Logger) error {
	return serveWithOptions(ctx, context.Background(), cfg, serveOptions{logger: logger})
}

// serveWithOptions runs the server until ctx is cancelled, then executes an ordered gameserver.Drain bound by drainCtx.
func serveWithOptions(ctx, drainCtx context.Context, cfg *gameserver.Config, opts serveOptions) error {
	logger := opts.logger
	if logger == nil {
		logger = log.New(os.Stderr, "dedicatedserver: ", 0)
	}
	policy, _ := cfg.Limits.Policy.GuardPolicy()
	rooms := gameserver.NewRooms()
	rooms.EmptyTimeout = cfg.Rooms.EmptyTimeout

	var transports []*listener
	var ticks, relayed atomic.Uint64
	match := &gameserver.Match{
		Name: "example",
		Rate: cfg.Match.Rate,
		Update: func(time.Duration) {
			for _, t := range transports {
				t.step(rooms, cfg.Rooms.DefaultCapacity, logger, &relayed)
			}
			rooms.Tick()
			ticks.Add(1)
		},
	}
	runner := &gameserver.Runner{Matches: []*gameserver.Match{match}}
	rooms.SetLoad(gameserver.Capacity{MaxRooms: cfg.Rooms.MaxRooms, MaxMembers: cfg.Rooms.MaxMembers}, runner.Load)

	auth := netplay.Auth{
		Verify:      gameserver.RefuseWhenBusy(runner.Busy, nil),
		GracePeriod: cfg.Auth.GracePeriod,
		IdleTimeout: cfg.Auth.IdleTimeout,
		MaxPeers:    cfg.Auth.MaxPeers,
	}
	var wsAddr, udpAddr, healthAddr string
	var wsSrv *netplay.WebSocketServer
	handoffListeners := map[string]net.Listener{}
	defer func() {
		for _, t := range transports {
			_ = t.srv.Close()
		}
	}()
	if addr := cfg.Listen.WebSocket.Addr; addr != "" {
		wsLn, inherited := gameserver.Inherited("ws")
		if !inherited {
			wsLn, inherited = gameserver.Inherited("")
		}
		if !inherited {
			var err error
			wsLn, err = net.Listen("tcp", addr)
			if err != nil {
				return fmt.Errorf("listen websocket on %s: %w", addr, err)
			}
		}
		var wsOpt netplay.WebSocketOptions
		if cfg.TLS != nil {
			cert, err := tls.LoadX509KeyPair(cfg.TLS.CertFile, cfg.TLS.KeyFile)
			if err != nil {
				_ = wsLn.Close()
				return fmt.Errorf("load tls certificate: %w", err)
			}
			wsOpt.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
			wsOpt.AllowedOrigins = cfg.Listen.WebSocket.Origins
		}
		srv, err := netplay.ServeWebSocketWith(wsLn, 1, auth, wsOpt)
		if err != nil {
			_ = wsLn.Close()
			return fmt.Errorf("serve websocket on %s: %w", addr, err)
		}
		wsSrv = srv
		handoffListeners["ws"] = wsLn
		wsAddr = srv.Addr().String()
		transports = append(transports, &listener{name: "websocket", srv: srv, guard: guardFor(cfg, policy), rooms: map[netplay.PeerID]*gameserver.Room{}})
	}
	if addr := cfg.Listen.UDP.Addr; addr != "" {
		srv, err := netplay.ListenUDPServer(addr, 1, auth)
		if err != nil {
			return fmt.Errorf("listen udp on %s: %w", addr, err)
		}
		udpAddr = srv.Addr().String()
		transports = append(transports, &listener{name: "udp", srv: srv, guard: guardFor(cfg, policy), rooms: map[netplay.PeerID]*gameserver.Room{}})
	}

	var healthHandler *gameserver.Health
	var healthServer *http.Server
	if addr := cfg.Health.Addr; addr != "" {
		healthLn, inherited := gameserver.Inherited("health")
		if !inherited {
			var err error
			healthLn, err = net.Listen("tcp", addr)
			if err != nil {
				return fmt.Errorf("listen health on %s: %w", addr, err)
			}
		}
		handoffListeners["health"] = healthLn
		healthAddr = healthLn.Addr().String()
		healthHandler = gameserver.NewHealthWith(nil, func() gameserver.Metrics {
			return gameserver.Metrics{Peers: peerCount(transports), Rooms: len(rooms.List())}
		}, gameserver.WithLoadReadiness(runner.Load, 0))
		runner.Health = healthHandler
		runner.OnOverrun = healthHandler.OnOverrun(nil)
		healthServer = &http.Server{Handler: healthHandler, ReadHeaderTimeout: 5 * time.Second}
		go func() {
			if err := healthServer.Serve(healthLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Printf("health endpoint on %s: %v", healthAddr, err)
			}
		}()
		defer func() { _ = healthServer.Close() }()
	}
	if opts.onListen != nil {
		opts.onListen(wsAddr, udpAddr, healthAddr)
	}

	serveCtx, cancelServe := context.WithCancel(ctx)
	defer cancelServe()

	if cfg.Admin != nil {
		reg := admin.NewRegistry()
		kickers := make([]gameserver.PeerKicker, 0, len(transports))
		for _, t := range transports {
			kickers = append(kickers, t.srv)
		}
		if err := gameserver.RegisterAdminCommands(reg, gameserver.AdminCommands{
			Rooms:      rooms,
			Load:       runner.Load,
			Transports: kickers,
			Broadcast: func(_ context.Context, text string) error {
				payload := []byte(text)
				for _, t := range transports {
					for _, peer := range t.srv.Peers() {
						if err := t.srv.Send(peer, netplay.ChannelReliableOrdered, payload); err != nil && !errors.Is(err, netplay.ErrUnknownPeer) {
							return err
						}
					}
				}
				return nil
			},
			Drain: func(context.Context) error {
				cancelServe()
				return nil
			},
		}); err != nil {
			return fmt.Errorf("register admin commands: %w", err)
		}
		base := opts.configBase
		if base == "" {
			base = "."
		}
		adminLn, err := admin.Listen(context.Background(), *cfg.Admin, base, admin.ListenOptions{
			Service:  "server",
			Commands: reg,
		})
		if err != nil {
			return fmt.Errorf("listen admin on %s: %w", cfg.Admin.Addr, err)
		}
		insp := gameserver.NewOperatorInspector(adminLn.Server)
		if err := adminLn.Server.Mount("/admin/v1/runtime", insp); err != nil {
			_ = adminLn.Shutdown(context.Background())
			return fmt.Errorf("mount admin inspector: %w", err)
		}
		defer func() {
			shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = adminLn.Shutdown(shutCtx)
		}()
		if opts.onAdminListen != nil {
			opts.onAdminListen(adminLn.Addr())
		}
	}

	runCtx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()
	runDone := make(chan error, 1)
	go func() {
		runDone <- runner.Run(runCtx)
	}()

	handoff := &gameserver.Handoff{
		Listeners:  handoffListeners,
		Executable: opts.upgradeExecutable,
		Args:       opts.upgradeArgs,
		Env:        opts.upgradeEnv,
	}
	if err := handoff.SignalReady(serveCtx); err != nil {
		cancelRun()
		<-runDone
		return fmt.Errorf("signal handoff ready: %w", err)
	}

	var runErr, drainErr error
	var startDrain bool
	for !startDrain {
		if serveCtx.Err() != nil {
			startDrain = true
			break
		}
		select {
		case runErr = <-runDone:
			goto done
		case <-serveCtx.Done():
			startDrain = true
		case <-opts.upgradeCh:
			if serveCtx.Err() != nil {
				startDrain = true
				break
			}
			logger.Printf("received upgrade signal, starting replacement process")
			timeout := opts.upgradeTimeout
			if timeout <= 0 {
				timeout = 30 * time.Second
			}
			upCtx, cancelUp := context.WithTimeout(serveCtx, timeout)
			err := handoff.Upgrade(upCtx)
			cancelUp()
			if opts.onUpgradeResult != nil {
				opts.onUpgradeResult(err)
			}
			if err != nil {
				logger.Printf("upgrade failed, keeping current process serving: %v", err)
				continue
			}
			logger.Printf("replacement process ready, stopping acceptance and draining")
			if wsSrv != nil {
				if err := wsSrv.StopAccepting(); err != nil {
					logger.Printf("stop accepting websocket: %v", err)
				}
			}
			if healthServer != nil {
				_ = healthServer.Close()
			}
			startDrain = true
		}
	}

	if opts.onDrainStart != nil {
		opts.onDrainStart()
	}
	{
		drainTransports := make([]gameserver.DrainTransport, 0, len(transports))
		for _, t := range transports {
			drainTransports = append(drainTransports, t.srv)
		}
		drain := &gameserver.Drain{
			Health:     healthHandler,
			Transports: drainTransports,
			Rooms:      rooms,
			Deadline:   opts.drainDeadline,
			Notice: func(remaining time.Duration) {
				logger.Printf("draining: %v remaining for active rooms", remaining.Round(time.Millisecond))
			},
			OnStep: func(step gameserver.DrainStep, took time.Duration, err error) {
				if err != nil {
					logger.Printf("drain step %s finished in %v: %v", step, took, err)
				} else {
					logger.Printf("drain step %s finished in %v", step, took)
				}
				if opts.onDrainStep != nil {
					opts.onDrainStep(step, took, err)
				}
			},
		}
		drainErr = drain.Run(drainCtx, func() {
			cancelRun()
			runErr = <-runDone
		})
	}

done:
	logger.Printf("stopped after %d ticks and %d relayed packets", ticks.Load(), relayed.Load())
	if runErr != nil {
		return runErr
	}
	if drainErr != nil && !errors.Is(drainErr, context.DeadlineExceeded) && !errors.Is(drainErr, context.Canceled) {
		return drainErr
	}
	return nil
}

// step admits peers to rooms, enforces the per-peer limits and relays accepted packets within a room.
func (t *listener) step(rooms *gameserver.Rooms, capacity int, logger *log.Logger, relayed *atomic.Uint64) {
	for ev, ok := t.srv.NextEvent(); ok; ev, ok = t.srv.NextEvent() {
		switch ev.Kind {
		case netplay.PeerJoined:
			room, err := joinRoom(rooms, capacity, ev.Peer)
			if err != nil {
				logger.Printf("%s peer %d: %v", t.name, ev.Peer, err)
				continue
			}
			t.rooms[ev.Peer] = room
			logger.Printf("%s peer %d joined room %d", t.name, ev.Peer, room.ID())
		case netplay.PeerLeft:
			if room := t.rooms[ev.Peer]; room != nil {
				rooms.Leave(room.ID(), ev.Peer)
				delete(t.rooms, ev.Peer)
			}
			t.guard.Reset(ev.Peer)
		}
	}
	for packet, ok := t.srv.Recv(); ok; packet, ok = t.srv.Recv() {
		action, err := t.guard.Check(packet.From, packet)
		if action == gameserver.GuardDisconnect {
			_ = t.srv.Kick(packet.From, err.Error())
			continue
		}
		if action != gameserver.GuardAllow {
			continue
		}
		room := t.rooms[packet.From]
		if room == nil {
			continue
		}
		if err := room.Deliver(packet.From, packet); err != nil {
			logger.Printf("%s peer %d: %v", t.name, packet.From, err)
			continue
		}
		relayed.Add(1)
		drainRoom(room)
	}
}

// joinRoom seats peer in the lowest-numbered public room with a free seat, or opens one with capacity seats.
func joinRoom(rooms *gameserver.Rooms, capacity int, peer netplay.PeerID) (*gameserver.Room, error) {
	var pick uint64
	for _, info := range rooms.List() {
		if info.Private || info.State == gameserver.RoomRunning || info.Members >= info.Capacity {
			continue
		}
		if pick == 0 || info.ID < pick {
			pick = info.ID
		}
	}
	if pick == 0 {
		room, err := rooms.Create(capacity, false)
		if err != nil {
			return nil, err
		}
		if _, err := rooms.Join(room.ID(), peer); err != nil {
			return nil, err
		}
		return room, nil
	}
	join, err := rooms.Join(pick, peer)
	if err != nil {
		return nil, err
	}
	return join.Room, nil
}

// drainRoom reads the room's inboxes so a relayed packet is not kept past the frame that delivered it; a game's simulation reads them instead.
func drainRoom(room *gameserver.Room) {
	for _, member := range room.Members() {
		for {
			if _, ok := room.Recv(member); !ok {
				break
			}
		}
	}
}

// guardFor builds the per-peer guard the limits section describes.
func guardFor(cfg *gameserver.Config, policy gameserver.LimitPolicy) *gameserver.Guard {
	l := cfg.Limits
	return &gameserver.Guard{
		Policy: policy,
		Limits: gameserver.Limits{
			PacketsPerSecond:   l.PacketsPerSecond,
			BytesPerSecond:     l.BytesPerSecond,
			BurstPackets:       l.BurstPackets,
			BurstBytes:         l.BurstBytes,
			MaxMessageSize:     l.MaxMessageSize,
			MaxPendingReliable: l.MaxPendingReliable,
		},
	}
}

func peerCount(transports []*listener) int {
	n := 0
	for _, t := range transports {
		n += len(t.srv.Peers())
	}
	return n
}
