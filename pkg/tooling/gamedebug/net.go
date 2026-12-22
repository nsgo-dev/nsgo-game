//go:build !release

package gamedebug

import (
	"fmt"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// maxOverlayNetRecent is the most recent message events the network inspector panel lists.
const maxOverlayNetRecent = 8

// CloneNetSnapshot returns a deep copy of src safe for concurrent readers.
func CloneNetSnapshot(src NetSnapshot) NetSnapshot {
	var dst NetSnapshot
	copyNetSnapshot(&dst, src)
	return dst
}

// SetNet updates the network inspector panel's pushed snapshot and immediately refreshes the panel. It is used when Options.Net is nil.
func (o *Overlay) SetNet(snap NetSnapshot) {
	if o == nil {
		return
	}
	o.netMu.Lock()
	copyNetSnapshot(&o.netSnap, snap)
	o.hasNet = true
	o.netTick++
	tick := o.netTick
	o.netMu.Unlock()
	if o.netSig != nil {
		o.netSig.Set(tick)
	}
}

// ClearNet clears the pushed network snapshot and hides the network inspector panel when Options.Net is nil.
func (o *Overlay) ClearNet() {
	if o == nil {
		return
	}
	o.netMu.Lock()
	o.netSnap.Inbox = NetInboxStats{}
	o.netSnap.Channels = o.netSnap.Channels[:0]
	o.netSnap.Peers = o.netSnap.Peers[:0]
	o.netSnap.Recent = o.netSnap.Recent[:0]
	o.netSnap.Replication = nil
	o.hasNet = false
	o.netTick++
	tick := o.netTick
	o.netMu.Unlock()
	if o.netSig != nil {
		o.netSig.Set(tick)
	}
}

// RefreshNet tells the network inspector panel to re-read Options.Net immediately.
func (o *Overlay) RefreshNet() {
	if o == nil {
		return
	}
	var next NetSnapshot
	hasOpt := o.opts.Net != nil
	if hasOpt {
		next = o.opts.Net()
	}
	o.netMu.Lock()
	if hasOpt {
		copyNetSnapshot(&o.lastNet, next)
	}
	o.netTick++
	tick := o.netTick
	o.netMu.Unlock()
	if o.netSig != nil {
		o.netSig.Set(tick)
	}
}

// HasNet reports whether a network snapshot source (Options.Net or SetNet) is active on o.
func (o *Overlay) HasNet() bool {
	if o == nil {
		return false
	}
	if o.opts.Net != nil {
		return true
	}
	o.netMu.RLock()
	has := o.hasNet
	o.netMu.RUnlock()
	return has
}

// NetSnapshot returns a deep copy of the currently displayed network snapshot from Options.Net if configured, or the most recent SetNet value.
func (o *Overlay) NetSnapshot() NetSnapshot {
	if o == nil {
		return NetSnapshot{}
	}
	if o.opts.Net != nil {
		return CloneNetSnapshot(o.opts.Net())
	}
	o.netMu.RLock()
	snap := CloneNetSnapshot(o.netSnap)
	o.netMu.RUnlock()
	return snap
}

func (o *Overlay) currentNet() (NetSnapshot, bool) {
	if o.netSig != nil {
		_ = o.netSig.Get()
	}
	if o.opts.Net != nil {
		return CloneNetSnapshot(o.opts.Net()), true
	}
	o.netMu.RLock()
	has := o.hasNet
	snap := CloneNetSnapshot(o.netSnap)
	o.netMu.RUnlock()
	if has {
		return snap, true
	}
	return NetSnapshot{}, false
}

func (o *Overlay) netInspectorView() core.Node {
	return core.Show{
		When: func() bool {
			_, ok := o.currentNet()
			return ok
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "debug-net-inspector",
				Style:  sectionDividerStyle,
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						snap, ok := o.currentNet()
						if !ok {
							return nil
						}
						nodes := []core.Node{
							core.Text{Content: "Net", Style: sectionHeaderStyle},
						}

						inboxStyle := layerLabelStyle
						if snap.Inbox.UnreliableDropped > 0 || snap.Inbox.ReliableRefused > 0 || snap.Inbox.ReliableBacklog {
							inboxStyle = alertTextStyle
						}
						inboxLine := fmt.Sprintf("inbox: rel %d / unrel %d · drop %d · ref %d · warn %d",
							snap.Inbox.Reliable,
							snap.Inbox.Unreliable,
							snap.Inbox.UnreliableDropped,
							snap.Inbox.ReliableRefused,
							snap.Inbox.ReliableWarnings,
						)
						nodes = append(nodes, core.Text{Content: inboxLine, Style: inboxStyle})

						for _, ch := range snap.Channels {
							val := fmt.Sprintf("%s/s · %.1f pkt/s", formatBytes(int64(ch.BytesPerSec)), ch.PacketsPerSec)
							nodes = append(nodes, core.View{
								Style: core.Style{
									Direction:      core.Row,
									JustifyContent: core.JustifySpaceBetween,
									Gap:            8,
								},
								Children: []core.Node{
									core.Text{Content: ch.Channel.String(), Style: layerLabelStyle},
									core.Text{Content: val, Style: layerCountStyle},
								},
							})
						}

						for _, p := range snap.Peers {
							label := fmt.Sprintf("peer %d", p.Peer)
							if p.Peer == NetPeerBroadcast {
								label = "broadcast"
							}
							val := fmt.Sprintf("%s/s · %.1f pkt/s", formatBytes(int64(p.BytesPerSec)), p.PacketsPerSec)
							if p.HasLink {
								val = fmt.Sprintf("%s · %.1fms (±%.1f) · %.1f%% loss", val, float64(p.Link.RTT)/float64(time.Millisecond), float64(p.Link.RTTVar)/float64(time.Millisecond), p.Link.Loss*100)
							}
							nodes = append(nodes, core.View{
								Style: core.Style{
									Direction:      core.Row,
									JustifyContent: core.JustifySpaceBetween,
									Gap:            8,
								},
								Children: []core.Node{
									core.Text{Content: label, Style: layerLabelStyle},
									core.Text{Content: val, Style: layerCountStyle},
								},
							})
						}

						if len(snap.Recent) > 0 {
							start := 0
							if len(snap.Recent) > maxOverlayNetRecent {
								start = len(snap.Recent) - maxOverlayNetRecent
							}
							recentRows := make([]core.Node, 0, len(snap.Recent)-start+1)
							recentRows = append(recentRows, core.Text{
								Content: fmt.Sprintf("Recent (%d)", len(snap.Recent)),
								Style:   sectionHeaderStyle,
							})
							for i := len(snap.Recent) - 1; i >= start; i-- {
								ev := snap.Recent[i]
								line := fmt.Sprintf("%s #%d %s (%d B)", ev.Dir, ev.Peer, ev.Type, ev.Bytes)
								recentRows = append(recentRows, core.Text{Content: line, Style: layerLabelStyle})
							}
							nodes = append(nodes, core.View{
								TestID:   "debug-net-recent",
								Style:    core.Style{Gap: 2},
								Children: recentRows,
							})
						}

						return core.Group(nodes)
					}),
				},
			}
		},
	}
}

func copyNetSnapshot(dst *NetSnapshot, src NetSnapshot) {
	dst.Inbox = src.Inbox
	dst.Channels = append(dst.Channels[:0], src.Channels...)
	dst.Peers = append(dst.Peers[:0], src.Peers...)
	dst.Recent = append(dst.Recent[:0], src.Recent...)
	if src.Replication != nil {
		rep := *src.Replication
		dst.Replication = &rep
	} else {
		dst.Replication = nil
	}
}

func netSnapshotsEqual(a, b NetSnapshot) bool {
	if (a.Replication == nil) != (b.Replication == nil) {
		return false
	}
	if a.Replication != nil && *a.Replication != *b.Replication {
		return false
	}
	return a.Inbox == b.Inbox &&
		slices.Equal(a.Channels, b.Channels) &&
		slices.Equal(a.Peers, b.Peers) &&
		slices.Equal(a.Recent, b.Recent)
}
