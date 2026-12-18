package library_test

import (
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/library"
)

// publisherKeys are a publisher's root key and a release key the root certified.
type publisherKeys struct {
	id      string
	root    ed25519.PrivateKey
	release ed25519.PrivateKey
	cert    string
}

func newPublisher(t *testing.T, id string) publisherKeys {
	t.Helper()
	root, err := library.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	release, err := library.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cert, err := library.Certify(root, id, release.Public().(ed25519.PublicKey), now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	return publisherKeys{id: id, root: root, release: release, cert: cert}
}

func (p publisherKeys) entry() library.Publisher {
	return library.Publisher{ID: p.id, Root: library.EncodePublicKey(p.root.Public().(ed25519.PublicKey))}
}

func (p publisherKeys) releaseID() string {
	return library.KeyID(p.release.Public().(ed25519.PublicKey))
}

const tilesSum = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"

func tilesEntry() library.Entry {
	return library.Entry{Name: "tiles", Kind: "asset", PackVersion: "1.0.0", Description: "Tiles.", License: "MIT", Source: "packs/tiles", SHA256: tilesSum}
}

// signedIndex returns a version 2 index listing pubs and the tiles entry signed by signer.
func signedIndex(t *testing.T, signer publisherKeys, pubs ...publisherKeys) *library.Index {
	t.Helper()
	idx := &library.Index{Version: library.IndexVersion}
	for _, p := range pubs {
		idx.Publishers = append(idx.Publishers, p.entry())
	}
	e := tilesEntry()
	if err := library.SignEntry(&e, signer.release, signer.cert, time.Now()); err != nil {
		t.Fatal(err)
	}
	idx.Packs = append(idx.Packs, e)
	return idx
}

// openIndex encodes idx, reads it back as a library in memory and returns it, so every test goes through ParseIndex.
func openIndex(t *testing.T, idx *library.Index) *library.Library {
	t.Helper()
	data, err := library.EncodeIndex(idx)
	if err != nil {
		t.Fatal(err)
	}
	lib, err := library.OpenFS(fstest.MapFS{library.IndexFileName: {Data: data}}, library.IndexFileName)
	if err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	return lib
}

func revoke(t *testing.T, p publisherKeys, seq uint64, keys, digests []string) string {
	t.Helper()
	list, err := library.Revoke(p.root, library.RevocationList{Publisher: p.id, Sequence: seq, Keys: keys, Digests: digests})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestVerifyAValidSignature(t *testing.T) {
	alice := newPublisher(t, "alice")
	lib := openIndex(t, signedIndex(t, alice, alice))
	v, err := lib.Verify("tiles", library.NewTrustState(), true)
	if err != nil {
		t.Fatal(err)
	}
	want := library.Verification{Signed: true, Publisher: "alice", ReleaseKey: alice.releaseID(), Review: library.ReviewCommunity}
	if v != want {
		t.Fatalf("Verify = %+v, want %+v", v, want)
	}
}

func TestVerifyRefusesAWrongPublisher(t *testing.T) {
	alice, mallory := newPublisher(t, "alice"), newPublisher(t, "mallory")
	// Mallory signs with her own release key but claims to be alice: alice's root did not certify it.
	idx := signedIndex(t, mallory, alice, mallory)
	idx.Packs[0].Publisher = "alice"
	if _, err := openIndex(t, idx).Verify("tiles", nil, false); !errors.Is(err, library.ErrSignature) {
		t.Fatalf("a certificate of another publisher's root: %v, want ErrSignature", err)
	}
	// Mallory lists alice under her own root: the certificate says alice, the root that signed it is mallory's.
	idx = signedIndex(t, alice, alice)
	idx.Publishers[0].Root = mallory.entry().Root
	if _, err := openIndex(t, idx).Verify("tiles", nil, false); !errors.Is(err, library.ErrSignature) {
		t.Fatalf("a swapped root: %v, want ErrSignature", err)
	}
}

func TestVerifyRefusesATamperedEntry(t *testing.T) {
	alice := newPublisher(t, "alice")
	idx := signedIndex(t, alice, alice)
	idx.Packs[0].SHA256 = strings.Repeat("0", 64)
	if _, err := openIndex(t, idx).Verify("tiles", nil, false); !errors.Is(err, library.ErrSignature) {
		t.Fatalf("a changed digest: %v, want ErrSignature", err)
	}
	idx = signedIndex(t, alice, alice)
	idx.Packs[0].PackVersion = "1.0.1"
	if _, err := openIndex(t, idx).Verify("tiles", nil, false); !errors.Is(err, library.ErrSignature) {
		t.Fatalf("a changed version: %v, want ErrSignature", err)
	}
}

func TestVerifyRefusesARevokedKey(t *testing.T) {
	alice := newPublisher(t, "alice")
	idx := signedIndex(t, alice, alice)
	idx.Publishers[0].Revocations = revoke(t, alice, 1, []string{alice.releaseID()}, nil)
	if _, err := openIndex(t, idx).Verify("tiles", nil, false); !errors.Is(err, library.ErrRevoked) {
		t.Fatalf("a revoked release key: %v, want ErrRevoked", err)
	}
}

func TestVerifyRefusesARevokedDigest(t *testing.T) {
	alice := newPublisher(t, "alice")
	idx := signedIndex(t, alice, alice)
	idx.Publishers[0].Revocations = revoke(t, alice, 1, nil, []string{tilesSum})
	lib := openIndex(t, idx)
	if _, err := lib.Verify("tiles", nil, false); !errors.Is(err, library.ErrRevoked) {
		t.Fatalf("a revoked digest: %v, want ErrRevoked", err)
	}
	if !lib.RevokedDigest("alice", tilesSum) {
		t.Fatal("RevokedDigest does not report the digest alice revoked")
	}
	if lib.RevokedDigest("alice", strings.Repeat("1", 64)) {
		t.Fatal("RevokedDigest reports a digest nobody revoked")
	}
	if lib.RevokedDigest("", tilesSum) || lib.RevokedDigest("nobody", tilesSum) {
		t.Fatal("RevokedDigest reports a digest for a publisher that did not revoke it")
	}
}

func TestAnotherPublishersRevocationListRevokesNothing(t *testing.T) {
	alice, mallory := newPublisher(t, "alice"), newPublisher(t, "mallory")
	idx := signedIndex(t, alice, alice, mallory)
	idx.Publishers[1].Revocations = revoke(t, mallory, 1, []string{alice.releaseID()}, []string{tilesSum})
	lib := openIndex(t, idx)
	if _, err := lib.Verify("tiles", nil, false); err != nil {
		t.Fatalf("an entry another publisher's list names: %v", err)
	}
	if lib.RevokedDigest("alice", tilesSum) {
		t.Fatal("RevokedDigest counts mallory's list against alice's release")
	}
	if !lib.RevokedDigest("mallory", tilesSum) {
		t.Fatal("RevokedDigest does not read mallory's own list")
	}
}

func TestVerifyRefusesARevocationListAnotherRootSigned(t *testing.T) {
	alice, mallory := newPublisher(t, "alice"), newPublisher(t, "mallory")
	idx := signedIndex(t, alice, alice)
	forged, err := library.Revoke(mallory.root, library.RevocationList{Publisher: "alice", Sequence: 9})
	if err != nil {
		t.Fatal(err)
	}
	idx.Publishers[0].Revocations = forged
	if _, err := openIndex(t, idx).Verify("tiles", nil, false); !errors.Is(err, library.ErrSignature) {
		t.Fatalf("a forged list: %v, want ErrSignature", err)
	}
}

func TestVerifyRefusesAReplayedRevocationList(t *testing.T) {
	alice := newPublisher(t, "alice")
	state := library.NewTrustState()
	idx := signedIndex(t, alice, alice)
	idx.Publishers[0].Revocations = revoke(t, alice, 2, nil, []string{strings.Repeat("a", 64)})
	if _, err := openIndex(t, idx).Verify("tiles", state, false); err != nil {
		t.Fatal(err)
	}
	if len(state.Revocations) != 1 || state.Revocations[0].Sequence != 2 || state.Revocations[0].Publisher != "alice" {
		t.Fatalf("state after list 2 = %+v", state.Revocations)
	}

	// The index goes back to list 1, which did not revoke the digest list 2 did: the project refuses it.
	idx.Publishers[0].Revocations = revoke(t, alice, 1, nil, nil)
	if _, err := openIndex(t, idx).Verify("tiles", state, false); !errors.Is(err, library.ErrStaleRevocations) {
		t.Fatalf("a replayed list: %v, want ErrStaleRevocations", err)
	}
	// Dropping the list altogether is a replay too.
	idx.Publishers[0].Revocations = ""
	if _, err := openIndex(t, idx).Verify("tiles", state, false); !errors.Is(err, library.ErrStaleRevocations) {
		t.Fatalf("a dropped list: %v, want ErrStaleRevocations", err)
	}
	// Without state, nothing was seen and either verifies.
	if _, err := openIndex(t, idx).Verify("tiles", nil, false); err != nil {
		t.Fatal(err)
	}
	// The same list again, and a newer one, are accepted.
	for _, seq := range []uint64{2, 3} {
		idx.Publishers[0].Revocations = revoke(t, alice, seq, nil, nil)
		if _, err := openIndex(t, idx).Verify("tiles", state, false); err != nil {
			t.Fatalf("list %d: %v", seq, err)
		}
	}
	if state.Revocations[0].Sequence != 3 {
		t.Fatalf("state after list 3 = %+v", state.Revocations)
	}
}

func TestVerifyAnUnsignedEntry(t *testing.T) {
	lib := openIndex(t, &library.Index{Version: library.IndexVersion, Packs: []library.Entry{tilesEntry()}})
	v, err := lib.Verify("tiles", nil, false)
	if err != nil || v.Signed || v.Publisher != "" || v.Review != library.ReviewCommunity {
		t.Fatalf("without requireSigned: %+v, %v", v, err)
	}
	if _, err := lib.Verify("tiles", nil, true); !errors.Is(err, library.ErrUnsigned) {
		t.Fatalf("with requireSigned: %v, want ErrUnsigned", err)
	}
	if _, err := lib.Verify("missing", nil, false); err == nil {
		t.Fatal("Verify accepted a pack the index does not list")
	}
}

func TestReviewTiersCountOnlyInTheOfficialIndex(t *testing.T) {
	e := tilesEntry()
	e.Review = library.ReviewOfficial
	idx := &library.Index{Version: library.IndexVersion, Packs: []library.Entry{e}}
	official := &library.Library{Index: idx, Location: library.DefaultIndex}
	if !official.Official() || official.Review(e) != library.ReviewOfficial {
		t.Fatalf("the official index shows %q", official.Review(e))
	}
	other := &library.Library{Index: idx, Location: "https://example.com/index.yaml"}
	if other.Official() || other.Review(e) != library.ReviewCommunity {
		t.Fatalf("another index shows %q", other.Review(e))
	}
	e.Review = ""
	if official.Review(e) != library.ReviewCommunity {
		t.Fatalf("an entry without review in the official index shows %q", official.Review(e))
	}
}

func TestSignEntryRefusesAMismatchedOrExpiredCertificate(t *testing.T) {
	alice, bob := newPublisher(t, "alice"), newPublisher(t, "bob")
	e := tilesEntry()
	if err := library.SignEntry(&e, bob.release, alice.cert, time.Now()); err == nil {
		t.Fatal("SignEntry signed with a key the certificate is not for")
	}
	if err := library.SignEntry(&e, alice.release, alice.cert, time.Now().Add(2*time.Hour)); err == nil {
		t.Fatal("SignEntry signed after the certificate ended")
	}
	if e.Signature != "" || e.Publisher != "" {
		t.Fatalf("a refused signing changed the entry: %+v", e)
	}
}

func TestSignedIndexRoundTrips(t *testing.T) {
	alice := newPublisher(t, "alice")
	idx := signedIndex(t, alice, alice)
	idx.Publishers[0].Revocations = revoke(t, alice, 1, []string{strings.Repeat("b", 16)}, nil)
	idx.Packs[0].Review = library.ReviewReviewed
	data, err := library.EncodeIndex(idx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), library.IndexSchemaCommentV2+"\n") {
		t.Fatalf("a version 2 index starts %q", strings.SplitN(string(data), "\n", 2)[0])
	}
	back, err := library.ParseIndex(data)
	if err != nil {
		t.Fatal(err)
	}
	again, err := library.EncodeIndex(back)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(data) {
		t.Fatalf("round trip changed the index:\n%s\n---\n%s", data, again)
	}
	// Version 1 still reads and writes back as version 1.
	v1 := &library.Index{Version: 1, Packs: []library.Entry{tilesEntry()}}
	data, err = library.EncodeIndex(v1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), library.IndexSchemaComment+"\nversion: 1\n") {
		t.Fatalf("a version 1 index encodes as %q", data)
	}
}

func TestParseIndexRefusesInvalidTrustFields(t *testing.T) {
	alice := newPublisher(t, "alice")
	good := signedIndex(t, alice, alice)
	cases := map[string]func(idx *library.Index){
		"v1 publishers": func(idx *library.Index) { idx.Version = 1; idx.Packs[0] = tilesEntry() },
		"v1 signature":  func(idx *library.Index) { idx.Version = 1; idx.Publishers = nil },
		"v1 review": func(idx *library.Index) {
			idx.Version, idx.Publishers, idx.Packs[0] = 1, nil, library.Entry{Name: "tiles", Kind: "asset", PackVersion: "1.0.0", Description: "Tiles.", License: "MIT", Source: "packs/tiles", SHA256: tilesSum, Review: "official"}
		},
		"unknown review":       func(idx *library.Index) { idx.Packs[0].Review = "trusted" },
		"unlisted publisher":   func(idx *library.Index) { idx.Publishers = nil },
		"no certificate":       func(idx *library.Index) { idx.Packs[0].Certificate = "" },
		"no publisher":         func(idx *library.Index) { idx.Packs[0].Publisher = "" },
		"signature not base64": func(idx *library.Index) { idx.Packs[0].Signature = "%%%" },
		"certificate garbage":  func(idx *library.Index) { idx.Packs[0].Certificate = "aGVsbG8=" },
		"root prefix": func(idx *library.Index) {
			idx.Publishers[0].Root = strings.TrimPrefix(idx.Publishers[0].Root, library.PublicKeyPrefix)
		},
		"secret as root":      func(idx *library.Index) { idx.Publishers[0].Root = library.EncodeSecretKey(alice.root) },
		"short root":          func(idx *library.Index) { idx.Publishers[0].Root = library.PublicKeyPrefix + "AAAA" },
		"publisher id":        func(idx *library.Index) { idx.Publishers[0].ID = "Alice"; idx.Packs[0].Publisher = "Alice" },
		"duplicate publisher": func(idx *library.Index) { idx.Publishers = append(idx.Publishers, idx.Publishers[0]) },
		"revocations garbage": func(idx *library.Index) { idx.Publishers[0].Revocations = "bm9wZQ==" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			idx := *good
			idx.Publishers = append([]library.Publisher(nil), good.Publishers...)
			idx.Packs = append([]library.Entry(nil), good.Packs...)
			change(&idx)
			if err := library.ValidateIndex(&idx); err == nil {
				t.Fatalf("ValidateIndex accepted %+v", idx)
			}
		})
	}
	if err := library.ValidateIndex(good); err != nil {
		t.Fatal(err)
	}
	if _, err := library.ParseIndex([]byte("version: 2\npublishers:\n  - {id: alice, root: '" + alice.entry().Root + "', extra: 1}\n")); err == nil {
		t.Fatal("ParseIndex accepted an unknown publisher field")
	}
}

func TestVerifyInProjectKeepsTheTrustState(t *testing.T) {
	alice := newPublisher(t, "alice")
	idx := signedIndex(t, alice, alice)
	idx.Publishers[0].Revocations = revoke(t, alice, 4, nil, nil)
	lib := openIndex(t, idx)
	dir := newProject(t, minimalProject)
	proj := readProjectFile(t, dir)
	if _, err := lib.VerifyInProject(dir, proj, "tiles"); err != nil {
		t.Fatal(err)
	}
	state, err := library.ReadTrustState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Revocations) != 1 || state.Revocations[0].Sequence != 4 || state.Revocations[0].Root != library.KeyID(alice.root.Public().(ed25519.PublicKey)) {
		t.Fatalf("trust state = %+v", state)
	}

	// Another checkout of the index with an older list is refused for this project.
	idx.Publishers[0].Revocations = revoke(t, alice, 3, nil, nil)
	if _, err := openIndex(t, idx).VerifyInProject(dir, proj, "tiles"); !errors.Is(err, library.ErrStaleRevocations) {
		t.Fatalf("an older list: %v, want ErrStaleRevocations", err)
	}

	// requireSigned in game.yaml refuses an unsigned entry, which installs without it.
	unsigned := openIndex(t, &library.Index{Version: 1, Packs: []library.Entry{tilesEntry()}})
	if _, err := unsigned.VerifyInProject(dir, proj, "tiles"); err != nil {
		t.Fatal(err)
	}
	strict := newProject(t, minimalProject+"requireSigned: true\n")
	if _, err := unsigned.VerifyInProject(strict, readProjectFile(t, strict), "tiles"); !errors.Is(err, library.ErrUnsigned) {
		t.Fatalf("requireSigned: %v, want ErrUnsigned", err)
	}
	if _, err := os.Stat(filepath.Join(strict, filepath.FromSlash(library.TrustStateFile))); !os.IsNotExist(err) {
		t.Fatalf("verifying an unsigned entry wrote the trust state: %v", err)
	}
	if f := readProjectFile(t, strict); !f.RequireSigned {
		t.Fatal("requireSigned did not parse")
	}
}

func TestParseTrustStateRefusesInvalidState(t *testing.T) {
	const root = "0123456789abcdef"
	cases := map[string]string{
		"version":   "version: 2\n",
		"unknown":   "version: 1\nextra: 1\n",
		"root":      "version: 1\nrevocations:\n  - {root: xyz, publisher: alice, sequence: 1}\n",
		"sequence":  "version: 1\nrevocations:\n  - {root: " + root + ", publisher: alice, sequence: 0}\n",
		"publisher": "version: 1\nrevocations:\n  - {root: " + root + ", publisher: Alice, sequence: 1}\n",
		"unsorted":  "version: 1\nrevocations:\n  - {root: " + root + ", publisher: alice, sequence: 1}\n  - {root: " + root + ", publisher: bob, sequence: 1}\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			if s, err := library.ParseTrustState([]byte(src)); err == nil {
				t.Fatalf("ParseTrustState accepted %q as %+v", src, s)
			}
		})
	}
}

func TestKeyEncodings(t *testing.T) {
	key, err := library.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	secret := library.EncodeSecretKey(key)
	back, err := library.DecodeSecretKey(" " + secret + "\n")
	if err != nil || !back.Equal(key) {
		t.Fatalf("DecodeSecretKey = %v, %v", back, err)
	}
	if _, err := library.DecodeSecretKey(library.EncodePublicKey(key.Public().(ed25519.PublicKey))); err == nil {
		t.Fatal("DecodeSecretKey read a public key")
	}
	pub, err := library.DecodePublicKey(library.EncodePublicKey(key.Public().(ed25519.PublicKey)))
	if err != nil || !pub.Equal(key.Public()) {
		t.Fatalf("DecodePublicKey = %v, %v", pub, err)
	}
	c, err := library.ParseCertificate(newPublisher(t, "alice").cert)
	if err != nil || c.Publisher != "alice" || !c.NotAfter.After(c.NotBefore) {
		t.Fatalf("ParseCertificate = %+v, %v", c, err)
	}
}
