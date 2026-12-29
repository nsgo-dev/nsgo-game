package console

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/klauspost/compress/gzip"
)

// Prefix is the path the console is served under on an admin listener.
const Prefix = "/admin/"

// ConfigPath is where the console reads its configuration: the title, the service whose listener serves it and the origins of the others' admin APIs, as JSON.
const ConfigPath = Prefix + "console.json"

// dist is the console's web build, written by go generate (internal/consolebuild): the NSGo web app in internal/web, built with nsgo build -target web, its WebAssembly module kept only gzipped.
//
//go:embed dist
var dist embed.FS

// hashed matches the file names the NSGo web build gives its assets, with a content hash before the extension, which never change and may be cached for good.
var hashed = regexp.MustCompile(`\.[0-9a-f]{10}\.[A-Za-z0-9]+$`)

// contentTypes are the types of the files the build writes, fixed here rather than read from the system's MIME table, which differs between hosts.
var contentTypes = map[string]string{
	".html":        "text/html; charset=utf-8",
	".js":          "text/javascript; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".json":        "application/json",
	".webmanifest": "application/manifest+json",
	".wasm":        "application/wasm",
	".png":         "image/png",
	".txt":         "text/plain; charset=utf-8",
}

// Options configure a console Handler.
type Options struct {
	// Config is console.yaml; nil serves the console with no title and only the service of the listener serving it.
	Config *Config
	// Service names the service whose admin listener serves the console, such as "accounts"; the console reaches it on its own origin. Empty for a listener of no service in ServiceNames.
	Service string
}

// appConfig is what ConfigPath answers.
type appConfig struct {
	Title    string            `json:"title,omitempty"`
	Service  string            `json:"service,omitempty"`
	Services map[string]string `json:"services"`
}

// handler serves the embedded build.
type handler struct {
	files  fs.FS
	config []byte
	csp    string
}

// contentSecurityPolicy is the policy of every response: scripts and the WebAssembly module only from the console's own origin, connections only to it and to the other services' admin listeners in origins, and no framing, plugins, form posts or base URL changes.
func contentSecurityPolicy(origins []string) string {
	connect := "'self'"
	for _, o := range origins {
		connect += " " + o
	}
	return "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src " + connect + "; worker-src 'self' blob:; frame-ancestors 'none'; base-uri 'self'; object-src 'none'; form-action 'none'"
}

// Handler returns the handler of the operator console: GET and HEAD of Prefix and the build's files under it, and ConfigPath; an admin listener serves it for every path under Prefix outside /admin/v1/. It answers "/admin" with a redirect to Prefix, any other method with 405 and a file the build does not have with 404. The WebAssembly module is sent gzipped, decompressed for a client that does not accept gzip. Files whose names carry a content hash may be cached for a year; the page, nsgo.json and ConfigPath are revalidated on every load. Every response forbids framing and sniffing, and its Content-Security-Policy lets the page run scripts only from its own origin and connect only to it and the origins Options.Config lists.
func Handler(o Options) (http.Handler, error) {
	if o.Config != nil {
		if err := o.Config.Validate(); err != nil {
			return nil, err
		}
	}
	files, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil, err
	}
	if _, err := fs.Stat(files, "index.html"); err != nil {
		return nil, errors.New("console: the embedded build has no index.html; run go generate ./pkg/online/admin/console")
	}
	ac := appConfig{Services: map[string]string{}}
	if o.Config != nil {
		ac.Title = o.Config.Title
		for _, name := range ServiceNames() {
			if origin := o.Config.Services.Origin(name); origin != "" {
				ac.Services[name] = origin
			}
		}
	}
	for _, name := range ServiceNames() {
		if name == o.Service {
			ac.Service = name
			ac.Services[name] = ""
		}
	}
	data, err := json.Marshal(ac)
	if err != nil {
		return nil, err
	}
	var origins []string
	for _, name := range ServiceNames() {
		if origin := ac.Services[name]; origin != "" {
			origins = append(origins, origin)
		}
	}
	return &handler{files: files, config: data, csp: contentSecurityPolicy(origins)}, nil
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	hd := w.Header()
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("X-Frame-Options", "DENY")
	hd.Set("Content-Security-Policy", h.csp)
	hd.Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		hd.Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path == strings.TrimSuffix(Prefix, "/") {
		http.Redirect(w, r, Prefix, http.StatusPermanentRedirect)
		return
	}
	name, ok := strings.CutPrefix(r.URL.Path, Prefix)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if name == "" {
		name = "index.html"
	}
	if r.URL.Path == ConfigPath {
		hd.Set("Cache-Control", "no-cache")
		hd.Set("Content-Type", contentTypes[".json"])
		hd.Set("Content-Length", strconv.Itoa(len(h.config)))
		if r.Method == http.MethodGet {
			_, _ = w.Write(h.config)
		}
		return
	}
	if !fs.ValidPath(name) || strings.HasSuffix(name, ".gz") {
		http.NotFound(w, r)
		return
	}
	ctype, known := contentTypes[path.Ext(name)]
	if !known {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(h.files, name)
	gzipped := false
	if errors.Is(err, fs.ErrNotExist) {
		data, err = fs.ReadFile(h.files, name+".gz")
		gzipped = err == nil
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if hashed.MatchString(name) {
		hd.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		hd.Set("Cache-Control", "no-cache")
	}
	hd.Set("Content-Type", ctype)
	if gzipped {
		hd.Add("Vary", "Accept-Encoding")
		if acceptsGzip(r) {
			hd.Set("Content-Encoding", "gzip")
		} else {
			zr, err := gzip.NewReader(bytes.NewReader(data))
			if err != nil {
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			data, err = io.ReadAll(zr)
			_ = zr.Close()
			if err != nil {
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
		}
	}
	hd.Set("Content-Length", strconv.Itoa(len(data)))
	if r.Method == http.MethodGet {
		_, _ = w.Write(data)
	}
}

// acceptsGzip reports whether r's Accept-Encoding lists gzip without q=0.
func acceptsGzip(r *http.Request) bool {
	for _, field := range r.Header.Values("Accept-Encoding") {
		for part := range strings.SplitSeq(field, ",") {
			coding, params, _ := strings.Cut(strings.TrimSpace(part), ";")
			if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
				continue
			}
			q := strings.ReplaceAll(strings.TrimSpace(params), " ", "")
			return q != "q=0" && q != "q=0.0" && q != "q=0.00" && q != "q=0.000"
		}
	}
	return false
}

// Files returns the names and sizes in bytes of the files the console's build embeds, as they are stored: the WebAssembly module gzipped, the rest as written. The console's size budget reads it.
func Files() (map[string]int64, error) {
	files, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	err = fs.WalkDir(files, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out[p] = info.Size()
		return nil
	})
	return out, err
}

// Open opens one of the files the console's build embeds, by a name Files returns.
func Open(name string) (fs.File, error) {
	return dist.Open(path.Join("dist", name))
}

// Serve returns the console's handler for the admin listener of service, with the console.yaml at configPath when it is not empty. It is the admin.ListenOptions.Console of the service daemons.
func Serve(configPath, service string) (http.Handler, error) {
	o := Options{Service: service}
	if configPath != "" {
		c, err := Load(configPath)
		if err != nil {
			return nil, err
		}
		o.Config = c
	}
	return Handler(o)
}
