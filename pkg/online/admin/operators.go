package admin

import (
	"bytes"
	"encoding/base32"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/passhash"
)

// OperatorsVersion is the operators file schema version this package reads and writes.
const OperatorsVersion = 1

// TOTPSecretsVersion is the TOTP secrets file schema version this package reads and writes.
const TOTPSecretsVersion = 1

// TOTPRequired is the value of Operator.TOTP that makes the operator sign in with a TOTP code as well as its password.
const TOTPRequired = "required"

// Operators is the operators file, operators.yaml: who may use a service's admin listener, with which role, and how each operator signs in.
//
//	version: 1
//	operators:
//	  - id: ada
//	    role: owner
//	    password: $argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g
//	    totp: required
//	  - id: ci
//	    role: viewer
//	    tokensNotBefore: 2026-11-30T12:00:00Z
//	roles:
//	  support-lead:
//	    - "*.read"
//	    - accounts.*
//
// An operator without a password cannot sign in with a session and uses bearer tokens only, as a CI job does. Unknown fields, duplicate keys and trailing documents are refused. Marshal writes the fields in the order above with 2-space indentation, the operators in the file's order and the roles sorted by name, so a file in that form reads back and writes again byte for byte.
type Operators struct {
	// Version is the schema version; it must be OperatorsVersion.
	Version int `yaml:"version"`
	// Operators are the operators, each under its own ID once.
	Operators []Operator `yaml:"operators"`
	// Roles are roles of the file's own, by name, each a list of permission patterns (see Allows). A name may not be one of BuiltinRoles.
	Roles map[string][]string `yaml:"roles,omitempty"`
}

// Operator is one operator of an operators file.
type Operator struct {
	// ID names the operator in audit records ("op:<id>") and tokens: 1 to 64 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit.
	ID string `yaml:"id"`
	// Role is a built-in role or one of the file's Roles.
	Role string `yaml:"role"`
	// Password is the argon2id hash of the operator's password in the PHC string format, as HashPassword writes it; empty for an operator that signs in with bearer tokens only.
	Password string `yaml:"password,omitempty"`
	// TOTP is TOTPRequired when sign-in also needs a TOTP code, whose secret is in the TOTP secrets file, or empty.
	TOTP string `yaml:"totp,omitempty"`
	// TokensNotBefore, when set, is an RFC 3339 UTC time in whole seconds, such as 2026-11-30T12:00:00Z: bearer tokens of the operator issued before it are refused. game admin operator add sets it, so the tokens of an earlier operator with the same ID stay refused, and game admin operator revoke-tokens moves it to the present.
	TokensNotBefore string `yaml:"tokensNotBefore,omitempty"`
}

// tokensNotBefore returns TokensNotBefore as a time, zero when it is not set.
func (op Operator) tokensNotBefore() time.Time {
	t, _ := parseNotBefore(op.TokensNotBefore)
	return t
}

// parseNotBefore parses a TokensNotBefore value, which must be in the form time.RFC3339 writes a UTC time in whole seconds.
func parseNotBefore(v string) (time.Time, error) {
	if v == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil || t.UTC().Format(time.RFC3339) != v {
		return time.Time{}, fmt.Errorf("%q is not an RFC 3339 UTC time in whole seconds", v)
	}
	return t, nil
}

// TOTPSecrets is the TOTP secrets file, kept beside the operators file under the name TOTPPath gives and readable by the service alone:
//
//	version: 1
//	secrets:
//	  - operator: ada
//	    secret: GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ
//
// A secret is the shared key of an authenticator app in unpadded base32 (RFC 4648), 16 to 64 bytes once decoded. The file holds secrets in the clear, which a TOTP check needs, so it stays out of version control while the operators file may be reviewed. Unknown fields, duplicate keys and trailing documents are refused, and Marshal writes the secrets sorted by operator, so a file in that form reads back and writes again byte for byte.
type TOTPSecrets struct {
	// Version is the schema version; it must be TOTPSecretsVersion.
	Version int `yaml:"version"`
	// Secrets are the operators' TOTP secrets, one per operator.
	Secrets []TOTPSecret `yaml:"secrets"`
}

// TOTPSecret is one operator's TOTP secret.
type TOTPSecret struct {
	// Operator is the ID of the operator in the operators file.
	Operator string `yaml:"operator"`
	// Secret is the shared key in unpadded base32.
	Secret string `yaml:"secret"`
}

// TOTPPath returns the path of the TOTP secrets file that belongs to the operators file at operatorsPath: the same name with ".totp.yaml" in place of its ".yaml" or ".yml" extension, or appended when it has neither, so operators.yaml keeps its secrets in operators.totp.yaml.
func TOTPPath(operatorsPath string) string {
	base := operatorsPath
	for _, ext := range []string{".yaml", ".yml"} {
		if b, ok := strings.CutSuffix(base, ext); ok {
			base = b
			break
		}
	}
	return base + ".totp.yaml"
}

// TOTPUsedDir returns the directory, beside the operators file at operatorsPath, where the listeners that share that file record the TOTP codes they accepted (Options.TOTPUsed): the same name with ".totp-used" in place of its ".yaml" or ".yml" extension, so operators.yaml has operators.totp-used.
func TOTPUsedDir(operatorsPath string) string {
	return strings.TrimSuffix(TOTPPath(operatorsPath), ".yaml") + "-used"
}

// base32NoPad is the encoding of TOTP secrets: RFC 4648 base32, upper case, unpadded.
var base32NoPad = base32.StdEncoding.WithPadding(base32.NoPadding)

// validID reports whether id is an operator ID or a role name: 1 to 64 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit.
func validID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case (c == '.' || c == '_' || c == '-') && i > 0:
		default:
			return false
		}
	}
	return true
}

// Validate checks that f is a version 1 operators file: operators with valid, unique IDs, known roles, well-formed password hashes and a valid totp value, and roles with valid names and patterns that do not redefine a built-in role.
func (f *Operators) Validate() error {
	if f == nil {
		return loaderr.Errorf("", "pass a non-nil *admin.Operators to Validate", "admin: nil operators file")
	}
	if f.Version != OperatorsVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of the operators file", OperatorsVersion), "admin: unsupported operators file version %d (want %d)", f.Version, OperatorsVersion)
	}
	for _, name := range sortedKeys(f.Roles) {
		path := "roles." + name
		if !validID(name) {
			return loaderr.Errorf(path, "name the role with 1 to 64 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit", "admin: invalid role name %q", name)
		}
		if _, ok := builtinRoles[name]; ok {
			return loaderr.Errorf(path, fmt.Sprintf("give the role another name: %s are built in", strings.Join(BuiltinRoles(), ", ")), "admin: role %q redefines a built-in role", name)
		}
		perms := f.Roles[name]
		if len(perms) == 0 {
			return loaderr.Errorf(path, "list at least one permission pattern such as accounts.read", "admin: role %q has no permissions", name)
		}
		for i, p := range perms {
			if !validPattern(p) {
				return loaderr.Errorf(fmt.Sprintf("%s[%d]", path, i), `write a permission as service.action, such as accounts.suspend, or a pattern "*", "service.*" or "*.action"`, "admin: role %q: invalid permission %q", name, p)
			}
			if slices.Contains(perms[:i], p) {
				return loaderr.Errorf(fmt.Sprintf("%s[%d]", path, i), "remove the duplicate permission", "admin: role %q lists %q twice", name, p)
			}
		}
	}
	seen := make(map[string]bool, len(f.Operators))
	for i, op := range f.Operators {
		path := fmt.Sprintf("operators[%d]", i)
		if !validID(op.ID) {
			return loaderr.Errorf(path+".id", "set id to 1 to 64 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit", "admin: invalid operator id %q", op.ID)
		}
		if seen[op.ID] {
			return loaderr.Errorf(path+".id", "give each operator its own id", "admin: operator %q listed twice", op.ID)
		}
		seen[op.ID] = true
		if _, ok := f.permissions(op.Role); !ok {
			return loaderr.Errorf(path+".role", fmt.Sprintf("set role to a built-in role (%s) or one defined under roles", strings.Join(BuiltinRoles(), ", ")), "admin: operator %q has unknown role %q", op.ID, op.Role)
		}
		if op.Password != "" {
			if _, err := passhash.Cost(op.Password); err != nil {
				return loaderr.Errorf(path+".password", "set password with game admin operator passwd, which writes an argon2id hash; never write a plaintext password", "admin: operator %q: password is not an argon2id hash", op.ID)
			}
		}
		if op.TOTP != "" && op.TOTP != TOTPRequired {
			return loaderr.Errorf(path+".totp", fmt.Sprintf("set totp to %q or remove it", TOTPRequired), "admin: operator %q: unknown totp value %q", op.ID, op.TOTP)
		}
		if _, err := parseNotBefore(op.TokensNotBefore); err != nil {
			return loaderr.Errorf(path+".tokensNotBefore", "set tokensNotBefore to a UTC time in whole seconds such as 2026-11-30T12:00:00Z, or run game admin operator revoke-tokens", "admin: operator %q: tokensNotBefore %v", op.ID, err)
		}
		if op.TOTP == TOTPRequired && op.Password == "" {
			return loaderr.Errorf(path+".totp", "give the operator a password with game admin operator passwd, or remove totp: a token-only operator never signs in with a code", "admin: operator %q requires TOTP but has no password", op.ID)
		}
	}
	return nil
}

// Operator returns the operator with id, and false when the file has none.
func (f *Operators) Operator(id string) (Operator, bool) {
	for _, op := range f.Operators {
		if op.ID == id {
			return op, true
		}
	}
	return Operator{}, false
}

// permissions returns the permission patterns of role, built in or defined by the file.
func (f *Operators) permissions(role string) ([]string, bool) {
	if p, ok := builtinRoles[role]; ok {
		return p, true
	}
	p, ok := f.Roles[role]
	return p, ok
}

// Permissions returns the permission patterns the role grants, built in or defined by the file, and false when the role is unknown.
func (f *Operators) Permissions(role string) ([]string, bool) {
	p, ok := f.permissions(role)
	return slices.Clone(p), ok
}

// ParseOperators decodes and validates an operators file. Unknown fields, duplicate keys and trailing documents are refused, and errors name the line and field.
func ParseOperators(data []byte) (*Operators, error) {
	var f Operators
	if err := decodeStrict(data, &f, "operators file", OperatorsVersion); err != nil {
		return nil, err
	}
	if len(f.Roles) == 0 {
		f.Roles = nil
	}
	if f.Operators == nil {
		f.Operators = []Operator{}
	}
	if err := f.Validate(); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	return &f, nil
}

// Marshal validates f and encodes it as deterministic 2-space YAML.
func (f *Operators) Marshal() ([]byte, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	c := *f
	if c.Operators == nil {
		c.Operators = []Operator{}
	}
	return encode(c, "operators file")
}

// Validate checks that s is a version 1 TOTP secrets file: one well-formed secret per operator ID.
func (s *TOTPSecrets) Validate() error {
	if s == nil {
		return loaderr.Errorf("", "pass a non-nil *admin.TOTPSecrets to Validate", "admin: nil TOTP secrets file")
	}
	if s.Version != TOTPSecretsVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of the TOTP secrets file", TOTPSecretsVersion), "admin: unsupported TOTP secrets file version %d (want %d)", s.Version, TOTPSecretsVersion)
	}
	for i, sec := range s.Secrets {
		path := fmt.Sprintf("secrets[%d]", i)
		if !validID(sec.Operator) {
			return loaderr.Errorf(path+".operator", "set operator to the id of an operator in the operators file", "admin: invalid operator id %q", sec.Operator)
		}
		if i > 0 && s.Secrets[i-1].Operator >= sec.Operator {
			return loaderr.Errorf(path+".operator", "keep one secret per operator, sorted by operator id; game admin operator totp writes them that way", "admin: TOTP secret of %q out of order or listed twice", sec.Operator)
		}
		if _, err := decodeSecret(sec.Secret); err != nil {
			return loaderr.Errorf(path+".secret", "set secret to the unpadded base32 key game admin operator totp printed, 16 to 64 bytes once decoded", "admin: TOTP secret of %q: %v", sec.Operator, err)
		}
	}
	return nil
}

// Secret returns the decoded TOTP secret of operator, and false when the file has none.
func (s *TOTPSecrets) Secret(operator string) ([]byte, bool) {
	if s == nil {
		return nil, false
	}
	for _, sec := range s.Secrets {
		if sec.Operator == operator {
			key, err := decodeSecret(sec.Secret)
			return key, err == nil
		}
	}
	return nil, false
}

// decodeSecret decodes an unpadded base32 TOTP secret of 16 to 64 bytes.
func decodeSecret(s string) ([]byte, error) {
	key, err := base32NoPad.DecodeString(s)
	if err != nil || base32NoPad.EncodeToString(key) != s {
		return nil, fmt.Errorf("not unpadded upper-case base32")
	}
	if len(key) < 16 || len(key) > 64 {
		return nil, fmt.Errorf("%d bytes, want 16 to 64", len(key))
	}
	return key, nil
}

// ParseTOTPSecrets decodes and validates a TOTP secrets file. Unknown fields, duplicate keys and trailing documents are refused, and errors name the line and field.
func ParseTOTPSecrets(data []byte) (*TOTPSecrets, error) {
	var s TOTPSecrets
	if err := decodeStrict(data, &s, "TOTP secrets file", TOTPSecretsVersion); err != nil {
		return nil, err
	}
	if s.Secrets == nil {
		s.Secrets = []TOTPSecret{}
	}
	if err := s.Validate(); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	return &s, nil
}

// Marshal validates s and encodes it as deterministic 2-space YAML.
func (s *TOTPSecrets) Marshal() ([]byte, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	c := *s
	if c.Secrets == nil {
		c.Secrets = []TOTPSecret{}
	}
	return encode(c, "TOTP secrets file")
}

// Set sets operator's secret, keeping the secrets sorted by operator.
func (s *TOTPSecrets) Set(operator, secret string) {
	i, found := slices.BinarySearchFunc(s.Secrets, operator, func(e TOTPSecret, id string) int { return strings.Compare(e.Operator, id) })
	if found {
		s.Secrets[i].Secret = secret
		return
	}
	s.Secrets = slices.Insert(s.Secrets, i, TOTPSecret{Operator: operator, Secret: secret})
}

// Remove removes operator's secret, if any.
func (s *TOTPSecrets) Remove(operator string) {
	s.Secrets = slices.DeleteFunc(s.Secrets, func(e TOTPSecret) bool { return e.Operator == operator })
}

// checkPair checks that the TOTP secrets match the operators file: a secret for every operator with totp: required and none for anyone else. totpPath names the secrets file in errors.
func checkPair(ops *Operators, secrets *TOTPSecrets, totpPath string) error {
	for i, op := range ops.Operators {
		if op.TOTP != TOTPRequired {
			continue
		}
		if _, ok := secrets.Secret(op.ID); !ok {
			return loaderr.Errorf(fmt.Sprintf("operators[%d].totp", i), fmt.Sprintf("enroll the operator with game admin operator totp %s, which writes its secret to %s", op.ID, filepath.Base(totpPath)), "admin: operator %q requires TOTP but %s has no secret for it", op.ID, filepath.Base(totpPath))
		}
	}
	if secrets == nil {
		return nil
	}
	for i, sec := range secrets.Secrets {
		op, ok := ops.Operator(sec.Operator)
		if !ok || op.TOTP != TOTPRequired {
			return &loaderr.Error{File: totpPath, Field: fmt.Sprintf("secrets[%d].operator", i), Problem: fmt.Sprintf("admin: %s holds a TOTP secret for %q, which is not an operator with totp: required", filepath.Base(totpPath), sec.Operator), Fix: "remove the secret with game admin operator totp -off, or set totp: required on the operator"}
		}
	}
	return nil
}

// decodeStrict decodes one YAML document into v, refusing unknown fields and trailing documents, and checks its version first so a file of a newer version is refused for that rather than for a field this version does not know.
func decodeStrict(data []byte, v any, what string, version int) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return loaderr.Locate(loaderr.Errorf("", fmt.Sprintf("start the %s with version: %d", what, version), "admin: empty %s", what), "", data, "")
	}
	var head struct {
		Version *int `yaml:"version"`
	}
	if err := yaml.Unmarshal(data, &head); err != nil {
		return loaderr.Locate(fmt.Errorf("admin: %s: %w", what, err), "", data, fmt.Sprintf("check the YAML syntax of the %s", what))
	}
	if head.Version == nil {
		return loaderr.Locate(loaderr.Errorf("version", fmt.Sprintf("add version: %d at the top of the %s", version, what), "admin: %s has no version", what), "", data, "")
	}
	if *head.Version != version {
		return loaderr.Locate(loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of the %s", version, what), "admin: unsupported %s version %d (want %d)", what, *head.Version, version), "", data, "")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil {
		return loaderr.Locate(fmt.Errorf("admin: %s: %w", what, err), "", data, fmt.Sprintf("check the YAML syntax and field names of the %s", what))
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return loaderr.Locate(loaderr.Errorf("", fmt.Sprintf("keep a single YAML document in the %s and remove any --- separator", what), "admin: %s: unexpected trailing YAML document", what), "", data, "")
		}
		return loaderr.Locate(fmt.Errorf("admin: %s: %w", what, err), "", data, fmt.Sprintf("remove trailing YAML content after the %s", what))
	}
	return nil
}

// encode writes v as 2-space YAML.
func encode(v any, what string) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("admin: %s: %w", what, err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("admin: %s: %w", what, err)
	}
	return buf.Bytes(), nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
