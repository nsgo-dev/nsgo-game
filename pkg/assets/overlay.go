package assets

import (
	"bytes"
	"compress/flate"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

const (
	webOverlayProtocolVersion      = 1
	webOverlayMaxFiles             = 64
	webOverlayMaxFileBytes         = 512 << 10
	webOverlayMaxTotalBytes        = 2 << 20
	webOverlayMaxTokenLen          = 128
	webOverlayMaxHashChars         = 32 << 10
	webOverlayMaxCompressedBytes   = 24 << 10
	webOverlayMaxDecompressedBytes = 128 << 10
	webOverlayHashEditPrefix       = "v1."
	webOverlayStoragePrefix        = "nsgo-playground-overlay:"
	webOverlayStatusType           = "nsgo:playground-status"
)

// NewOverlayFS builds an immutable in-memory fs.FS from relative file paths and
// contents, suitable for passing to WithOverlay or ReadOverlayFile. Paths must
// be valid relative fs.FS paths (no leading slash, no "..", no backslashes or
// NUL bytes) and respect the overlay file-count and size limits.
func NewOverlayFS(files map[string][]byte) (fs.FS, error) {
	if len(files) > webOverlayMaxFiles {
		return nil, fmt.Errorf("assets: overlay has %d files, limit is %d", len(files), webOverlayMaxFiles)
	}
	entries := make(map[string][]byte, len(files))
	var total int64
	for rawName, data := range files {
		clean, err := cleanOverlayPath(rawName)
		if err != nil {
			return nil, err
		}
		if len(data) > webOverlayMaxFileBytes {
			return nil, fmt.Errorf("assets: overlay file %q is %d bytes, limit is %d", clean, len(data), webOverlayMaxFileBytes)
		}
		total += int64(len(data))
		if total > webOverlayMaxTotalBytes {
			return nil, fmt.Errorf("assets: overlay exceeds total limit of %d bytes", webOverlayMaxTotalBytes)
		}
		if _, dup := entries[clean]; dup {
			return nil, fmt.Errorf("assets: duplicate overlay path %q", clean)
		}
		entries[clean] = slices.Clone(data)
	}
	return &overlayFS{files: entries}, nil
}

// ReadOverlayFile reads name from overlay when overlay is non-nil and holds
// that file, returning (data, true). Otherwise it returns (fallback, false).
func ReadOverlayFile(overlay fs.FS, name string, fallback []byte) ([]byte, bool) {
	if overlay == nil {
		return fallback, false
	}
	clean, err := cleanOverlayPath(name)
	if err != nil {
		return fallback, false
	}
	data, err := fs.ReadFile(overlay, clean)
	if err != nil {
		return fallback, false
	}
	return data, true
}

// WebOverlay returns an in-memory fs.FS containing edited files provided by a
// same-origin host page (such as the website playground) or carried in a
// self-contained `#edit=v1.<payload>` URL fragment before the web build starts.
// On web targets it checks `window.__nsgoPlaygroundOverlay`, the same-origin
// `window.parent` and `window.opener` overlay registries, `sessionStorage` and
// `localStorage` for `?overlay=<token>`, and finally `#edit=v1.<payload>`. On
// non-web targets, or when no valid overlay was provided for app, it returns
// nil.
func WebOverlay(app string) fs.FS {
	return webOverlay(app)
}

// ReportWebOverlay notifies a same-origin host page of the overlay files that
// app applied and any structured load error (such as a *loaderr.Error) raised
// while parsing them. On non-web targets it is a no-op.
func ReportWebOverlay(app string, applied []string, loadErr error) {
	reportWebOverlay(app, applied, loadErr)
}

func cleanOverlayPath(name string) (string, error) {
	if name == "" || strings.ContainsRune(name, 0) || strings.ContainsRune(name, '\\') {
		return "", fmt.Errorf("assets: invalid overlay path %q", name)
	}
	if strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("assets: overlay path %q must be relative", name)
	}
	for seg := range strings.SplitSeq(name, "/") {
		if seg == ".." {
			return "", fmt.Errorf("assets: overlay path %q must not contain \"..\"", name)
		}
	}
	clean := path.Clean(name)
	if clean == "." || !fs.ValidPath(clean) {
		return "", fmt.Errorf("assets: invalid overlay path %q", name)
	}
	return clean, nil
}

func isValidOverlayToken(token string) bool {
	if token == "" || len(token) > webOverlayMaxTokenLen {
		return false
	}
	for i := range len(token) {
		c := token[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

func readOverlayURI(overlay fs.FS, ctx context.Context, uri string) ([]byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if strings.HasPrefix(uri, "file://") {
		return nil, false, nil
	}
	var candidates []string
	if rel, ok := strings.CutPrefix(uri, "asset:"); ok {
		rel = strings.TrimPrefix(rel, "/")
		if clean, err := cleanOverlayPath(rel); err == nil {
			candidates = append(candidates, clean)
			if !strings.HasPrefix(clean, "resources/") {
				candidates = append(candidates, "resources/"+clean)
			}
		}
	} else if clean, err := cleanOverlayPath(strings.TrimPrefix(uri, "/")); err == nil {
		candidates = append(candidates, clean)
	}
	for _, name := range candidates {
		data, err := fs.ReadFile(overlay, name)
		if err == nil {
			return data, true, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, false, err
		}
	}
	return nil, false, nil
}

type webOverlayPayload struct {
	Version int               `json:"version"`
	Example string            `json:"example"`
	Files   map[string]string `json:"files"`
}

type webOverlaySources struct {
	direct         func() []byte
	token          string
	parentEntry    func(token string) []byte
	openerEntry    func(token string) []byte
	sessionStorage func(key string) []byte
	localStorage   func(key string) []byte
	hash           string
}

func resolveWebOverlay(app string, src webOverlaySources) fs.FS {
	if src.direct != nil {
		if raw := src.direct(); len(raw) > 0 {
			fsys, err := parseWebOverlayJSON(app, raw)
			if err != nil {
				return nil
			}
			return fsys
		}
	}

	if isValidOverlayToken(src.token) {
		var raw []byte
		if src.parentEntry != nil {
			raw = src.parentEntry(src.token)
		}
		if len(raw) == 0 && src.openerEntry != nil {
			raw = src.openerEntry(src.token)
		}
		key := webOverlayStoragePrefix + src.token
		if len(raw) == 0 && src.sessionStorage != nil {
			raw = src.sessionStorage(key)
		}
		if len(raw) == 0 && src.localStorage != nil {
			raw = src.localStorage(key)
		}
		if len(raw) > 0 {
			fsys, err := parseWebOverlayJSON(app, raw)
			if err != nil {
				return nil
			}
			return fsys
		}
	}

	if src.hash != "" {
		fsys, err := parseWebOverlayHash(app, src.hash)
		if err != nil {
			return nil
		}
		return fsys
	}

	return nil
}

type webOverlayHashPayload struct {
	Version int               `json:"v"`
	Example string            `json:"example,omitempty"`
	Files   map[string]string `json:"f"`
}

func isValidBase64URL(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

func parseWebOverlayHash(app, rawHash string) (fs.FS, error) {
	if rawHash == "" || rawHash == "#" {
		return nil, nil
	}
	if len(rawHash) > webOverlayMaxHashChars {
		return nil, errors.New("assets: web overlay hash exceeds limit")
	}
	raw := strings.TrimPrefix(rawHash, "#")
	if raw == "" || !strings.Contains(raw, "=") {
		return nil, nil
	}
	params, err := url.ParseQuery(raw)
	if err != nil {
		return nil, fmt.Errorf("assets: parse web overlay hash: %w", err)
	}
	editParam := params.Get("edit")
	if editParam == "" {
		return nil, nil
	}
	encoded, ok := strings.CutPrefix(editParam, webOverlayHashEditPrefix)
	if !ok || !isValidBase64URL(encoded) {
		return nil, errors.New("assets: invalid web overlay hash encoding")
	}
	if base64.RawURLEncoding.DecodedLen(len(encoded)) > webOverlayMaxCompressedBytes {
		return nil, errors.New("assets: web overlay hash compressed payload exceeds limit")
	}
	compressed, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("assets: decode web overlay hash: %w", err)
	}
	if len(compressed) == 0 || len(compressed) > webOverlayMaxCompressedBytes {
		return nil, errors.New("assets: web overlay hash compressed payload empty or oversized")
	}
	fr := flate.NewReader(bytes.NewReader(compressed))
	inflated, err := io.ReadAll(io.LimitReader(fr, webOverlayMaxDecompressedBytes+1))
	closeErr := fr.Close()
	if err != nil {
		return nil, fmt.Errorf("assets: inflate web overlay hash: %w", err)
	}
	if len(inflated) > webOverlayMaxDecompressedBytes {
		return nil, errors.New("assets: web overlay hash exceeds decompressed limit")
	}
	if closeErr != nil {
		return nil, fmt.Errorf("assets: close web overlay hash reader: %w", closeErr)
	}
	if !utf8.Valid(inflated) {
		return nil, errors.New("assets: web overlay hash is not valid UTF-8")
	}
	var payload webOverlayHashPayload
	if err := json.Unmarshal(inflated, &payload); err != nil {
		return nil, fmt.Errorf("assets: decode web overlay hash json: %w", err)
	}
	if payload.Version != webOverlayProtocolVersion {
		return nil, fmt.Errorf("assets: unsupported web overlay hash version %d", payload.Version)
	}
	if app != "" && payload.Example != "" && payload.Example != app {
		return nil, fmt.Errorf("assets: web overlay hash example %q does not match %q", payload.Example, app)
	}
	if payload.Files == nil {
		return nil, errors.New("assets: web overlay hash missing files map")
	}
	if len(payload.Files) == 0 {
		return nil, nil
	}
	files := make(map[string][]byte, len(payload.Files))
	for k, v := range payload.Files {
		files[k] = []byte(v)
	}
	return NewOverlayFS(files)
}

func parseWebOverlayJSON(app string, raw []byte) (fs.FS, error) {
	if len(raw) == 0 || len(raw) > webOverlayMaxTotalBytes+65536 {
		return nil, errors.New("assets: web overlay payload empty or oversized")
	}
	var payload webOverlayPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("assets: decode web overlay: %w", err)
	}
	if payload.Version != webOverlayProtocolVersion {
		return nil, fmt.Errorf("assets: unsupported web overlay version %d", payload.Version)
	}
	if app != "" && payload.Example != app {
		return nil, fmt.Errorf("assets: web overlay example %q does not match %q", payload.Example, app)
	}
	if len(payload.Files) == 0 {
		return nil, nil
	}
	files := make(map[string][]byte, len(payload.Files))
	for k, v := range payload.Files {
		files[k] = []byte(v)
	}
	return NewOverlayFS(files)
}

type webOverlayErrorPayload struct {
	Message  string `json:"message"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Column   int    `json:"column,omitempty"`
	Field    string `json:"field,omitempty"`
	Problem  string `json:"problem,omitempty"`
	Expected string `json:"expected,omitempty"`
	Fix      string `json:"fix,omitempty"`
}

type webOverlayStatusPayload struct {
	Type    string                  `json:"type"`
	Version int                     `json:"version"`
	Example string                  `json:"example"`
	Token   string                  `json:"token,omitempty"`
	Applied []string                `json:"applied"`
	Error   *webOverlayErrorPayload `json:"error,omitempty"`
}

func buildWebOverlayStatus(app, token string, applied []string, loadErr error) webOverlayStatusPayload {
	sorted := slices.Clone(applied)
	if sorted == nil {
		sorted = []string{}
	} else {
		slices.Sort(sorted)
	}
	status := webOverlayStatusPayload{
		Type:    webOverlayStatusType,
		Version: webOverlayProtocolVersion,
		Example: app,
		Token:   token,
		Applied: sorted,
	}
	if loadErr != nil {
		ep := &webOverlayErrorPayload{Message: loadErr.Error()}
		if le, ok := loaderr.As(loadErr); ok {
			ep.File = le.File
			ep.Line = le.Line
			ep.Column = le.Column
			ep.Field = le.Field
			ep.Problem = le.Problem
			ep.Expected = le.Expected
			ep.Fix = le.Fix
		}
		status.Error = ep
	}
	return status
}

// overlayFS is an immutable in-memory fs.FS backed by clean relative paths.
type overlayFS struct {
	files map[string][]byte
}

func (o *overlayFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	data, ok := o.files[name]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return &overlayFile{
		name: path.Base(name),
		r:    bytes.NewReader(slices.Clone(data)),
		size: int64(len(data)),
	}, nil
}

func (o *overlayFS) ReadFile(name string) ([]byte, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readfile", Path: name, Err: fs.ErrInvalid}
	}
	data, ok := o.files[name]
	if !ok {
		return nil, &fs.PathError{Op: "readfile", Path: name, Err: fs.ErrNotExist}
	}
	return slices.Clone(data), nil
}

type overlayFile struct {
	name string
	r    *bytes.Reader
	size int64
}

func (f *overlayFile) Stat() (fs.FileInfo, error) {
	return overlayFileInfo{name: f.name, size: f.size}, nil
}

func (f *overlayFile) Read(p []byte) (int, error) {
	return f.r.Read(p)
}

func (f *overlayFile) Close() error { return nil }

var _ io.Reader = (*overlayFile)(nil)

type overlayFileInfo struct {
	name string
	size int64
}

func (i overlayFileInfo) Name() string       { return i.name }
func (i overlayFileInfo) Size() int64        { return i.size }
func (i overlayFileInfo) Mode() fs.FileMode  { return 0o444 }
func (i overlayFileInfo) ModTime() time.Time { return time.Time{} }
func (i overlayFileInfo) IsDir() bool        { return false }
func (i overlayFileInfo) Sys() any           { return nil }
