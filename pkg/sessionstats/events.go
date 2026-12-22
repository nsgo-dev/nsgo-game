package sessionstats

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// EventLogVersion is the version every line of an event log declares in its "v" key.
const EventLogVersion = 1

// PositionEvent is the type of the events EventLog.Step records when EventLogOptions.SampleEvery and Sample are set.
const PositionEvent = "position"

// DefaultFlushBytes is the buffered size at which an EventLog writes its lines out when EventLogOptions.FlushBytes is zero or negative.
const DefaultFlushBytes = 64 << 10

// maxEventLineBytes bounds one line, newline included, that Record writes and ReadEvents accepts, so a corrupt file cannot make the reader buffer without limit.
const maxEventLineBytes = 1 << 20

// maxSessionLen bounds a session ID, which also names the file CreateEventLog writes.
const maxSessionLen = 64

// ErrEventLogClosed is returned by Record and Flush after Close.
var ErrEventLogClosed = errors.New("sessionstats: event log is closed")

// Event is one line of an event log: a game-defined event at a world position.
type Event struct {
	// Time is the game time since the log started, as the sum of the durations passed to EventLog.Step.
	Time time.Duration
	// Session identifies the play session the event belongs to.
	Session string
	// Type names the event, such as "death", "pickup" or PositionEvent.
	Type string
	// Pos is where the event happened, in world units.
	Pos math3d.Vec3
	// Fields holds the event's own data; ReadEvents decodes JSON numbers in it as float64.
	Fields map[string]any
}

// eventLine is an Event as one line of the file, in the documented key order.
type eventLine struct {
	V       int            `json:"v"`
	T       float64        `json:"t"`
	Session string         `json:"session"`
	Type    string         `json:"type"`
	X       float32        `json:"x"`
	Y       float32        `json:"y"`
	Z       float32        `json:"z"`
	Fields  map[string]any `json:"fields,omitempty"`
}

// EventLogOptions configures an EventLog.
type EventLogOptions struct {
	// Session is written on every line and names the file CreateEventLog creates: 1 to 64 ASCII letters, digits, '-' or '_'. Empty generates 32 random hexadecimal digits.
	Session string
	// FlushBytes is how many encoded bytes the log buffers before it writes them out; DefaultFlushBytes when zero or negative.
	FlushBytes int
	// SampleEvery is the game time between the PositionEvent samples Step records; zero or negative turns sampling off.
	SampleEvery time.Duration
	// Sample returns the position to sample, typically the player's, and false when there is none to record. Nil turns sampling off.
	Sample func() (math3d.Vec3, bool)
	// OnError receives, once, the first error writing the log out, from whichever call hit it, so a game can route it to its own error reporting; the log records nothing after it. It also receives the error for a sampled position that is not finite, which Step drops. It runs on the goroutine of that call, outside the log's lock.
	OnError func(error)
}

// EventLog buffers gameplay events as JSON Lines and writes them out when the buffer reaches EventLogOptions.FlushBytes and on Flush and Close. A nil *EventLog records nothing and does not allocate, so a game can keep its calls in place and create a log only in playtest builds. Its methods are safe for concurrent use.
type EventLog struct {
	mu          sync.Mutex
	w           io.Writer
	file        *os.File
	session     string
	flushBytes  int
	sampleEvery time.Duration
	sample      func() (math3d.Vec3, bool)
	onError     func(error)
	buf         bytes.Buffer
	enc         *json.Encoder
	now         time.Duration
	sinceSample time.Duration
	err         error
	reported    bool
	closed      bool
}

// NewEventLog returns a log that writes its lines to w. The caller keeps ownership of w: Close flushes the log but does not close w.
func NewEventLog(w io.Writer, opts EventLogOptions) (*EventLog, error) {
	if w == nil {
		return nil, errors.New("sessionstats: event log writer is nil")
	}
	return newEventLog(w, nil, opts)
}

// CreateEventLog creates dir if needed and a new file <session>.jsonl in it, such as in a directory under core.Scope.DataDir, and returns a log that writes to it. It refuses a file that already exists. Close closes the file.
func CreateEventLog(dir string, opts EventLogOptions) (*EventLog, error) {
	if dir == "" {
		return nil, errors.New("sessionstats: event log directory is empty")
	}
	session, err := eventSession(opts.Session)
	if err != nil {
		return nil, err
	}
	opts.Session = session
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("sessionstats: create event log directory: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, session+".jsonl"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return nil, fmt.Errorf("sessionstats: create event log: %w", err)
	}
	return newEventLog(f, f, opts)
}

func newEventLog(w io.Writer, f *os.File, opts EventLogOptions) (*EventLog, error) {
	session, err := eventSession(opts.Session)
	if err != nil {
		return nil, err
	}
	l := &EventLog{w: w, file: f, session: session, flushBytes: opts.FlushBytes, onError: opts.OnError}
	if l.flushBytes <= 0 {
		l.flushBytes = DefaultFlushBytes
	}
	if opts.SampleEvery > 0 && opts.Sample != nil {
		l.sampleEvery = opts.SampleEvery
		l.sample = opts.Sample
	}
	l.enc = json.NewEncoder(&l.buf)
	l.enc.SetEscapeHTML(false)
	return l, nil
}

// eventSession validates s, or generates a session ID when it is empty.
func eventSession(s string) (string, error) {
	if s == "" {
		var b [16]byte
		_, _ = rand.Read(b[:])
		return hex.EncodeToString(b[:]), nil
	}
	if !validSession(s) {
		return "", fmt.Errorf("sessionstats: session %q must be 1 to %d ASCII letters, digits, '-' or '_'", s, maxSessionLen)
	}
	return s, nil
}

func validSession(s string) bool {
	if s == "" || len(s) > maxSessionLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// Enabled reports whether the log still records: it is not nil, not closed and has not failed to write. Check it before building fields that cost something to compute.
func (l *EventLog) Enabled() bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.closed && l.err == nil
}

// Session returns the session ID on every line, or "" for a nil log.
func (l *EventLog) Session() string {
	if l == nil {
		return ""
	}
	return l.session
}

// Time returns the game time the next event is stamped with.
func (l *EventLog) Time() time.Duration {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.now
}

// Step advances the log's game time by dt, one frame or fixed step, and records a PositionEvent when a sample is due. It ignores non-positive durations, and after a long step it records one sample, not one per missed interval. While sampling is off it does not allocate.
func (l *EventLog) Step(dt time.Duration) {
	if l == nil || dt <= 0 {
		return
	}
	l.mu.Lock()
	l.now += dt
	if l.sample == nil || l.closed || l.err != nil {
		l.mu.Unlock()
		return
	}
	l.sinceSample += dt
	if l.sinceSample < l.sampleEvery {
		l.mu.Unlock()
		return
	}
	l.sinceSample %= l.sampleEvery
	sample := l.sample
	l.mu.Unlock()

	// Sample runs outside the lock so it may call back into the log.
	pos, ok := sample()
	if !ok {
		return
	}
	if !finite(pos.X) || !finite(pos.Y) || !finite(pos.Z) {
		if l.onError != nil {
			l.onError(fmt.Errorf("sessionstats: sampled position %v is not finite", pos))
		}
		return
	}
	// The only errors left are a write error, which Record has passed to OnError, and ErrEventLogClosed.
	_ = l.Record(PositionEvent, pos, nil)
}

// Record appends one event at the current game time. It returns an error, and records nothing, for an empty type, a position that is not finite, fields encoding/json cannot encode and a line longer than the 1 MiB ReadEvents accepts, and returns the write error when the buffer fills and writing it out fails. A nil log returns nil. The fields are encoded before Record returns, so the caller may reuse the map.
func (l *EventLog) Record(typ string, pos math3d.Vec3, fields map[string]any) error {
	if l == nil {
		return nil
	}
	if typ == "" {
		return errors.New("sessionstats: event type is empty")
	}
	if !finite(pos.X) || !finite(pos.Y) || !finite(pos.Z) {
		return fmt.Errorf("sessionstats: event %q position %v is not finite", typ, pos)
	}
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return ErrEventLogClosed
	}
	if l.err != nil {
		err := l.err
		l.mu.Unlock()
		return err
	}
	line := eventLine{V: EventLogVersion, T: l.now.Seconds(), Session: l.session, Type: typ, X: pos.X, Y: pos.Y, Z: pos.Z, Fields: fields}
	start := l.buf.Len()
	if err := l.enc.Encode(&line); err != nil {
		l.mu.Unlock()
		return fmt.Errorf("sessionstats: encode event %q: %w", typ, err)
	}
	// A line ReadEvents would refuse is dropped, so every log the writer produces reads back.
	if n := l.buf.Len() - start; n > maxEventLineBytes {
		l.buf.Truncate(start)
		l.mu.Unlock()
		return fmt.Errorf("sessionstats: event %q encodes to %d bytes, more than %d", typ, n, maxEventLineBytes)
	}
	var err error
	if l.buf.Len() >= l.flushBytes {
		err = l.flushLocked()
	}
	report := l.takeReportLocked()
	l.mu.Unlock()
	if report != nil {
		report(err)
	}
	return err
}

// Flush writes the buffered lines out. Call it when the app goes to the background or quits, as core.Scope.OnQuit does, since the system may end it without a Close. It returns the log's write error, if any, and ErrEventLogClosed after Close.
func (l *EventLog) Flush() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return ErrEventLogClosed
	}
	err := l.flushLocked()
	report := l.takeReportLocked()
	l.mu.Unlock()
	if report != nil {
		report(err)
	}
	return err
}

// Close flushes the log and closes the file CreateEventLog created. After it, Record and Flush return ErrEventLogClosed and Close returns nil.
func (l *EventLog) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	err := l.flushLocked()
	if l.file != nil {
		if cerr := l.file.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("sessionstats: close event log: %w", cerr)
			l.err = err
		}
	}
	report := l.takeReportLocked()
	l.mu.Unlock()
	if report != nil {
		report(err)
	}
	return err
}

// flushLocked writes the buffer out and keeps the first write error, after which the log drops what it buffered and records nothing.
func (l *EventLog) flushLocked() error {
	if l.err != nil {
		return l.err
	}
	if l.buf.Len() == 0 {
		return nil
	}
	_, err := l.w.Write(l.buf.Bytes())
	l.buf.Reset()
	if err != nil {
		l.err = fmt.Errorf("sessionstats: write event log: %w", err)
		return l.err
	}
	return nil
}

// takeReportLocked returns OnError the first time the log holds a write error, and nil otherwise.
func (l *EventLog) takeReportLocked() func(error) {
	if l.err == nil || l.reported {
		return nil
	}
	l.reported = true
	return l.onError
}

func finite(f float32) bool {
	return !math.IsNaN(float64(f)) && !math.IsInf(float64(f), 0)
}

// DecodeEvent decodes one line of an event log. It refuses a line whose "v" is not EventLogVersion, an unknown or missing key (only "fields" is optional), a session ID CreateEventLog would refuse, an empty type, a negative time and trailing data.
func DecodeEvent(line []byte) (Event, error) {
	ev, err := decodeEvent(line)
	if err != nil {
		return Event{}, fmt.Errorf("sessionstats: decode event: %w", err)
	}
	return ev, nil
}

func decodeEvent(line []byte) (Event, error) {
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	var raw struct {
		V       *int           `json:"v"`
		T       *float64       `json:"t"`
		Session string         `json:"session"`
		Type    string         `json:"type"`
		X       *float32       `json:"x"`
		Y       *float32       `json:"y"`
		Z       *float32       `json:"z"`
		Fields  map[string]any `json:"fields"`
	}
	if err := dec.Decode(&raw); err != nil {
		return Event{}, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return Event{}, errors.New("trailing data after the event")
	}
	switch {
	case raw.V == nil:
		return Event{}, errors.New(`missing "v"`)
	case *raw.V != EventLogVersion:
		return Event{}, fmt.Errorf(`"v" is %d, want %d`, *raw.V, EventLogVersion)
	case raw.T == nil:
		return Event{}, errors.New(`missing "t"`)
	// float64(math.MaxInt64) is 2^63, the first value a Duration cannot hold.
	case *raw.T < 0 || math.Round(*raw.T*float64(time.Second)) >= float64(math.MaxInt64):
		return Event{}, fmt.Errorf(`"t" %v is out of range`, *raw.T)
	case !validSession(raw.Session):
		return Event{}, fmt.Errorf(`"session" %q must be 1 to %d ASCII letters, digits, '-' or '_'`, raw.Session, maxSessionLen)
	case raw.Type == "":
		return Event{}, errors.New(`missing "type"`)
	case raw.X == nil || raw.Y == nil || raw.Z == nil:
		return Event{}, errors.New(`missing "x", "y" or "z"`)
	}
	return Event{
		Time:    time.Duration(math.Round(*raw.T * float64(time.Second))),
		Session: raw.Session,
		Type:    raw.Type,
		Pos:     math3d.Vec3{X: *raw.X, Y: *raw.Y, Z: *raw.Z},
		Fields:  raw.Fields,
	}, nil
}

// ReadEvents decodes every line of an event log with DecodeEvent, skipping blank lines, and names the line of the first it refuses.
func ReadEvents(r io.Reader) ([]Event, error) {
	if r == nil {
		return nil, errors.New("sessionstats: event log reader is nil")
	}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64<<10), maxEventLineBytes)
	var events []Event
	for n := 1; scanner.Scan(); n++ {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		ev, err := decodeEvent(line)
		if err != nil {
			return nil, fmt.Errorf("sessionstats: event log line %d: %w", n, err)
		}
		events = append(events, ev)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("sessionstats: read event log: %w", err)
	}
	return events, nil
}
