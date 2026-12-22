//go:build !release

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/automation"
)

var (
	schemaAISnapshot = json.RawMessage(`{
		"type": "object",
		"additionalProperties": false,
		"properties": {
			"agent": {
				"type": "string",
				"description": "Optional agent identifier to filter snapshots to a single agent."
			}
		}
	}`)

	schemaNetSnapshot = json.RawMessage(`{
		"type": "object",
		"additionalProperties": false,
		"properties": {
			"recent_limit": {
				"type": "integer",
				"minimum": 0,
				"description": "Maximum number of most recent decoded network message events to include (omit or 0 for all retained events)."
			}
		}
	}`)
)

func (b *Bridge) aiNetTools() []automation.Tool {
	return []automation.Tool{
		{
			Name:        ToolAISnapshot,
			Description: "Inspect live registered AI Behavior Trees (active node path, node statuses, blackboard entries) and State Machines (current state and transition history).",
			InputSchema: schemaAISnapshot,
			Handler:     b.handleAISnapshot,
		},
		{
			Name:        ToolNetSnapshot,
			Description: "Inspect live network peers (ID, state, RTT ms, jitter, packet loss %, TX/RX bytes/sec), transport channels, inbox counters, recent packets, and replication metrics.",
			InputSchema: schemaNetSnapshot,
			Handler:     b.handleNetSnapshot,
		},
	}
}

type aiSnapshotArgs struct {
	Agent string `json:"agent"`
}

func (b *Bridge) handleAISnapshot(_ context.Context, raw json.RawMessage) (any, error) {
	args, err := decodeArgs[aiSnapshotArgs](raw)
	if err != nil {
		return nil, err
	}
	agentFilter := strings.TrimSpace(args.Agent)

	res := AISnapshotResult{
		Agents: []AIAgentSnapshot{},
	}

	var snaps []gamedebug.AISnapshot
	configured := false
	switch {
	case b.cfg.AIsFunc != nil:
		configured = true
		for _, s := range b.cfg.AIsFunc() {
			snaps = append(snaps, gamedebug.CloneAISnapshot(s))
		}
	case b.cfg.AIFunc != nil:
		configured = true
		snaps = []gamedebug.AISnapshot{gamedebug.CloneAISnapshot(b.cfg.AIFunc())}
	case b.cfg.Overlay != nil && b.cfg.Overlay.HasAI():
		configured = true
		snaps = b.cfg.Overlay.AISnapshots()
	}

	if !configured {
		return res, nil
	}
	res.Configured = true

	for _, snap := range snaps {
		if agentFilter != "" && snap.Agent != agentFilter {
			continue
		}
		if snap.Agent == "" && len(snap.Tree) == 0 && snap.Machine == nil && len(snap.Blackboard) == 0 {
			continue
		}
		agentInfo := AIAgentSnapshot{
			Agent:      snap.Agent,
			ActivePath: []string{},
		}
		if len(snap.Tree) > 0 {
			agentInfo.Tree = make([]AIBTNodeInfo, len(snap.Tree))
			for i, n := range snap.Tree {
				kind := n.Kind
				if kind == "" {
					kind = "custom"
				}
				agentInfo.Tree[i] = AIBTNodeInfo{
					Path:   n.Path,
					Depth:  n.Depth,
					Name:   n.Name,
					Kind:   kind,
					Status: n.StatusString(),
					Ticked: n.Ticked,
					Active: n.Active,
				}
				if n.Active {
					label := n.Name
					if label == "" {
						label = kind
					}
					if n.Path != "" {
						agentInfo.ActivePath = append(agentInfo.ActivePath, n.Path+":"+label)
					} else {
						agentInfo.ActivePath = append(agentInfo.ActivePath, label)
					}
				}
			}
		}
		if snap.Machine != nil {
			m := snap.Machine
			hist := make([]AITransitionInfo, len(m.History))
			for i, tr := range m.History {
				hist[i] = AITransitionInfo{
					From:       tr.From,
					To:         tr.To,
					Step:       tr.Step,
					Transition: tr.Transition,
				}
			}
			agentInfo.Machine = &AIMachineInfo{
				Current:       m.Current,
				Previous:      m.Previous,
				HasPrevious:   m.HasPrevious,
				Step:          m.Step,
				TimeInStateMs: sanitizeJSONFloat(durationMs(m.TimeInState)),
				History:       hist,
			}
		}
		if len(snap.Blackboard) > 0 {
			agentInfo.Blackboard = make([]AIBlackboardEntryInfo, len(snap.Blackboard))
			for i, e := range snap.Blackboard {
				agentInfo.Blackboard[i] = AIBlackboardEntryInfo{
					Key:   e.Key,
					Kind:  e.Kind,
					Value: e.Value,
				}
			}
			slices.SortFunc(agentInfo.Blackboard, func(a, b AIBlackboardEntryInfo) int {
				return cmp.Compare(a.Key, b.Key)
			})
		}
		res.Agents = append(res.Agents, agentInfo)
	}
	return res, nil
}

type netSnapshotArgs struct {
	RecentLimit int `json:"recent_limit"`
}

func (b *Bridge) handleNetSnapshot(_ context.Context, raw json.RawMessage) (any, error) {
	args, err := decodeArgs[netSnapshotArgs](raw)
	if err != nil {
		return nil, err
	}
	if args.RecentLimit < 0 {
		return nil, fmt.Errorf("mcp: recent_limit must be >= 0 (got %d)", args.RecentLimit)
	}

	res := NetSnapshotResult{
		Channels: []NetChannelInfo{},
		Peers:    []NetPeerInfo{},
		Recent:   []NetRecentMessageInfo{},
	}

	var snap gamedebug.NetSnapshot
	configured := false
	switch {
	case b.cfg.NetFunc != nil:
		configured = true
		snap = gamedebug.CloneNetSnapshot(b.cfg.NetFunc())
	case b.cfg.Overlay != nil && b.cfg.Overlay.HasNet():
		configured = true
		snap = b.cfg.Overlay.NetSnapshot()
	}

	if !configured {
		return res, nil
	}
	res.Configured = true

	res.Inbox = NetInboxInfo{
		Unreliable:           snap.Inbox.Unreliable,
		Reliable:             snap.Inbox.Reliable,
		UnreliableDropped:    snap.Inbox.UnreliableDropped,
		ReliableRefused:      snap.Inbox.ReliableRefused,
		ReliableWarnings:     snap.Inbox.ReliableWarnings,
		ReliableBacklog:      snap.Inbox.ReliableBacklog,
		DecompressionRefused: snap.Inbox.DecompressionRefused,
	}

	var totalTx, totalRx float64
	if len(snap.Channels) > 0 {
		res.Channels = make([]NetChannelInfo, len(snap.Channels))
		for i, ch := range snap.Channels {
			tx := sanitizeJSONFloat(ch.SendBytesPerSec)
			rx := sanitizeJSONFloat(ch.RecvBytesPerSec)
			totalTx += tx
			totalRx += rx
			res.Channels[i] = NetChannelInfo{
				Channel:           ch.Channel.String(),
				BytesPerSec:       sanitizeJSONFloat(ch.BytesPerSec),
				PacketsPerSec:     sanitizeJSONFloat(ch.PacketsPerSec),
				SendBytesPerSec:   tx,
				RecvBytesPerSec:   rx,
				SendPacketsPerSec: sanitizeJSONFloat(ch.SendPacketsPerSec),
				RecvPacketsPerSec: sanitizeJSONFloat(ch.RecvPacketsPerSec),
			}
		}
		slices.SortFunc(res.Channels, func(a, b NetChannelInfo) int {
			return cmp.Compare(a.Channel, b.Channel)
		})
	}

	var peerTx, peerRx float64
	if len(snap.Peers) > 0 {
		res.Peers = make([]NetPeerInfo, len(snap.Peers))
		for i, p := range snap.Peers {
			label := fmt.Sprintf("peer %d", p.Peer)
			state := strings.TrimSpace(p.State)
			if p.Peer == gamedebug.NetPeerBroadcast {
				label = "broadcast"
				if state == "" {
					state = "broadcast"
				}
			} else if state == "" {
				state = "connected"
			}
			tx := sanitizeJSONFloat(p.SendBytesPerSec)
			rx := sanitizeJSONFloat(p.RecvBytesPerSec)
			peerTx += tx
			peerRx += rx
			var rttMs, jitterMs, lossPct, drainMs float64
			var bytesSent, bytesRecv, packetsSent, packetsRecv uint64
			var sendRate, queuedBytes int64
			if p.HasLink {
				rttMs = sanitizeJSONFloat(float64(p.Link.RTT) / float64(time.Millisecond))
				jitterMs = sanitizeJSONFloat(float64(p.Link.RTTVar) / float64(time.Millisecond))
				lossPct = sanitizeJSONFloat(p.Link.Loss * 100.0)
				drainMs = sanitizeJSONFloat(float64(p.Link.DrainTime) / float64(time.Millisecond))
				bytesSent = p.Link.BytesSent
				bytesRecv = p.Link.BytesRecv
				packetsSent = p.Link.PacketsSent
				packetsRecv = p.Link.PacketsRecv
				sendRate = p.Link.SendRate
				queuedBytes = p.Link.QueuedBytes
			}
			res.Peers[i] = NetPeerInfo{
				ID:              uint32(p.Peer),
				Label:           label,
				State:           state,
				BytesPerSec:     sanitizeJSONFloat(p.BytesPerSec),
				PacketsPerSec:   sanitizeJSONFloat(p.PacketsPerSec),
				TxBytesPerSec:   tx,
				RxBytesPerSec:   rx,
				TxPacketsPerSec: sanitizeJSONFloat(p.SendPacketsPerSec),
				RxPacketsPerSec: sanitizeJSONFloat(p.RecvPacketsPerSec),
				HasLink:         p.HasLink,
				RTTMs:           rttMs,
				JitterMs:        jitterMs,
				LossPct:         lossPct,
				BytesSent:       bytesSent,
				BytesRecv:       bytesRecv,
				PacketsSent:     packetsSent,
				PacketsRecv:     packetsRecv,
				SendRate:        sendRate,
				QueuedBytes:     queuedBytes,
				DrainTimeMs:     drainMs,
			}
		}
		slices.SortFunc(res.Peers, func(a, b NetPeerInfo) int {
			return cmp.Compare(a.ID, b.ID)
		})
	}

	if totalTx == 0 && totalRx == 0 {
		totalTx = peerTx
		totalRx = peerRx
	}
	res.TotalTxBps = sanitizeJSONFloat(totalTx)
	res.TotalRxBps = sanitizeJSONFloat(totalRx)

	recent := snap.Recent
	if args.RecentLimit > 0 && args.RecentLimit < len(recent) {
		recent = recent[len(recent)-args.RecentLimit:]
	}
	if len(recent) > 0 {
		res.Recent = make([]NetRecentMessageInfo, len(recent))
		for i, ev := range recent {
			res.Recent[i] = NetRecentMessageInfo{
				Dir:     string(ev.Dir),
				Peer:    uint32(ev.Peer),
				Channel: ev.Channel.String(),
				Type:    ev.Type,
				Bytes:   ev.Bytes,
			}
		}
	}

	if snap.Replication != nil {
		rep := snap.Replication
		res.Replication = NetReplicationInfo{
			Entities:          rep.Entities,
			SnapshotsSent:     rep.SnapshotsSent,
			SnapshotsRecv:     rep.SnapshotsRecv,
			SnapshotsDeferred: rep.SnapshotsDeferred,
			DeltasSent:        rep.DeltasSent,
			DeltasRecv:        rep.DeltasRecv,
			BytesSent:         rep.BytesSent,
			BytesPerTick:      sanitizeJSONFloat(rep.BytesPerTick),
			PacketsSent:       rep.PacketsSent,
		}
	}
	// Enrich replication and rollback counters from registered gamedebug.Monitors when present.
	if b.hasMonitorsSource() {
		mon := b.activeMonitors()
		readMon := func(name string) (float64, bool) {
			s, ok := mon.Get(name)
			if !ok {
				return 0, false
			}
			v := sanitizeJSONFloat(s.Latest)
			if v < 0 {
				v = 0
			}
			return v, true
		}
		if res.Replication.SnapshotsSent == 0 {
			if v, ok := readMon(gamedebug.MonitorNameNetSnapshotsSent); ok {
				res.Replication.SnapshotsSent = uint64(v)
			}
		}
		if res.Replication.SnapshotsDeferred == 0 {
			if v, ok := readMon(gamedebug.MonitorNameNetSnapshotsDeferred); ok {
				res.Replication.SnapshotsDeferred = uint64(v)
			}
		}
		if res.Replication.BytesSent == 0 {
			if v, ok := readMon(gamedebug.MonitorNameNetBytesSent); ok {
				res.Replication.BytesSent = uint64(v)
			}
		}
		if res.Replication.BytesPerTick == 0 {
			if v, ok := readMon(gamedebug.MonitorNameNetBytesPerTick); ok {
				res.Replication.BytesPerTick = v
			}
		}
		if res.Replication.PacketsSent == 0 {
			if v, ok := readMon(gamedebug.MonitorNameNetPacketsSent); ok {
				res.Replication.PacketsSent = uint64(v)
			}
		}
		if v, ok := readMon(gamedebug.MonitorNameNetRollbacks); ok {
			res.Replication.Rollbacks = uint64(v)
		}
		if v, ok := readMon(gamedebug.MonitorNameNetRollbackDepth); ok {
			res.Replication.RollbackDepth = uint64(v)
		}
		if v, ok := readMon(gamedebug.MonitorNameNetMispredictions); ok {
			res.Replication.Mispredictions = uint64(v)
		}
		if v, ok := readMon(gamedebug.MonitorNameNetDesyncs); ok {
			res.Replication.Desyncs = uint64(v)
		}
	}

	return res, nil
}
