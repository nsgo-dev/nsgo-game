package netplay

import (
	"fmt"
	"math"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

// DefaultMaxTrackedPreAuthIPs is the default cap on per-IP token buckets kept
// by a server transport's pre-auth limiter when PreAuthLimits.MaxTrackedIPs is
// zero or negative.
const DefaultMaxTrackedPreAuthIPs = 16384

const reasonTooManyConns = "too many connections"

// PreAuthLimits bounds pre-authentication handshake and upgrade traffic on
// WebSocketServer, UDPServer, and WebTransportServer before Auth.Verify or
// expensive cryptographic work runs. Zero values leave that bound disabled
// unless noted.
type PreAuthLimits struct {
	// HandshakesPerSecondPerIP is the sustained handshake/upgrade rate allowed
	// per canonical client IP (honoring Auth.TrustedProxies on WebSocketServer
	// and WebTransportServer). On UDPServer this applies after the stateless
	// address cookie succeeds, so spoofed source addresses cannot exhaust a
	// legitimate peer's bucket.
	HandshakesPerSecondPerIP float64
	// BurstHandshakesPerIP is the per-IP token-bucket burst size; defaults to
	// max(1, HandshakesPerSecondPerIP) when HandshakesPerSecondPerIP > 0 and
	// BurstHandshakesPerIP <= 0.
	BurstHandshakesPerIP float64
	// MaxConcurrentHandshakes caps total in-flight pre-auth handshakes across
	// all IPs (connections or sessions that have not yet finished admission).
	MaxConcurrentHandshakes int
	// MaxActivePerIP caps simultaneous connected peers from one canonical
	// client IP.
	MaxActivePerIP int
	// BannedIPs lists initial IP addresses or CIDR prefixes (such as
	// "203.0.113.5", "198.51.100.0/24", or "2001:db8::/32") whose handshakes
	// are refused before authentication. Invalid IPs, invalid CIDRs, or zoned
	// IPv6 addresses make the server constructor return an error.
	BannedIPs []string
	// MaxTrackedIPs caps the number of per-IP token-bucket entries retained at
	// once so an IP-rotation flood cannot grow memory without bound; zero or
	// negative uses DefaultMaxTrackedPreAuthIPs.
	MaxTrackedIPs int
}

// Validate checks that l contains only finite non-negative rates, non-negative
// caps, and syntactically valid IP/CIDR entries in BannedIPs.
func (l PreAuthLimits) Validate() error {
	if math.IsNaN(l.HandshakesPerSecondPerIP) || math.IsInf(l.HandshakesPerSecondPerIP, 0) || l.HandshakesPerSecondPerIP < 0 {
		return fmt.Errorf("net: invalid PreAuth.HandshakesPerSecondPerIP %v", l.HandshakesPerSecondPerIP)
	}
	if math.IsNaN(l.BurstHandshakesPerIP) || math.IsInf(l.BurstHandshakesPerIP, 0) || l.BurstHandshakesPerIP < 0 {
		return fmt.Errorf("net: invalid PreAuth.BurstHandshakesPerIP %v", l.BurstHandshakesPerIP)
	}
	if l.MaxConcurrentHandshakes < 0 {
		return fmt.Errorf("net: invalid PreAuth.MaxConcurrentHandshakes %d", l.MaxConcurrentHandshakes)
	}
	if l.MaxActivePerIP < 0 {
		return fmt.Errorf("net: invalid PreAuth.MaxActivePerIP %d", l.MaxActivePerIP)
	}
	if l.MaxTrackedIPs < 0 {
		return fmt.Errorf("net: invalid PreAuth.MaxTrackedIPs %d", l.MaxTrackedIPs)
	}
	for _, raw := range l.BannedIPs {
		if _, _, err := parseBanEntry(raw); err != nil {
			return err
		}
	}
	return nil
}

// PreAuthStats reports pre-authentication throttling and ban counters for a
// server transport.
type PreAuthStats struct {
	// ActiveHandshakes is the current number of in-flight pre-auth handshakes.
	ActiveHandshakes int
	// RateLimited counts handshakes rejected by HandshakesPerSecondPerIP.
	RateLimited uint64
	// ConcurrentLimited counts handshakes rejected because MaxConcurrentHandshakes was full.
	ConcurrentLimited uint64
	// ActivePerIPLimited counts handshakes rejected because MaxActivePerIP was reached.
	ActivePerIPLimited uint64
	// Banned counts handshakes rejected by the IP/CIDR banlist.
	Banned uint64
}

type preAuthVerdict uint8

const (
	preAuthAllow preAuthVerdict = iota
	preAuthBanned
	preAuthRateLimited
	preAuthConcurrentLimit
	preAuthActiveLimit
)

const preAuthEvictSample = 8

type preAuthBucket struct {
	ip     netip.Addr
	tokens float64
	last   time.Time
	prev   *preAuthBucket
	next   *preAuthBucket
}

type preAuthLimiter struct {
	mu                sync.Mutex
	nowFn             func() time.Time
	limits            PreAuthLimits
	bannedExact       map[netip.Addr]struct{}
	bannedPrefixes    []netip.Prefix
	buckets           map[netip.Addr]*preAuthBucket
	bucketHead        *preAuthBucket // oldest / LRU bucket
	bucketTail        *preAuthBucket // newest / MRU bucket
	activeByIP        map[netip.Addr]int
	activeHandshakes  int
	rateLimited       uint64
	concurrentLimited uint64
	activePerIPLimit  uint64
	banned            uint64
}

func newPreAuthLimiter(l PreAuthLimits, nowFn func() time.Time) *preAuthLimiter {
	p := &preAuthLimiter{
		nowFn:       nowFn,
		limits:      l,
		bannedExact: make(map[netip.Addr]struct{}),
		buckets:     make(map[netip.Addr]*preAuthBucket),
		activeByIP:  make(map[netip.Addr]int),
	}
	for _, raw := range l.BannedIPs {
		_ = p.banLocked(raw)
	}
	return p
}

func (p *preAuthLimiter) now() time.Time {
	if p.nowFn != nil {
		return p.nowFn()
	}
	return time.Now()
}

func canonicalPreAuthIP(addr netip.Addr) netip.Addr {
	if !addr.IsValid() {
		return netip.Addr{}
	}
	return addr.WithZone("").Unmap()
}

// parseBanEntry parses a single IP address or CIDR prefix into a canonical
// masked prefix. isExact is true for a single-host entry (/32 IPv4 or /128 IPv6).
func parseBanEntry(raw string) (prefix netip.Prefix, isExact bool, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return netip.Prefix{}, false, fmt.Errorf("net: invalid ban entry %q", raw)
	}
	if strings.Contains(s, "/") {
		p, perr := netip.ParsePrefix(s)
		if perr != nil {
			return netip.Prefix{}, false, fmt.Errorf("net: invalid ban CIDR %q: %w", raw, perr)
		}
		if addr := p.Addr(); addr.Is4In6() && p.Bits() >= 96 {
			p = netip.PrefixFrom(addr.Unmap(), p.Bits()-96)
		}
		p = p.Masked()
		return p, p.Bits() == p.Addr().BitLen(), nil
	}
	addr, aerr := netip.ParseAddr(s)
	if aerr != nil || addr.Zone() != "" {
		return netip.Prefix{}, false, fmt.Errorf("net: invalid ban IP %q", raw)
	}
	addr = addr.Unmap()
	return netip.PrefixFrom(addr, addr.BitLen()), true, nil
}

func (p *preAuthLimiter) banLocked(raw string) error {
	prefix, isExact, err := parseBanEntry(raw)
	if err != nil {
		return err
	}
	if isExact {
		p.bannedExact[prefix.Addr()] = struct{}{}
		return nil
	}
	if !slices.Contains(p.bannedPrefixes, prefix) {
		p.bannedPrefixes = append(p.bannedPrefixes, prefix)
	}
	return nil
}

func (p *preAuthLimiter) ban(raw string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.banLocked(raw)
}

func (p *preAuthLimiter) unban(raw string) error {
	prefix, isExact, err := parseBanEntry(raw)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if isExact {
		delete(p.bannedExact, prefix.Addr())
		return nil
	}
	for i, existing := range p.bannedPrefixes {
		if existing == prefix {
			p.bannedPrefixes = slices.Delete(p.bannedPrefixes, i, i+1)
			return nil
		}
	}
	return nil
}

func (p *preAuthLimiter) isBannedLocked(ip netip.Addr) bool {
	if !ip.IsValid() {
		return false
	}
	if _, ok := p.bannedExact[ip]; ok {
		return true
	}
	for _, pref := range p.bannedPrefixes {
		if pref.Contains(ip) {
			return true
		}
	}
	return false
}

func (p *preAuthLimiter) isBanned(addr netip.Addr) bool {
	ip := canonicalPreAuthIP(addr)
	if !ip.IsValid() {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.isBannedLocked(ip)
}

// checkBanned checks the banlist and increments the Banned counter on a match.
func (p *preAuthLimiter) checkBanned(addr netip.Addr) bool {
	ip := canonicalPreAuthIP(addr)
	if !ip.IsValid() {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.isBannedLocked(ip) {
		p.banned++
		return true
	}
	return false
}

// setLimits updates rate, concurrency, and active-per-IP caps, merges any
// BannedIPs entries into the dynamic banlist, and trims excess per-IP buckets
// if MaxTrackedIPs was lowered.
func (p *preAuthLimiter) setLimits(l PreAuthLimits) error {
	if err := l.Validate(); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.limits = l
	for _, raw := range l.BannedIPs {
		_ = p.banLocked(raw)
	}
	capLimit := p.maxTrackedLocked()
	if len(p.buckets) > capLimit {
		now := p.now()
		rate := p.limits.HandshakesPerSecondPerIP
		burst := p.burstLocked()
		for len(p.buckets) > capLimit {
			p.evictOneBucketLocked(now, rate, burst)
		}
	}
	return nil
}

func (p *preAuthLimiter) maxTrackedLocked() int {
	if p.limits.MaxTrackedIPs > 0 {
		return p.limits.MaxTrackedIPs
	}
	return DefaultMaxTrackedPreAuthIPs
}

func (p *preAuthLimiter) burstLocked() float64 {
	if b := p.limits.BurstHandshakesPerIP; b > 0 && !math.IsNaN(b) && !math.IsInf(b, 0) {
		return b
	}
	if r := p.limits.HandshakesPerSecondPerIP; r > 0 && !math.IsNaN(r) && !math.IsInf(r, 0) {
		return max(1.0, r)
	}
	return 0
}

// tryAcquireSlot reserves one global MaxConcurrentHandshakes slot without
// checking per-IP state (used when the real client IP sits behind a trusted
// proxy and cannot be known until HTTP headers are read).
func (p *preAuthLimiter) tryAcquireSlot() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.limits.MaxConcurrentHandshakes > 0 && p.activeHandshakes >= p.limits.MaxConcurrentHandshakes {
		p.concurrentLimited++
		return false
	}
	p.activeHandshakes++
	return true
}

func (p *preAuthLimiter) releaseSlot() {
	p.mu.Lock()
	if p.activeHandshakes > 0 {
		p.activeHandshakes--
	}
	p.mu.Unlock()
}

// tryBeginHandshake atomically enforces the banlist, per-IP active cap, per-IP
// handshake token bucket, and global MaxConcurrentHandshakes cap. When it
// returns preAuthAllow, the caller owns one active handshake slot and must call
// releaseSlot once the handshake completes or fails.
func (p *preAuthLimiter) tryBeginHandshake(addr netip.Addr) preAuthVerdict {
	ip := canonicalPreAuthIP(addr)
	p.mu.Lock()
	defer p.mu.Unlock()

	if ip.IsValid() && p.isBannedLocked(ip) {
		p.banned++
		return preAuthBanned
	}
	if ip.IsValid() && p.limits.MaxActivePerIP > 0 && p.activeByIP[ip] >= p.limits.MaxActivePerIP {
		p.activePerIPLimit++
		return preAuthActiveLimit
	}

	var bucket *preAuthBucket
	if ip.IsValid() && p.limits.HandshakesPerSecondPerIP > 0 {
		now := p.now()
		bucket = p.bucketLocked(ip, now)
		if bucket.tokens < 1 {
			p.rateLimited++
			return preAuthRateLimited
		}
	}

	if p.limits.MaxConcurrentHandshakes > 0 && p.activeHandshakes >= p.limits.MaxConcurrentHandshakes {
		p.concurrentLimited++
		return preAuthConcurrentLimit
	}

	if bucket != nil {
		bucket.tokens--
	}
	p.activeHandshakes++
	return preAuthAllow
}

// checkResolvedClient enforces the banlist, per-IP active cap, and per-IP
// handshake token bucket for a connection that already holds a global slot
// (used after resolving Forwarded/X-Forwarded-For from a trusted proxy).
func (p *preAuthLimiter) checkResolvedClient(addr netip.Addr) preAuthVerdict {
	ip := canonicalPreAuthIP(addr)
	p.mu.Lock()
	defer p.mu.Unlock()

	if ip.IsValid() && p.isBannedLocked(ip) {
		p.banned++
		return preAuthBanned
	}
	if ip.IsValid() && p.limits.MaxActivePerIP > 0 && p.activeByIP[ip] >= p.limits.MaxActivePerIP {
		p.activePerIPLimit++
		return preAuthActiveLimit
	}
	if ip.IsValid() && p.limits.HandshakesPerSecondPerIP > 0 {
		now := p.now()
		bucket := p.bucketLocked(ip, now)
		if bucket.tokens < 1 {
			p.rateLimited++
			return preAuthRateLimited
		}
		bucket.tokens--
	}
	return preAuthAllow
}

func (p *preAuthLimiter) bucketLocked(ip netip.Addr, now time.Time) *preAuthBucket {
	burst := p.burstLocked()
	rate := p.limits.HandshakesPerSecondPerIP
	if b, ok := p.buckets[ip]; ok {
		elapsed := now.Sub(b.last).Seconds()
		if elapsed > 0 {
			b.tokens += rate * elapsed
			if b.tokens > burst {
				b.tokens = burst
			}
			b.last = now
		}
		p.moveBucketToTailLocked(b)
		return b
	}
	if capLimit := p.maxTrackedLocked(); len(p.buckets) >= capLimit {
		p.evictOneBucketLocked(now, rate, burst)
	}
	b := &preAuthBucket{ip: ip, tokens: burst, last: now}
	p.buckets[ip] = b
	p.appendBucketLocked(b)
	return b
}

func (p *preAuthLimiter) appendBucketLocked(b *preAuthBucket) {
	b.prev = p.bucketTail
	b.next = nil
	if p.bucketTail != nil {
		p.bucketTail.next = b
	} else {
		p.bucketHead = b
	}
	p.bucketTail = b
}

func (p *preAuthLimiter) moveBucketToTailLocked(b *preAuthBucket) {
	if b == p.bucketTail {
		return
	}
	if b.prev != nil {
		b.prev.next = b.next
	} else {
		p.bucketHead = b.next
	}
	if b.next != nil {
		b.next.prev = b.prev
	}
	b.prev = p.bucketTail
	b.next = nil
	if p.bucketTail != nil {
		p.bucketTail.next = b
	} else {
		p.bucketHead = b
	}
	p.bucketTail = b
}

func (p *preAuthLimiter) removeBucketLocked(b *preAuthBucket) {
	if b == nil {
		return
	}
	if b.prev != nil {
		b.prev.next = b.next
	} else {
		p.bucketHead = b.next
	}
	if b.next != nil {
		b.next.prev = b.prev
	} else {
		p.bucketTail = b.prev
	}
	b.prev = nil
	b.next = nil
	delete(p.buckets, b.ip)
}

// evictOneBucketLocked runs in O(1) bounded time by scanning at most
// preAuthEvictSample oldest entries from the LRU head, preferring an idle full
// bucket and falling back to the LRU head.
func (p *preAuthLimiter) evictOneBucketLocked(now time.Time, rate, burst float64) {
	if p.bucketHead == nil {
		return
	}
	cur := p.bucketHead
	for checked := 0; cur != nil && checked < preAuthEvictSample; checked++ {
		if rate > 0 {
			elapsed := now.Sub(cur.last).Seconds()
			if elapsed > 0 && cur.tokens+rate*elapsed >= burst {
				p.removeBucketLocked(cur)
				return
			}
		}
		cur = cur.next
	}
	p.removeBucketLocked(p.bucketHead)
}

// canAdmitActive checks whether addr is below MaxActivePerIP. When at or above
// the cap it increments ActivePerIPLimited and returns false.
func (p *preAuthLimiter) canAdmitActive(addr netip.Addr) bool {
	ip := canonicalPreAuthIP(addr)
	if !ip.IsValid() {
		return true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.limits.MaxActivePerIP > 0 && p.activeByIP[ip] >= p.limits.MaxActivePerIP {
		p.activePerIPLimit++
		return false
	}
	return true
}

func (p *preAuthLimiter) addActive(addr netip.Addr) {
	ip := canonicalPreAuthIP(addr)
	if !ip.IsValid() {
		return
	}
	p.mu.Lock()
	p.activeByIP[ip]++
	p.mu.Unlock()
}

func (p *preAuthLimiter) removeActive(addr netip.Addr) {
	ip := canonicalPreAuthIP(addr)
	if !ip.IsValid() {
		return
	}
	p.mu.Lock()
	if n := p.activeByIP[ip]; n <= 1 {
		delete(p.activeByIP, ip)
	} else {
		p.activeByIP[ip] = n - 1
	}
	p.mu.Unlock()
}

func (p *preAuthLimiter) stats() PreAuthStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return PreAuthStats{
		ActiveHandshakes:   p.activeHandshakes,
		RateLimited:        p.rateLimited,
		ConcurrentLimited:  p.concurrentLimited,
		ActivePerIPLimited: p.activePerIPLimit,
		Banned:             p.banned,
	}
}
