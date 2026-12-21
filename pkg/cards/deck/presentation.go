package deck

import (
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// ArtPath returns where the card's art is in the file system the card set at setName was loaded from: Art resolved against the directory of setName, or "" when the card has no art.
func (d *Definition) ArtPath(setName string) string {
	if d.Art == "" {
		return ""
	}
	return path.Join(path.Dir(setName), d.Art)
}

// TextArgs returns the values Text's placeholders can name: every argument of the card's effects as "N.name", N counting the effects from 1, and also as plain "name", which is the first effect's that has it. Deal {1.amount} damage, then {2.amount} names the amounts of two damage effects, and Deal {amount} damage the first one.
//
// A game that localizes Text passes these to its catalog as l10n.Param values, so the translated message fills the same placeholders.
func (d *Definition) TextArgs() map[string]any {
	args := make(map[string]any)
	for i, effect := range d.Effects {
		for name, v := range effect.Args {
			args[strconv.Itoa(i+1)+"."+name] = v
		}
	}
	for _, effect := range d.Effects {
		for name, v := range effect.Args {
			if _, ok := args[name]; !ok {
				args[name] = v
			}
		}
	}
	return args
}

// FormatText returns s, the card's Text or a translation of it, with every {name} placeholder replaced by the TextArgs value it names and {{ and }} by literal braces. It refuses a placeholder that names no effect argument, one that names a list or a map, a styled or plural placeholder, which belongs to the game's localization catalog, and an unmatched brace.
func (d *Definition) FormatText(s string) (string, error) {
	if !strings.ContainsAny(s, "{}") {
		return s, nil
	}
	return formatText(s, d.TextArgs())
}

func formatText(s string, args map[string]any) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '{':
			if i+1 < len(s) && s[i+1] == '{' {
				b.WriteByte('{')
				i++
				continue
			}
			end := strings.IndexAny(s[i+1:], "{}")
			if end < 0 || s[i+1+end] != '}' {
				return "", fmt.Errorf("unclosed { at byte %d", i)
			}
			name := s[i+1 : i+1+end]
			v, err := placeholderValue(name, args)
			if err != nil {
				return "", err
			}
			b.WriteString(v)
			i += end + 1
		case '}':
			if i+1 < len(s) && s[i+1] == '}' {
				b.WriteByte('}')
				i++
				continue
			}
			return "", fmt.Errorf("unmatched } at byte %d", i)
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), nil
}

// placeholderValue returns the text a {name} placeholder stands for.
func placeholderValue(name string, args map[string]any) (string, error) {
	if strings.Contains(name, ",") {
		return "", fmt.Errorf("placeholder {%s} has a style; card text takes only {name}, and styled or plural forms belong in the localized message", name)
	}
	v, ok := args[name]
	if !ok {
		return "", fmt.Errorf("placeholder {%s} names no effect argument", name)
	}
	switch v := v.(type) {
	case string, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return fmt.Sprint(v), nil
	case float32:
		return strconv.FormatFloat(float64(v), 'f', -1, 32), nil
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), nil
	default:
		return "", fmt.Errorf("placeholder {%s} names an argument holding %T, not a number, string or boolean", name, v)
	}
}

// validatePresentation checks the presentation fields of the card at field: a clean relative art path, text whose placeholders name the card's effect arguments, and attributes with names.
func (d *Definition) validatePresentation(field string) error {
	if d.Art != "" && !cleanRelativePath(d.Art) {
		return loaderr.Errorf(field+".art", "write the image's path relative to the card set's directory with slashes, such as art/strike.png", "cards/deck: card %q art %q is not a clean relative path", d.ID, d.Art)
	}
	if _, err := d.FormatText(d.Text); err != nil {
		return loaderr.Errorf(field+".text", "name an effect argument such as {amount} or {1.amount}, and write a literal brace as {{ or }}", "cards/deck: card %q text: %w", d.ID, err)
	}
	for name := range d.Attrs {
		if strings.TrimSpace(name) == "" {
			return loaderr.Errorf(field+".attrs", "give every attribute a name, such as faction", "cards/deck: card %q has an attribute without a name", d.ID)
		}
	}
	return nil
}

// cleanRelativePath reports whether p is a relative slash-separated path in its shortest form naming something below or beside the card set's directory, such as art/strike.png or ../art/strike.png.
func cleanRelativePath(p string) bool {
	if strings.Contains(p, `\`) || path.IsAbs(p) || path.Clean(p) != p {
		return false
	}
	base := path.Base(p)
	return base != "." && base != ".."
}

// checkArt checks that the art of every card names a file of fsys, resolved against dir.
func (set *CardSet) checkArt(fsys fs.FS, dir string) error {
	for i := range set.Cards {
		card := &set.Cards[i]
		if card.Art == "" {
			continue
		}
		field := loaderr.Path("cards", i, "art")
		name := path.Join(dir, card.Art)
		if !fs.ValidPath(name) {
			return loaderr.Errorf(field, "keep the art inside the directory tree the card set is loaded from", "cards/deck: card %q art %q is outside the file system", card.ID, card.Art)
		}
		info, err := fs.Stat(fsys, name)
		if err != nil {
			return loaderr.Errorf(field, "add the image or correct the path, which is relative to the card set's directory", "cards/deck: card %q art %q: %w", card.ID, card.Art, err)
		}
		if !info.Mode().IsRegular() {
			return loaderr.Errorf(field, "name an image file, not a directory", "cards/deck: card %q art %q is not a file", card.ID, card.Art)
		}
	}
	return nil
}
