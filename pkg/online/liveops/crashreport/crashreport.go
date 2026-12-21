// Package crashreport is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package crashreport holds the JSON/YAML schema, built-in PII scrubber,
// release-safe diagnostic collectors and offline bundle exporter shared by the
// client-side liveops.CrashReporter and the server-side gameserver.Panic report.
// It imports no NSGo package, so a headless dedicated server links it without
// pulling in the windowing layer.
package crashreport

import (
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/replay"
)

// StepRecord describes one recorded step in a CrashReporter's fixed-size ring buffer.
type StepRecord struct {
	// Step is the 1-based monotonic step counter assigned when the step was recorded.
	Step uint64 `json:"step" yaml:"step"`
	// DT is the fixed simulation step duration passed to RecordStep or Loop.Update.
	DT time.Duration `json:"dt" yaml:"dt"`
	// Summary is an optional short label describing what ran in the step.
	Summary string `json:"summary,omitempty" yaml:"summary,omitempty"`
	// Data holds optional structured context attached to the step.
	Data any `json:"data,omitempty" yaml:"data,omitempty"`
}

// LogLine is one release-safe diagnostic log entry captured before a crash.
type LogLine struct {
	// Time is when the log entry was recorded, or zero when omitted.
	Time time.Time `json:"time,omitempty" yaml:"time,omitempty"`
	// Level is an optional short severity label such as "info", "warn" or "error".
	Level string `json:"level,omitempty" yaml:"level,omitempty"`
	// Category is an optional subsystem label such as "render", "audio" or "net".
	Category string `json:"category,omitempty" yaml:"category,omitempty"`
	// Message is the log message text.
	Message string `json:"message" yaml:"message"`
}

// GPUAdapter identifies the active graphics API and GPU adapter reported at runtime.
type GPUAdapter struct {
	// API is the graphics API name (for example "metal", "vulkan", "d3d12", "opengl", "webgpu", "software").
	API string `json:"api,omitempty" yaml:"api,omitempty"`
	// Vendor is the GPU vendor string when exposed by the backend.
	Vendor string `json:"vendor,omitempty" yaml:"vendor,omitempty"`
	// Architecture is the GPU architecture string when exposed by the backend.
	Architecture string `json:"architecture,omitempty" yaml:"architecture,omitempty"`
	// Description is the adapter model or driver description when exposed by the backend.
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
}

// IsZero reports whether all GPUAdapter fields are empty.
func (g GPUAdapter) IsZero() bool {
	return g.API == "" && g.Vendor == "" && g.Architecture == "" && g.Description == ""
}

// Environment describes the OS, CPU, Go runtime, build info and GPU adapter at crash time.
type Environment struct {
	// OS is runtime.GOOS.
	OS string `json:"os,omitempty" yaml:"os,omitempty"`
	// Arch is runtime.GOARCH.
	Arch string `json:"arch,omitempty" yaml:"arch,omitempty"`
	// NumCPU is runtime.NumCPU().
	NumCPU int `json:"num_cpu,omitempty" yaml:"num_cpu,omitempty"`
	// GoVersion is runtime.Version().
	GoVersion string `json:"go_version,omitempty" yaml:"go_version,omitempty"`
	// MainPath is the Go main module path from runtime/debug.ReadBuildInfo.
	MainPath string `json:"main_path,omitempty" yaml:"main_path,omitempty"`
	// MainVersion is the Go main module version from runtime/debug.ReadBuildInfo.
	MainVersion string `json:"main_version,omitempty" yaml:"main_version,omitempty"`
	// VCSRevision is the VCS commit revision embedded by the Go toolchain, when available.
	VCSRevision string `json:"vcs_revision,omitempty" yaml:"vcs_revision,omitempty"`
	// VCSTime is the VCS commit timestamp embedded by the Go toolchain, when available.
	VCSTime string `json:"vcs_time,omitempty" yaml:"vcs_time,omitempty"`
	// VCSModified reports whether the binary was built with uncommitted changes.
	VCSModified bool `json:"vcs_modified,omitempty" yaml:"vcs_modified,omitempty"`
	// BuildTags records build tags embedded in build info (for example "release").
	BuildTags string `json:"build_tags,omitempty" yaml:"build_tags,omitempty"`
	// GPU holds the active GPU adapter metadata when provided by the caller.
	GPU *GPUAdapter `json:"gpu,omitempty" yaml:"gpu,omitempty"`
}

// Clone returns a deep copy of e, or nil when e is nil.
func (e *Environment) Clone() *Environment {
	if e == nil {
		return nil
	}
	cp := *e
	if e.GPU != nil {
		g := *e.GPU
		cp.GPU = &g
	}
	return &cp
}

// CrashReport is a JSON-marshalable snapshot built when a guarded callback panics.
type CrashReport struct {
	// Timestamp is when the panic was caught, from CrashOptions.Now or time.Now.
	Timestamp time.Time `json:"timestamp" yaml:"timestamp,omitempty"`
	// Panic is the raw value returned by recover. When marshaled to JSON, an error that does not implement json.Marshaler or encoding.TextMarshaler, or any non-JSON-marshalable value, is encoded as its string message.
	Panic any `json:"panic,omitempty" yaml:"panic,omitempty"`
	// Message is fmt.Sprint(Panic).
	Message string `json:"message" yaml:"message"`
	// Stack is the goroutine stack trace captured at recovery via runtime/debug.Stack.
	Stack string `json:"stack" yaml:"stack,omitempty"`
	// Step is the reporter's monotonic step counter at the time of the crash.
	Step uint64 `json:"step" yaml:"step"`
	// LastSteps holds the buffered steps in chronological order, oldest to newest.
	LastSteps []StepRecord `json:"last_steps,omitempty" yaml:"last_steps,omitempty"`
	// State is the optional snapshot returned by CrashOptions.CaptureState.
	State any `json:"state,omitempty" yaml:"state,omitempty"`
	// Metadata holds a copy of the reporter's metadata key-value pairs (such as app version, target OS or scene name).
	Metadata map[string]string `json:"metadata,omitempty" yaml:"metadata,omitempty"`
	// Logs holds recent release-safe diagnostic log lines in chronological order, oldest to newest.
	Logs []LogLine `json:"logs,omitempty" yaml:"logs,omitempty"`
	// Environment holds OS, CPU, build-info and GPU adapter diagnostics captured at crash time.
	Environment *Environment `json:"environment,omitempty" yaml:"environment,omitempty"`
	// ReplayTail holds an optional rolling last-N-ticks replay recording for deterministic crash reproduction.
	ReplayTail *replay.Recording `json:"replay_tail,omitempty" yaml:"-"`
}

// Clone returns a deep copy of r's maps, slices, pointer fields and nested
// State/Panic/LastSteps Data values so scrubbing or exporting does not mutate
// the caller's CrashReport.
func (r CrashReport) Clone() CrashReport {
	out := r
	out.Panic = cloneValue(r.Panic, 0)
	if len(r.LastSteps) > 0 {
		out.LastSteps = make([]StepRecord, len(r.LastSteps))
		for i, st := range r.LastSteps {
			st.Data = cloneValue(st.Data, 0)
			out.LastSteps[i] = st
		}
	} else {
		out.LastSteps = nil
	}
	out.State = cloneValue(r.State, 0)
	out.Metadata = maps.Clone(r.Metadata)
	out.Logs = slices.Clone(r.Logs)
	out.Environment = r.Environment.Clone()
	out.ReplayTail = r.ReplayTail.Clone()
	return out
}

const maxCloneDepth = 32

func cloneValue(v any, depth int) any {
	if isTypedNil(v) {
		return nil
	}
	if depth >= maxCloneDepth {
		return v
	}
	switch x := v.(type) {
	case string, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, time.Time, time.Duration:
		return x
	case error:
		return x
	case map[string]string:
		return maps.Clone(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = cloneValue(val, depth+1)
		}
		return out
	case []string:
		return slices.Clone(x)
	case []any:
		out := make([]any, len(x))
		for i, elem := range x {
			out[i] = cloneValue(elem, depth+1)
		}
		return out
	}

	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Map:
		out := reflect.MakeMapWithSize(rv.Type(), rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			val := cloneValue(iter.Value().Interface(), depth+1)
			if val == nil {
				out.SetMapIndex(iter.Key(), reflect.Zero(rv.Type().Elem()))
			} else if cv := reflect.ValueOf(val); cv.Type().AssignableTo(rv.Type().Elem()) {
				out.SetMapIndex(iter.Key(), cv)
			} else {
				out.SetMapIndex(iter.Key(), iter.Value())
			}
		}
		return out.Interface()
	case reflect.Slice:
		out := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
		for i := range rv.Len() {
			val := cloneValue(rv.Index(i).Interface(), depth+1)
			if val == nil {
				continue
			}
			if cv := reflect.ValueOf(val); cv.Type().AssignableTo(rv.Type().Elem()) {
				out.Index(i).Set(cv)
			} else {
				out.Index(i).Set(rv.Index(i))
			}
		}
		return out.Interface()
	default:
		return v
	}
}

func isTypedNil(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return rv.IsNil()
	}
	return false
}

// MarshalJSON encodes r as JSON, ensuring Panic values that are plain errors or non-JSON types serialize cleanly as strings rather than empty objects or marshal errors.
func (r CrashReport) MarshalJSON() ([]byte, error) {
	type alias CrashReport
	out := alias(r)
	out.Panic = jsonSafePanic(r.Panic)
	return json.Marshal(out)
}

func jsonSafePanic(v any) any {
	if isTypedNil(v) {
		return nil
	}
	if err, ok := v.(error); ok {
		if _, jm := v.(json.Marshaler); !jm {
			if _, tm := v.(encoding.TextMarshaler); !tm {
				return err.Error()
			}
		}
	}
	if _, err := json.Marshal(v); err != nil {
		return fmt.Sprint(v)
	}
	return v
}

// Fingerprint returns a stable "sha256:" grouping key for the panic's top application frames. File paths, line numbers, argument addresses, goroutine IDs and runtime/testing frames are omitted so line shifts and scheduling details do not split one bug into multiple groups.
func (r CrashReport) Fingerprint() string {
	frames := strings.Split(r.Stack, "\n")
	var names []string
	for i := 0; i+1 < len(frames) && len(names) < 8; i++ {
		fn := strings.TrimSpace(frames[i])
		if fn == "" || strings.HasPrefix(fn, "goroutine ") || strings.HasPrefix(fn, "runtime.") || strings.HasPrefix(fn, "testing.") {
			continue
		}
		if strings.Contains(fn, "/runtime.") || strings.Contains(fn, "/testing.") {
			continue
		}
		if strings.HasPrefix(frames[i+1], "\t") {
			names = append(names, frameName(fn))
		}
	}
	if len(names) == 0 {
		names = []string{r.Message}
	}
	h := sha256.Sum256([]byte(strings.Join(names, "\n")))
	return "sha256:" + hex.EncodeToString(h[:])
}

// frameName drops the parts of a stack function line that change between runs of the same bug: the argument list, whose words are runtime addresses ("main.step(0xc000012345, 0x1)"), and the creating goroutine's ID in a "created by f in goroutine N" line.
func frameName(fn string) string {
	if i := strings.Index(fn, " in goroutine "); i >= 0 {
		return fn[:i]
	}
	if strings.HasSuffix(fn, ")") {
		if i := strings.LastIndexByte(fn, '('); i > 0 {
			return fn[:i]
		}
	}
	return fn
}
