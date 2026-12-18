package refs

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"go.yaml.in/yaml/v3"
)

// IndexFileName is the project index's name at a project's root, beside game.yaml.
const IndexFileName = "game.index.yaml"

// IndexVersion is the index schema version this package reads and writes.
const IndexVersion = 1

// indexComment is the first line EncodeIndex writes, telling a person who opens the file what it is.
const indexComment = "# The stable IDs of this project's files, kept by game index, game mv and the editor. Keep it in version control.\n"

// Index is the project index: where each file a reference may name was the last time a tool looked. Its files are sorted by path, and each has either a UID or a SHA256.
type Index struct {
	// Version is the schema version; it must equal IndexVersion (1).
	Version int `yaml:"version"`
	// Files are the indexed files in path order.
	Files []IndexEntry `yaml:"files,omitempty"`
}

// IndexEntry is one indexed file.
type IndexEntry struct {
	// Path is the file's slash-separated path from the project root.
	Path string `yaml:"path"`
	// UID is the stable ID in the header of a scene or resource file.
	UID string `yaml:"uid,omitempty"`
	// SHA256 is the lower-case hexadecimal SHA-256 of the contents of any other file, such as an image (with CRLF normalized to LF for text files).
	SHA256 string `yaml:"sha256,omitempty"`
}

// IndexMergeConflict describes a path MergeIndex could not merge cleanly: both sides changed its entry differently from the common base, in which case the merged index keeps ours' entry, or the merge gave its UID to another path as well, in which case the merged index drops it. Callers present the conflict and let game index rebuild the authoritative value.
type IndexMergeConflict struct {
	// Path is the slash-separated path of the conflicting entry.
	Path string
	// Reason says why the entry conflicts.
	Reason string
}

// MergeIndex performs a deterministic three-way merge of project indexes. Entries are matched by path. An entry changed on only one side wins, entries added independently are joined, and a same-path add or edit on both sides is reported as a conflict while retaining ours. When the joined entries give one UID to several paths, as when both sides move the same file to different places, the merged index keeps the path ours gives that UID (or the first such path when ours gives it to none of them) and reports every other path as a conflict. A nil base represents an empty index. The returned index is valid and sorted even when conflicts are present, and the conflicts are sorted by path.
func MergeIndex(base, ours, theirs *Index) (*Index, []IndexMergeConflict, error) {
	if base == nil {
		base = &Index{Version: IndexVersion}
	}
	for name, ix := range map[string]*Index{"base": base, "ours": ours, "theirs": theirs} {
		if ix == nil {
			return nil, nil, fmt.Errorf("refs: merge %s index is nil", name)
		}
		if err := ix.Validate(); err != nil {
			return nil, nil, fmt.Errorf("refs: merge %s index: %w", name, err)
		}
	}
	if ours.Version != theirs.Version || ours.Version != base.Version {
		return nil, nil, fmt.Errorf("refs: merge indexes have incompatible versions %d, %d, %d", base.Version, ours.Version, theirs.Version)
	}
	b, o, t := indexEntries(base), indexEntries(ours), indexEntries(theirs)
	paths := make([]string, 0, len(b)+len(o)+len(t))
	seen := make(map[string]bool, cap(paths))
	for p := range b {
		seen[p] = true
		paths = append(paths, p)
	}
	for p := range o {
		if !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	for p := range t {
		if !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	merged := &Index{Version: ours.Version, Files: make([]IndexEntry, 0, len(paths))}
	var conflicts []IndexMergeConflict
	for _, p := range paths {
		bv, bok := b[p]
		ov, ook := o[p]
		tv, tok := t[p]
		chosen, present := ov, ook
		switch {
		case equalIndexEntry(ov, ook, tv, tok):
			chosen, present = ov, ook
		case equalIndexEntry(ov, ook, bv, bok):
			chosen, present = tv, tok
		case equalIndexEntry(tv, tok, bv, bok):
			chosen, present = ov, ook
		default:
			conflicts = append(conflicts, IndexMergeConflict{Path: p, Reason: "both sides changed the entry differently"})
		}
		if present {
			merged.Files = append(merged.Files, chosen)
		}
	}
	merged.Files, conflicts = dropDuplicateUIDs(merged.Files, ours, conflicts)
	if err := merged.Validate(); err != nil {
		return nil, conflicts, fmt.Errorf("refs: merge result: %w", err)
	}
	return merged, conflicts, nil
}

// ResolveIndexMerge merges three YAML project index documents (base, ours, theirs) by path without
// ever failing, consulting tree (when non-nil) to pick the entry matching each file in the merged
// project tree (by top-level YAML uid or normalized SHA-256) whenever both sides changed the same
// path or moved the same uid to different paths. Empty or unparsable inputs are treated as empty
// indexes so an already-conflicted game.index.yaml never blocks Git merges. The returned Index is
// always sorted and valid per Index.Validate.
func ResolveIndexMerge(baseData, oursData, theirsData []byte, tree fs.FS) *Index {
	parseTolerant := func(data []byte) (*Index, bool) {
		if len(bytes.TrimSpace(data)) == 0 {
			return &Index{Version: IndexVersion}, false
		}
		ix, err := ParseIndex(data)
		if err != nil || ix == nil {
			return &Index{Version: IndexVersion}, true
		}
		return ix, false
	}
	base, _ := parseTolerant(baseData)
	ours, oursFailed := parseTolerant(oursData)
	theirs, theirsFailed := parseTolerant(theirsData)
	if oursFailed || theirsFailed {
		// Never treat an unparsable/conflicted side as having deleted unchanged base entries.
		base = &Index{Version: IndexVersion}
	}

	b, o, t := indexEntries(base), indexEntries(ours), indexEntries(theirs)
	paths := make([]string, 0, len(b)+len(o)+len(t))
	seen := make(map[string]bool, cap(paths))
	for p := range b {
		seen[p] = true
		paths = append(paths, p)
	}
	for p := range o {
		if !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	for p := range t {
		if !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)

	merged := &Index{Version: IndexVersion, Files: make([]IndexEntry, 0, len(paths))}
	for _, p := range paths {
		bv, bok := b[p]
		ov, ook := o[p]
		tv, tok := t[p]
		var chosen IndexEntry
		var present bool
		switch {
		case equalIndexEntry(ov, ook, tv, tok):
			chosen, present = ov, ook
		case equalIndexEntry(ov, ook, bv, bok):
			chosen, present = tv, tok
		case equalIndexEntry(tv, tok, bv, bok):
			chosen, present = ov, ook
		default:
			chosen, present = resolveConflictedIndexEntry(p, ov, ook, tv, tok, tree)
		}
		if present {
			merged.Files = append(merged.Files, chosen)
		}
	}
	merged.Files = resolveDuplicateUIDsWithTree(merged.Files, ours, tree)
	return merged
}

func resolveConflictedIndexEntry(p string, ov IndexEntry, ook bool, tv IndexEntry, tok bool, tree fs.FS) (IndexEntry, bool) {
	if liveUID, liveSHA, exists := inspectTreeEntry(tree, p); exists {
		if tok && entryMatchesTree(tv, liveUID, liveSHA) {
			return tv, true
		}
		if ook && entryMatchesTree(ov, liveUID, liveSHA) {
			return ov, true
		}
		if liveUID != "" {
			return IndexEntry{Path: p, UID: liveUID}, true
		}
		if liveSHA != "" {
			return IndexEntry{Path: p, SHA256: liveSHA}, true
		}
	}
	if ook {
		return ov, true
	}
	if tok {
		return tv, true
	}
	return IndexEntry{}, false
}

func entryMatchesTree(e IndexEntry, liveUID, liveSHA string) bool {
	if e.UID != "" {
		return liveUID != "" && e.UID == liveUID
	}
	if e.SHA256 != "" {
		return liveSHA != "" && e.SHA256 == liveSHA
	}
	return false
}

func inspectTreeEntry(tree fs.FS, relPath string) (uid, sha string, exists bool) {
	if tree == nil || !validPath(relPath) {
		return "", "", false
	}
	data, err := fs.ReadFile(tree, relPath)
	if err != nil {
		return "", "", false
	}
	lower := strings.ToLower(relPath)
	if strings.HasSuffix(lower, ".yaml") || strings.HasSuffix(lower, ".yml") {
		var root yaml.Node
		if err := yaml.Unmarshal(data, &root); err == nil && root.Kind == yaml.DocumentNode && len(root.Content) > 0 && root.Content[0].Kind == yaml.MappingNode {
			doc := root.Content[0]
			if n := field(doc, "uid"); n != nil && n.Kind == yaml.ScalarNode && resource.ValidUID(n.Value) && field(doc, "version") != nil {
				return n.Value, "", true
			}
		}
	}
	return "", hashContent(relPath, data), true
}

func resolveDuplicateUIDsWithTree(files []IndexEntry, ours *Index, tree fs.FS) []IndexEntry {
	oursPath := make(map[string]string, len(ours.Files))
	for _, e := range ours.Files {
		if e.UID != "" {
			oursPath[e.UID] = e.Path
		}
	}
	byUID := make(map[string][]int, len(files))
	for i, e := range files {
		if e.UID != "" {
			byUID[e.UID] = append(byUID[e.UID], i)
		}
	}
	keep := make(map[string]int, len(byUID))
	for uid, idxs := range byUID {
		best := idxs[0]
		matchedTree := false
		for _, idx := range idxs {
			liveUID, _, exists := inspectTreeEntry(tree, files[idx].Path)
			if exists && liveUID == uid {
				if !matchedTree || files[idx].Path == oursPath[uid] {
					best = idx
					matchedTree = true
				}
			}
		}
		if !matchedTree {
			for _, idx := range idxs {
				if files[idx].Path == oursPath[uid] {
					best = idx
					break
				}
			}
		}
		keep[uid] = best
	}
	out := make([]IndexEntry, 0, len(files))
	for i, e := range files {
		if e.UID != "" && keep[e.UID] != i {
			continue
		}
		out = append(out, e)
	}
	return out
}

// dropDuplicateUIDs keeps one path for each UID the merged files give to several paths, preferring the path ours gives it, and adds a conflict for each path it drops. It returns the conflicts sorted by path.
func dropDuplicateUIDs(files []IndexEntry, ours *Index, conflicts []IndexMergeConflict) ([]IndexEntry, []IndexMergeConflict) {
	oursPath := make(map[string]string, len(ours.Files))
	for _, e := range ours.Files {
		if e.UID != "" {
			oursPath[e.UID] = e.Path
		}
	}
	keep := make(map[string]int, len(files))
	for i, e := range files {
		if e.UID == "" {
			continue
		}
		if j, dup := keep[e.UID]; !dup || (files[j].Path != oursPath[e.UID] && e.Path == oursPath[e.UID]) {
			keep[e.UID] = i
		}
	}
	out := files[:0:0]
	for i, e := range files {
		if j, ok := keep[e.UID]; e.UID != "" && ok && j != i {
			conflicts = append(conflicts, IndexMergeConflict{Path: e.Path, Reason: fmt.Sprintf("uid %s is also given to %s, which the merge keeps", e.UID, files[j].Path)})
			continue
		}
		out = append(out, e)
	}
	slices.SortStableFunc(conflicts, func(a, b IndexMergeConflict) int { return strings.Compare(a.Path, b.Path) })
	return out, conflicts
}

func indexEntries(ix *Index) map[string]IndexEntry {
	out := make(map[string]IndexEntry, len(ix.Files))
	for _, e := range ix.Files {
		out[e.Path] = e
	}
	return out
}

func equalIndexEntry(a IndexEntry, aOK bool, b IndexEntry, bOK bool) bool {
	return aOK == bOK && (!aOK || a == b)
}

// ParseIndex decodes a YAML project index and validates it. Unknown fields and trailing YAML documents are refused.
func ParseIndex(data []byte) (*Index, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Locate(loaderr.Errorf("", fmt.Sprintf("add a project index starting with version: %d (or regenerate it with game index)", IndexVersion), "refs: empty index"), "", data, "")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var ix Index
	if err := dec.Decode(&ix); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("refs: decode index: %w", err), "", data, "check the YAML syntax and field names in the project index")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Locate(loaderr.Errorf("", "keep a single YAML document in the project index and remove any --- separator", "refs: unexpected trailing YAML document in the index"), "", data, "")
		}
		return nil, loaderr.Locate(fmt.Errorf("refs: decode index: %w", err), "", data, "remove trailing YAML content after the project index")
	}
	if err := ix.Validate(); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	return &ix, nil
}

// EncodeIndex validates ix and writes it as deterministic 2-space YAML after a one-line comment saying what the file is, which ParseIndex reads back unchanged.
func EncodeIndex(ix *Index) ([]byte, error) {
	if err := ix.Validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString(indexComment)
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(ix); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("refs: encode index: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("refs: encode index: %w", err)
	}
	return buf.Bytes(), nil
}

// Validate checks that ix conforms to the version 1 schema: valid relative paths in strictly increasing order, and for each exactly one of a valid UID and a SHA-256 of 64 lower-case hexadecimal digits, with no UID used twice.
func (ix *Index) Validate() error {
	if ix == nil {
		return loaderr.Errorf("", "pass a non-nil *refs.Index to Validate", "refs: nil index")
	}
	if ix.Version != IndexVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of the project index", IndexVersion), "refs: unsupported index version %d (want %d)", ix.Version, IndexVersion)
	}
	uids := make(map[string]string, len(ix.Files))
	for i, e := range ix.Files {
		fPath := fmt.Sprintf("files[%d]", i)
		if !validPath(e.Path) {
			return loaderr.Errorf(fPath+".path", "set path to a slash-separated path relative to the project root", "refs: index file %d path %q must be a slash-separated path inside the project", i, e.Path)
		}
		if i > 0 && ix.Files[i-1].Path >= e.Path {
			return loaderr.Errorf(fPath+".path", "sort files in strictly increasing path order with no duplicates (or regenerate with game index)", "refs: index file %q must come after %q: files are sorted by path, each once", ix.Files[i-1].Path, e.Path)
		}
		switch {
		case e.UID != "" && e.SHA256 != "":
			return loaderr.Errorf(fPath, "keep either uid or sha256 on each index entry, not both", "refs: index file %q has both a uid and a sha256", e.Path)
		case e.UID != "":
			if !resource.ValidUID(e.UID) {
				return loaderr.Errorf(fPath+".uid", fmt.Sprintf("set uid to %d characters of 0-9 and a-z without i, l, o and u", resource.UIDLength), "refs: index file %q uid %q is not a uid", e.Path, e.UID)
			}
			if other, dup := uids[e.UID]; dup {
				return loaderr.Errorf(fPath+".uid", "give each indexed file its own unique uid", "refs: index files %q and %q have the same uid %q", other, e.Path, e.UID)
			}
			uids[e.UID] = e.Path
		case e.SHA256 != "":
			if !validSHA256(e.SHA256) {
				return loaderr.Errorf(fPath+".sha256", "set sha256 to 64 lower-case hexadecimal digits", "refs: index file %q sha256 %q must be 64 lower-case hexadecimal digits", e.Path, e.SHA256)
			}
		default:
			return loaderr.Errorf(fPath, "set either uid or sha256 on the index entry", "refs: index file %q needs a uid or a sha256", e.Path)
		}
	}
	return nil
}

// Lookup returns the entry for path, a slash-separated path from the project root.
func (ix *Index) Lookup(path string) (IndexEntry, bool) {
	if ix == nil {
		return IndexEntry{}, false
	}
	i, ok := slices.BinarySearchFunc(ix.Files, path, func(e IndexEntry, p string) int { return cmp.Compare(e.Path, p) })
	if !ok {
		return IndexEntry{}, false
	}
	return ix.Files[i], true
}

// validSHA256 reports whether s is 64 lower-case hexadecimal digits.
func validSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := range len(s) {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// validPath reports whether p is a slash-separated path of a file inside the project, as fs.ValidPath accepts it, other than the root itself.
func validPath(p string) bool {
	return p != "." && fs.ValidPath(p) && !strings.ContainsRune(p, '\\')
}
