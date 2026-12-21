package crashreport

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/analytics"
)

const (
	redactedUser  = "<redacted>"
	redactedEmail = "<redacted-email>"
	redactedToken = "<redacted-token>"
	redactedKey   = "<redacted-key>"
)

var (
	// Matches macOS (/Users/<name>), Linux (/home/<name>) and Windows
	// (C:\Users\<name>, C:/Users/<name>, C:\\Users\\<name>) home paths.
	// Group 1 is the user segment to redact, preserving surrounding separators,
	// leading tabs and newlines so stack frame structure and Fingerprint() stay intact.
	reUserHomePath = regexp.MustCompile(`(?m)(?:^|[^A-Za-z0-9_.-])(?:/(?:Users|home)/|[A-Za-z]:(?:\\\\|\\|/)[Uu][Ss][Ee][Rr][Ss](?:\\\\|\\|/))([A-Za-z0-9._-]+)`)

	// Matches standard email addresses while skipping Go module semver tags (@v1.2.3-alpha.rc).
	reEmail = regexp.MustCompile(`\b[A-Za-z0-9._%+\-]+@([A-Za-z0-9.\-]+\.[A-Za-z]{2,})\b`)

	// Matches PEM private key blocks (complete or truncated at end of buffer).
	rePEMPrivateKey = regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----[\s\S]*?(?:-----END (?:[A-Z0-9]+ )*PRIVATE KEY-----|$)`)

	// Matches HTTP Authorization headers (optional scheme + single token), preserving trailing log fields.
	reAuthHeader = regexp.MustCompile(`(?im)\b(Authorization|Proxy-Authorization)(\s*:\s*)(?:(Bearer|Basic|Digest|Token|ApiKey|OAuth)\s+([^\s"',;\]})]+)|([^\s"',;\]})]+))`)

	// Matches HTTP Cookie/Set-Cookie headers.
	reCookieHeader = regexp.MustCompile(`(?im)\b(Cookie|Set-Cookie)(\s*:\s*)([^\r\n]+)`)

	// Matches Bearer / Basic scheme tokens anywhere in free text.
	reBearerToken = regexp.MustCompile(`(?i)\b(Bearer|Basic)(\s+)([A-Za-z0-9._~+/=-]{8,})`)

	// Matches compact JWT tokens (three base64url segments beginning with eyJ).
	reJWT = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)

	// Matches well-known cloud and API provider key shapes.
	reProviderAPIKey = regexp.MustCompile(`\b(?:(?:AKIA|ASIA)[0-9A-Z]{16}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|sk-ant-[A-Za-z0-9_-]{16,}|sk-(?:proj-|svcacct-)?[A-Za-z0-9_-]{20,}|(?:sk|rk|pk)_(?:live|test)_[0-9A-Za-z]{16,}|xox[abposr]-[A-Za-z0-9-]{10,}|AIza[0-9A-Za-z_-]{35})\b`)

	// Matches key=value or key: value credential assignments in URLs, JSON or logs.
	reKVSecret = regexp.MustCompile(`(?i)\b(access[_-]?token|refresh[_-]?token|id[_-]?token|auth[_-]?token|session[_-]?token|api[_-]?key|x-api-key|client[_-]?secret|secret[_-]?key|private[_-]?key|password|passwd|secret|token)(["']?\s*[:=]\s*)(?:"([^"\r\n]*)"|'([^'\r\n]*)'|([^\s&;,\]})'"<>]+))`)
)

// extraForbiddenCrashKeys supplements analytics.IsForbiddenKey with HTTP auth
// and API credential key names commonly attached to diagnostic metadata.
var extraForbiddenCrashKeys = map[string]struct{}{
	"api_key":             {},
	"auth_token":          {},
	"authorization":       {},
	"bearer":              {},
	"client_secret":       {},
	"cookie":              {},
	"id_token":            {},
	"private_key":         {},
	"proxy_authorization": {},
	"secret_key":          {},
	"session_token":       {},
	"set_cookie":          {},
	"x_api_key":           {},
}

// ScrubPII redacts personally identifiable information and credentials from r
// in place: OS user home paths (macOS, Linux, Windows), email addresses,
// bearer/auth/API tokens and private keys, and metadata or structured keys
// matching analytics.IsForbiddenKey. Scrubbing preserves Go stack frame lines
// and leading tabs so CrashReport.Fingerprint remains stable across scrubbed
// and unscrubbed stack traces. ScrubPII is idempotent and safe to call on nil.
func ScrubPII(r *CrashReport) {
	if r == nil {
		return
	}
	r.Message = scrubText(r.Message)
	r.Stack = scrubText(r.Stack)
	if r.Panic != nil {
		r.Panic = scrubValue(r.Panic, 0)
	}
	if len(r.Logs) > 0 {
		logs := make([]LogLine, len(r.Logs))
		for i, line := range r.Logs {
			line.Category = scrubText(line.Category)
			line.Message = scrubText(line.Message)
			logs[i] = line
		}
		r.Logs = logs
	}
	if len(r.LastSteps) > 0 {
		steps := make([]StepRecord, len(r.LastSteps))
		for i, st := range r.LastSteps {
			st.Summary = scrubText(st.Summary)
			if st.Data != nil {
				st.Data = scrubValue(st.Data, 0)
			}
			steps[i] = st
		}
		r.LastSteps = steps
	}
	if len(r.Metadata) > 0 {
		r.Metadata = scrubStringMap(r.Metadata)
	}
	if r.State != nil {
		r.State = scrubValue(r.State, 0)
	}
	if r.Environment != nil {
		env := r.Environment.Clone()
		env.OS = scrubText(env.OS)
		env.Arch = scrubText(env.Arch)
		env.GoVersion = scrubText(env.GoVersion)
		env.MainPath = scrubText(env.MainPath)
		env.MainVersion = scrubText(env.MainVersion)
		env.VCSRevision = scrubText(env.VCSRevision)
		env.VCSTime = scrubText(env.VCSTime)
		env.BuildTags = scrubText(env.BuildTags)
		if env.GPU != nil {
			env.GPU.API = scrubText(env.GPU.API)
			env.GPU.Vendor = scrubText(env.GPU.Vendor)
			env.GPU.Architecture = scrubText(env.GPU.Architecture)
			env.GPU.Description = scrubText(env.GPU.Description)
		}
		r.Environment = env
	}
	if r.ReplayTail != nil {
		tail := r.ReplayTail.Clone()
		tail.Build = scrubText(tail.Build)
		tail.Ticket = scrubText(tail.Ticket)
		if len(tail.Result) > 0 {
			tail.Result = scrubStringMap(tail.Result)
		}
		r.ReplayTail = tail
	}
}

func isForbiddenKey(key string) bool {
	if analytics.IsForbiddenKey(key) {
		return true
	}
	norm := strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + ('a' - 'A')
		}
		if r == '-' || r == '.' {
			return '_'
		}
		return r
	}, key)
	_, ok := extraForbiddenCrashKeys[norm]
	return ok
}

func scrubStringMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		if isForbiddenKey(k) {
			continue
		}
		out[k] = scrubText(v)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func scrubText(s string) string {
	if s == "" {
		return s
	}
	s = rePEMPrivateKey.ReplaceAllString(s, redactedKey)
	s = scrubUserHomePaths(s)
	s = scrubAuthHeaders(s)
	s = reBearerToken.ReplaceAllString(s, "$1$2"+redactedToken)
	s = reJWT.ReplaceAllString(s, redactedToken)
	s = reProviderAPIKey.ReplaceAllString(s, redactedToken)
	s = scrubKVSecrets(s)
	s = scrubEmails(s)
	return s
}

func scrubUserHomePaths(s string) string {
	matches := reUserHomePath.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for _, m := range matches {
		userStart, userEnd := m[2], m[3]
		b.WriteString(s[last:userStart])
		b.WriteString(redactedUser)
		last = userEnd
	}
	b.WriteString(s[last:])
	return b.String()
}

func scrubAuthHeaders(s string) string {
	s = reCookieHeader.ReplaceAllString(s, "$1$2"+redactedToken)
	matches := reAuthHeader.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for _, m := range matches {
		nameStart, nameEnd := m[2], m[3]
		sepStart, sepEnd := m[4], m[5]
		b.WriteString(s[last:nameStart])
		b.WriteString(s[nameStart:nameEnd])
		b.WriteString(s[sepStart:sepEnd])
		if m[6] >= 0 {
			b.WriteString(s[m[6]:m[7]])
			b.WriteByte(' ')
			b.WriteString(redactedToken)
			last = m[9]
		} else {
			b.WriteString(redactedToken)
			last = m[11]
		}
	}
	b.WriteString(s[last:])
	return b.String()
}

func scrubKVSecrets(s string) string {
	matches := reKVSecret.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for _, m := range matches {
		valStart, valEnd := -1, -1
		switch {
		case m[6] >= 0:
			valStart, valEnd = m[6], m[7]
		case m[8] >= 0:
			valStart, valEnd = m[8], m[9]
		case m[10] >= 0:
			valStart, valEnd = m[10], m[11]
		}
		if valStart < 0 || valStart == valEnd {
			continue
		}
		val := s[valStart:valEnd]
		if val == redactedToken || val == redactedUser || val == redactedKey {
			continue
		}
		b.WriteString(s[last:valStart])
		b.WriteString(redactedToken)
		last = valEnd
	}
	b.WriteString(s[last:])
	return b.String()
}

func scrubEmails(s string) string {
	matches := reEmail.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for _, m := range matches {
		fullStart, fullEnd := m[0], m[1]
		domStart, domEnd := m[2], m[3]
		if isSemverTag(s[domStart:domEnd]) {
			continue
		}
		b.WriteString(s[last:fullStart])
		b.WriteString(redactedEmail)
		last = fullEnd
	}
	b.WriteString(s[last:])
	return b.String()
}

func isSemverTag(domain string) bool {
	if len(domain) < 3 || domain[0] != 'v' {
		return false
	}
	return domain[1] >= '0' && domain[1] <= '9'
}

const maxScrubDepth = 32

func scrubValue(v any, depth int) any {
	if v == nil || depth >= maxScrubDepth {
		return v
	}
	switch x := v.(type) {
	case string:
		return scrubText(x)
	case error:
		return errors.New(scrubText(x.Error()))
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return x
	case map[string]string:
		return scrubStringMap(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if isForbiddenKey(k) {
				continue
			}
			out[k] = scrubValue(val, depth+1)
		}
		return out
	case []string:
		out := make([]string, len(x))
		for i, s := range x {
			out[i] = scrubText(s)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, elem := range x {
			out[i] = scrubValue(elem, depth+1)
		}
		return out
	}

	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer:
		if rv.IsNil() {
			return nil
		}
		return scrubValue(rv.Elem().Interface(), depth+1)
	case reflect.String:
		return scrubText(rv.String())
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		return v
	case reflect.Slice, reflect.Array:
		n := rv.Len()
		out := make([]any, n)
		for i := range n {
			out[i] = scrubValue(rv.Index(i).Interface(), depth+1)
		}
		return out
	case reflect.Map:
		out := make(map[string]any, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			k := fmt.Sprint(iter.Key().Interface())
			if isForbiddenKey(k) {
				continue
			}
			out[k] = scrubValue(iter.Value().Interface(), depth+1)
		}
		return out
	case reflect.Struct:
		if s, ok := v.(fmt.Stringer); ok {
			// Preserve time.Time and similar scalar stringers cleanly unless string contains PII.
			if rv.Type().PkgPath() == "time" && rv.Type().Name() == "Time" {
				return v
			}
			_ = s
		}
		rt := rv.Type()
		out := make(map[string]any, rt.NumField())
		for i := range rt.NumField() {
			sf := rt.Field(i)
			if !sf.IsExported() {
				continue
			}
			name := structFieldKey(sf)
			if name == "-" {
				continue
			}
			if isForbiddenKey(name) || isForbiddenKey(sf.Name) {
				continue
			}
			out[name] = scrubValue(rv.Field(i).Interface(), depth+1)
		}
		return out
	default:
		return scrubText(fmt.Sprint(v))
	}
}

func structFieldKey(sf reflect.StructField) string {
	if tag := sf.Tag.Get("json"); tag != "" {
		name, _, _ := strings.Cut(tag, ",")
		if name != "" {
			return name
		}
	}
	return sf.Name
}
