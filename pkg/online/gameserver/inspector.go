package gameserver

import (
	"bytes"
	"encoding/json"
	"net/http"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
)

// Inspector serves authenticated, read-only runtime inspection on an admin listener. It is intentionally a separate handler so a player-facing server never exposes profiling endpoints by accident. With an Authorizer, the operators of an operators file use it: a request without a valid session or token is refused with 401, and an operator without admin.PermServerRead (admin.PermServerPprof for the profiles) with 403, recorded in the audit log when the Authorizer is an *admin.Server. Without one, every route is refused with 401 unless Authorize allows the request.
type Inspector struct {
	// Authorizer authenticates operators, such as the *admin.Server of the game server's admin listener. When set, Authorize is not used.
	Authorizer admin.Authorizer
	// Authorize decides whether an admin request may proceed when Authorizer is nil. A nil Authorize denies every request.
	Authorize func(*http.Request) bool
	// Provider, when set, adds the /admin/v1/matches, /admin/v1/rooms and /admin/v1/peers views. Without it those routes answer 404.
	Provider InspectProvider
	// Pprof adds the /admin/v1/pprof/ routes. It is off by default, so a handler mounted only for its JSON views serves no profiles.
	Pprof bool
}

// InspectProvider supplies the match, room and peer lists an Inspector serves. The application implements it over its own server state; each method is called once per request and must return a snapshot without holding a match's lock across the response.
type InspectProvider interface {
	Matches() []InspectMatch
	Rooms() []InspectRoom
	Peers() []InspectPeer
}

// InspectMatch is one match the server runs, as /admin/v1/matches lists it: its name, its tick rate in ticks per second, the ticks it has run and how many of them overran their budget.
type InspectMatch struct {
	Name     string `json:"name"`
	Rate     int    `json:"rate"`
	Ticks    uint64 `json:"ticks"`
	Overruns uint64 `json:"overruns"`
}

// InspectRoom is one room the server hosts, as /admin/v1/rooms lists it: its ID, its state, its member count and when it was created.
type InspectRoom struct {
	ID      uint64    `json:"id"`
	State   string    `json:"state"`
	Members int       `json:"members"`
	Created time.Time `json:"created"`
}

// InspectPeer is one connected peer, as /admin/v1/peers lists it: its ID, the room it is in and how many messages wait in its inbox.
type InspectPeer struct {
	ID    uint64 `json:"id"`
	Room  uint64 `json:"room"`
	Inbox int    `json:"inbox"`
}

// RuntimeInfo is a point-in-time process health snapshot.
type RuntimeInfo struct {
	Goroutines int    `json:"goroutines"`
	HeapBytes  uint64 `json:"heapBytes"`
	HeapInUse  uint64 `json:"heapInUse"`
	NumGC      uint32 `json:"numGC"`
	// GCPauseTotalNs is the cumulative stop-the-world pause time since the process started.
	GCPauseTotalNs uint64 `json:"gcPauseTotalNs"`
}

// maxCPUProfileSeconds bounds /admin/v1/pprof/profile so one request cannot keep the CPU profiler, which only one caller can hold at a time, busy indefinitely.
const maxCPUProfileSeconds = 300

// NewInspector returns an authenticated admin inspection handler with the runtime view only; set Provider for the match, room and peer views and Pprof for profiles.
func NewInspector(authorize func(*http.Request) bool) *Inspector {
	return &Inspector{Authorize: authorize}
}

// NewOperatorInspector returns an inspection handler for the operators a, such as an *admin.Server, authenticates, with the runtime view only; set Provider for the match, room and peer views and Pprof for profiles.
func NewOperatorInspector(a admin.Authorizer) *Inspector {
	return &Inspector{Authorizer: a}
}

func (i *Inspector) allowed(r *http.Request) bool {
	return i != nil && i.Authorize != nil && i.Authorize(r)
}

// ServeHTTP exposes GET /admin/v1/runtime, /admin/v1/matches, /admin/v1/rooms and /admin/v1/peers (with a Provider) and /admin/v1/pprof/* (with Pprof). Each request reads the runtime and the Provider afresh.
func (i *Inspector) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if i != nil && i.Authorizer != nil {
		perm := admin.PermServerRead
		if strings.HasPrefix(r.URL.Path, "/admin/v1/pprof/") {
			perm = admin.PermServerPprof
		}
		if _, ok := admin.Require(i.Authorizer, w, r, perm); !ok {
			return
		}
	} else if !i.allowed(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch p := r.URL.Path; {
	case p == "/admin/v1/runtime":
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		writeJSON(w, RuntimeInfo{Goroutines: runtime.NumGoroutine(), HeapBytes: m.HeapAlloc, HeapInUse: m.HeapInuse, NumGC: m.NumGC, GCPauseTotalNs: m.PauseTotalNs})
	case p == "/admin/v1/matches" && i.Provider != nil:
		writeJSON(w, i.Provider.Matches())
	case p == "/admin/v1/rooms" && i.Provider != nil:
		writeJSON(w, i.Provider.Rooms())
	case p == "/admin/v1/peers" && i.Provider != nil:
		writeJSON(w, i.Provider.Peers())
	case p == "/admin/v1/pprof/profile" && i.Pprof:
		serveCPUProfile(w, r)
	case strings.HasPrefix(p, "/admin/v1/pprof/") && i.Pprof:
		serveProfile(w, r, strings.TrimPrefix(p, "/admin/v1/pprof/"))
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// serveProfile writes the runtime/pprof profile called name, such as goroutine, heap or mutex.
func serveProfile(w http.ResponseWriter, r *http.Request, name string) {
	if name == "" || strings.ContainsAny(name, "/\\") {
		http.NotFound(w, r)
		return
	}
	profile := pprof.Lookup(name)
	if profile == nil {
		http.NotFound(w, r)
		return
	}
	// debug=0 (the default) writes the gzipped protobuf that go tool pprof reads; debug>0 writes the legacy text form, as net/http/pprof does.
	debug, err := strconv.Atoi(r.URL.Query().Get("debug"))
	if err != nil || debug < 0 {
		debug = 0
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if debug > 0 {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	}
	_ = profile.WriteTo(w, debug)
}

// serveCPUProfile records a CPU profile for ?seconds=N (default 30, at most maxCPUProfileSeconds) and writes it in the protobuf form go tool pprof reads, as net/http/pprof's /debug/pprof/profile does. It answers 409 while another CPU profile is running and writes nothing when the client goes away first.
func serveCPUProfile(w http.ResponseWriter, r *http.Request) {
	seconds := 30
	if s := r.URL.Query().Get("seconds"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > maxCPUProfileSeconds {
			http.Error(w, "seconds must be an integer from 1 to "+strconv.Itoa(maxCPUProfileSeconds), http.StatusBadRequest)
			return
		}
		seconds = n
	}
	var buf bytes.Buffer
	if err := pprof.StartCPUProfile(&buf); err != nil {
		http.Error(w, "CPU profiling is already running", http.StatusConflict)
		return
	}
	t := time.NewTimer(time.Duration(seconds) * time.Second)
	select {
	case <-t.C:
	case <-r.Context().Done():
	}
	t.Stop()
	pprof.StopCPUProfile()
	if r.Context().Err() != nil {
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="profile"`)
	_, _ = w.Write(buf.Bytes())
}
