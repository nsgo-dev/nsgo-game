package loadtest

import (
	"context"
	"crypto/ecdh"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// Client is one load-test bot script driven against a live server transport.
// Run calls Step once on connection and then every Config.StepInterval until
// the scenario finishes or the bot disconnects.
type Client interface {
	Step(ctx context.Context, tx netplay.Transport, now time.Time) error
}

// ClientFunc adapts a plain function to the Client interface.
type ClientFunc func(ctx context.Context, tx netplay.Transport, now time.Time) error

// Step calls f(ctx, tx, now).
func (f ClientFunc) Step(ctx context.Context, tx netplay.Transport, now time.Time) error {
	return f(ctx, tx, now)
}

// Options configures optional hooks for RunWith and Main.
type Options struct {
	// Token returns the handshake credential presented by bot i (0-indexed).
	// Nil sends an empty token.
	Token func(i int) []byte

	// ClientVersion returns the build version string presented by bot i.
	// When nil or returning empty, Config.ClientVersion is used.
	ClientVersion func(i int) string

	// UDPPublicKey overrides Config.UDPPublicKey and any ?pubkey= query
	// parameter when dialing udp:// targets.
	UDPPublicKey *ecdh.PublicKey

	// Dial overrides how bots connect to Config.Target. When nil, the built-in
	// dialer opens real WebSocket (ws://, wss://) or Noise NK UDP (udp://)
	// sessions via netplay.
	Dial func(ctx context.Context, botIndex int, target string, opts netplay.DialOptions) (netplay.Transport, error)

	// HTTPClient is used to scrape Config.MetricsURL. When nil, a default
	// client with a 5s timeout is used.
	HTTPClient *http.Client

	// Now supplies the clock used for timing measurements. Nil uses time.Now.
	Now func() time.Time
}

// RampUpSchedule returns the start offset for each of clients bots distributed
// evenly across rampUp. When clients <= 0 it returns nil. When clients == 1 or
// rampUp <= 0 every bot starts at offset 0.
func RampUpSchedule(clients int, rampUp time.Duration) []time.Duration {
	if clients <= 0 {
		return nil
	}
	schedule := make([]time.Duration, clients)
	if clients == 1 || rampUp <= 0 {
		return schedule
	}
	for i := range clients {
		schedule[i] = time.Duration(int64(rampUp) * int64(i) / int64(clients-1))
	}
	return schedule
}

// RecordRTT records an explicit application-level round-trip duration sample
// for the bot owning tx. Calling RecordRTT switches that bot from automatic
// send-to-receive latency sampling to explicit samples only. It is a no-op if
// tx is not a transport handed to Client.Step by Run or RunWith.
func RecordRTT(tx netplay.Transport, d time.Duration) {
	if d < 0 {
		return
	}
	if tr, ok := tx.(*trackedTransport); ok {
		tr.recordExplicitRTT(d)
	}
}

// RecordLoss adds count lost packets on ch for the bot owning tx, for scripts
// that detect protocol-level loss such as skipped snapshot ticks. It is a no-op
// if tx is not a transport handed to Client.Step by Run or RunWith.
func RecordLoss(tx netplay.Transport, ch netplay.Channel, count uint64) {
	if count == 0 {
		return
	}
	if tr, ok := tx.(*trackedTransport); ok {
		tr.recordLoss(ch, count)
	}
}

type connStateReporter interface {
	State() netplay.ConnState
	Err() error
}

type channelTotals struct {
	sent          uint64
	received      uint64
	lost          uint64
	bytesSent     uint64
	bytesReceived uint64
}

type trackedTransport struct {
	inner netplay.Transport
	now   func() time.Time

	mu            sync.Mutex
	channels      map[netplay.Channel]*channelTotals
	explicitRTT   bool
	rtts          []time.Duration
	pendingSendAt time.Time
	hasPending    bool
	disconnected  bool
	inboxHarvest  bool
}

func newTrackedTransport(inner netplay.Transport, now func() time.Time) *trackedTransport {
	return &trackedTransport{
		inner:    inner,
		now:      now,
		channels: make(map[netplay.Channel]*channelTotals),
	}
}

func (t *trackedTransport) chanStatsLocked(ch netplay.Channel) *channelTotals {
	st := t.channels[ch]
	if st == nil {
		st = &channelTotals{}
		t.channels[ch] = st
	}
	return st
}

func (t *trackedTransport) Send(to netplay.PeerID, ch netplay.Channel, payload []byte) error {
	err := t.inner.Send(to, ch, payload)
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.chanStatsLocked(ch)
	if err == nil {
		st.sent++
		st.bytesSent += uint64(len(payload))
		if !t.explicitRTT && !t.hasPending {
			t.pendingSendAt = t.now()
			t.hasPending = true
		}
	} else {
		if errors.Is(err, netplay.ErrDisconnected) || errors.Is(err, netplay.ErrKicked) || errors.Is(err, netplay.ErrClosed) {
			t.disconnected = true
		} else {
			st.lost++
		}
	}
	return err
}

func (t *trackedTransport) Recv() (netplay.Packet, bool) {
	pkt, ok := t.inner.Recv()
	if !ok {
		return pkt, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.chanStatsLocked(pkt.Channel)
	st.received++
	st.bytesReceived += uint64(len(pkt.Payload))
	if !t.explicitRTT && t.hasPending {
		if d := t.now().Sub(t.pendingSendAt); d >= 0 {
			t.rtts = append(t.rtts, d)
		}
		t.hasPending = false
	}
	return pkt, true
}

func (t *trackedTransport) LocalID() netplay.PeerID { return t.inner.LocalID() }
func (t *trackedTransport) Peers() []netplay.PeerID { return t.inner.Peers() }
func (t *trackedTransport) Close() error            { return t.inner.Close() }

func (t *trackedTransport) InboxStats() netplay.InboxStats {
	if rep, ok := t.inner.(netplay.InboxReporter); ok {
		return rep.InboxStats()
	}
	return netplay.InboxStats{}
}

func (t *trackedTransport) recordExplicitRTT(d time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.explicitRTT {
		t.explicitRTT = true
		t.rtts = t.rtts[:0]
		t.hasPending = false
	}
	t.rtts = append(t.rtts, d)
}

func (t *trackedTransport) recordLoss(ch netplay.Channel, count uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.chanStatsLocked(ch).lost += count
}

func (t *trackedTransport) isDisconnected() bool {
	t.mu.Lock()
	marked := t.disconnected
	t.mu.Unlock()
	if marked {
		return true
	}
	if sr, ok := t.inner.(connStateReporter); ok {
		return sr.State() == netplay.ConnDisconnected
	}
	return false
}

func (t *trackedTransport) harvestInbox() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.inboxHarvest {
		return
	}
	t.inboxHarvest = true
	rep, ok := t.inner.(netplay.InboxReporter)
	if !ok {
		return
	}
	stats := rep.InboxStats()
	if stats.UnreliableDropped > 0 {
		t.chanStatsLocked(netplay.ChannelUnreliable).lost += stats.UnreliableDropped
	}
	if stats.ReliableRefused > 0 {
		t.chanStatsLocked(netplay.ChannelReliableOrdered).lost += stats.ReliableRefused
	}
}

func (t *trackedTransport) snapshot() (map[netplay.Channel]channelTotals, []time.Duration) {
	t.harvestInbox()
	t.mu.Lock()
	defer t.mu.Unlock()
	chans := make(map[netplay.Channel]channelTotals, len(t.channels))
	for ch, st := range t.channels {
		chans[ch] = *st
	}
	rtts := slices.Clone(t.rtts)
	return chans, rtts
}

type runCollector struct {
	mu          sync.Mutex
	connected   int
	rejected    int
	dialErrors  int
	disconnects int
	handshakes  []time.Duration
	rtts        []time.Duration
	channels    map[netplay.Channel]*channelTotals
	rejects     map[string]int
}

func newRunCollector(clients int) *runCollector {
	return &runCollector{
		handshakes: make([]time.Duration, 0, clients),
		channels:   make(map[netplay.Channel]*channelTotals),
		rejects:    make(map[string]int),
	}
}

func (c *runCollector) addConnected(handshake time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.connected++
	if handshake >= 0 {
		c.handshakes = append(c.handshakes, handshake)
	}
}

func (c *runCollector) addReject(reason string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rejected++
	c.rejects[reason]++
}

func (c *runCollector) addDialError() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dialErrors++
}

func (c *runCollector) addDisconnect() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.disconnects++
}

func (c *runCollector) mergeTransport(chans map[netplay.Channel]channelTotals, rtts []time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for ch, st := range chans {
		dst := c.channels[ch]
		if dst == nil {
			dst = &channelTotals{}
			c.channels[ch] = dst
		}
		dst.sent += st.sent
		dst.received += st.received
		dst.lost += st.lost
		dst.bytesSent += st.bytesSent
		dst.bytesReceived += st.bytesReceived
	}
	c.rtts = append(c.rtts, rtts...)
}

// Run executes the load test configured by cfg using the named bot factory in
// scripts and returns the resulting deterministic Report.
func Run(ctx context.Context, cfg Config, scripts map[string]func(i int) Client) (Report, error) {
	return RunWith(ctx, cfg, scripts, Options{})
}

// RunWith executes the load test configured by cfg with optional hooks such as
// per-bot authentication tokens, custom dialers, or UDP server public keys.
func RunWith(ctx context.Context, cfg Config, scripts map[string]func(i int) Client, opts Options) (Report, error) {
	if err := cfg.Validate(); err != nil {
		return Report{}, err
	}
	factory := scripts[cfg.Script]
	if factory == nil {
		return Report{}, fmt.Errorf("loadtest: unknown script %q", cfg.Script)
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Second}
	}

	stepInterval := cfg.effectiveStepInterval()
	metricsInterval := cfg.effectiveMetricsInterval()
	schedule := RampUpSchedule(cfg.Clients, cfg.RampUp)

	runStart := nowFn()
	// stepCtx ends Duration after the last bot has left its ramp-up delay, so bots stop stepping then, while closeGate stays open until the final peak-load metrics scrape finishes so /metrics still observes active peers and rooms. The window is anchored on the bots' actual starts rather than on a fixed RampUp+Duration deadline from runStart: on a loaded machine a ramp-up timer can fire late, and a fixed deadline would then end the run before that bot dials, leaving it counted nowhere in ClientCounts.
	stepCtx, cancelStep := context.WithCancel(ctx)
	defer cancelStep()
	closeGate := make(chan struct{})
	var started sync.WaitGroup
	started.Add(cfg.Clients)
	go func() {
		allStarted := make(chan struct{})
		go func() {
			started.Wait()
			close(allStarted)
		}()
		select {
		case <-allStarted:
		case <-stepCtx.Done():
			return
		}
		timer := time.NewTimer(cfg.Duration)
		defer timer.Stop()
		select {
		case <-timer.C:
			cancelStep()
		case <-stepCtx.Done():
		}
	}()

	var (
		metricsMu     sync.Mutex
		metricsReport *ServerMetricsReport
		metricsDone   chan struct{}
	)
	if cfg.MetricsURL != "" {
		metricsReport = &ServerMetricsReport{URL: cfg.MetricsURL}
		metricsDone = make(chan struct{})
		go func() {
			defer close(metricsDone)
			recordScrape := func() {
				scrapeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				sample, err := scrapeMetrics(scrapeCtx, httpClient, cfg.MetricsURL)
				cancel()
				metricsMu.Lock()
				defer metricsMu.Unlock()
				if err != nil {
					metricsReport.ScrapeErrors++
					return
				}
				elapsed := nowFn().Sub(runStart)
				if elapsed < 0 {
					elapsed = 0
				}
				sample.Elapsed = elapsed.Truncate(time.Millisecond)
				metricsReport.Samples = append(metricsReport.Samples, sample)
			}
			ticker := time.NewTicker(metricsInterval)
			defer ticker.Stop()
			for {
				select {
				case <-stepCtx.Done():
					// Perform a final scrape while bots are still connected so short runs
					// always capture peak server metrics, unless the caller canceled ctx.
					if ctx.Err() == nil {
						recordScrape()
					}
					return
				case <-ticker.C:
					recordScrape()
				}
			}
		}()
	}

	col := newRunCollector(cfg.Clients)
	var wg sync.WaitGroup
	for i := range cfg.Clients {
		offset := schedule[i]
		wg.Add(1)
		go func(botIndex int, startDelay time.Duration) {
			defer wg.Done()
			// Only the caller's ctx cancels the ramp-up wait; the scenario window does not end until every bot has started.
			if startDelay > 0 {
				timer := time.NewTimer(startDelay)
				select {
				case <-ctx.Done():
					timer.Stop()
				case <-timer.C:
				}
			}
			started.Done()
			if ctx.Err() != nil {
				return
			}

			dialOpts := netplay.DialOptions{ClientVersion: cfg.ClientVersion}
			if opts.Token != nil {
				dialOpts.Token = opts.Token(botIndex)
			}
			if opts.ClientVersion != nil {
				if v := opts.ClientVersion(botIndex); v != "" {
					dialOpts.ClientVersion = v
				}
			}

			dialStart := nowFn()
			var (
				rawTx netplay.Transport
				err   error
			)
			if opts.Dial != nil {
				rawTx, err = opts.Dial(stepCtx, botIndex, cfg.Target, dialOpts)
			} else {
				rawTx, err = defaultDial(stepCtx, cfg.Target, cfg.UDPPublicKey, opts.UDPPublicKey, dialOpts)
			}
			handshake := nowFn().Sub(dialStart)
			if err != nil {
				if rej, ok := errors.AsType[*netplay.RejectError](err); ok {
					col.addReject(formatRejectReason(rej))
					return
				}
				// A dial the caller canceled is not an outcome; one still pending when the scenario window ends failed to connect within the run and counts as a dial error.
				if ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
					return
				}
				col.addDialError()
				return
			}
			col.addConnected(handshake)

			tracked := newTrackedTransport(rawTx, nowFn)
			bot := factory(botIndex)
			disconnectedEarly := false

			runStep := func() bool {
				err := bot.Step(stepCtx, tracked, nowFn())
				if err != nil {
					if stepCtx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
						return false
					}
					if errors.Is(err, netplay.ErrDisconnected) || errors.Is(err, netplay.ErrKicked) || errors.Is(err, netplay.ErrClosed) || tracked.isDisconnected() {
						disconnectedEarly = true
						return false
					}
				}
				if tracked.isDisconnected() && stepCtx.Err() == nil {
					disconnectedEarly = true
					return false
				}
				return true
			}

			if runStep() {
				ticker := time.NewTicker(stepInterval)
				defer ticker.Stop()
			loop:
				for {
					select {
					case <-stepCtx.Done():
						break loop
					case <-ticker.C:
						if !runStep() {
							break loop
						}
					}
				}
			}

			if disconnectedEarly {
				col.addDisconnect()
			} else {
				// Keep the session open until the final metrics scrape completes.
				select {
				case <-closeGate:
				case <-ctx.Done():
				}
			}

			chans, rtts := tracked.snapshot()
			_ = tracked.Close()
			col.mergeTransport(chans, rtts)
		}(i, offset)
	}

	// Wait until the scenario window expires or caller cancels ctx, wait for the
	// final peak-load metrics scrape to finish, then release bots to close.
	<-stepCtx.Done()
	if metricsDone != nil {
		<-metricsDone
	}
	close(closeGate)
	wg.Wait()

	col.mu.Lock()
	channels := make([]ChannelStats, 0, len(col.channels))
	for ch, st := range col.channels {
		channels = append(channels, ChannelStats{
			Channel:       ch.String(),
			Sent:          st.sent,
			Received:      st.received,
			Lost:          st.lost,
			BytesSent:     st.bytesSent,
			BytesReceived: st.bytesReceived,
		})
	}
	rejects := make([]RejectCount, 0, len(col.rejects))
	for reason, count := range col.rejects {
		rejects = append(rejects, RejectCount{Reason: reason, Count: count})
	}
	rep := Report{
		Version: ReportVersion,
		Target:  cfg.Target,
		Script:  cfg.Script,
		Clients: ClientCounts{
			Configured:  cfg.Clients,
			Connected:   col.connected,
			Rejected:    col.rejected,
			DialErrors:  col.dialErrors,
			Disconnects: col.disconnects,
		},
		RampUp:    cfg.RampUp,
		Duration:  cfg.Duration,
		Handshake: ComputeLatencySummary(col.handshakes),
		RTT:       ComputeLatencySummary(col.rtts),
		Channels:  channels,
		Rejects:   rejects,
	}
	col.mu.Unlock()

	if metricsReport != nil {
		metricsMu.Lock()
		rep.ServerMetrics = metricsReport
		metricsMu.Unlock()
	}

	return rep.normalized(), nil
}

func formatRejectReason(rej *netplay.RejectError) string {
	reason := strings.TrimSpace(rej.Reason)
	switch {
	case rej.Code != netplay.RejectUnspecified && reason != "":
		return rej.Code.String() + ": " + reason
	case reason != "":
		return reason
	case rej.Code != netplay.RejectUnspecified:
		return rej.Code.String()
	default:
		return "rejected"
	}
}

// RunCLI parses standard loadtest runner flags (-config, -out, -target,
// -udp-pubkey, -metrics-url, -clients, -duration, -ramp-up), runs the scenario
// with RunWith, and writes the deterministic YAML report to -out (or stdout
// when -out is empty or "-").
func RunCLI(ctx context.Context, args []string, scripts map[string]func(i int) Client, opts Options, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("loadtest", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath := fs.String("config", FileName, "path to loadtest.yaml")
	outPath := fs.String("out", "", "path to write the YAML report (empty or - writes YAML to stdout)")
	target := fs.String("target", "", "override target in loadtest.yaml")
	udpPubKey := fs.String("udp-pubkey", "", "override udpPublicKey in loadtest.yaml")
	metricsURL := fs.String("metrics-url", "", "override metricsURL in loadtest.yaml")
	clients := fs.Int("clients", 0, "override clients in loadtest.yaml when positive")
	duration := fs.Duration("duration", 0, "override duration in loadtest.yaml when positive")
	rampUp := fs.Duration("ramp-up", 0, "override rampUp in loadtest.yaml")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("loadtest: expected at most one config file argument, got %d", fs.NArg())
	}
	if fs.NArg() == 1 {
		*cfgPath = fs.Arg(0)
	}
	visited := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })

	cfg, err := LoadFile(*cfgPath)
	if err != nil {
		return err
	}
	if *target != "" {
		cfg.Target = *target
	}
	if *udpPubKey != "" {
		cfg.UDPPublicKey = *udpPubKey
	}
	if visited["metrics-url"] {
		cfg.MetricsURL = *metricsURL
	}
	if *clients < 0 {
		return fmt.Errorf("loadtest: -clients must be 0 or more, got %d", *clients)
	}
	if *duration < 0 {
		return fmt.Errorf("loadtest: -duration must be 0 or more, got %s", *duration)
	}
	if *clients > 0 {
		cfg.Clients = *clients
	}
	if *duration > 0 {
		cfg.Duration = *duration
	}
	if visited["ramp-up"] {
		cfg.RampUp = *rampUp
	}

	rep, err := RunWith(ctx, cfg, scripts, opts)
	if err != nil {
		return err
	}
	data, err := rep.Marshal()
	if err != nil {
		return err
	}
	if *outPath == "" || *outPath == "-" {
		if _, err := stdout.Write(data); err != nil {
			return err
		}
		fmt.Fprint(stderr, rep.Summary())
		return nil
	}
	if err := SaveReportFile(*outPath, rep); err != nil {
		return err
	}
	fmt.Fprint(stdout, rep.Summary())
	return nil
}

// Main is the entry point for a game project's cmd/loadtest binary. It binds
// os.Interrupt cancellation, calls RunCLI with os.Args[1:], and exits with
// status 1 on error.
func Main(scripts map[string]func(i int) Client, opts Options) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := RunCLI(ctx, os.Args[1:], scripts, opts, os.Stdout, os.Stderr); err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			os.Exit(1)
		}
	}
}
