package console

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/cors"
)

// Version is the console.yaml schema version this package reads and writes.
const Version = 1

// MaxTitleRunes is the longest Config.Title, in characters.
const MaxTitleRunes = 64

// Config is console.yaml, which the admin: block's console field names: what the console shows as its title and where it finds the admin API of each service it manages.
//
//	version: 1
//	title: Star Catcher
//	services:
//	  accounts: https://admin-accounts.example.com
//	  cloudsave: https://admin-cloudsave.example.com
//	  leaderboard: https://admin-leaderboard.example.com
//	  server: https://admin-server.example.com
//
// Each service entry is the origin of that service's admin listener, which serves its admin API under /admin/v1/; the console calls it from the browser with the operator's session on that listener, so the listener lists the console's origin in its allowedOrigins. The service whose listener serves the console needs no entry: the console reaches it on its own origin. A service without an entry, other than that one, has no page. Unknown fields, duplicate keys and trailing documents are refused, and Marshal writes the fields in the order above with 2-space indentation, so a file in that form reads back and writes again byte for byte.
type Config struct {
	// Version is the schema version; it must be Version.
	Version int `yaml:"version"`
	// Title is the console's title, such as the game's name: 1 to MaxTitleRunes printable characters, or empty for "Operator console".
	Title string `yaml:"title,omitempty"`
	// Services are the origins of the services' admin listeners.
	Services Services `yaml:"services,omitempty"`
}

// Services are the origins of the services' admin listeners, each an http or https origin such as https://admin.example.com with no path, or empty.
type Services struct {
	// Accounts is the account service's admin listener (accountsd).
	Accounts string `yaml:"accounts,omitempty"`
	// Cloudsave is the cloud save service's admin listener (cloudsaved).
	Cloudsave string `yaml:"cloudsave,omitempty"`
	// Leaderboard is the leaderboard service's admin listener (leaderboardd).
	Leaderboard string `yaml:"leaderboard,omitempty"`
	// Server is a game server's admin listener, which mounts gameserver.Inspector.
	Server string `yaml:"server,omitempty"`
}

// Names of the services a console manages, as Services and the console's pages name them.
const (
	ServiceAccounts    = "accounts"
	ServiceCloudsave   = "cloudsave"
	ServiceLeaderboard = "leaderboard"
	ServiceServer      = "server"
)

// ServiceNames returns the names of the services a console manages, in the order its pages list them.
func ServiceNames() []string {
	return []string{ServiceAccounts, ServiceCloudsave, ServiceLeaderboard, ServiceServer}
}

// Origin returns the origin configured for the service name, empty when it has none or name is not a service.
func (s Services) Origin(name string) string {
	switch name {
	case ServiceAccounts:
		return s.Accounts
	case ServiceCloudsave:
		return s.Cloudsave
	case ServiceLeaderboard:
		return s.Leaderboard
	case ServiceServer:
		return s.Server
	}
	return ""
}

// Origins returns the origins the services list, in ServiceNames order, each once.
func (s Services) Origins() []string {
	var out []string
	seen := map[string]bool{}
	for _, name := range ServiceNames() {
		if o := s.Origin(name); o != "" && !seen[o] {
			seen[o] = true
			out = append(out, o)
		}
	}
	return out
}

// Validate checks that c is a version 1 console configuration with a printable title and an origin for each service it names.
func (c *Config) Validate() error {
	if c == nil {
		return loaderr.Errorf("", "pass a non-nil *console.Config to Validate", "console: nil configuration")
	}
	if c.Version != Version {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of console.yaml", Version), "console: unsupported console.yaml version %d (want %d)", c.Version, Version)
	}
	if !validTitle(c.Title) {
		return loaderr.Errorf("title", fmt.Sprintf("set title to 1 to %d printable characters, such as the game's name, or remove it", MaxTitleRunes), "console: title %q is not 1 to %d printable characters", c.Title, MaxTitleRunes)
	}
	for _, name := range ServiceNames() {
		o := c.Services.Origin(name)
		if o == "" {
			continue
		}
		if err := cors.ValidateOrigins([]string{o}); err != nil {
			return loaderr.Errorf("services."+name, "set the service to the origin of its admin listener, such as https://admin.example.com, with no path, query or fragment", "console: services.%s %q is not an origin", name, o)
		}
	}
	return nil
}

func validTitle(s string) bool {
	if s == "" {
		return true
	}
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > MaxTitleRunes {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// Parse decodes and validates console.yaml. Unknown fields, duplicate keys, a missing or unsupported version and trailing documents are refused, with errors that name the line and field.
func Parse(data []byte) (*Config, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Locate(loaderr.Errorf("", fmt.Sprintf("start console.yaml with version: %d", Version), "console: empty console.yaml"), "", data, "")
	}
	var head struct {
		Version *int `yaml:"version"`
	}
	if err := yaml.Unmarshal(data, &head); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("console: %w", err), "", data, "check the YAML syntax of console.yaml")
	}
	if head.Version == nil {
		return nil, loaderr.Locate(loaderr.Errorf("version", fmt.Sprintf("add version: %d at the top of console.yaml", Version), "console: console.yaml has no version"), "", data, "")
	}
	if *head.Version != Version {
		return nil, loaderr.Locate(loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of console.yaml", Version), "console: unsupported console.yaml version %d (want %d)", *head.Version, Version), "", data, "")
	}
	var c Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("console: %w", err), "", data, "check the YAML syntax and field names of console.yaml")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Locate(loaderr.Errorf("", "keep a single YAML document in console.yaml and remove any --- separator", "console: unexpected trailing YAML document"), "", data, "")
		}
		return nil, loaderr.Locate(fmt.Errorf("console: %w", err), "", data, "remove trailing YAML content after console.yaml")
	}
	if err := c.Validate(); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	return &c, nil
}

// Load reads and parses the console.yaml at path; its errors name the file, line and field.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c, err := Parse(data)
	if err != nil {
		return nil, loaderr.Locate(err, path, nil, "")
	}
	return c, nil
}

// Marshal validates c and encodes it as deterministic 2-space YAML.
func (c *Config) Marshal() ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("console: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("console: %w", err)
	}
	return buf.Bytes(), nil
}
