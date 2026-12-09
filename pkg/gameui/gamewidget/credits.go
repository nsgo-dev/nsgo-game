package gamewidget

// CreditEntry is one credited asset or third-party notice.
type CreditEntry struct {
	// Name is the credited asset, library or notice, such as "Kenney Pixel Font".
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Author is the optional creator or copyright holder.
	Author string `yaml:"author,omitempty"`
	// License is the optional license name or SPDX identifier, such as "CC0-1.0" or "MIT".
	License string `yaml:"license,omitempty"`
	// Source is the optional origin of the asset, such as a URL or pack name.
	Source string `yaml:"source,omitempty"`
	// URL is the optional address of the asset's source or license text.
	URL string `yaml:"url,omitempty"`
	// Notice is optional license text or copyright notice shipped with the asset.
	Notice string `yaml:"notice,omitempty"`
}

// Credits groups app version/build metadata and acknowledgements.
type Credits struct {
	// Title is the displayed game title.
	Title string
	// Version is the displayed app version.
	Version string
	// Build is an optional build identifier.
	Build string
	// Team lists the game's own contributors in presentation order.
	Team []CreditPerson
	// Entries contains third-party acknowledgements.
	Entries []CreditEntry
}

// Valid reports whether the credits have the required title and version.
func (c Credits) Valid() bool { return c.Title != "" && c.Version != "" }

// Sorted returns a copy of the entries sorted by name; entries with the same name keep their order.
func (c Credits) Sorted() []CreditEntry {
	o := append([]CreditEntry(nil), c.Entries...)
	for i := 1; i < len(o); i++ {
		for j := i; j > 0 && o[j].Name < o[j-1].Name; j-- {
			o[j], o[j-1] = o[j-1], o[j]
		}
	}
	return o
}
