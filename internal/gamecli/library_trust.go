package gamecli

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/library"
)

// libraryKeygen writes a publisher's key files to out: a new root key, unless root names an existing one, and a release key with the root's certificate for it, valid from now for valid. It refuses to overwrite a file, and prints the publishers entry the index lists.
func libraryKeygen(a *app, publisher, out, root string, valid time.Duration) error {
	if err := project.ValidatePackName(publisher); err != nil {
		return usagef("-publisher: %v", err)
	}
	var rootKey ed25519.PrivateKey
	var err error
	files := map[string]string{}
	if root != "" {
		if rootKey, err = readSecretKey(root); err != nil {
			return err
		}
	} else {
		if rootKey, err = library.GenerateKey(); err != nil {
			return err
		}
		files[publisher+".root.key"] = library.EncodeSecretKey(rootKey) + "\n"
	}
	release, err := library.GenerateKey()
	if err != nil {
		return err
	}
	now := time.Now()
	cert, err := library.Certify(rootKey, publisher, release.Public().(ed25519.PublicKey), now, now.Add(valid))
	if err != nil {
		return err
	}
	files[publisher+".release.key"] = library.EncodeSecretKey(release) + "\n"
	files[publisher+".release.cert"] = cert + "\n"
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
		if _, err := os.Stat(filepath.Join(out, name)); err == nil {
			return fmt.Errorf("%s already exists; move it away or write the keys elsewhere with -out", filepath.Join(out, name))
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	slices.Sort(names)
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	for _, name := range names {
		mode := os.FileMode(0o600)
		if strings.HasSuffix(name, ".cert") {
			mode = 0o644
		}
		f, err := os.OpenFile(filepath.Join(out, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return err
		}
		_, werr := f.WriteString(files[name])
		if err := errors.Join(werr, f.Close()); err != nil {
			return err
		}
		fmt.Fprintf(a.stdout, "wrote %s\n", filepath.Join(out, name))
	}
	releaseID := library.KeyID(release.Public().(ed25519.PublicKey))
	fmt.Fprintf(a.stdout, "release key %s may sign until %s\n", releaseID, now.Add(valid).UTC().Format(time.RFC3339))
	fmt.Fprintf(a.stdout, "list the publisher in the library's index (version: 2):\npublishers:\n  - id: %s\n    root: %s\n", publisher, library.EncodePublicKey(rootKey.Public().(ed25519.PublicKey)))
	if root == "" {
		fmt.Fprintf(a.stdout, "keep %s offline: it certifies release keys and signs revocation lists\n", filepath.Join(out, publisher+".root.key"))
	}
	return nil
}

// librarySign signs each named entry of the index file at index with the release key in keyFile, which the certificate in certFile certifies, and writes the index back.
func librarySign(a *app, index, keyFile, certFile string, names []string) error {
	file, idx, err := readIndexFile(index)
	if err != nil {
		return err
	}
	key, err := readSecretKey(keyFile)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(certFile)
	if err != nil {
		return err
	}
	cert := strings.TrimSpace(string(data))
	c, err := library.ParseCertificate(cert)
	if err != nil {
		return fmt.Errorf("%s: %w", certFile, err)
	}
	if _, ok := idx.FindPublisher(c.Publisher); !ok {
		return fmt.Errorf("%s does not list publisher %s; add the publishers entry game library keygen printed", file, c.Publisher)
	}
	idx.Version = library.IndexVersion
	now := time.Now()
	for _, name := range names {
		i := slices.IndexFunc(idx.Packs, func(e library.Entry) bool { return e.Name == name })
		if i < 0 {
			return fmt.Errorf("no pack %q in %s", name, file)
		}
		if err := library.SignEntry(&idx.Packs[i], key, cert, now); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	// Signing with a certificate another root issued would write entries that never verify; check them as installing will.
	lib := &library.Library{Index: idx, Location: file}
	for _, name := range names {
		if _, err := lib.Verify(name, nil, true); err != nil {
			return err
		}
	}
	if err := writeIndexFile(file, idx); err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "signed %s as publisher %s with release key %s in %s\n", strings.Join(names, ", "), c.Publisher, library.KeyID(c.Key), file)
	return nil
}

// libraryRevoke adds the release key IDs and pack digests in ids to publisher's revocation list in the index file at index, signed with the root key in keyFile under the next sequence number, and writes the index back.
func libraryRevoke(a *app, index, keyFile, publisher string, ids []string) error {
	file, idx, err := readIndexFile(index)
	if err != nil {
		return err
	}
	root, err := readSecretKey(keyFile)
	if err != nil {
		return err
	}
	pub, ok := idx.FindPublisher(publisher)
	if !ok {
		return fmt.Errorf("%s does not list publisher %s", file, publisher)
	}
	rootKey, err := pub.RootKey()
	if err != nil {
		return err
	}
	if !rootKey.Equal(root.Public()) {
		return fmt.Errorf("%s is not publisher %s's root key (root %s)", keyFile, publisher, library.KeyID(rootKey))
	}
	list := library.RevocationList{Publisher: publisher}
	if held, err := pub.RevocationList(); err != nil {
		return err
	} else if held != nil {
		list = *held
	}
	list.Sequence++
	list.IssuedAt = time.Time{}
	for _, id := range ids {
		switch id = strings.ToLower(id); len(id) {
		case 16:
			list.Keys = append(list.Keys, id)
		case 64:
			list.Digests = append(list.Digests, id)
		default:
			return usagef("%q is neither a release key ID (16 hexadecimal digits) nor a pack digest (64)", id)
		}
	}
	signed, err := library.Revoke(root, list)
	if err != nil {
		return err
	}
	pub.Revocations = signed
	final, err := pub.RevocationList()
	if err != nil {
		return err
	}
	if err := writeIndexFile(file, idx); err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "publisher %s's revocation list %d in %s revokes %d release keys and %d packs\n", publisher, final.Sequence, file, len(final.Keys), len(final.Digests))
	return nil
}

// readIndexFile reads the local index at index, a file or a directory holding index.yaml, for a verb that writes it back.
func readIndexFile(index string) (string, *library.Index, error) {
	if strings.HasPrefix(index, "https://") || strings.HasPrefix(index, "http://") {
		return "", nil, usagef("-index must be a local index file or directory to change it, not %s", index)
	}
	file := index
	if info, err := os.Stat(index); err == nil && info.IsDir() {
		file = filepath.Join(index, library.IndexFileName)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return "", nil, err
	}
	idx, err := library.ParseIndex(data)
	if err != nil {
		return "", nil, fmt.Errorf("%s: %w", file, err)
	}
	return file, idx, nil
}

// writeIndexFile writes idx to file in EncodeIndex's form.
func writeIndexFile(file string, idx *library.Index) error {
	data, err := library.EncodeIndex(idx)
	if err != nil {
		return err
	}
	return os.WriteFile(file, data, 0o644)
}

// readSecretKey reads a key file game library keygen wrote.
func readSecretKey(name string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	key, err := library.DecodeSecretKey(string(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return key, nil
}
