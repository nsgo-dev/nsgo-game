package gamecli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/library"
	"golang.org/x/mod/modfile"
)

// libraryVerbs are what follows game library's flags.
var libraryVerbs = []string{"list", "install", "remove", "digest", "publish", "keygen", "sign", "revoke"}

// libraryCommand finds packs in a library and installs them into a project, or removes them.
var libraryCommand = &command{
	name:    "library",
	args:    "list [words] | install <pack>... | remove <pack>... | digest <pack-dir> | publish <dir> | keygen -publisher <id> | sign -key <file> -cert <file> <pack>... | revoke -key <file> <publisher> <key-id-or-digest>...",
	summary: "Find asset, editor plugin and template packs and Go plugins in a library, install packs into a project, remove them, print a pack's digest or publish a pack or Go plugin to a local index, or make publisher keys, sign entries and revoke releases",
	define:  defineLibrary,
	prepareArgs: hoistFlags(map[string]bool{
		"index":       true,
		"project":     true,
		"kind":        true,
		"dir":         true,
		"publisher":   true,
		"out":         true,
		"root":        true,
		"valid":       true,
		"key":         true,
		"cert":        true,
		"version":     true,
		"source":      true,
		"tags":        true,
		"authors":     true,
		"homepage":    true,
		"icon":        true,
		"screenshots": true,
		"pr":          false,
	}),
	complete: map[string]completion{
		"index":   filePaths,
		"project": filePaths,
		"dir":     filePaths,
		"out":     filePaths,
		"root":    filePaths,
		"key":     filePaths,
		"cert":    filePaths,
		"source":  filePaths,
		"kind":    oneOf(project.PackKinds...),
		"":        oneOf(libraryVerbs...),
	},
}

func defineLibrary(a *app, fs *flag.FlagSet) func() error {
	index := fs.String("index", "", "read only this library's index, an https URL, an index file or a directory holding index.yaml, instead of the shared library and the ones the project's game.yaml lists under libraries; publish, sign and revoke: the local index file or directory to change (publish defaults to library/index.yaml when present)")
	dir := fs.String("project", ".", "the project directory holding game.yaml, which install and remove change and list marks installed packs from")
	kind := fs.String("kind", "", "list only packs of this kind, without Go plugins: "+strings.Join(project.PackKinds, ", "))
	into := fs.String("dir", "", "install the pack into this directory of the project instead of the one it is installed in or its manifest names (one pack at a time)")
	publisher := fs.String("publisher", "", "keygen: the publisher's ID, which the index lists under publishers and names the key files")
	out := fs.String("out", ".", "keygen: the directory to write the key files to")
	root := fs.String("root", "", "keygen: certify a new release key with this existing root key file instead of making a new root")
	valid := fs.Duration("valid", 2*365*24*time.Hour, "keygen: how long the release key may sign entries, from now")
	key := fs.String("key", "", "sign: the release key file; revoke: the root key file")
	cert := fs.String("cert", "", "sign: the release key's certificate file")
	version := fs.String("version", "", "publish (plugins): the module version to list, such as 1.2.0 (defaults to a v<semver> git tag at HEAD)")
	source := fs.String("source", "", "publish (packs): the pack's source path or https URL in the index (defaults to the pack's path relative to the index directory)")
	tags := fs.String("tags", "", "publish: comma-separated lower-case search tags for the entry")
	authors := fs.String("authors", "", "publish: comma-separated authors for the entry (overrides plugin.yaml authors)")
	homepage := fs.String("homepage", "", "publish: http or https homepage URL for the entry (overrides plugin.yaml repository)")
	icon := fs.String("icon", "", "publish: https icon image URL for the entry")
	screenshots := fs.String("screenshots", "", "publish: comma-separated https screenshot image URLs for the entry")
	openPR := fs.Bool("pr", false, "publish: commit the index change on a branch, push it and open a pull request with gh")

	return func() error {
		if fs.NArg() == 0 {
			return usagef("expected one of %s", strings.Join(libraryVerbs, ", "))
		}
		// Flags may also follow the verb, as in game library keygen -publisher example.
		verb := fs.Arg(0)
		if err := fs.Parse(fs.Args()[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return err
			}
			return usagef("%v", err)
		}
		args := fs.Args()
		setFlags := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })
		if *kind != "" && verb != "list" {
			return usagef("-kind is for list")
		}
		if *into != "" && verb != "install" {
			return usagef("-dir is for install")
		}
		for _, f := range []struct {
			name string
			set  bool
			verb []string
		}{
			{"publisher", *publisher != "", []string{"keygen"}},
			{"out", *out != ".", []string{"keygen"}},
			{"root", *root != "", []string{"keygen"}},
			{"valid", *valid != 2*365*24*time.Hour, []string{"keygen"}},
			{"key", *key != "", []string{"sign", "revoke"}},
			{"cert", *cert != "", []string{"sign"}},
			{"version", setFlags["version"], []string{"publish"}},
			{"source", setFlags["source"], []string{"publish"}},
			{"tags", setFlags["tags"], []string{"publish"}},
			{"authors", setFlags["authors"], []string{"publish"}},
			{"homepage", setFlags["homepage"], []string{"publish"}},
			{"icon", setFlags["icon"], []string{"publish"}},
			{"screenshots", setFlags["screenshots"], []string{"publish"}},
			{"pr", setFlags["pr"], []string{"publish"}},
		} {
			if f.set && !slices.Contains(f.verb, verb) {
				return usagef("-%s is for %s", f.name, strings.Join(f.verb, " and "))
			}
		}
		ctx := context.Background()
		switch verb {
		case "list":
			if *kind != "" && !slices.Contains(project.PackKinds, *kind) {
				return usagef("-kind %q must be one of %s", *kind, strings.Join(project.PackKinds, ", "))
			}
			return libraryList(ctx, a, *index, *dir, *kind, strings.Join(args, " "))
		case "install":
			if len(args) == 0 {
				return usagef("install needs the name of a pack")
			}
			if *into != "" && len(args) > 1 {
				return usagef("-dir installs one pack, not %d", len(args))
			}
			return libraryInstall(ctx, a, *index, *dir, *into, args)
		case "remove":
			if len(args) == 0 {
				return usagef("remove needs the name of an installed pack")
			}
			for _, name := range args {
				c, err := library.Remove(*dir, name)
				if err != nil {
					return err
				}
				fmt.Fprintf(a.stdout, "removed %s %s from %s (%d files)\n", c.Pack.Name, c.Pack.PackVersion, c.Pack.Dir, len(c.Remove))
			}
			return nil
		case "digest":
			if len(args) != 1 {
				return usagef("digest takes one pack directory")
			}
			p, err := library.ReadPack(os.DirFS(args[0]), ".")
			if err != nil {
				return err
			}
			fmt.Fprintln(a.stdout, p.Digest())
			return nil
		case "publish":
			if len(args) != 1 {
				return usagef("publish takes one pack or plugin directory")
			}
			return libraryPublish(a, libraryPublishOptions{
				index:          *index,
				targetDir:      args[0],
				version:        *version,
				versionSet:     setFlags["version"],
				source:         *source,
				sourceSet:      setFlags["source"],
				tags:           *tags,
				tagsSet:        setFlags["tags"],
				authors:        *authors,
				authorsSet:     setFlags["authors"],
				homepage:       *homepage,
				homepageSet:    setFlags["homepage"],
				icon:           *icon,
				iconSet:        setFlags["icon"],
				screenshots:    *screenshots,
				screenshotsSet: setFlags["screenshots"],
				openPR:         *openPR,
			})
		case "keygen":
			if len(args) != 0 {
				return usagef("keygen takes no arguments; name the publisher with -publisher")
			}
			if *publisher == "" {
				return usagef("keygen needs -publisher")
			}
			if *valid <= 0 {
				return usagef("-valid must be positive")
			}
			return libraryKeygen(a, *publisher, *out, *root, *valid)
		case "sign":
			if len(args) == 0 {
				return usagef("sign needs the name of a pack in the index")
			}
			if *key == "" || *cert == "" {
				return usagef("sign needs -key and -cert")
			}
			if *index == "" {
				return usagef("sign needs -index, the local index file or directory to change")
			}
			return librarySign(a, *index, *key, *cert, args)
		case "revoke":
			if len(args) < 2 {
				return usagef("revoke needs a publisher and the release key IDs or pack digests it revokes")
			}
			if *key == "" {
				return usagef("revoke needs -key, the publisher's root key file")
			}
			if *index == "" {
				return usagef("revoke needs -index, the local index file or directory to change")
			}
			return libraryRevoke(a, *index, *key, args[0], args[1:])
		default:
			return usagef("unknown verb %q; use %s", verb, strings.Join(libraryVerbs, ", "))
		}
	}
}

// openLibraries opens the library at index, or, when index is empty, the libraries the project proj in dir reads: the shared one first unless its game.yaml lists it, then those it lists under libraries. Without a project, only the shared library is read.
func openLibraries(ctx context.Context, a *app, index, dir string, proj *project.File) (library.Libraries, error) {
	if index != "" {
		return library.OpenAll(ctx, []string{index})
	}
	shared := a.sharedLibrary
	if shared == "" {
		shared = library.DefaultIndex
	}
	var listed []string
	if proj != nil {
		listed = proj.Libraries
	}
	return library.OpenAll(ctx, library.ProjectLocations(dir, shared, listed))
}

// pickLibraryHint turns an *library.AmbiguousError into an error that says how to pick one of its libraries with -index.
func pickLibraryHint(err error) error {
	var amb *library.AmbiguousError
	if errors.As(err, &amb) {
		return fmt.Errorf("%w with -index, such as -index %s", err, amb.Locations[0])
	}
	return err
}

// libraryList prints the packs of the libraries index or the project in dir names (see openLibraries) that are of kind and match query, one per line, with the version installed in the project in dir, or - when it has none installed or there is no project there; then, when kind is empty, the Go plugins that match, with the version the project's go.mod requires of those game.yaml lists. When more than one library is read, a LIBRARY column names the one listing each row.
func libraryList(ctx context.Context, a *app, index, dir, kind, query string) error {
	proj, err := readProjectIfAny(dir)
	if err != nil {
		return err
	}
	libs, err := openLibraries(ctx, a, index, dir, proj)
	if err != nil {
		return err
	}
	entries := libs.Search(kind, query)
	var plugins []library.PluginMatch
	if kind == "" {
		plugins = libs.SearchPlugins(query)
	}
	if len(entries) == 0 && len(plugins) == 0 {
		fmt.Fprintln(a.stderr, "no packs or plugins match")
		return nil
	}
	// where is the LIBRARY cell of a row, empty when only one library is read.
	where := func(l *library.Library) string {
		if len(libs) == 1 {
			return ""
		}
		return "\t" + l.Location
	}
	header := func(s string) string {
		if len(libs) == 1 {
			return s
		}
		return s + "\tLIBRARY"
	}
	tw := tabwriter.NewWriter(a.stdout, 0, 0, 2, ' ', 0)
	if len(entries) > 0 {
		fmt.Fprintln(tw, header("PACK\tKIND\tVERSION\tINSTALLED\tREVIEW\tPUBLISHER\tDESCRIPTION"))
		for _, m := range entries {
			e := m.Entry
			lib := m.Library
			v, verr := lib.Verify(e.Name, nil, false)
			publisher := "-"
			switch {
			case verr != nil:
				publisher = "invalid"
				if errors.Is(verr, library.ErrRevoked) {
					publisher = "revoked"
				}
			case v.Signed:
				publisher = v.Publisher
			}
			installed := "-"
			if proj != nil {
				if p := proj.FindPack(e.Name); p != nil {
					installed = p.PackVersion
					if lib.RevokedDigest(e.Publisher, p.SHA256) || p.SHA256 == e.SHA256 && errors.Is(verr, library.ErrRevoked) {
						installed += " (revoked)"
						fmt.Fprintf(a.stderr, "warning: %s %s installed in %s is revoked by publisher %s; remove it or install a release that is not revoked\n", e.Name, p.PackVersion, dir, e.Publisher)
					}
				}
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s%s\n", e.Name, e.Kind, e.PackVersion, installed, lib.Review(e), publisher, e.Description, where(m.Library))
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}

	if len(plugins) == 0 {
		return nil
	}
	if len(entries) > 0 {
		fmt.Fprintln(a.stdout)
	}
	required, err := goModRequires(dir)
	if err != nil {
		return err
	}
	tw = tabwriter.NewWriter(a.stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, header("PLUGIN\tMODULE\tVERSION\tINSTALLED\tDESCRIPTION"))
	for _, m := range plugins {
		e := m.Entry
		installed := "-"
		if proj != nil && slices.ContainsFunc(proj.Plugins, func(p project.Plugin) bool { return p.Module == e.Module }) {
			installed = "yes"
			if v, ok := required[e.Module]; ok {
				installed = strings.TrimPrefix(v, "v")
			}
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s%s\n", e.Name, e.Module, e.Version, installed, e.Description, where(m.Library))
	}
	return tw.Flush()
}

// goModRequires maps each module the go.mod in dir requires to its version, and returns an empty map when dir has no go.mod.
func goModRequires(dir string) (map[string]string, error) {
	file := filepath.Join(dir, "go.mod")
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	mod, err := modfile.ParseLax(file, data, nil)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(mod.Require))
	for _, r := range mod.Require {
		out[r.Mod.Path] = r.Mod.Version
	}
	return out, nil
}

// libraryInstall fetches each named pack from the library at index, or from the one of the project's libraries that lists it (see openLibraries), and installs it into the project in dir, under into when it is set.
func libraryInstall(ctx context.Context, a *app, index, dir, into string, names []string) error {
	proj, err := readProjectIfAny(dir)
	if err != nil {
		return err
	}
	if proj == nil {
		return fmt.Errorf("no %s in %s; run game library install in a project, or name one with -project", project.FileName, dir)
	}
	libs, err := openLibraries(ctx, a, index, dir, proj)
	if err != nil {
		return err
	}
	// Every name is looked up before any pack is installed, so that a name no library or more than one lists leaves the project as it was rather than with the packs named before it installed.
	matches := make([]library.PackMatch, len(names))
	for i, name := range names {
		if matches[i], err = libs.Find(name); err != nil {
			return pickLibraryHint(err)
		}
	}
	for i, name := range names {
		proj, err := readProjectIfAny(dir)
		if err != nil {
			return err
		}
		if proj == nil {
			return fmt.Errorf("no %s in %s; run game library install in a project, or name one with -project", project.FileName, dir)
		}
		lib := matches[i].Library
		var before *project.Pack
		if p := proj.FindPack(name); p != nil {
			before = p
		}
		v, err := lib.VerifyInProject(dir, proj, name)
		if err != nil {
			return err
		}
		if v.Signed {
			fmt.Fprintf(a.stdout, "%s is signed by publisher %s with release key %s (review: %s)\n", name, v.Publisher, v.ReleaseKey, v.Review)
		} else {
			fmt.Fprintf(a.stderr, "warning: %s is not signed by a publisher (review: %s); set requireSigned: true in %s to refuse unsigned packs\n", name, v.Review, project.FileName)
		}
		p, err := lib.Fetch(ctx, name)
		if err != nil {
			return err
		}
		c, err := library.Install(dir, p, into)
		if err != nil {
			return err
		}
		switch {
		case c.NoOp():
			fmt.Fprintf(a.stdout, "%s %s is already installed in %s\n", name, c.Pack.PackVersion, c.Pack.Dir)
		case before != nil:
			fmt.Fprintf(a.stdout, "updated %s %s to %s in %s (%d files written, %d removed)\n", name, before.PackVersion, c.Pack.PackVersion, c.Pack.Dir, len(c.Write), len(c.Remove))
		default:
			fmt.Fprintf(a.stdout, "installed %s %s into %s (%d files)\n", name, c.Pack.PackVersion, c.Pack.Dir, len(c.Write))
		}
	}
	return nil
}

// readProjectIfAny reads the game.yaml in dir with project.ReadFS, returning nil when there is none.
func readProjectIfAny(dir string) (*project.File, error) {
	f, err := project.ReadFS(os.DirFS(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, project.FileName), err)
	}
	return f, nil
}
