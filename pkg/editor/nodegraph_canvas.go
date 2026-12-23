package editor

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// GraphPortDir identifies whether a node-graph port accepts incoming or emits outgoing connections.
type GraphPortDir int

const (
	// GraphPortIn accepts incoming edges.
	GraphPortIn GraphPortDir = iota
	// GraphPortOut emits outgoing edges.
	GraphPortOut
)

// GraphTone selects a semantic Spec theme role for node headers, badges, and edges.
type GraphTone int

const (
	GraphToneNeutral GraphTone = iota
	GraphToneAccent
	GraphToneAdded
	GraphToneChanged
	GraphToneWarning
	GraphToneRemoved
	GraphToneAgent
)

// GraphDiagnosticSeverity classifies a node-graph validation diagnostic.
type GraphDiagnosticSeverity int

const (
	GraphDiagWarning GraphDiagnosticSeverity = iota
	GraphDiagError
)

// GraphLayoutDirection controls how AutoLayoutGraph arranges layered nodes.
type GraphLayoutDirection int

const (
	// GraphLayoutLeftToRight arranges layers in columns from left to right.
	GraphLayoutLeftToRight GraphLayoutDirection = iota
	// GraphLayoutTopDown arranges layers in rows from top to bottom.
	GraphLayoutTopDown
)

// GraphPos stores a node's 2D world position on a node-graph canvas.
type GraphPos struct {
	X float32 `json:"x"`
	Y float32 `json:"y"`
}

// GraphPort describes one connection socket on a GraphNode.
type GraphPort struct {
	ID    string
	Label string
	Dir   GraphPortDir
	Kind  string
	Multi bool
}

// GraphNodeBadge renders a compact status or category pill inside a GraphNode header.
type GraphNodeBadge struct {
	Text string
	Tone GraphTone
}

// GraphNode is one interactive node card in a data-driven NodeGraphModel.
type GraphNode struct {
	ID        string
	Title     string
	Subtitle  string
	Category  string
	Tone      GraphTone
	X         float32
	Y         float32
	W         float32
	H         float32
	Inputs    []GraphPort
	Outputs   []GraphPort
	Badges    []GraphNodeBadge
	Entry     bool
	Dimmed    bool
	Highlight bool
}

// GraphEdge connects an output port on FromNode to an input port on ToNode.
type GraphEdge struct {
	ID       string
	FromNode string
	FromPort string
	ToNode   string
	ToPort   string
	Label    string
	Tone     GraphTone
	Dashed   bool
	Invalid  bool
}

// GraphDiagnostic attaches a validation warning or error to a node or edge.
type GraphDiagnostic struct {
	NodeID   string
	EdgeID   string
	Field    string
	Severity GraphDiagnosticSeverity
	Message  string
}

// NodeGraphModel is a generic data-driven graph snapshot consumed by NodeGraphCanvas.
type NodeGraphModel struct {
	Nodes           []GraphNode
	Edges           []GraphEdge
	Diagnostics     []GraphDiagnostic
	LayoutDir       GraphLayoutDirection
	AllowCycles     bool
	AllowDuplicates bool
	AllowSelfLoops  bool
	// ValidateWireFunc optionally enforces domain-specific connection rules after port/arity/cycle checks pass.
	ValidateWireFunc func(fromNode, fromPort, toNode, toPort string) error
}

const (
	defaultGraphNodeW float32 = 188
	defaultGraphNodeH float32 = 76
	graphMinZoom      float32 = 0.25
	graphMaxZoom      float32 = 2.5
	graphPortRadius   float32 = 6
	graphPortHitR     float32 = 13
	graphMinimapW     float32 = 156
	graphMinimapH     float32 = 96
	graphMinimapPad   float32 = 12
)

// Node returns a pointer to the node with ID id, or nil.
func (m *NodeGraphModel) Node(id string) *GraphNode {
	if m == nil || id == "" {
		return nil
	}
	for i := range m.Nodes {
		if m.Nodes[i].ID == id {
			return &m.Nodes[i]
		}
	}
	return nil
}

// Edge returns a pointer to the edge with ID id, or nil.
func (m *NodeGraphModel) Edge(id string) *GraphEdge {
	if m == nil || id == "" {
		return nil
	}
	for i := range m.Edges {
		if m.Edges[i].ID == id {
			return &m.Edges[i]
		}
	}
	return nil
}

// NodeDiagnostics returns all diagnostics targeting nodeID.
func (m *NodeGraphModel) NodeDiagnostics(nodeID string) []GraphDiagnostic {
	if m == nil || nodeID == "" {
		return nil
	}
	var out []GraphDiagnostic
	for _, d := range m.Diagnostics {
		if d.NodeID == nodeID {
			out = append(out, d)
		}
	}
	return out
}

// EdgeDiagnostics returns all diagnostics targeting edgeID.
func (m *NodeGraphModel) EdgeDiagnostics(edgeID string) []GraphDiagnostic {
	if m == nil || edgeID == "" {
		return nil
	}
	var out []GraphDiagnostic
	for _, d := range m.Diagnostics {
		if d.EdgeID == edgeID {
			out = append(out, d)
		}
	}
	return out
}

// ErrorCount returns the number of error-severity diagnostics in the model.
func (m *NodeGraphModel) ErrorCount() int {
	if m == nil {
		return 0
	}
	n := 0
	for _, d := range m.Diagnostics {
		if d.Severity == GraphDiagError {
			n++
		}
	}
	return n
}

// WarningCount returns the number of warning-severity diagnostics in the model.
func (m *NodeGraphModel) WarningCount() int {
	if m == nil {
		return 0
	}
	n := 0
	for _, d := range m.Diagnostics {
		if d.Severity == GraphDiagWarning {
			n++
		}
	}
	return n
}

func (n *GraphNode) effectiveSize() (float32, float32) {
	w, h := n.W, n.H
	if w <= 0 {
		w = defaultGraphNodeW
	}
	if h <= 0 {
		h = defaultGraphNodeH
	}
	return w, h
}

// PortWorldPos returns the world-space center coordinates of portID on node n.
func (m *NodeGraphModel) PortWorldPos(nodeID, portID string, dir GraphPortDir) (float32, float32, bool) {
	n := m.Node(nodeID)
	if n == nil {
		return 0, 0, false
	}
	w, h := n.effectiveSize()
	var ports []GraphPort
	if dir == GraphPortIn {
		ports = n.Inputs
	} else {
		ports = n.Outputs
	}
	idx := -1
	for i, p := range ports {
		if p.ID == portID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return 0, 0, false
	}
	if m.LayoutDir == GraphLayoutTopDown {
		step := w / float32(len(ports)+1)
		px := n.X + step*float32(idx+1)
		py := n.Y
		if dir == GraphPortOut {
			py = n.Y + h
		}
		return px, py, true
	}
	headerH := float32(24)
	availH := max(h-headerH, 16)
	step := availH / float32(len(ports)+1)
	py := n.Y + headerH + step*float32(idx+1)
	px := n.X
	if dir == GraphPortOut {
		px = n.X + w
	}
	return px, py, true
}

// ValidateWire checks whether connecting (fromNode, fromPort) -> (toNode, toPort) is allowed by port types, arity, duplicate, self-loop, and cycle rules.
func (m *NodeGraphModel) ValidateWire(fromNode, fromPort, toNode, toPort string) error {
	if m == nil {
		return errors.New("editor: nil node graph model")
	}
	src := m.Node(fromNode)
	dst := m.Node(toNode)
	if src == nil {
		return fmt.Errorf("editor: unknown source node %q", fromNode)
	}
	if dst == nil {
		return fmt.Errorf("editor: unknown target node %q", toNode)
	}
	if fromNode == toNode && !m.AllowSelfLoops {
		return errors.New("editor: self-loop connections are not allowed")
	}
	var outP *GraphPort
	for i := range src.Outputs {
		if src.Outputs[i].ID == fromPort {
			outP = &src.Outputs[i]
			break
		}
	}
	if outP == nil {
		return fmt.Errorf("editor: unknown output port %q on %q", fromPort, fromNode)
	}
	var inP *GraphPort
	for i := range dst.Inputs {
		if dst.Inputs[i].ID == toPort {
			inP = &dst.Inputs[i]
			break
		}
	}
	if inP == nil {
		return fmt.Errorf("editor: unknown input port %q on %q", toPort, toNode)
	}
	if outP.Kind != "" && inP.Kind != "" && outP.Kind != inP.Kind {
		return fmt.Errorf("editor: incompatible port kinds %q -> %q", outP.Kind, inP.Kind)
	}
	outCount := 0
	inCount := 0
	for _, e := range m.Edges {
		if e.FromNode == fromNode && e.FromPort == fromPort && e.ToNode == toNode && e.ToPort == toPort {
			if !m.AllowDuplicates {
				return errors.New("editor: connection already exists")
			}
		}
		if e.FromNode == fromNode && e.FromPort == fromPort {
			outCount++
		}
		if e.ToNode == toNode && e.ToPort == toPort {
			inCount++
		}
	}
	if !outP.Multi && outCount > 0 {
		return fmt.Errorf("editor: output port %q accepts only one connection", fromPort)
	}
	if !inP.Multi && inCount > 0 {
		// Note: tree reparenting may handle single-input re-attachment explicitly,
		// while generic graph wiring enforces input arity when Multi is false.
		return fmt.Errorf("editor: input port %q accepts only one connection", toPort)
	}
	if !m.AllowCycles && m.wouldCreateCycle(fromNode, toNode) {
		return errors.New("editor: connection would create a cycle")
	}
	if m.ValidateWireFunc != nil {
		if err := m.ValidateWireFunc(fromNode, fromPort, toNode, toPort); err != nil {
			return err
		}
	}
	return nil
}

func (m *NodeGraphModel) wouldCreateCycle(fromNode, toNode string) bool {
	if fromNode == toNode {
		return true
	}
	// Adding edge fromNode -> toNode creates a cycle iff fromNode is reachable from toNode.
	adj := make(map[string][]string, len(m.Nodes))
	for _, e := range m.Edges {
		adj[e.FromNode] = append(adj[e.FromNode], e.ToNode)
	}
	visited := map[string]bool{toNode: true}
	queue := []string{toNode}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, nxt := range adj[cur] {
			if nxt == fromNode {
				return true
			}
			if !visited[nxt] {
				visited[nxt] = true
				queue = append(queue, nxt)
			}
		}
	}
	return false
}

// AutoLayoutGraph computes deterministic hierarchical (left-to-right or top-down) positions for all nodes in model.
func AutoLayoutGraph(model *NodeGraphModel) map[string]GraphPos {
	out := make(map[string]GraphPos)
	if model == nil || len(model.Nodes) == 0 {
		return out
	}

	nodeIdx := make(map[string]int, len(model.Nodes))
	inDeg := make(map[string]int, len(model.Nodes))
	adj := make(map[string][]string, len(model.Nodes))
	for i, n := range model.Nodes {
		nodeIdx[n.ID] = i
	}
	for _, e := range model.Edges {
		if _, ok1 := nodeIdx[e.FromNode]; !ok1 {
			continue
		}
		if _, ok2 := nodeIdx[e.ToNode]; !ok2 {
			continue
		}
		if e.FromNode == e.ToNode {
			continue
		}
		adj[e.FromNode] = append(adj[e.FromNode], e.ToNode)
		inDeg[e.ToNode]++
	}

	// Deterministic BFS layering starting from entry nodes, then zero-in-degree roots, then remaining nodes.
	rank := make(map[string]int, len(model.Nodes))
	visited := make(map[string]bool, len(model.Nodes))
	var seeds []string
	for _, n := range model.Nodes {
		if n.Entry {
			seeds = append(seeds, n.ID)
		}
	}
	for _, n := range model.Nodes {
		if !n.Entry && inDeg[n.ID] == 0 {
			seeds = append(seeds, n.ID)
		}
	}
	if len(seeds) == 0 {
		seeds = append(seeds, model.Nodes[0].ID)
	}

	bfsFrom := func(start []string, baseRank int) {
		queue := make([]string, 0, len(start))
		for _, id := range start {
			if visited[id] {
				continue
			}
			visited[id] = true
			rank[id] = baseRank
			queue = append(queue, id)
		}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			curR := rank[cur]
			for _, nxt := range adj[cur] {
				if !visited[nxt] {
					visited[nxt] = true
					rank[nxt] = curR + 1
					queue = append(queue, nxt)
				}
			}
		}
	}

	bfsFrom(seeds, 0)
	maxRank := 0
	for _, r := range rank {
		if r > maxRank {
			maxRank = r
		}
	}
	// Place any disconnected cycles or unreachable components cleanly, one component root at a time,
	// so disconnected cycles spread across layers instead of collapsing onto a single rank.
	for _, n := range model.Nodes {
		if visited[n.ID] {
			continue
		}
		bfsFrom([]string{n.ID}, maxRank+1)
		for _, r := range rank {
			if r > maxRank {
				maxRank = r
			}
		}
	}

	maxRank = 0
	layers := make(map[int][]int)
	for i, n := range model.Nodes {
		r := rank[n.ID]
		if r > maxRank {
			maxRank = r
		}
		layers[r] = append(layers[r], i)
	}

	const (
		marginX float32 = 36
		marginY float32 = 36
		gapX    float32 = 76
		gapY    float32 = 44
	)

	if model.LayoutDir == GraphLayoutTopDown {
		// Compute max height per row and center each row horizontally.
		rowW := make([]float32, maxRank+1)
		rowH := make([]float32, maxRank+1)
		maxTotalW := float32(0)
		for r := 0; r <= maxRank; r++ {
			idxs := layers[r]
			var wSum float32
			for k, idx := range idxs {
				nw, nh := model.Nodes[idx].effectiveSize()
				if k > 0 {
					wSum += gapX * 0.55
				}
				wSum += nw
				if nh > rowH[r] {
					rowH[r] = nh
				}
			}
			rowW[r] = wSum
			if wSum > maxTotalW {
				maxTotalW = wSum
			}
		}
		curY := marginY
		for r := 0; r <= maxRank; r++ {
			idxs := layers[r]
			if len(idxs) == 0 {
				continue
			}
			curX := marginX + (maxTotalW-rowW[r])/2
			for _, idx := range idxs {
				n := &model.Nodes[idx]
				nw, _ := n.effectiveSize()
				out[n.ID] = GraphPos{X: roundGraphCoord(curX), Y: roundGraphCoord(curY)}
				curX += nw + gapX*0.55
			}
			curY += rowH[r] + gapY*1.25
		}
		return out
	}

	// Left-to-right columns.
	colW := make([]float32, maxRank+1)
	colH := make([]float32, maxRank+1)
	maxTotalH := float32(0)
	for r := 0; r <= maxRank; r++ {
		idxs := layers[r]
		var hSum float32
		for k, idx := range idxs {
			nw, nh := model.Nodes[idx].effectiveSize()
			if k > 0 {
				hSum += gapY
			}
			hSum += nh
			if nw > colW[r] {
				colW[r] = nw
			}
		}
		colH[r] = hSum
		if hSum > maxTotalH {
			maxTotalH = hSum
		}
	}
	curX := marginX
	for r := 0; r <= maxRank; r++ {
		idxs := layers[r]
		if len(idxs) == 0 {
			continue
		}
		curY := marginY + (maxTotalH-colH[r])/2
		for _, idx := range idxs {
			n := &model.Nodes[idx]
			_, nh := n.effectiveSize()
			out[n.ID] = GraphPos{X: roundGraphCoord(curX), Y: roundGraphCoord(curY)}
			curY += nh + gapY
		}
		curX += colW[r] + gapX
	}
	return out
}

func roundGraphCoord(v float32) float32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
		return 0
	}
	return float32(math.Round(float64(v)*2) / 2)
}

// ApplyPositions fills each node's X and Y from saved positions where available, falling back to AutoLayoutGraph for unpositioned nodes.
func ApplyGraphPositions(model *NodeGraphModel, saved map[string]GraphPos) {
	if model == nil || len(model.Nodes) == 0 {
		return
	}
	auto := AutoLayoutGraph(model)
	for i := range model.Nodes {
		id := model.Nodes[i].ID
		if pos, ok := saved[id]; ok && isFiniteFloat32(pos.X) && isFiniteFloat32(pos.Y) {
			model.Nodes[i].X = pos.X
			model.Nodes[i].Y = pos.Y
		} else if ap, ok := auto[id]; ok {
			model.Nodes[i].X = ap.X
			model.Nodes[i].Y = ap.Y
		}
	}
}

// WireDragState tracks an in-progress interactive wire connection drag.
type WireDragState struct {
	Active       bool
	FromNode     string
	FromPort     string
	CursorWorldX float32
	CursorWorldY float32
	HoverNode    string
	HoverPort    string
	Valid        bool
	RejectReason string
}

// BoxSelectState tracks an in-progress world-space marquee selection rectangle.
type BoxSelectState struct {
	Active   bool
	Additive bool
	StartWX  float32
	StartWY  float32
	EndWX    float32
	EndWY    float32
}

// NodeDragState tracks an in-progress drag of one or more selected nodes.
type NodeDragState struct {
	Active       bool
	StartWX      float32
	StartWY      float32
	CurrentWX    float32
	CurrentWY    float32
	Originals    map[string]GraphPos
	LivePosition map[string]GraphPos
}

// NodeGraphCanvas manages reusable pan/zoom, single/multi/box selection, multi-node drag,
// interactive port wiring, and minimap navigation for any NodeGraphModel.
type NodeGraphCanvas struct {
	PanX     float32
	PanY     float32
	Zoom     float32
	MinZoom  float32
	MaxZoom  float32
	ViewSize core.Size

	SelectedNodes []string
	SelectedEdge  string

	NodeDrag     NodeDragState
	WireDrag     WireDragState
	BoxSelectOp  BoxSelectState
	Panning      bool
	MinimapDrag  bool
	minimapSnap  minimapDragSnapshot
	panLastSX    float32
	panLastSY    float32
	fittedOnce   bool
}

type minimapDragSnapshot struct {
	active    bool
	scale     float32
	worldMinX float32
	worldMinY float32
}

// NewNodeGraphCanvas constructs a NodeGraphCanvas with default zoom bounds.
func NewNodeGraphCanvas() *NodeGraphCanvas {
	return &NodeGraphCanvas{
		Zoom:    1,
		MinZoom: graphMinZoom,
		MaxZoom: graphMaxZoom,
	}
}

func (c *NodeGraphCanvas) ensureDefaults() {
	if !isFiniteFloat32(c.MinZoom) || c.MinZoom <= 0 {
		c.MinZoom = graphMinZoom
	}
	if !isFiniteFloat32(c.MaxZoom) || c.MaxZoom <= 0 {
		c.MaxZoom = graphMaxZoom
	}
	if c.MaxZoom <= c.MinZoom {
		c.MinZoom = graphMinZoom
		c.MaxZoom = graphMaxZoom
	}
	if !isFiniteFloat32(c.Zoom) || c.Zoom <= 0 {
		c.Zoom = 1
	}
	c.Zoom = clampGraphZoom(c.Zoom, c.MinZoom, c.MaxZoom)
	if !isFiniteFloat32(c.PanX) {
		c.PanX = 0
	}
	if !isFiniteFloat32(c.PanY) {
		c.PanY = 0
	}
}

func clampGraphZoom(z, lo, hi float32) float32 {
	if z < lo {
		return lo
	}
	if z > hi {
		return hi
	}
	return z
}

// WorldToScreen converts a world coordinate to canvas-local screen coordinates.
func (c *NodeGraphCanvas) WorldToScreen(wx, wy float32) (float32, float32) {
	if c == nil {
		return wx, wy
	}
	c.ensureDefaults()
	return wx*c.Zoom + c.PanX, wy*c.Zoom + c.PanY
}

// ScreenToWorld converts a canvas-local screen coordinate to world coordinates.
func (c *NodeGraphCanvas) ScreenToWorld(sx, sy float32) (float32, float32) {
	if c == nil {
		return sx, sy
	}
	c.ensureDefaults()
	return (sx - c.PanX) / c.Zoom, (sy - c.PanY) / c.Zoom
}

// PanBy translates the canvas viewport by screen-space deltas (dx, dy).
func (c *NodeGraphCanvas) PanBy(dx, dy float32) {
	if c == nil {
		return
	}
	c.ensureDefaults()
	if !isFiniteFloat32(dx) || !isFiniteFloat32(dy) {
		return
	}
	c.PanX += dx
	c.PanY += dy
}

// ZoomAt scales Zoom by factor while keeping the world point under (screenX, screenY) fixed.
func (c *NodeGraphCanvas) ZoomAt(factor, screenX, screenY float32) {
	if c == nil || !isFiniteFloat32(factor) || factor <= 0 || !isFiniteFloat32(screenX) || !isFiniteFloat32(screenY) {
		return
	}
	c.ensureDefaults()
	wx, wy := c.ScreenToWorld(screenX, screenY)
	next := clampGraphZoom(c.Zoom*factor, c.MinZoom, c.MaxZoom)
	c.Zoom = next
	c.PanX = screenX - wx*next
	c.PanY = screenY - wy*next
}

// ContentBounds returns the world-space bounding box covering all nodes in model.
func (c *NodeGraphCanvas) ContentBounds(model *NodeGraphModel) (minX, minY, maxX, maxY float32, ok bool) {
	if model == nil || len(model.Nodes) == 0 {
		return 0, 0, 0, 0, false
	}
	minX, minY = float32(math.MaxFloat32), float32(math.MaxFloat32)
	maxX, maxY = float32(-math.MaxFloat32), float32(-math.MaxFloat32)
	for i := range model.Nodes {
		n := &model.Nodes[i]
		x, y := c.NodePosition(n)
		w, h := n.effectiveSize()
		if x < minX {
			minX = x
		}
		if y < minY {
			minY = y
		}
		if x+w > maxX {
			maxX = x + w
		}
		if y+h > maxY {
			maxY = y + h
		}
	}
	return minX, minY, maxX, maxY, true
}

// NodePosition returns a node's live drag position when dragging, otherwise its model position.
func (c *NodeGraphCanvas) NodePosition(n *GraphNode) (float32, float32) {
	if n == nil {
		return 0, 0
	}
	if c != nil && c.NodeDrag.Active {
		if pos, ok := c.NodeDrag.LivePosition[n.ID]; ok {
			return pos.X, pos.Y
		}
	}
	return n.X, n.Y
}

// FitAll centers and scales the viewport so all nodes in model fit comfortably inside (viewW, viewH).
func (c *NodeGraphCanvas) FitAll(model *NodeGraphModel, viewW, viewH float32) {
	if c == nil {
		return
	}
	c.ensureDefaults()
	if !isFiniteFloat32(viewW) || viewW <= 0 {
		viewW = float32(c.ViewSize.Width)
	}
	if !isFiniteFloat32(viewH) || viewH <= 0 {
		viewH = float32(c.ViewSize.Height)
	}
	if !isFiniteFloat32(viewW) || viewW <= 0 {
		viewW = 720
	}
	if !isFiniteFloat32(viewH) || viewH <= 0 {
		viewH = 360
	}
	minX, minY, maxX, maxY, ok := c.ContentBounds(model)
	if !ok {
		c.Zoom = 1
		c.PanX = 0
		c.PanY = 0
		return
	}
	const pad float32 = 36
	spanW := max(maxX-minX, 1)
	spanH := max(maxY-minY, 1)
	availW := max(viewW-pad*2, 48)
	availH := max(viewH-pad*2, 48)
	z := min(availW/spanW, availH/spanH)
	if z > 1.15 {
		z = 1.15
	}
	c.Zoom = clampGraphZoom(z, c.MinZoom, c.MaxZoom)
	cx := (minX + maxX) / 2
	cy := (minY + maxY) / 2
	c.PanX = viewW/2 - cx*c.Zoom
	c.PanY = viewH/2 - cy*c.Zoom
	c.fittedOnce = true
}

// SelectNode replaces the selection with id (or clears when id == "").
func (c *NodeGraphCanvas) SelectNode(id string) {
	if c == nil {
		return
	}
	c.SelectedEdge = ""
	if id == "" {
		c.SelectedNodes = nil
		return
	}
	c.SelectedNodes = []string{id}
}

// ToggleSelectNode adds or removes id in SelectedNodes without clearing other selected nodes.
func (c *NodeGraphCanvas) ToggleSelectNode(id string) {
	if c == nil || id == "" {
		return
	}
	c.SelectedEdge = ""
	if idx := slices.Index(c.SelectedNodes, id); idx >= 0 {
		c.SelectedNodes = slices.Delete(c.SelectedNodes, idx, idx+1)
		return
	}
	c.SelectedNodes = append(c.SelectedNodes, id)
}

// ClearSelection clears both node and edge selection.
func (c *NodeGraphCanvas) ClearSelection() {
	if c == nil {
		return
	}
	c.SelectedNodes = nil
	c.SelectedEdge = ""
}

// IsNodeSelected reports whether id is currently selected.
func (c *NodeGraphCanvas) IsNodeSelected(id string) bool {
	if c == nil || id == "" {
		return false
	}
	return slices.Contains(c.SelectedNodes, id)
}

// PrimarySelectedNode returns the first selected node ID, or "".
func (c *NodeGraphCanvas) PrimarySelectedNode() string {
	if c == nil || len(c.SelectedNodes) == 0 {
		return ""
	}
	return c.SelectedNodes[0]
}

// SelectEdge selects edgeID and clears node selection.
func (c *NodeGraphCanvas) SelectEdge(edgeID string) {
	if c == nil {
		return
	}
	c.SelectedNodes = nil
	c.SelectedEdge = edgeID
}

// PruneSelection removes any selected node or edge IDs that no longer exist in model (or clears selection when model is nil).
func (c *NodeGraphCanvas) PruneSelection(model *NodeGraphModel) {
	if c == nil {
		return
	}
	if model == nil {
		c.SelectedNodes = nil
		c.SelectedEdge = ""
		return
	}
	if len(c.SelectedNodes) > 0 {
		kept := c.SelectedNodes[:0]
		for _, id := range c.SelectedNodes {
			if model.Node(id) != nil {
				kept = append(kept, id)
			}
		}
		c.SelectedNodes = kept
	}
	if c.SelectedEdge != "" && model.Edge(c.SelectedEdge) == nil {
		c.SelectedEdge = ""
	}
}

// BoxSelect selects all nodes in model whose bounding rectangles intersect the world-space rectangle [(x0,y0), (x1,y1)].
func (c *NodeGraphCanvas) BoxSelect(model *NodeGraphModel, x0, y0, x1, y1 float32, additive bool) []string {
	if c == nil || model == nil {
		return nil
	}
	minX, maxX := min(x0, x1), max(x0, x1)
	minY, maxY := min(y0, y1), max(y0, y1)
	c.SelectedEdge = ""
	if !additive {
		c.SelectedNodes = nil
	}
	for i := range model.Nodes {
		n := &model.Nodes[i]
		nx, ny := c.NodePosition(n)
		nw, nh := n.effectiveSize()
		if nx+nw >= minX && nx <= maxX && ny+nh >= minY && ny <= maxY {
			if !slices.Contains(c.SelectedNodes, n.ID) {
				c.SelectedNodes = append(c.SelectedNodes, n.ID)
			}
		}
	}
	return slices.Clone(c.SelectedNodes)
}

// BeginBoxSelect starts an interactive box-select marquee at world position (wx, wy).
func (c *NodeGraphCanvas) BeginBoxSelect(wx, wy float32, additive bool) {
	if c == nil {
		return
	}
	c.BoxSelectOp = BoxSelectState{
		Active:   true,
		Additive: additive,
		StartWX:  wx,
		StartWY:  wy,
		EndWX:    wx,
		EndWY:    wy,
	}
}

// UpdateBoxSelect updates the active box-select corner to world position (wx, wy).
func (c *NodeGraphCanvas) UpdateBoxSelect(wx, wy float32) {
	if c == nil || !c.BoxSelectOp.Active || !isFiniteFloat32(wx) || !isFiniteFloat32(wy) {
		return
	}
	c.BoxSelectOp.EndWX = wx
	c.BoxSelectOp.EndWY = wy
}

// EndBoxSelect completes the active box-select drag and selects intersecting nodes.
func (c *NodeGraphCanvas) EndBoxSelect(model *NodeGraphModel) []string {
	if c == nil || !c.BoxSelectOp.Active {
		return nil
	}
	op := c.BoxSelectOp
	c.BoxSelectOp = BoxSelectState{}
	dx := float32(math.Abs(float64(op.EndWX - op.StartWX)))
	dy := float32(math.Abs(float64(op.EndWY - op.StartWY)))
	if dx < 2 && dy < 2 {
		if !op.Additive {
			c.ClearSelection()
		}
		return slices.Clone(c.SelectedNodes)
	}
	return c.BoxSelect(model, op.StartWX, op.StartWY, op.EndWX, op.EndWY, op.Additive)
}

// CancelBoxSelect aborts an in-progress box-select drag.
func (c *NodeGraphCanvas) CancelBoxSelect() bool {
	if c == nil || !c.BoxSelectOp.Active {
		return false
	}
	c.BoxSelectOp = BoxSelectState{}
	return true
}

// BeginNodeDrag starts dragging nodeID (and all other selected nodes if nodeID is part of SelectedNodes).
func (c *NodeGraphCanvas) BeginNodeDrag(model *NodeGraphModel, nodeID string, startWX, startWY float32) bool {
	if c == nil || model == nil || model.Node(nodeID) == nil {
		return false
	}
	if !c.IsNodeSelected(nodeID) {
		c.SelectNode(nodeID)
	}
	originals := make(map[string]GraphPos, len(c.SelectedNodes))
	live := make(map[string]GraphPos, len(c.SelectedNodes))
	for _, id := range c.SelectedNodes {
		if n := model.Node(id); n != nil {
			pos := GraphPos{X: n.X, Y: n.Y}
			originals[id] = pos
			live[id] = pos
		}
	}
	if len(originals) == 0 {
		return false
	}
	c.NodeDrag = NodeDragState{
		Active:       true,
		StartWX:      startWX,
		StartWY:      startWY,
		CurrentWX:    startWX,
		CurrentWY:    startWY,
		Originals:    originals,
		LivePosition: live,
	}
	return true
}

// UpdateNodeDrag updates live preview coordinates for all nodes in the active drag.
func (c *NodeGraphCanvas) UpdateNodeDrag(wx, wy float32) {
	if c == nil || !c.NodeDrag.Active || !isFiniteFloat32(wx) || !isFiniteFloat32(wy) {
		return
	}
	c.NodeDrag.CurrentWX = wx
	c.NodeDrag.CurrentWY = wy
	dx := wx - c.NodeDrag.StartWX
	dy := wy - c.NodeDrag.StartWY
	for id, orig := range c.NodeDrag.Originals {
		c.NodeDrag.LivePosition[id] = GraphPos{
			X: roundGraphCoord(orig.X + dx),
			Y: roundGraphCoord(orig.Y + dy),
		}
	}
}

// EndNodeDrag ends the active node drag, returning the final moved positions and whether any node actually moved (zero-delta early-out).
func (c *NodeGraphCanvas) EndNodeDrag() (moved map[string]GraphPos, changed bool) {
	if c == nil || !c.NodeDrag.Active {
		return nil, false
	}
	orig := c.NodeDrag.Originals
	live := c.NodeDrag.LivePosition
	c.NodeDrag = NodeDragState{}
	for id, pos := range live {
		o := orig[id]
		if math.Abs(float64(pos.X-o.X)) > 1e-4 || math.Abs(float64(pos.Y-o.Y)) > 1e-4 {
			changed = true
			break
		}
	}
	if !changed {
		return nil, false
	}
	return live, true
}

// CancelNodeDrag cancels an active node drag without committing any position changes.
func (c *NodeGraphCanvas) CancelNodeDrag() bool {
	if c == nil || !c.NodeDrag.Active {
		return false
	}
	c.NodeDrag = NodeDragState{}
	return true
}

// BeginWireDrag starts an interactive port wire drag from output port (fromNode, fromPort).
func (c *NodeGraphCanvas) BeginWireDrag(model *NodeGraphModel, fromNode, fromPort string, cursorWX, cursorWY float32) bool {
	if c == nil || model == nil {
		return false
	}
	if _, _, ok := model.PortWorldPos(fromNode, fromPort, GraphPortOut); !ok {
		return false
	}
	c.WireDrag = WireDragState{
		Active:       true,
		FromNode:     fromNode,
		FromPort:     fromPort,
		CursorWorldX: cursorWX,
		CursorWorldY: cursorWY,
	}
	c.UpdateWireDrag(model, cursorWX, cursorWY)
	return true
}

// UpdateWireDrag updates the live Bézier wire preview endpoint and evaluates target port compatibility.
func (c *NodeGraphCanvas) UpdateWireDrag(model *NodeGraphModel, cursorWX, cursorWY float32) {
	if c == nil || !c.WireDrag.Active || !isFiniteFloat32(cursorWX) || !isFiniteFloat32(cursorWY) {
		return
	}
	c.WireDrag.CursorWorldX = cursorWX
	c.WireDrag.CursorWorldY = cursorWY
	c.WireDrag.HoverNode = ""
	c.WireDrag.HoverPort = ""
	c.WireDrag.Valid = false
	c.WireDrag.RejectReason = ""
	if model == nil {
		return
	}
	hitR := graphPortHitR / max(c.Zoom, 0.5)
	if hitNode, hitPort, ok := c.HitTestPort(model, cursorWX, cursorWY, GraphPortIn, hitR); ok {
		c.WireDrag.HoverNode = hitNode
		c.WireDrag.HoverPort = hitPort
		if err := model.ValidateWire(c.WireDrag.FromNode, c.WireDrag.FromPort, hitNode, hitPort); err != nil {
			c.WireDrag.Valid = false
			c.WireDrag.RejectReason = err.Error()
		} else {
			c.WireDrag.Valid = true
		}
	}
}

// EndWireDrag finishes an interactive port wire drag and returns the validated connection endpoints if valid.
func (c *NodeGraphCanvas) EndWireDrag(model *NodeGraphModel) (fromNode, fromPort, toNode, toPort string, ok bool, rejectReason string) {
	if c == nil || !c.WireDrag.Active {
		return "", "", "", "", false, ""
	}
	w := c.WireDrag
	c.WireDrag = WireDragState{}
	if w.HoverNode == "" || w.HoverPort == "" {
		return w.FromNode, w.FromPort, "", "", false, ""
	}
	if model == nil {
		if !w.Valid {
			return w.FromNode, w.FromPort, w.HoverNode, w.HoverPort, false, w.RejectReason
		}
		return w.FromNode, w.FromPort, "", "", false, "editor: nil node graph model"
	}
	if err := model.ValidateWire(w.FromNode, w.FromPort, w.HoverNode, w.HoverPort); err != nil {
		return w.FromNode, w.FromPort, w.HoverNode, w.HoverPort, false, err.Error()
	}
	return w.FromNode, w.FromPort, w.HoverNode, w.HoverPort, true, ""
}

// CancelWireDrag aborts any in-progress wire drag.
func (c *NodeGraphCanvas) CancelWireDrag() bool {
	if c == nil || !c.WireDrag.Active {
		return false
	}
	c.WireDrag = WireDragState{}
	return true
}

// CancelInteraction cancels any in-progress node drag, wire drag, box-select, pan, or minimap drag.
func (c *NodeGraphCanvas) CancelInteraction() bool {
	if c == nil {
		return false
	}
	cancelled := false
	if c.CancelNodeDrag() {
		cancelled = true
	}
	if c.CancelWireDrag() {
		cancelled = true
	}
	if c.CancelBoxSelect() {
		cancelled = true
	}
	if c.Panning {
		c.Panning = false
		cancelled = true
	}
	if c.MinimapDrag {
		c.MinimapDrag = false
		c.minimapSnap = minimapDragSnapshot{}
		cancelled = true
	}
	return cancelled
}

// Dragging reports whether any interactive drag is active on the canvas.
func (c *NodeGraphCanvas) Dragging() bool {
	if c == nil {
		return false
	}
	return c.NodeDrag.Active || c.WireDrag.Active || c.BoxSelectOp.Active || c.Panning || c.MinimapDrag
}

// HitTestPort finds the nearest port matching dir within world radius hitRadius of (wx, wy).
func (c *NodeGraphCanvas) HitTestPort(model *NodeGraphModel, wx, wy float32, dir GraphPortDir, hitRadius float32) (nodeID, portID string, ok bool) {
	if model == nil {
		return "", "", false
	}
	bestDistSq := hitRadius * hitRadius
	for i := range model.Nodes {
		n := &model.Nodes[i]
		ports := n.Outputs
		if dir == GraphPortIn {
			ports = n.Inputs
		}
		for _, p := range ports {
			px, py, found := model.PortWorldPos(n.ID, p.ID, dir)
			if !found {
				continue
			}
			// Adjust for live drag offset if dragging.
			lx, ly := c.NodePosition(n)
			px += lx - n.X
			py += ly - n.Y
			dx, dy := wx-px, wy-py
			d2 := dx*dx + dy*dy
			if d2 <= bestDistSq {
				bestDistSq = d2
				nodeID = n.ID
				portID = p.ID
				ok = true
			}
		}
	}
	return nodeID, portID, ok
}

// HitTestNode finds the topmost node containing world point (wx, wy).
func (c *NodeGraphCanvas) HitTestNode(model *NodeGraphModel, wx, wy float32) string {
	if model == nil {
		return ""
	}
	for i := len(model.Nodes) - 1; i >= 0; i-- {
		n := &model.Nodes[i]
		nx, ny := c.NodePosition(n)
		nw, nh := n.effectiveSize()
		if wx >= nx && wx <= nx+nw && wy >= ny && wy <= ny+nh {
			return n.ID
		}
	}
	return ""
}

// HitTestEdge finds the closest edge within world tolerance tol of (wx, wy).
func (c *NodeGraphCanvas) HitTestEdge(model *NodeGraphModel, wx, wy, tol float32) string {
	if model == nil {
		return ""
	}
	best := tol * tol
	hit := ""
	for _, e := range model.Edges {
		x1, y1, ok1 := c.edgePortPos(model, e.FromNode, e.FromPort, GraphPortOut)
		x2, y2, ok2 := c.edgePortPos(model, e.ToNode, e.ToPort, GraphPortIn)
		if !ok1 || !ok2 {
			continue
		}
		c1x, c1y, c2x, c2y := bezierControlPoints(x1, y1, x2, y2, model.LayoutDir)
		const steps = 16
		prevX, prevY := x1, y1
		for s := 1; s <= steps; s++ {
			t := float32(s) / steps
			px, py := evalCubicBezier(x1, y1, c1x, c1y, c2x, c2y, x2, y2, t)
			if d2 := pointSegmentDistSq(wx, wy, prevX, prevY, px, py); d2 < best {
				best = d2
				hit = e.ID
			}
			prevX, prevY = px, py
		}
	}
	return hit
}

func (c *NodeGraphCanvas) edgePortPos(model *NodeGraphModel, nodeID, portID string, dir GraphPortDir) (float32, float32, bool) {
	n := model.Node(nodeID)
	if n == nil {
		return 0, 0, false
	}
	px, py, ok := model.PortWorldPos(nodeID, portID, dir)
	if !ok {
		return 0, 0, false
	}
	lx, ly := c.NodePosition(n)
	return px + (lx - n.X), py + (ly - n.Y), true
}

func bezierControlPoints(x1, y1, x2, y2 float32, dir GraphLayoutDirection) (c1x, c1y, c2x, c2y float32) {
	if dir == GraphLayoutTopDown {
		span := float32(math.Abs(float64(y2 - y1)))
		off := clampFloat32(span*0.48, 28, 120)
		return x1, y1 + off, x2, y2 - off
	}
	span := float32(math.Abs(float64(x2 - x1)))
	off := clampFloat32(span*0.48, 36, 140)
	return x1 + off, y1, x2 - off, y2
}

func evalCubicBezier(x0, y0, x1, y1, x2, y2, x3, y3, t float32) (float32, float32) {
	u := 1 - t
	tt := t * t
	uu := u * u
	uuu := uu * u
	ttt := tt * t
	x := uuu*x0 + 3*uu*t*x1 + 3*u*tt*x2 + ttt*x3
	y := uuu*y0 + 3*uu*t*y1 + 3*u*tt*y2 + ttt*y3
	return x, y
}

func pointSegmentDistSq(px, py, x1, y1, x2, y2 float32) float32 {
	dx, dy := x2-x1, y2-y1
	l2 := dx*dx + dy*dy
	if l2 <= 1e-6 {
		ex, ey := px-x1, py-y1
		return ex*ex + ey*ey
	}
	t := ((px-x1)*dx + (py-y1)*dy) / l2
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	projX := x1 + t*dx
	projY := y1 + t*dy
	ex, ey := px-projX, py-projY
	return ex*ex + ey*ey
}

func clampFloat32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// MinimapRect returns the screen-space rectangle of the bottom-right minimap overlay.
func (c *NodeGraphCanvas) MinimapRect(viewW, viewH float32) (x, y, w, h float32, visible bool) {
	if !isFiniteFloat32(viewW) || !isFiniteFloat32(viewH) || viewW < graphMinimapW+graphMinimapPad*3 || viewH < graphMinimapH+graphMinimapPad*3 {
		return 0, 0, 0, 0, false
	}
	return viewW - graphMinimapW - graphMinimapPad, viewH - graphMinimapH - graphMinimapPad, graphMinimapW, graphMinimapH, true
}

func (c *NodeGraphCanvas) minimapTransform(model *NodeGraphModel, viewW, viewH float32) (mmX, mmY, mmW, mmH, scale, worldMinX, worldMinY float32, ok bool) {
	mmX, mmY, mmW, mmH, visible := c.MinimapRect(viewW, viewH)
	if !visible {
		return 0, 0, 0, 0, 0, 0, 0, false
	}
	if c != nil && c.MinimapDrag && c.minimapSnap.active && c.minimapSnap.scale > 0 {
		return mmX, mmY, mmW, mmH, c.minimapSnap.scale, c.minimapSnap.worldMinX, c.minimapSnap.worldMinY, true
	}
	minX, minY, maxX, maxY, hasNodes := c.ContentBounds(model)
	// Include current viewport bounds so panning far away stays represented inside the minimap.
	vx0, vy0 := c.ScreenToWorld(0, 0)
	vx1, vy1 := c.ScreenToWorld(viewW, viewH)
	if !hasNodes {
		minX, minY, maxX, maxY = vx0, vy0, vx1, vy1
	} else {
		minX = min(minX, vx0)
		minY = min(minY, vy0)
		maxX = max(maxX, vx1)
		maxY = max(maxY, vy1)
	}
	const margin float32 = 40
	minX -= margin
	minY -= margin
	maxX += margin
	maxY += margin
	spanW := max(maxX-minX, 1)
	spanH := max(maxY-minY, 1)
	innerPad := float32(6)
	scale = min((mmW-innerPad*2)/spanW, (mmH-innerPad*2)/spanH)
	return mmX, mmY, mmW, mmH, scale, minX, minY, true
}

// BeginMinimapDrag snapshots the current minimap world transform and pans to (sx, sy).
func (c *NodeGraphCanvas) BeginMinimapDrag(model *NodeGraphModel, sx, sy, viewW, viewH float32) bool {
	if c == nil || !isFiniteFloat32(sx) || !isFiniteFloat32(sy) || !isFiniteFloat32(viewW) || !isFiniteFloat32(viewH) {
		return false
	}
	c.minimapSnap = minimapDragSnapshot{}
	_, _, _, _, scale, wMinX, wMinY, ok := c.minimapTransform(model, viewW, viewH)
	if !ok || scale <= 0 {
		return false
	}
	c.MinimapDrag = true
	c.minimapSnap = minimapDragSnapshot{active: true, scale: scale, worldMinX: wMinX, worldMinY: wMinY}
	return c.PanFromMinimapPoint(model, sx, sy, viewW, viewH)
}

// EndMinimapDrag ends an active minimap drag and clears its snapshotted transform.
func (c *NodeGraphCanvas) EndMinimapDrag() {
	if c == nil {
		return
	}
	c.MinimapDrag = false
	c.minimapSnap = minimapDragSnapshot{}
}

// PanFromMinimapPoint centers the viewport on the world point corresponding to screen position (sx, sy) inside the minimap.
func (c *NodeGraphCanvas) PanFromMinimapPoint(model *NodeGraphModel, sx, sy, viewW, viewH float32) bool {
	if c == nil || !isFiniteFloat32(sx) || !isFiniteFloat32(sy) || !isFiniteFloat32(viewW) || !isFiniteFloat32(viewH) {
		return false
	}
	mmX, mmY, _, _, scale, wMinX, wMinY, ok := c.minimapTransform(model, viewW, viewH)
	if !ok || scale <= 0 {
		return false
	}
	const innerPad float32 = 6
	wx := wMinX + (sx-(mmX+innerPad))/scale
	wy := wMinY + (sy-(mmY+innerPad))/scale
	c.ensureDefaults()
	c.PanX = viewW/2 - wx*c.Zoom
	c.PanY = viewH/2 - wy*c.Zoom
	return true
}

// --- Clean Editor Graph Layout Metadata Persistence ---

// GraphLayoutsFile is the project-relative editor metadata path where visual node positions
// are stored outside strict runtime schemas (*.animgraph.yaml, *.bt.yaml, *.yarn).
const GraphLayoutsFile = ".nsgo/graph-layouts.json"

const graphLayoutsVersion = 1

type graphLayoutsDoc struct {
	Version int                            `json:"version"`
	Graphs  map[string]map[string]GraphPos `json:"graphs,omitempty"`
}

func (e *Editor) graphLayoutsFilePath() (string, bool) {
	if e == nil {
		return "", false
	}
	if e.GraphLayoutsPath != "" {
		return e.GraphLayoutsPath, false
	}
	if e.ProjectPath != "" {
		return filepath.Join(filepath.Dir(e.ProjectPath), filepath.FromSlash(GraphLayoutsFile)), true
	}
	return "", false
}

func normalizeGraphLayoutKey(raw string) string {
	p := strings.TrimSpace(strings.ReplaceAll(raw, `\`, "/"))
	if p == "" {
		return ""
	}
	p = path.Clean(p)
	p = strings.TrimPrefix(p, "./")
	if p == "." || p == "" {
		return ""
	}
	return p
}

func (e *Editor) verifyGraphLayoutsPath(p string, projectScoped bool) error {
	if err := refuseSymlinkPath(filepath.Dir(p)); err != nil {
		return err
	}
	if err := refuseSymlinkPath(p); err != nil {
		return err
	}
	if projectScoped && e != nil && e.ProjectPath != "" {
		root := filepath.Dir(e.ProjectPath)
		rootReal, err := filepath.EvalSymlinks(root)
		if err != nil {
			rootReal = filepath.Clean(root)
		}
		dir := filepath.Dir(p)
		if _, err := os.Lstat(dir); err == nil {
			dirReal, derr := filepath.EvalSymlinks(dir)
			if derr != nil {
				return derr
			}
			rel, rerr := filepath.Rel(rootReal, dirReal)
			if rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
				return fmt.Errorf("editor: refusing graph layout directory escaping project root: %s", dir)
			}
		}
		if _, err := os.Lstat(p); err == nil {
			if err := verifyFileWithinProjectRoot(root, p); err != nil {
				return err
			}
		}
	}
	return nil
}

// LoadGraphLayout reads persisted node positions for graphKey from the editor's graph layout metadata.
func (e *Editor) LoadGraphLayout(graphKey string) map[string]GraphPos {
	key := normalizeGraphLayoutKey(graphKey)
	if e == nil || key == "" {
		return nil
	}
	p, projectScoped := e.graphLayoutsFilePath()
	if p == "" {
		return nil
	}
	if err := e.verifyGraphLayoutsPath(p, projectScoped); err != nil {
		return nil
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	doc, err := parseGraphLayoutsJSON(data)
	if err != nil || doc.Graphs == nil {
		return nil
	}
	raw := doc.Graphs[key]
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string]GraphPos, len(raw))
	for id, pos := range raw {
		if isFiniteFloat32(pos.X) && isFiniteFloat32(pos.Y) {
			out[id] = pos
		}
	}
	return out
}

// SaveGraphLayout persists node positions for graphKey cleanly into .nsgo/graph-layouts.json (or Editor.GraphLayoutsPath) without modifying any runtime asset file.
func (e *Editor) SaveGraphLayout(graphKey string, positions map[string]GraphPos) error {
	key := normalizeGraphLayoutKey(graphKey)
	if e == nil || key == "" {
		return nil
	}
	p, projectScoped := e.graphLayoutsFilePath()
	if p == "" {
		return nil
	}
	if err := e.verifyGraphLayoutsPath(p, projectScoped); err != nil {
		return err
	}
	doc := &graphLayoutsDoc{
		Version: graphLayoutsVersion,
		Graphs:  make(map[string]map[string]GraphPos),
	}
	if existing, err := os.ReadFile(p); err == nil {
		if parsed, perr := parseGraphLayoutsJSON(existing); perr == nil && parsed.Graphs != nil {
			doc.Graphs = parsed.Graphs
		}
	}
	cleaned := make(map[string]GraphPos, len(positions))
	for id, pos := range positions {
		if id != "" && isFiniteFloat32(pos.X) && isFiniteFloat32(pos.Y) {
			cleaned[id] = GraphPos{X: roundGraphCoord(pos.X), Y: roundGraphCoord(pos.Y)}
		}
	}
	if len(cleaned) == 0 {
		delete(doc.Graphs, key)
	} else {
		doc.Graphs[key] = cleaned
	}
	encoded, err := encodeGraphLayoutsJSON(doc)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if err := e.verifyGraphLayoutsPath(p, projectScoped); err != nil {
		return err
	}
	return writeFileAtomic(p, encoded)
}

func refuseSymlinkPath(p string) error {
	if fi, err := os.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("editor: refusing symlink graph layout path %s", p)
	}
	return nil
}

func parseGraphLayoutsJSON(data []byte) (*graphLayoutsDoc, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return &graphLayoutsDoc{Version: graphLayoutsVersion, Graphs: map[string]map[string]GraphPos{}}, nil
	}
	var doc graphLayoutsDoc
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	if doc.Version != graphLayoutsVersion {
		return nil, fmt.Errorf("editor: unsupported graph layouts version %d", doc.Version)
	}
	return &doc, nil
}

func encodeGraphLayoutsJSON(doc *graphLayoutsDoc) ([]byte, error) {
	if doc == nil {
		doc = &graphLayoutsDoc{Version: graphLayoutsVersion}
	}
	// Deterministic JSON output (Go's encoding/json sorts map keys lexicographically).
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// graphLayoutCmd records a coalesced single-step undoable node-layout move or auto-layout change.
type graphLayoutCmd struct {
	ed      *Editor
	label   string
	target  func() *map[string]GraphPos
	key     func() string
	before  map[string]GraphPos
	after   map[string]GraphPos
	onApply func()
}

func (c *graphLayoutCmd) Label() string { return c.label }
func (c *graphLayoutCmd) Do()           { c.apply(c.after) }
func (c *graphLayoutCmd) Undo()         { c.apply(c.before) }

func (c *graphLayoutCmd) apply(pos map[string]GraphPos) {
	dst := c.target()
	if dst == nil {
		return
	}
	*dst = cloneGraphPositions(pos)
	if c.key != nil {
		if k := c.key(); k != "" {
			_ = c.ed.SaveGraphLayout(k, *dst)
		}
	}
	if c.onApply != nil {
		c.onApply()
	}
	c.ed.Status = c.label
}

func cloneGraphPositions(src map[string]GraphPos) map[string]GraphPos {
	if len(src) == 0 {
		return make(map[string]GraphPos)
	}
	dst := make(map[string]GraphPos, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func graphPositionsEqual(a, b map[string]GraphPos) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok {
			return false
		}
		if math.Abs(float64(va.X-vb.X)) > 1e-4 || math.Abs(float64(va.Y-vb.Y)) > 1e-4 {
			return false
		}
	}
	return true
}

// CancelNodeGraphInteractions aborts any active node drag, wire drag, box-select, pan, minimap drag,
// or blend-space drag across all open node-graph editors.
func (e *Editor) CancelNodeGraphInteractions() bool {
	if e == nil {
		return false
	}
	cancelled := false
	if e.animGraph.canvas != nil && e.animGraph.canvas.CancelInteraction() {
		cancelled = true
	}
	if e.CancelAnimGraphBlendDrag() {
		cancelled = true
	}
	if e.bt.canvas != nil && e.bt.canvas.CancelInteraction() {
		cancelled = true
	}
	if e.yarn.canvas != nil && e.yarn.canvas.CancelInteraction() {
		cancelled = true
	}
	if cancelled {
		e.notify()
	}
	return cancelled
}
