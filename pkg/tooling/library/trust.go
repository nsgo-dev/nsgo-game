package library

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	tsxpkg "github.com/nsgo-dev/nsgo-tsx/pkg/nsgopkg"
)

// The review tiers an index entry's review field takes. Only the official index (DefaultIndex) may mark an entry official or reviewed; Library.Review shows every other index's entries as community.
const (
	// ReviewOfficial marks an entry the game project publishes itself.
	ReviewOfficial = "official"
	// ReviewReviewed marks an entry the game project's maintainers reviewed.
	ReviewReviewed = "reviewed"
	// ReviewCommunity marks an entry nobody but its publisher vouches for, the tier of every entry outside the official index.
	ReviewCommunity = "community"
)

// ReviewTiers are the values an entry's review field takes, from the most to the least trusted.
var ReviewTiers = []string{ReviewOfficial, ReviewReviewed, ReviewCommunity}

// PublicKeyPrefix starts a publisher's root public key in an index, as in "ed25519:<base64>".
const PublicKeyPrefix = "ed25519:"

// SecretKeyPrefix starts a secret key file game library keygen writes, so that a secret key pasted where a public one belongs is refused rather than published.
const SecretKeyPrefix = "ed25519-secret:"

// The tsx/pkg document contexts a library's certificates, entry signatures and revocation lists are signed in, so that none of them passes for another, nor for an NSGo package or an app's own document.
const (
	certificateContext = "app:nsgo-game-library-certificate-v1"
	signatureContext   = "app:nsgo-game-library-entry-v1"
	revocationsContext = "app:nsgo-game-library-revocations-v1"
)

// Why an entry is refused; Verify's errors wrap them with the details.
var (
	// ErrUnsigned refuses an entry without a signature where signed entries are required (project.File.RequireSigned).
	ErrUnsigned = errors.New("library: the entry is not signed")
	// ErrSignature refuses an entry whose certificate or signature does not verify against its publisher's root, or says something other than the entry.
	ErrSignature = errors.New("library: the entry's signature does not verify")
	// ErrRevoked refuses an entry whose release key or digest its publisher's revocation list names.
	ErrRevoked = errors.New("library: revoked by its publisher")
	// ErrStaleRevocations refuses every entry of a publisher whose revocation list is older than one the project saw before, or missing after one was seen: an index serving it may be replaying an old list to undo a revocation.
	ErrStaleRevocations = errors.New("library: the publisher's revocation list is older than one seen before")
)

// Publisher is one publisher an index's signed entries name: the root key that certifies its release keys, and its newest revocation list.
type Publisher struct {
	// ID names the publisher, as a pack name is written (project.ValidatePackName); it is unique in the index and entries name it in their publisher field.
	ID string `yaml:"id" schema:"required"`
	// Root is the publisher's root public key, PublicKeyPrefix followed by the base64 of the 32-byte Ed25519 key. Its secret half stays offline and only certifies release keys and signs revocation lists.
	Root string `yaml:"root" schema:"required"`
	// Revocations is the publisher's newest revocation list as game library revoke writes it: the base64 of a document its root signed, naming release keys and pack digests that must not install. Empty when the publisher has revoked nothing.
	Revocations string `yaml:"revocations,omitempty"`
}

// Certificate is what a publisher's root says about a release key: whose it is and when it may sign.
type Certificate struct {
	// Publisher is the ID of the publisher whose root signed the certificate.
	Publisher string
	// Key is the release key.
	Key ed25519.PublicKey
	// NotBefore and NotAfter bound when the key may sign entries.
	NotBefore, NotAfter time.Time
}

// RevocationList is what a publisher's revocation list says.
type RevocationList struct {
	// Publisher is the ID of the publisher whose root signed the list.
	Publisher string
	// Sequence orders a publisher's lists, counting from 1: a project refuses a list older than one it saw (ErrStaleRevocations).
	Sequence uint64
	// IssuedAt is when the list was signed.
	IssuedAt time.Time
	// Keys are the IDs of revoked release keys (KeyID), and Digests the SHA-256 digests of revoked packs, each sorted and unique.
	Keys, Digests []string
}

// Verification is what Library.Verify found out about an entry.
type Verification struct {
	// Signed reports whether the entry carries a signature, which then verified.
	Signed bool
	// Publisher is the ID of the publisher that signed the entry, empty when it is unsigned.
	Publisher string
	// ReleaseKey is the ID of the release key that signed the entry, empty when it is unsigned.
	ReleaseKey string
	// Review is the entry's review tier as Library.Review shows it.
	Review string
}

type certificateBody struct {
	Format    int    `json:"format"`
	Publisher string `json:"publisher"`
	Key       string `json:"key"`
	NotBefore int64  `json:"notBefore"`
	NotAfter  int64  `json:"notAfter"`
}

type signatureBody struct {
	Format      int    `json:"format"`
	Publisher   string `json:"publisher"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	PackVersion string `json:"packVersion"`
	SHA256      string `json:"sha256"`
	SignedAt    int64  `json:"signedAt"`
}

type revocationsBody struct {
	Format    int      `json:"format"`
	Publisher string   `json:"publisher"`
	Sequence  uint64   `json:"sequence"`
	IssuedAt  int64    `json:"issuedAt"`
	Keys      []string `json:"keys"`
	Digests   []string `json:"digests"`
}

// GenerateKey makes a root or release key, as tsx/pkg makes the keys that sign NSGo packages.
func GenerateKey() (ed25519.PrivateKey, error) { return tsxpkg.GenerateKey() }

// KeyID is the ID of a public key, as revocation lists and Verification name release keys: the first 8 bytes of its SHA-256, in hex (tsx/pkg's KeyID).
func KeyID(key ed25519.PublicKey) string { return tsxpkg.KeyID(key) }

// EncodePublicKey writes key as an index's publisher root holds it: PublicKeyPrefix followed by base64.
func EncodePublicKey(key ed25519.PublicKey) string {
	return PublicKeyPrefix + tsxpkg.EncodePublicKey(key)
}

// DecodePublicKey reads a key EncodePublicKey wrote.
func DecodePublicKey(text string) (ed25519.PublicKey, error) {
	rest, ok := strings.CutPrefix(text, PublicKeyPrefix)
	if !ok {
		return nil, fmt.Errorf("library: public key %q must start with %s", text, PublicKeyPrefix)
	}
	key, err := tsxpkg.DecodePublicKey(rest)
	if err != nil {
		return nil, fmt.Errorf("library: public key: %w", err)
	}
	return key, nil
}

// EncodeSecretKey writes key as a key file holds it: SecretKeyPrefix followed by the base64 of its seed.
func EncodeSecretKey(key ed25519.PrivateKey) string {
	return SecretKeyPrefix + tsxpkg.EncodeSecretKey(key)
}

// DecodeSecretKey reads a key EncodeSecretKey wrote, ignoring surrounding spaces and line breaks.
func DecodeSecretKey(text string) (ed25519.PrivateKey, error) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(text), SecretKeyPrefix)
	if !ok {
		return nil, fmt.Errorf("library: a secret key file starts with %s", SecretKeyPrefix)
	}
	key, err := tsxpkg.DecodeSecretKey(rest)
	if err != nil {
		return nil, fmt.Errorf("library: secret key: %w", err)
	}
	return key, nil
}

// Certify has the publisher's root certify release to sign the publisher's entries between notBefore and notAfter, and returns the certificate as an entry's certificate field holds it.
func Certify(root ed25519.PrivateKey, publisher string, release ed25519.PublicKey, notBefore, notAfter time.Time) (string, error) {
	if err := validatePublisherID(publisher); err != nil {
		return "", err
	}
	if len(release) != ed25519.PublicKeySize {
		return "", fmt.Errorf("library: the release key is %d bytes, not %d", len(release), ed25519.PublicKeySize)
	}
	if !notAfter.After(notBefore) {
		return "", errors.New("library: a certificate ends after it starts")
	}
	return signDocument(root, certificateContext, certificateBody{
		Format: 1, Publisher: publisher, Key: tsxpkg.EncodePublicKey(release), NotBefore: notBefore.Unix(), NotAfter: notAfter.Unix(),
	})
}

// ParseCertificate reads a certificate without checking who signed it, for showing what it says; Verify checks it against the publisher's root.
func ParseCertificate(text string) (Certificate, error) {
	s, err := decodeSigned(text)
	if err != nil {
		return Certificate{}, fmt.Errorf("library: certificate: %w", err)
	}
	data, err := base64.StdEncoding.DecodeString(s.Body)
	if err != nil {
		return Certificate{}, fmt.Errorf("library: certificate: the body is not base64: %w", err)
	}
	var b certificateBody
	if err := decodeJSONStrict(data, &b); err != nil {
		return Certificate{}, fmt.Errorf("library: certificate: %w", err)
	}
	return b.certificate()
}

func (b certificateBody) certificate() (Certificate, error) {
	if b.Format != 1 {
		return Certificate{}, fmt.Errorf("library: certificate format %d", b.Format)
	}
	key, err := tsxpkg.DecodePublicKey(b.Key)
	if err != nil {
		return Certificate{}, fmt.Errorf("library: certificate: %w", err)
	}
	return Certificate{Publisher: b.Publisher, Key: key, NotBefore: time.Unix(b.NotBefore, 0), NotAfter: time.Unix(b.NotAfter, 0)}, nil
}

// SignEntry signs e with release, which certificate certifies, at time at: it sets e's publisher, certificate and signature. It refuses a certificate whose key is not release's or whose time does not cover at.
func SignEntry(e *Entry, release ed25519.PrivateKey, certificate string, at time.Time) error {
	c, err := ParseCertificate(certificate)
	if err != nil {
		return err
	}
	if !c.Key.Equal(release.Public()) {
		return fmt.Errorf("library: the certificate is for release key %s, not %s", KeyID(c.Key), KeyID(release.Public().(ed25519.PublicKey)))
	}
	if at.Before(c.NotBefore) || at.After(c.NotAfter) {
		return fmt.Errorf("library: the certificate of release key %s covers %s to %s, not %s", KeyID(c.Key), c.NotBefore.UTC().Format(time.RFC3339), c.NotAfter.UTC().Format(time.RFC3339), at.UTC().Format(time.RFC3339))
	}
	sig, err := signDocument(release, signatureContext, signatureBody{
		Format: 1, Publisher: c.Publisher, Name: e.Name, Kind: e.Kind, PackVersion: e.PackVersion, SHA256: e.SHA256, SignedAt: at.Unix(),
	})
	if err != nil {
		return err
	}
	e.Publisher, e.Certificate, e.Signature = c.Publisher, certificate, sig
	return nil
}

// Revoke has the publisher's root sign list, whose Publisher and Sequence (1 or more) must be set, and returns it as a publisher's revocations field holds it. Keys and digests are lower-cased, sorted and made unique, and IssuedAt is set to now when it is zero.
func Revoke(root ed25519.PrivateKey, list RevocationList) (string, error) {
	if err := validatePublisherID(list.Publisher); err != nil {
		return "", err
	}
	if list.Sequence == 0 {
		return "", errors.New("library: revocation lists count from 1")
	}
	b := revocationsBody{Format: 1, Publisher: list.Publisher, Sequence: list.Sequence, IssuedAt: list.IssuedAt.Unix(), Keys: normalizeIDs(list.Keys), Digests: normalizeIDs(list.Digests)}
	if list.IssuedAt.IsZero() {
		b.IssuedAt = time.Now().Unix()
	}
	for _, k := range b.Keys {
		if !isKeyID(k) {
			return "", fmt.Errorf("library: %q is not a release key ID (16 hexadecimal digits)", k)
		}
	}
	for _, d := range b.Digests {
		if !project.IsSHA256(d) {
			return "", fmt.Errorf("library: %q is not a pack digest (64 hexadecimal digits)", d)
		}
	}
	return signDocument(root, revocationsContext, b)
}

// normalizeIDs lower-cases ids, then sorts them and drops duplicates, returning an empty, non-nil list for none so a signed list always holds the field.
func normalizeIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, strings.ToLower(id))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// isKeyID reports whether s is a KeyID: 16 lower-case hexadecimal digits.
func isKeyID(s string) bool {
	if len(s) != 16 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil && strings.ToLower(s) == s
}

// RootKey returns the publisher's root key.
func (p *Publisher) RootKey() (ed25519.PublicKey, error) { return DecodePublicKey(p.Root) }

// RevocationList returns the publisher's revocation list once its root verifies it, or nil when it has none.
func (p *Publisher) RevocationList() (*RevocationList, error) {
	if p.Revocations == "" {
		return nil, nil
	}
	root, err := p.RootKey()
	if err != nil {
		return nil, err
	}
	var b revocationsBody
	if err := openDocument(p.Revocations, revocationsContext, root, &b); err != nil {
		return nil, fmt.Errorf("%w: publisher %s's revocation list: %v", ErrSignature, p.ID, err)
	}
	if b.Format != 1 {
		return nil, fmt.Errorf("library: publisher %s's revocation list has format %d", p.ID, b.Format)
	}
	if b.Publisher != p.ID {
		return nil, fmt.Errorf("%w: publisher %s's revocation list is %s's", ErrSignature, p.ID, b.Publisher)
	}
	return &RevocationList{Publisher: b.Publisher, Sequence: b.Sequence, IssuedAt: time.Unix(b.IssuedAt, 0), Keys: b.Keys, Digests: b.Digests}, nil
}

// Official reports whether l is the official library, the one DefaultIndex names, whose entries alone may be marked official or reviewed.
func (l *Library) Official() bool { return l.Location == DefaultIndex }

// Review returns the review tier e shows in l: its review field in the official library, and community everywhere else or when the field is empty.
func (l *Library) Review(e Entry) string {
	if l.Official() && e.Review != "" {
		return e.Review
	}
	return ReviewCommunity
}

// Verify checks the entry called name: its certificate against its publisher's root, its signature against the release key the certificate names, and neither the key nor the entry's digest revoked by the publisher's list. An unsigned entry verifies, as Verification.Signed reports, unless requireSigned is set, when it is refused with ErrUnsigned. When state is not nil, a publisher's list older than one state saw before is refused with ErrStaleRevocations, and a newer one is recorded in state, even when the entry is then refused.
func (l *Library) Verify(name string, state *TrustState, requireSigned bool) (Verification, error) {
	e, ok := l.Index.Find(name)
	if !ok {
		return Verification{}, fmt.Errorf("library: no pack %q in %s", name, l.Location)
	}
	v := Verification{Review: l.Review(e)}
	if e.Signature == "" {
		if requireSigned {
			return v, fmt.Errorf("%w: %s in %s, and the project requires signed packs (requireSigned in %s)", ErrUnsigned, name, l.Location, project.FileName)
		}
		return v, nil
	}
	pub, ok := l.Index.FindPublisher(e.Publisher)
	if !ok {
		return v, fmt.Errorf("library: %s names publisher %q, which the index does not list", name, e.Publisher)
	}
	root, err := pub.RootKey()
	if err != nil {
		return v, err
	}
	list, err := pub.RevocationList()
	if err != nil {
		return v, err
	}
	if state != nil {
		if err := state.observe(pub.ID, root, list); err != nil {
			return v, err
		}
	}
	var cb certificateBody
	if err := openDocument(e.Certificate, certificateContext, root, &cb); err != nil {
		return v, fmt.Errorf("%w: %s's certificate is not publisher %s's: %v", ErrSignature, name, pub.ID, err)
	}
	cert, err := cb.certificate()
	if err != nil {
		return v, err
	}
	if cert.Publisher != pub.ID {
		return v, fmt.Errorf("%w: %s's certificate is for publisher %s, not %s", ErrSignature, name, cert.Publisher, pub.ID)
	}
	keyID := KeyID(cert.Key)
	if list != nil && slices.Contains(list.Keys, keyID) {
		return v, fmt.Errorf("%w: %s was signed with release key %s, which publisher %s revoked", ErrRevoked, name, keyID, pub.ID)
	}
	if list != nil && slices.Contains(list.Digests, e.SHA256) {
		return v, fmt.Errorf("%w: publisher %s revoked %s %s (%s)", ErrRevoked, pub.ID, name, e.PackVersion, e.SHA256)
	}
	var sb signatureBody
	if err := openDocument(e.Signature, signatureContext, cert.Key, &sb); err != nil {
		return v, fmt.Errorf("%w: %s: %v", ErrSignature, name, err)
	}
	signed := signatureBody{Format: 1, Publisher: pub.ID, Name: e.Name, Kind: e.Kind, PackVersion: e.PackVersion, SHA256: e.SHA256, SignedAt: sb.SignedAt}
	if sb != signed {
		return v, fmt.Errorf("%w: %s: the signature is for %s %s pack %s %s (%s), not this entry", ErrSignature, name, sb.Publisher, sb.Kind, sb.Name, sb.PackVersion, sb.SHA256)
	}
	if at := time.Unix(sb.SignedAt, 0); at.Before(cert.NotBefore) || at.After(cert.NotAfter) {
		return v, fmt.Errorf("%w: %s was signed at %s, outside its certificate's %s to %s", ErrSignature, name, at.UTC().Format(time.RFC3339), cert.NotBefore.UTC().Format(time.RFC3339), cert.NotAfter.UTC().Format(time.RFC3339))
	}
	v.Signed, v.Publisher, v.ReleaseKey = true, pub.ID, keyID
	return v, nil
}

// RevokedDigest reports whether the revocation list of the publisher with ID publisher names digest, as Verify consults only the list of an entry's own publisher; an unknown publisher, or a list that does not verify, revokes nothing here, and Verify refuses the entries of a publisher whose list does not verify.
func (l *Library) RevokedDigest(publisher, digest string) bool {
	p, ok := l.Index.FindPublisher(publisher)
	if !ok {
		return false
	}
	list, err := p.RevocationList()
	return err == nil && list != nil && slices.Contains(list.Digests, digest)
}

// signDocument signs body with key in context and returns the base64 of the signed envelope's JSON, the form an index holds.
func signDocument(key ed25519.PrivateKey, context string, body any) (string, error) {
	s, err := tsxpkg.SignDocument(key, context, body)
	if err != nil {
		return "", fmt.Errorf("library: sign: %w", err)
	}
	data, err := json.Marshal(s)
	if err != nil {
		return "", fmt.Errorf("library: sign: %w", err)
	}
	return base64.StdEncoding.EncodeToString(data), nil
}

// decodeSigned reads the envelope signDocument wrote.
func decodeSigned(text string) (tsxpkg.Signed, error) {
	data, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return tsxpkg.Signed{}, fmt.Errorf("not base64: %w", err)
	}
	var s tsxpkg.Signed
	if err := decodeJSONStrict(data, &s); err != nil {
		return tsxpkg.Signed{}, err
	}
	return s, nil
}

// isSigned reports whether text has the form signDocument writes, without checking its signature.
func isSigned(text string) bool {
	_, err := decodeSigned(text)
	return err == nil
}

// openDocument verifies text, as signDocument wrote it, with key in context, and decodes its body into v.
func openDocument(text, context string, key ed25519.PublicKey, v any) error {
	s, err := decodeSigned(text)
	if err != nil {
		return err
	}
	return s.Open(context, []ed25519.PublicKey{key}, v)
}

// decodeJSONStrict decodes one JSON value into v, refusing fields v lacks.
func decodeJSONStrict(data []byte, v any) error {
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("trailing data after the JSON value")
	}
	return nil
}

// validatePublisherID refuses a publisher ID a pack name could not be.
func validatePublisherID(id string) error {
	if err := project.ValidatePackName(id); err != nil {
		return fmt.Errorf("library: publisher ID: %w", err)
	}
	return nil
}
