package economy

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"io"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/cors"
	"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth"
)

// ConfigVersion is the configuration file schema version this package reads and writes.
const ConfigVersion = 1

// DefaultAudience is the player token audience the service accepts when Config.Audience is empty. The account service issues tokens for it on request (accounts.Service.RefreshFor), never at sign-in, so the token a player sends a game server cannot reach the player's wallet.
const DefaultAudience = "economy"

// DefaultServerAudience is the bearer token audience the server-only routes accept when Config.ServerAudience is empty. It must differ from the player audience so a player token can never mint currency.
const DefaultServerAudience = "economy-server"

// DefaultServerIssuer is the issuer used when building a server token verifier from Config.ServerKeys and Config.ServerIssuer is empty.
const DefaultServerIssuer = "economy-server"

// Config declares an economy's currencies, item kinds, catalog exchanges, store products and HTTP service settings, kept in economy.yaml:
//
//	version: 1
//	audience: economy
//	serverAudience: economy-server
//	currencies:
//	  - id: coins
//	    cap: 1000000
//	  - id: gems
//	items:
//	  - id: health-potion
//	    cap: 99
//	exchanges:
//	  - id: buy-potion
//	    spendCurrencies:
//	      - id: coins
//	        amount: 50
//	    grantItems:
//	      - id: health-potion
//	        amount: 1
//	products:
//	  - id: com.example.game.gems100
//	    currencies:
//	      - id: gems
//	        amount: 100
//	allowedOrigins:
//	  - https://play.example.com
//	metrics: 127.0.0.1:9104
//
// An optional admin: block (admin.Config) at the end gives the daemon an admin listener for operators.
//
// Unknown fields and trailing documents are refused. Marshal writes the canonical form with 2-space indentation in the field order above, omitting empty optional fields. A file in that form reads back and writes again unchanged.
type Config struct {
	// Version is the schema version; it must be ConfigVersion.
	Version int `yaml:"version"`
	// Audience is the player token audience Handler accepts, which the account service must list in its audiences; empty means DefaultAudience. It must differ from ServerTokenAudience, the key set's game server audience, "accounts" and "admin".
	Audience string `yaml:"audience,omitempty"`
	// ServerAudience is the bearer token audience accepted by the server-only grant, spend and exchange routes; empty means DefaultServerAudience. It must differ from TokenAudience, "accounts" and "admin".
	ServerAudience string `yaml:"serverAudience,omitempty"`
	// ServerIssuer is the issuer expected in server tokens when ServerKeys is used; empty means DefaultServerIssuer.
	ServerIssuer string `yaml:"serverIssuer,omitempty"`
	// Currencies declares the economy's currencies and optional balance caps (0 for no cap).
	Currencies []Currency `yaml:"currencies"`
	// Items declares the economy's stackable item kinds and optional per-account caps (0 for no cap).
	Items []Item `yaml:"items,omitempty"`
	// Exchanges declares catalog-defined atomic exchanges that players may call with their own token.
	Exchanges []CatalogExchange `yaml:"exchanges,omitempty"`
	// Products declares in-app store product IDs and the currencies and/or items granted per unit purchased.
	Products []Product `yaml:"products,omitempty"`
	// ServerKeys lists the Ed25519 public keys of game servers or other backend services allowed to call server routes when Options.ServerTokens is nil.
	ServerKeys []authtoken.PublicKey `yaml:"serverKeys,omitempty"`
	// AllowedOrigins lists the web origins ("https://play.example.com") whose pages may call the player routes from a browser.
	AllowedOrigins []string `yaml:"allowedOrigins,omitempty"`
	// Metrics, when set, is the TCP address economyd serves GET /healthz, /readyz and /metrics on.
	Metrics string `yaml:"metrics,omitempty"`
	// Admin, when set, gives economyd an admin listener for operators (package admin).
	Admin *admin.Config `yaml:"admin,omitempty"`
}

// DefaultConfig returns a starter configuration with DefaultAudience, DefaultServerAudience and one "coins" currency.
func DefaultConfig() Config {
	return Config{
		Version:        ConfigVersion,
		Audience:       DefaultAudience,
		ServerAudience: DefaultServerAudience,
		Currencies:     []Currency{{ID: "coins"}},
	}
}

// TokenAudience is the player token audience the service accepts: Audience, or DefaultAudience when empty.
func (c Config) TokenAudience() string {
	if c.Audience == "" {
		return DefaultAudience
	}
	return c.Audience
}

// ServerTokenAudience is the server token audience the service accepts: ServerAudience, or DefaultServerAudience when empty.
func (c Config) ServerTokenAudience() string {
	if c.ServerAudience == "" {
		return DefaultServerAudience
	}
	return c.ServerAudience
}

// ServerTokenIssuer is the issuer expected in server tokens built from ServerKeys: ServerIssuer, or DefaultServerIssuer when empty.
func (c Config) ServerTokenIssuer() string {
	if c.ServerIssuer == "" {
		return DefaultServerIssuer
	}
	return c.ServerIssuer
}

// Validate checks that c is a valid version 1 configuration.
func (c Config) Validate() error {
	if c.Version != ConfigVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of the economy config", ConfigVersion), "economy: unsupported config version %d", c.Version)
	}
	aud := c.TokenAudience()
	if aud == authtoken.AccountServiceAudience {
		return loaderr.Errorf("audience", fmt.Sprintf("set audience to a service name such as %q, not %q", DefaultAudience, authtoken.AccountServiceAudience), "economy: audience %q is reserved for the account service", authtoken.AccountServiceAudience)
	}
	if aud == authtoken.AdminAudience {
		return loaderr.Errorf("audience", fmt.Sprintf("set audience to a service name such as %q, not %q", DefaultAudience, authtoken.AdminAudience), "economy: audience %q is reserved for operator tokens", authtoken.AdminAudience)
	}
	srvAud := c.ServerTokenAudience()
	if srvAud == authtoken.AccountServiceAudience {
		return loaderr.Errorf("serverAudience", fmt.Sprintf("set serverAudience to a dedicated server audience such as %q, not %q", DefaultServerAudience, authtoken.AccountServiceAudience), "economy: serverAudience %q is reserved for the account service", authtoken.AccountServiceAudience)
	}
	if srvAud == authtoken.AdminAudience {
		return loaderr.Errorf("serverAudience", fmt.Sprintf("set serverAudience to a dedicated server audience such as %q, not %q", DefaultServerAudience, authtoken.AdminAudience), "economy: serverAudience %q is reserved for operator tokens", authtoken.AdminAudience)
	}
	if srvAud == aud {
		return loaderr.Errorf("serverAudience", "set serverAudience to a value different from audience so player tokens cannot call server routes", "economy: serverAudience %q must differ from audience %q", srvAud, aud)
	}
	currencies := make(map[string]bool, len(c.Currencies))
	for i, cur := range c.Currencies {
		path := fmt.Sprintf("currencies[%d]", i)
		if !validID(cur.ID) || currencies[cur.ID] {
			return loaderr.Errorf(path+".id", "give each currency a unique ID of letters, digits, '.', '_' or '-'", "economy: invalid currency %q", cur.ID)
		}
		if cur.Cap < 0 {
			return loaderr.Errorf(path+".cap", "set cap to 0 (no cap) or a positive integer", "economy: invalid currency %q", cur.ID)
		}
		currencies[cur.ID] = true
	}
	items := make(map[string]bool, len(c.Items))
	for i, it := range c.Items {
		path := fmt.Sprintf("items[%d]", i)
		if !validID(it.ID) || items[it.ID] {
			return loaderr.Errorf(path+".id", "give each item a unique ID of letters, digits, '.', '_' or '-'", "economy: invalid item %q", it.ID)
		}
		if it.Cap < 0 {
			return loaderr.Errorf(path+".cap", "set cap to 0 (no cap) or a positive integer", "economy: invalid item %q", it.ID)
		}
		items[it.ID] = true
	}
	exchanges := make(map[string]bool, len(c.Exchanges))
	for i, ex := range c.Exchanges {
		path := fmt.Sprintf("exchanges[%d]", i)
		if !validID(ex.ID) || exchanges[ex.ID] {
			return loaderr.Errorf(path+".id", "give each exchange a unique ID of letters, digits, '.', '_' or '-'", "economy: invalid exchange %q", ex.ID)
		}
		if len(ex.SpendCurrencies) == 0 && len(ex.SpendItems) == 0 {
			return loaderr.Errorf(path, "declare at least one entry in spendCurrencies or spendItems", "economy: exchange %q must spend at least one currency or item", ex.ID)
		}
		if len(ex.GrantCurrencies) == 0 && len(ex.GrantItems) == 0 {
			return loaderr.Errorf(path, "declare at least one entry in grantCurrencies or grantItems", "economy: exchange %q must grant at least one currency or item", ex.ID)
		}
		if err := validateAmounts(path+".spendCurrencies", ex.SpendCurrencies, currencies, "currency"); err != nil {
			return err
		}
		if err := validateAmounts(path+".spendItems", ex.SpendItems, items, "item"); err != nil {
			return err
		}
		if err := validateAmounts(path+".grantCurrencies", ex.GrantCurrencies, currencies, "currency"); err != nil {
			return err
		}
		if err := validateAmounts(path+".grantItems", ex.GrantItems, items, "item"); err != nil {
			return err
		}
		exchanges[ex.ID] = true
	}
	products := make(map[string]bool, len(c.Products))
	for i, p := range c.Products {
		path := fmt.Sprintf("products[%d]", i)
		if !validProductID(p.ID) || products[p.ID] {
			return loaderr.Errorf(path+".id", "give each product a unique non-empty store product ID", "economy: invalid product %q", p.ID)
		}
		if len(p.Currencies) == 0 && len(p.Items) == 0 {
			return loaderr.Errorf(path, "declare at least one entry in currencies or items", "economy: product %q must grant at least one currency or item", p.ID)
		}
		if err := validateAmounts(path+".currencies", p.Currencies, currencies, "currency"); err != nil {
			return err
		}
		if err := validateAmounts(path+".items", p.Items, items, "item"); err != nil {
			return err
		}
		products[p.ID] = true
	}
	seenKeys := make(map[string]bool, len(c.ServerKeys))
	for i, k := range c.ServerKeys {
		path := fmt.Sprintf("serverKeys[%d]", i)
		pub, err := decodePublicKey(k)
		if err != nil {
			return loaderr.Errorf(path, "set id to authtoken.KeyID(pub) and key to the base64-encoded 32-byte Ed25519 public key", "economy: serverKeys[%d]: %v", i, err)
		}
		if want := authtoken.KeyID(pub); k.ID != want {
			return loaderr.Errorf(path+".id", fmt.Sprintf("set id to %q to match the public key", want), "economy: serverKeys[%d]: key ID %q does not match key", i, k.ID)
		}
		if seenKeys[k.ID] {
			return loaderr.Errorf(path+".id", "remove the duplicate server key", "economy: server key %q listed twice", k.ID)
		}
		seenKeys[k.ID] = true
	}
	if err := cors.ValidateOrigins(c.AllowedOrigins); err != nil {
		return loaderr.Errorf("allowedOrigins", "set each allowedOrigins entry to an origin such as https://play.example.com with no path, query or fragment", "economy: %w", err)
	}
	if c.Metrics != "" {
		if err := servicehealth.CheckAddr(c.Metrics); err != nil {
			return loaderr.Errorf("metrics", "set metrics to a listen address with a port such as 127.0.0.1:9104, or remove it to serve no metrics", "economy: metrics: %w", err)
		}
	}
	return c.Admin.Validate("admin")
}

func validateAmounts(basePath string, list []Amount, known map[string]bool, kind string) error {
	seen := make(map[string]bool, len(list))
	for i, a := range list {
		path := fmt.Sprintf("%s[%d]", basePath, i)
		if !known[a.ID] {
			return loaderr.Errorf(path+".id", fmt.Sprintf("declare %q under %ss or fix the ID", a.ID, kind), "economy: unknown %s %q", kind, a.ID)
		}
		if seen[a.ID] {
			return loaderr.Errorf(path+".id", fmt.Sprintf("combine duplicate %s %q into one entry", kind, a.ID), "economy: duplicate %s %q", kind, a.ID)
		}
		if a.Amount <= 0 {
			return loaderr.Errorf(path+".amount", "set amount to a positive integer", "economy: %s %q amount %d must be positive", kind, a.ID, a.Amount)
		}
		seen[a.ID] = true
	}
	return nil
}

func decodePublicKey(k authtoken.PublicKey) (ed25519.PublicKey, error) {
	if k.ID == "" || k.Key == "" {
		return nil, fmt.Errorf("id and key are required")
	}
	raw, err := base64.StdEncoding.DecodeString(k.Key)
	if err != nil {
		return nil, fmt.Errorf("key is not valid base64: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("key is %d bytes, want %d", len(raw), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(raw), nil
}

// validID checks an economy identifier (currency, item or exchange ID): 1 to 64 ASCII bytes of letters, digits, '.', '_' and '-', starting with a letter or digit.
func validID(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if i == 0 && !isAlphaNum {
			return false
		}
		if !isAlphaNum && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// validProductID checks a store product ID: 1 to 128 bytes of UTF-8 without whitespace or control characters.
func validProductID(s string) bool {
	if len(s) == 0 || len(s) > 128 || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r <= 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// ParseConfig decodes and validates an economy.yaml configuration. Unknown fields and trailing documents are refused.
func ParseConfig(data []byte) (Config, error) {
	var c Config
	if len(bytes.TrimSpace(data)) == 0 {
		return Config{}, loaderr.Locate(loaderr.Errorf("", fmt.Sprintf("add an economy config starting with version: %d", ConfigVersion), "economy: empty config"), "", data, "")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return Config{}, loaderr.Locate(fmt.Errorf("economy: config: %w", err), "", data, "check the YAML syntax and field names in the economy config")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return Config{}, loaderr.Locate(loaderr.Errorf("", "keep a single YAML document in the economy config and remove any --- separator", "economy: config: unexpected trailing YAML document"), "", data, "")
		}
		return Config{}, loaderr.Locate(fmt.Errorf("economy: config: %w", err), "", data, "remove trailing YAML content after the economy config")
	}
	if len(c.Items) == 0 {
		c.Items = nil
	}
	if len(c.Exchanges) == 0 {
		c.Exchanges = nil
	}
	if len(c.Products) == 0 {
		c.Products = nil
	}
	if len(c.ServerKeys) == 0 {
		c.ServerKeys = nil
	}
	if len(c.AllowedOrigins) == 0 {
		c.AllowedOrigins = nil
	}
	c.Admin.Normalize()
	if err := c.Validate(); err != nil {
		return Config{}, loaderr.Locate(err, "", data, "")
	}
	return c, nil
}

// Marshal validates c and encodes it as deterministic 2-space YAML.
func (c Config) Marshal() ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("economy: config: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("economy: config: %w", err)
	}
	return buf.Bytes(), nil
}
