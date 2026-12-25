package tilemap

// LayerKind names the Tilemap list a LayerRef points into.
type LayerKind uint8

const (
	// LayerTile is a layer of Tilemap.Layers.
	LayerTile = LayerKind(layerKindTile)
	// LayerImage is a layer of Tilemap.ImageLayers.
	LayerImage = LayerKind(layerKindImage)
	// LayerObject is a layer of Tilemap.Objects.
	LayerObject = LayerKind(layerKindObject)
	// LayerIntGrid is a layer of Tilemap.IntGrids.
	LayerIntGrid = LayerKind(layerKindIntGrid)
)

// LayerRef points to one layer of a Tilemap: element Index of the list Kind names.
type LayerRef struct {
	Kind  LayerKind
	Index int
}

// LayerStack returns every layer of m once, bottom layer first, in the order the map's file stacks them.
//
// An LDtk IntGrid layer that also draws auto-layer tiles gives its LayerIntGrid entry followed directly by the entries of the tile layers built from those tiles. Layers added to the exported lists after loading come on top, images first, then tile, object and IntGrid layers.
func (m *Tilemap) LayerStack() []LayerRef {
	if m == nil {
		return nil
	}
	sizes := [...]int{
		layerKindTile:    len(m.Layers),
		layerKindImage:   len(m.ImageLayers),
		layerKindObject:  len(m.Objects),
		layerKindIntGrid: len(m.IntGrids),
	}
	total := 0
	var seen [len(sizes)][]bool
	for k, n := range sizes {
		total += n
		seen[k] = make([]bool, n)
	}
	out := make([]LayerRef, 0, total)
	add := func(kind layerKind, index int) {
		if index < 0 || index >= sizes[kind] || seen[kind][index] {
			return
		}
		seen[kind][index] = true
		out = append(out, LayerRef{Kind: LayerKind(kind), Index: index})
	}
	for _, ref := range m.layerOrder {
		add(ref.kind, ref.index)
	}
	for _, kind := range [...]layerKind{layerKindImage, layerKindTile, layerKindObject, layerKindIntGrid} {
		for i := range sizes[kind] {
			add(kind, i)
		}
	}
	return out
}
