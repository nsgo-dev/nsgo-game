package gameserver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// PeerKicker is the part of a server transport needed by the built-in kick command.
// *netplay.WebSocketServer and *netplay.UDPServer both implement it.
type PeerKicker interface {
	Kick(peer netplay.PeerID, reason string) error
}

// AdminCommands configures the dedicated server built-in commands registered by
// RegisterAdminCommands. Only commands whose corresponding fields are configured
// are registered; "version" is always registered.
type AdminCommands struct {
	// Rooms supplies the "rooms" command (admin.PermServerRead).
	Rooms *Rooms
	// Load, when set (typically runner.Load), appends the runner's load
	// summary (busy state, overrun ratio, tick p50/p99, and per-match load)
	// to the "rooms" command output.
	Load func() Load
	// Kick handles "kick <peer> [reason]" (admin.PermServerKick).
	// When nil and Transports has at least one non-nil entry, "kick" calls
	// Kick on each transport in order until one succeeds (ignoring
	// netplay.ErrUnknownPeer). Supply Kick directly when multiple transports
	// can share numeric PeerIDs and need disambiguation.
	Kick func(ctx context.Context, peer netplay.PeerID, reason string) error
	// Transports are fallback kick targets when Kick is nil. Nil entries are ignored.
	Transports []PeerKicker
	// Broadcast handles "broadcast <text>" (admin.PermServerBroadcast).
	Broadcast func(ctx context.Context, text string) error
	// Drain handles "drain" (admin.PermServerDrain), typically by starting an
	// ordered gameserver.Drain (for example canceling the server's run context).
	Drain func(ctx context.Context) error
	// Data supplies "tables reload" (admin.PermServerReload).
	Data *datatable.Set
	// Version is the string returned by "version" (admin.PermServerRead).
	// When empty, "version" reports the Go module version from build info and runtime.Version().
	Version string
}

// RegisterAdminCommands registers the dedicated server's built-in operator commands
// ("rooms", "kick", "broadcast", "drain", "tables", "version") on r.
// Only commands whose corresponding fields in cfg are set are registered;
// "version" is always registered.
func RegisterAdminCommands(r *admin.Registry, cfg AdminCommands) error {
	if r == nil {
		return errors.New("gameserver: nil admin registry")
	}
	if cfg.Rooms != nil {
		rooms := cfg.Rooms
		loadFn := cfg.Load
		if err := r.Register("rooms", "rooms - list open rooms", admin.PermServerRead, func(_ context.Context, args []string) (string, error) {
			if len(args) != 0 {
				return "", errors.New("usage: rooms")
			}
			list := rooms.List()
			lines := make([]string, 0, len(list)+1)
			if len(list) == 0 {
				lines = append(lines, "no rooms")
			} else {
				for _, info := range list {
					var b strings.Builder
					fmt.Fprintf(&b, "room %d state=%s members=%d/%d epoch=%d tick=%d", info.ID, info.State, info.Members, info.Capacity, info.Epoch, info.Tick)
					if info.Private {
						b.WriteString(" private")
					}
					if info.Name != "" {
						fmt.Fprintf(&b, " name=%q", info.Name)
					}
					lines = append(lines, b.String())
				}
			}
			if loadFn != nil {
				l := loadFn()
				var b strings.Builder
				fmt.Fprintf(&b, "load busy=%t overrun=%.2f%% p50=%s p99=%s window=%s", l.Busy, l.OverrunRatio*100, l.P50, l.P99, l.Window)
				if l.MailboxWarning {
					b.WriteString(" mailbox_warning=true")
				}
				lines = append(lines, b.String())
				for _, m := range l.Matches {
					var mb strings.Builder
					fmt.Fprintf(&mb, "match %s ticks=%d overruns=%d overrun=%.2f%% p50=%s p99=%s mailbox=%d/%d", m.Name, m.Ticks, m.Overruns, m.OverrunRatio*100, m.P50, m.P99, m.MailboxLen, m.MailboxCap)
					if m.MailboxWarning {
						mb.WriteString(" warning")
					}
					lines = append(lines, mb.String())
				}
			}
			return strings.Join(lines, "\n"), nil
		}); err != nil {
			return err
		}
	}

	kickFn := cfg.Kick
	if kickFn == nil {
		var transports []PeerKicker
		for _, t := range cfg.Transports {
			if t != nil {
				transports = append(transports, t)
			}
		}
		if len(transports) > 0 {
			kickFn = func(_ context.Context, peer netplay.PeerID, reason string) error {
				for _, t := range transports {
					err := t.Kick(peer, reason)
					if err == nil {
						return nil
					}
					if !errors.Is(err, netplay.ErrUnknownPeer) {
						return err
					}
				}
				return netplay.ErrUnknownPeer
			}
		}
	}
	if kickFn != nil {
		if err := r.Register("kick", "kick <peer> [reason] - disconnect a peer from the server", admin.PermServerKick, func(ctx context.Context, args []string) (string, error) {
			if len(args) == 0 {
				return "", errors.New("usage: kick <peer> [reason]")
			}
			id, err := strconv.ParseUint(args[0], 10, 32)
			if err != nil || id == 0 || id > math.MaxUint32 {
				return "", fmt.Errorf("invalid peer id %q", args[0])
			}
			reason := strings.TrimSpace(strings.Join(args[1:], " "))
			if err := kickFn(ctx, netplay.PeerID(id), reason); err != nil {
				return "", err
			}
			if reason != "" {
				return fmt.Sprintf("kicked peer %d (%s)", id, reason), nil
			}
			return fmt.Sprintf("kicked peer %d", id), nil
		}); err != nil {
			return err
		}
	}

	if cfg.Broadcast != nil {
		broadcast := cfg.Broadcast
		if err := r.Register("broadcast", "broadcast <text> - send a message to connected peers", admin.PermServerBroadcast, func(ctx context.Context, args []string) (string, error) {
			text := strings.TrimSpace(strings.Join(args, " "))
			if text == "" {
				return "", errors.New("usage: broadcast <text>")
			}
			if err := broadcast(ctx, text); err != nil {
				return "", err
			}
			return "broadcast sent", nil
		}); err != nil {
			return err
		}
	}

	if cfg.Drain != nil {
		drain := cfg.Drain
		if err := r.Register("drain", "drain - start an ordered server drain", admin.PermServerDrain, func(ctx context.Context, args []string) (string, error) {
			if len(args) != 0 {
				return "", errors.New("usage: drain")
			}
			if err := drain(ctx); err != nil {
				return "", err
			}
			return "drain started", nil
		}); err != nil {
			return err
		}
	}

	if cfg.Data != nil {
		data := cfg.Data
		if err := r.Register("tables", "tables reload - reload server data tables", admin.PermServerReload, func(_ context.Context, args []string) (string, error) {
			if len(args) != 1 || args[0] != "reload" {
				return "", errors.New("usage: tables reload")
			}
			if err := data.Reload(); err != nil {
				return "", err
			}
			return fmt.Sprintf("reloaded tables (version %d)", data.Current().Version()), nil
		}); err != nil {
			return err
		}
	}

	version := cfg.Version
	if version == "" {
		version = defaultServerVersion()
	}
	return r.Register("version", "version - show server version", admin.PermServerRead, func(_ context.Context, args []string) (string, error) {
		if len(args) != 0 {
			return "", errors.New("usage: version")
		}
		return version, nil
	})
}

func defaultServerVersion() string {
	ver := "dev"
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		ver = bi.Main.Version
	}
	return fmt.Sprintf("%s (%s)", ver, runtime.Version())
}
