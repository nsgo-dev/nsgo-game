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
	redactedUser       = "<redacted>"
	redactedEmail      = "<redacted-email>"
	redactedToken      = "<redacted-token>"
	redactedKey        = "<redacted-key>"
	redactedDepthLimit = "<redacted-depth-limit>"
)

var (
	// Matches macOS (/Users/<name>), Linux (/home/<name>) and Windows
	// (C:\Users\<name>, C:/Users/<name>, C:\\Users\\<name>) home paths.
	// Supports Unicode usernames, email-as-username (alice@corp.com), and
	// multi-word usernames with spaces when bounded by a trailing path separator.
	// Group 1 (with trailing separator) or group 2 (bare end-of-token) is the
	// user segment to redact, preserving surrounding separators, leading tabs
	// and newlines so stack frame structure and Fingerprint() stay intact.
	reUserHomePath = regexp.MustCompile(`(?m)(?:^|[^A-Za-z0-9_.-])(?:/(?:Users|home)/|[A-Za-z]:(?:\\\\|\\|/)[Uu][Ss][Ee][Rr][Ss](?:\\\\|\\|/))((?:[^\s/\\"'<>|:*?=,;()\[\]{}]+(?: [^\s/\\"'<>|:*?=,;()\[\]{}]+){0,2})(?:(?:/|\\\\|\\))|([^\s/\\"'<>|:*?=,;()\[\]{}]+))`)

	// Matches standard email addresses while skipping Go module semver tags (@v1.2.3-alpha.rc).
	reEmail = regexp.MustCompile(`\b[A-Za-z0-9._%+\-]+@([A-Za-z0-9.\-]+\.[A-Za-z]{2,})\b`)

	// Matches exact Go module semantic version tags (vMAJOR.MINOR.PATCH with optional pre-release/build).
	reSemverTag = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(?:[-+][A-Za-z0-9._-]+)?$`)

	// Matches PEM private key blocks (complete or truncated at end of buffer).
	rePEMPrivateKey = regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----[\s\S]*?(?:-----END (?:[A-Z0-9]+ )*PRIVATE KEY-----|$)`)

	// Matches JSON-quoted or slog-escaped JSON Authorization/Cookie headers.
	reJSONAuthHeader = regexp.MustCompile(`(?i)(\\?")(Authorization|Proxy-Authorization|Cookie|Set-Cookie)(\\?")(\s*:\s*)(\\?")((?:[^"\r\n\\]|\\[^"])*)(\\?")`)

	// Matches multi-parameter HTTP Authorization schemes (Digest, AWS4-HMAC-SHA256) with comma-separated k=v parameters.
	reMultiParamAuthHeader = regexp.MustCompile(`(?im)\b(Authorization|Proxy-Authorization)(\s*:\s*)(Digest|AWS4-HMAC-SHA256)\s+((?:[A-Za-z0-9_.-]+\s*=\s*(?:"[^"\r\n]*"|[^\s,\r\n]+)(?:\s*,\s*)?)+)`)

	// Matches single-token HTTP Authorization headers (optional scheme + token), preserving trailing log fields.
	reAuthHeader = regexp.MustCompile(`(?im)\b(Authorization|Proxy-Authorization)(\s*:\s*)(?:(Bearer|Basic|Digest|Token|ApiKey|OAuth)\s+([^\s"',;\]})]+)|([^\s"',;\]})]+))`)

	// Matches HTTP Cookie/Set-Cookie headers.
	reCookieHeader = regexp.MustCompile(`(?im)\b(Cookie|Set-Cookie)(\s*:\s*)([^\r\n]+)`)

	// Matches standalone Bearer tokens anywhere in free text.
	reBearerToken = regexp.MustCompile(`(?i)\b(Bearer)(\s+)([A-Za-z0-9._~+/=-]{8,})`)

	// Matches standalone HTTP Basic base64 tokens (case-sensitive "Basic", filtered by looksLikeBasicAuth so ordinary English prose like "basic renderer initialized" is untouched).
	reBasicToken = regexp.MustCompile(`\b(Basic)(\s+)([A-Za-z0-9+/]{8,}={0,2})\b`)

	// Matches compact JWT tokens (three base64url segments beginning with eyJ).
	reJWT = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)

	// Matches well-known cloud and API provider key shapes.
	reProviderAPIKey = regexp.MustCompile(`\b(?:(?:AKIA|ASIA)[0-9A-Z]{16}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|sk-ant-[A-Za-z0-9_-]{16,}|sk-(?:proj-|svcacct-)?[A-Za-z0-9_-]{20,}|(?:sk|rk|pk)_(?:live|test)_[0-9A-Za-z]{16,}|xox[abposr]-[A-Za-z0-9-]{10,}|AIza[0-9A-Za-z_-]{35})\b`)

	// Matches key=value or key: value credential assignments in URLs, JSON, slog-escaped JSON, or logs.
	reKVSecret = regexp.MustCompile(`(?i)\b(access[_-]?token|refresh[_-]?token|id[_-]?token|auth[_-]?token|session[_-]?token|api[_-]?key|x[_-]api[_-]key|client[_-]?secret|secret[_-]?key|private[_-]?key|password|passwd|secret|token)((?:\\?["'])?\s*[:=]\s*)(?:\\"((?:[^"\r\n\\]|\\[^"])*)\\"|"([^"\r\n]*)"|'([^'\r\n]*)'|([^\s&;,\]})'"<>\\]+))`)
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
			line.Level = scrubText(line.Level)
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
	snake := normalizeKeyToSnake(key)
	if analytics.IsForbiddenKey(snake) {
		return true
	}
	_, ok := extraForbiddenCrashKeys[snake]
	return ok
}

// normalizeKeyToSnake converts camelCase, PascalCase, acronyms (APIKey, IPAddress),
// hyphens, dots and spaces into lowercase snake_case so struct field names and
// mixed-case metadata keys match analytics.IsForbiddenKey consistently.
func normalizeKeyToSnake(key string) string {
	var b strings.Builder
	b.Grow(len(key) + 4)
	prevUnderscore := true
	for i := 0; i < len(key); i++ {
		c := key[i]
		switch {
		case c == '-' || c == '.' || c == '_' || c == ' ':
			if !prevUnderscore {
				b.WriteByte('_')
				prevUnderscore = true
			}
		case c >= 'A' && c <= 'Z':
			if i > 0 && !prevUnderscore {
				prev := key[i-1]
				prevLowerOrDigit := (prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9')
				prevUpperNextLower := (prev >= 'A' && prev <= 'Z') && i+1 < len(key) && key[i+1] >= 'a' && key[i+1] <= 'z'
				if prevLowerOrDigit || prevUpperNextLower {
					b.WriteByte('_')
				}
			}
			b.WriteByte(c + ('a' - 'A'))
			prevUnderscore = false
		default:
			b.WriteByte(c)
			prevUnderscore = false
		}
	}
	return b.String()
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
	s = scrubBasicTokens(s)
	s = reJWT.ReplaceAllString(s, redactedToken)
	s = reProviderAPIKey.ReplaceAllString(s, redactedToken)
	s = scrubKVSecrets(s)
	s = scrubEmails(s)
	return s
}

func scrubUserHomePaths(s string) string {
	// Loop to handle adjacent/nested home path segments (e.g. /Users/<user>/Users/<other>/file.go)
	// where the first redaction introduces '>' before the next /Users/ or /home/ prefix.
	const maxHomePasses = 16
	for range maxHomePasses {
		next := scrubUserHomePathsOnce(s)
		if next == s {
			return s
		}
		s = next
	}
	return s
}

func scrubUserHomePathsOnce(s string) string {
	matches := reUserHomePath.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for _, m := range matches {
		if m[4] >= 0 {
			// Group 2: bare end-of-token username without trailing separator.
			userStart, userEnd := m[4], m[5]
			b.WriteString(s[last:userStart])
			b.WriteString(redactedUser)
			last = userEnd
			continue
		}
		// Group 1: username plus trailing separator ('/', '\', or '\\').
		segStart, segEnd := m[2], m[3]
		seg := s[segStart:segEnd]
		sepLen := 1
		if strings.HasSuffix(seg, `\\`) {
			sepLen = 2
		}
		userEnd := segEnd - sepLen
		b.WriteString(s[last:segStart])
		b.WriteString(redactedUser)
		last = userEnd
	}
	b.WriteString(s[last:])
	return b.String()
}

func scrubAuthHeaders(s string) string {
	s = scrubJSONAuthHeaders(s)
	s = reMultiParamAuthHeader.ReplaceAllString(s, "$1$2$3 "+redactedToken)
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

func scrubJSONAuthHeaders(s string) string {
	matches := reJSONAuthHeader.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for _, m := range matches {
		name := s[m[4]:m[5]]
		valStart, valEnd := m[12], m[13]
		val := s[valStart:valEnd]
		if val == "" || val == redactedToken {
			continue
		}
		b.WriteString(s[last:valStart])
		if strings.EqualFold(name, "Authorization") || strings.EqualFold(name, "Proxy-Authorization") {
			if scheme, _, hasSpace := strings.Cut(strings.TrimSpace(val), " "); hasSpace && isAuthScheme(scheme) {
				b.WriteString(scheme)
				b.WriteByte(' ')
				b.WriteString(redactedToken)
			} else {
				b.WriteString(redactedToken)
			}
		} else {
			b.WriteString(redactedToken)
		}
		last = valEnd
	}
	b.WriteString(s[last:])
	return b.String()
}

func isAuthScheme(s string) bool {
	switch strings.ToLower(s) {
	case "bearer", "basic", "digest", "token", "apikey", "oauth", "aws4-hmac-sha256":
		return true
	}
	return false
}

func scrubBasicTokens(s string) string {
	matches := reBasicToken.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for _, m := range matches {
		tokStart, tokEnd := m[6], m[7]
		if !looksLikeBasicAuth(s[tokStart:tokEnd]) {
			continue
		}
		b.WriteString(s[last:tokStart])
		b.WriteString(redactedToken)
		last = tokEnd
	}
	b.WriteString(s[last:])
	return b.String()
}

// looksLikeBasicAuth distinguishes Base64-encoded Basic credentials from
// ordinary English words following "Basic" in log prose.
func looksLikeBasicAuth(tok string) bool {
	if strings.ContainsAny(tok, "+/=") {
		return true
	}
	var hasUpper, hasLower, hasDigit bool
	for i := 0; i < len(tok); i++ {
		c := tok[i]
		switch {
		case c >= 'A' && c <= 'Z':
			hasUpper = true
		case c >= 'a' && c <= 'z':
			hasLower = true
		case c >= '0' && c <= '9':
			hasDigit = true
		}
	}
	if hasDigit && (hasUpper || hasLower) {
		return true
	}
	return len(tok) >= 12 && hasUpper && hasLower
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
		case m[12] >= 0:
			valStart, valEnd = m[12], m[13]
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
	return reSemverTag.MatchString(domain)
}

const maxScrubDepth = 32

func scrubValue(v any, depth int) any {
	if isTypedNil(v) {
		return nil
	}
	if depth >= maxScrubDepth {
		return redactedDepthLimit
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
		if rv.Type().PkgPath() == "time" && rv.Type().Name() == "Time" {
			return v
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
