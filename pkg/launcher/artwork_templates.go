package launcher

import (
	"embed"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

//go:embed assets/templates/*.jpg
var templateArtworkFS embed.FS

var (
	templateArtOnce sync.Once
	templateArtMap  map[string][]byte
)

// TemplateArtwork returns the embedded art-directed 16:9 cover JPEG for a built-in
// template identifier (such as "starter" or "action3d"), if present.
func TemplateArtwork(id string) ([]byte, bool) {
	return loadTemplateArtwork(id)
}

func loadTemplateArtwork(id string) ([]byte, bool) {
	templateArtOnce.Do(func() {
		templateArtMap = make(map[string][]byte, 36)
		entries, err := templateArtworkFS.ReadDir("assets/templates")
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if len(name) <= 4 || name[len(name)-4:] != ".jpg" {
				continue
			}
			data, rerr := templateArtworkFS.ReadFile("assets/templates/" + name)
			if rerr == nil && len(data) > 0 {
				templateArtMap[name[:len(name)-4]] = data
			}
		}
	})
	data, ok := templateArtMap[id]
	return data, ok
}

// templatePreviewCanvas renders the embedded art-directed 16:9 preview image for all 34 official NSGo Game and NSGo App starter templates, falling back to a procedural schematic canvas for dynamic plugin-contributed templates.
func templatePreviewCanvas(tpl Template, style core.Style) core.Node {
	if data, ok := loadTemplateArtwork(tpl.ID); ok {
		return core.Image{
			Source:     core.ImageSource{Data: data},
			ResizeMode: core.Cover,
			Style:      style,
		}
	}
	id := tpl.ID
	isApp := tpl.Kind == ProjectKindApp
	return core.Canvas{
		Style: style,
		Draw: func(d *core.Drawing, s core.Size) {
			w, h := float32(s.Width), float32(s.Height)
			if w <= 0 || h <= 0 {
				return
			}
			// Base dark studio stage so gameplay & app schematics read crisply in both themes.
			if isApp {
				d.SetFillColor(core.RGB(0x101827))
			} else {
				d.SetFillColor(core.RGB(0x0E131F))
			}
			d.FillRect(0, 0, w, h)

			// Subtle coordinate grid backdrop
			d.SetStrokeColor(core.RGBA(0x94A3B8, 0.08))
			d.SetLineWidth(1)
			step := float32(22)
			for x := step; x < w; x += step {
				strokeLine(d, x, 0, x, h)
			}
			for y := step; y < h; y += step {
				strokeLine(d, 0, y, w, y)
			}

			switch id {
			case "starter":
				// Animated sprite + tap ripples + score pill
				d.SetStrokeColor(core.RGBA(0x3B82F6, 0.30))
				d.SetLineWidth(1.5)
				strokeCircle(d, w*0.50, h*0.54, h*0.32)
				d.SetStrokeColor(core.RGBA(0x60A5FA, 0.55))
				strokeCircle(d, w*0.50, h*0.54, h*0.20)
				d.SetFillColor(core.RGB(0x3B82F6))
				fillCircle(d, w*0.50, h*0.54, h*0.12)
				d.SetFillColor(core.RGB(0xFFFFFF))
				fillCircle(d, w*0.47, h*0.51, h*0.03)
				// Score pill top-right
				d.SetFillColor(core.RGBA(0x1E293B, 0.90))
				fillRoundRect(d, w*0.72, h*0.14, w*0.20, h*0.16, 5)
				d.SetFillColor(core.RGB(0x38BDF8))
				fillRoundRect(d, w*0.76, h*0.20, w*0.12, h*0.04, 2)

			case "platformer2d":
				// Ground + floating platforms + lantern glow + jumping character
				d.SetFillColor(core.RGBA(0xF59E0B, 0.16))
				fillCircle(d, w*0.74, h*0.36, h*0.28)
				d.SetFillColor(core.RGB(0x334155))
				d.FillRect(0, h*0.78, w, h*0.22)
				d.SetFillColor(core.RGB(0x475569))
				fillRoundRect(d, w*0.16, h*0.56, w*0.24, h*0.09, 3)
				fillRoundRect(d, w*0.56, h*0.44, w*0.28, h*0.09, 3)
				// Lantern checkpoint
				d.SetFillColor(core.RGB(0xFBBF24))
				fillCircle(d, w*0.74, h*0.36, 5)
				d.SetStrokeColor(core.RGB(0x94A3B8))
				d.SetLineWidth(2)
				strokeLine(d, w*0.74, h*0.39, w*0.74, h*0.44)
				// Jumping hero + arc
				d.SetStrokeColor(core.RGBA(0x38BDF8, 0.55))
				d.SetLineWidth(1.5)
				strokeLine(d, w*0.34, h*0.50, w*0.47, h*0.32)
				strokeLine(d, w*0.47, h*0.32, w*0.58, h*0.38)
				d.SetFillColor(core.RGB(0x38BDF8))
				fillRoundRect(d, w*0.44, h*0.26, 12, 16, 4)

			case "metroidvania2d":
				// Connected room minimap across two biomes + ability gate
				rooms := [][4]float32{
					{0.10, 0.44, 0.18, 0.20},
					{0.30, 0.44, 0.18, 0.20},
					{0.30, 0.20, 0.18, 0.20},
					{0.50, 0.44, 0.16, 0.20},
					{0.68, 0.44, 0.22, 0.20},
					{0.68, 0.68, 0.22, 0.18},
				}
				for i, r := range rooms {
					if i < 3 {
						d.SetFillColor(core.RGBA(0x10B981, 0.28))
						d.SetStrokeColor(core.RGB(0x34D399))
					} else {
						d.SetFillColor(core.RGBA(0x8B5CF6, 0.28))
						d.SetStrokeColor(core.RGB(0xA78BFA))
					}
					d.SetLineWidth(1.5)
					fillRoundRect(d, w*r[0], h*r[1], w*r[2], h*r[3], 3)
					strokeBox(d, w*r[0], h*r[1], w*r[2], h*r[3])
				}
				// Ability gate bar
				d.SetFillColor(core.RGB(0xF59E0B))
				d.FillRect(w*0.665, h*0.48, 3, h*0.12)
				// Player dot
				d.SetFillColor(core.RGB(0xFFFFFF))
				fillCircle(d, w*0.39, h*0.54, 4)

			case "roguelike2d":
				// Dungeon room walls + tile floor + player + enemies + loot
				d.SetFillColor(core.RGBA(0x6366F1, 0.12))
				d.FillRect(w*0.16, h*0.18, w*0.68, h*0.64)
				d.SetStrokeColor(core.RGB(0x818CF8))
				d.SetLineWidth(2.5)
				strokeBox(d, w*0.16, h*0.18, w*0.68, h*0.64)
				// Path dots
				d.SetFillColor(core.RGBA(0x34D399, 0.80))
				for i := 0; i < 4; i++ {
					fillCircle(d, w*(0.28+float32(i)*0.11), h*0.52, 2.5)
				}
				// Hero & monsters
				d.SetFillColor(core.RGB(0x38BDF8))
				fillCircle(d, w*0.24, h*0.52, 6)
				d.SetFillColor(core.RGB(0xF43F5E))
				fillRoundRect(d, w*0.68, h*0.36, 11, 11, 2)
				fillRoundRect(d, w*0.64, h*0.60, 11, 11, 2)
				// Potion
				d.SetFillColor(core.RGB(0xFBBF24))
				fillCircle(d, w*0.48, h*0.32, 4.5)

			case "survivors2d":
				// Center hero + orbiting weapon ring + horde dots
				cx, cy := w*0.50, h*0.52
				d.SetStrokeColor(core.RGBA(0x38BDF8, 0.45))
				d.SetLineWidth(1.5)
				strokeCircle(d, cx, cy, h*0.26)
				d.SetFillColor(core.RGB(0x38BDF8))
				fillCircle(d, cx, cy, 7)
				// Orbiting blades
				d.SetFillColor(core.RGB(0xFBBF24))
				for i := 0; i < 3; i++ {
					ang := float64(i)*2*math.Pi/3 + 0.4
					fillCircle(d, cx+float32(math.Cos(ang))*h*0.26, cy+float32(math.Sin(ang))*h*0.26, 4)
				}
				// Surrounding enemy swarm
				d.SetFillColor(core.RGBA(0xF43F5E, 0.85))
				for i := 0; i < 16; i++ {
					ang := float64(i) * 2 * math.Pi / 16
					r := h*0.36 + float32(i%3)*7
					fillCircle(d, cx+float32(math.Cos(ang))*r*1.35, cy+float32(math.Sin(ang))*r*0.95, 3)
				}

			case "shmup2d":
				// Portrait arcade frame in center
				fw := h * 0.62
				fx := (w - fw) / 2
				d.SetFillColor(core.RGB(0x090D16))
				d.FillRect(fx, h*0.06, fw, h*0.88)
				d.SetStrokeColor(core.RGBA(0x64748B, 0.5))
				d.SetLineWidth(1)
				strokeBox(d, fx, h*0.06, fw, h*0.88)
				// Player ship + twin laser
				d.SetFillColor(core.RGB(0x38BDF8))
				fillRoundRect(d, w*0.50-5, h*0.76, 10, 12, 3)
				d.SetStrokeColor(core.RGB(0x60A5FA))
				d.SetLineWidth(2)
				strokeLine(d, w*0.50-3, h*0.74, w*0.50-3, h*0.34)
				strokeLine(d, w*0.50+3, h*0.74, w*0.50+3, h*0.34)
				// Enemy wave & bullets
				d.SetFillColor(core.RGB(0xF43F5E))
				for i := -1; i <= 1; i++ {
					fillRoundRect(d, w*0.50+float32(i)*18-5, h*0.22+float32(math.Abs(float64(i)))*8, 10, 8, 2)
				}
				d.SetFillColor(core.RGB(0xFBBF24))
				for i := 0; i < 5; i++ {
					fillCircle(d, fx+fw*(0.20+float32(i)*0.15), h*(0.46+float32(i%2)*0.10), 2.5)
				}

			case "match3":
				// 5x4 vibrant gem board with match-3 highlight
				palette := []uint32{0xEF4444, 0x3B82F6, 0x22C55E, 0xF59E0B, 0xA855F7}
				cols, rows := 5, 4
				cell := h * 0.18
				gap := float32(4)
				gw := float32(cols)*cell + float32(cols-1)*gap
				gh := float32(rows)*cell + float32(rows-1)*gap
				sx, sy := (w-gw)/2, (h-gh)/2
				for r := 0; r < rows; r++ {
					for c := 0; c < cols; c++ {
						colIdx := (r*3 + c*2) % len(palette)
						if r == 1 && c >= 1 && c <= 3 {
							colIdx = 3 // golden 3-in-a-row match
						}
						d.SetFillColor(core.RGB(palette[colIdx]))
						fillRoundRect(d, sx+float32(c)*(cell+gap), sy+float32(r)*(cell+gap), cell, cell, 4)
					}
				}
				d.SetStrokeColor(core.RGB(0xFFFFFF))
				d.SetLineWidth(2)
				strokeBox(d, sx+1*(cell+gap)-2, sy+1*(cell+gap)-2, 3*cell+2*gap+4, cell+4)

			case "merge2d":
				// 4x3 merge grid with tier circles + merge arrow
				cols, rows := 4, 3
				cell := h * 0.22
				gap := float32(5)
				gw := float32(cols)*cell + float32(cols-1)*gap
				gh := float32(rows)*cell + float32(rows-1)*gap
				sx, sy := (w-gw)/2, (h-gh)/2
				for r := 0; r < rows; r++ {
					for c := 0; c < cols; c++ {
						x, y := sx+float32(c)*(cell+gap), sy+float32(r)*(cell+gap)
						d.SetFillColor(core.RGB(0x1E293B))
						fillRoundRect(d, x, y, cell, cell, 4)
						if (r+c)%2 == 0 {
							d.SetFillColor(core.RGB(0x10B981))
							fillCircle(d, x+cell/2, y+cell/2, cell*0.28)
						} else if r == 1 && c == 2 {
							d.SetFillColor(core.RGB(0xF59E0B))
							fillCircle(d, x+cell/2, y+cell/2, cell*0.34)
						}
					}
				}
				// Merge connector arrow
				d.SetStrokeColor(core.RGB(0x38BDF8))
				d.SetLineWidth(2)
				strokeLine(d, sx+cell*1.5+gap, sy+cell*1.5+gap, sx+cell*2.5+2*gap, sy+cell*1.5+gap)

			case "puzzle2d":
				// Sliding spark trail lighting lamps
				d.SetStrokeColor(core.RGB(0x475569))
				d.SetLineWidth(2)
				strokeBox(d, w*0.20, h*0.16, w*0.60, h*0.68)
				// Trail
				d.SetStrokeColor(core.RGB(0xFBBF24))
				d.SetLineWidth(2.5)
				strokeLine(d, w*0.28, h*0.70, w*0.28, h*0.30)
				strokeLine(d, w*0.28, h*0.30, w*0.66, h*0.30)
				strokeLine(d, w*0.66, h*0.30, w*0.66, h*0.64)
				// Lamps
				d.SetFillColor(core.RGB(0xFBBF24))
				fillCircle(d, w*0.28, h*0.30, 5.5)
				fillCircle(d, w*0.66, h*0.30, 5.5)
				fillCircle(d, w*0.66, h*0.64, 6.5)
				// Unlit lamp
				d.SetFillColor(core.RGB(0x64748B))
				fillCircle(d, w*0.48, h*0.64, 5)

			case "physics2d":
				// Slingshot + parabolic arc + stacked wood/stone/glass tower
				d.SetFillColor(core.RGB(0x334155))
				d.FillRect(0, h*0.80, w, h*0.20)
				// Slingshot fork
				d.SetStrokeColor(core.RGB(0xD97706))
				d.SetLineWidth(3)
				strokeLine(d, w*0.18, h*0.80, w*0.18, h*0.58)
				// Projectile arc
				d.SetFillColor(core.RGBA(0x38BDF8, 0.8))
				for i := 0; i < 6; i++ {
					t := float32(i) / 5.0
					px := w * (0.22 + t*0.44)
					py := h * (0.56 - 0.28*float32(math.Sin(float64(t)*math.Pi)))
					fillCircle(d, px, py, 2.5)
				}
				d.SetFillColor(core.RGB(0xEF4444))
				fillCircle(d, w*0.22, h*0.56, 5.5)
				// Tower blocks
				d.SetFillColor(core.RGB(0xB45309))
				d.FillRect(w*0.64, h*0.56, 8, h*0.24)
				d.FillRect(w*0.80, h*0.56, 8, h*0.24)
				d.SetFillColor(core.RGB(0x38BDF8))
				d.FillRect(w*0.62, h*0.48, w*0.22, 8)
				d.SetFillColor(core.RGB(0x94A3B8))
				d.FillRect(w*0.68, h*0.32, w*0.10, h*0.16)

			case "towerdefense2d":
				// S-curve road + towers with range rings + enemies
				d.SetStrokeColor(core.RGB(0x475569))
				d.SetLineWidth(14)
				strokeLine(d, 0, h*0.32, w*0.65, h*0.32)
				strokeLine(d, w*0.65, h*0.32, w*0.65, h*0.68)
				strokeLine(d, w*0.65, h*0.68, w, h*0.68)
				// Towers + range rings
				d.SetFillColor(core.RGBA(0x3B82F6, 0.14))
				fillCircle(d, w*0.36, h*0.60, 26)
				d.SetFillColor(core.RGB(0x3B82F6))
				fillRoundRect(d, w*0.36-7, h*0.60-7, 14, 14, 3)
				d.SetFillColor(core.RGBA(0x22C55E, 0.14))
				fillCircle(d, w*0.82, h*0.34, 24)
				d.SetFillColor(core.RGB(0x22C55E))
				fillRoundRect(d, w*0.82-7, h*0.34-7, 14, 14, 3)
				// Enemies marching
				d.SetFillColor(core.RGB(0xF43F5E))
				fillCircle(d, w*0.24, h*0.32, 4.5)
				fillCircle(d, w*0.44, h*0.32, 4.5)
				fillCircle(d, w*0.65, h*0.52, 4.5)

			case "rts2d":
				// Crystals + base + box selection around green squad + fog corner
				d.SetFillColor(core.RGB(0x38BDF8))
				fillRoundRect(d, w*0.12, h*0.22, 10, 14, 2)
				fillRoundRect(d, w*0.18, h*0.30, 8, 12, 2)
				// Selection marquee
				d.SetFillColor(core.RGBA(0x22C55E, 0.14))
				d.FillRect(w*0.38, h*0.32, w*0.26, h*0.38)
				d.SetStrokeColor(core.RGB(0x22C55E))
				d.SetLineWidth(1.5)
				strokeBox(d, w*0.38, h*0.32, w*0.26, h*0.38)
				d.SetFillColor(core.RGB(0x4ADE80))
				fillCircle(d, w*0.45, h*0.44, 4.5)
				fillCircle(d, w*0.55, h*0.48, 4.5)
				fillCircle(d, w*0.50, h*0.60, 4.5)
				// Enemy outpost in fog
				d.SetFillColor(core.RGBA(0x020617, 0.65))
				d.FillRect(w*0.72, 0, w*0.28, h)
				d.SetFillColor(core.RGBA(0xF43F5E, 0.65))
				fillRoundRect(d, w*0.80, h*0.56, 16, 16, 3)

			case "rpg2d":
				// Town cottage + grass + hero + NPC with speech bubble
				d.SetFillColor(core.RGBA(0x15803D, 0.25))
				d.FillRect(0, 0, w, h)
				d.SetFillColor(core.RGB(0x78350F))
				fillRoundRect(d, w*0.16, h*0.24, w*0.24, h*0.32, 4)
				d.SetFillColor(core.RGB(0xDC2626))
				fillRoundRect(d, w*0.14, h*0.18, w*0.28, h*0.14, 4)
				// Hero & NPC
				d.SetFillColor(core.RGB(0x38BDF8))
				fillCircle(d, w*0.54, h*0.60, 6)
				d.SetFillColor(core.RGB(0xF59E0B))
				fillCircle(d, w*0.72, h*0.54, 6)
				// Dialogue bubble
				d.SetFillColor(core.RGB(0xF8FAFC))
				fillRoundRect(d, w*0.66, h*0.26, w*0.22, h*0.18, 5)
				d.SetFillColor(core.RGB(0x334155))
				fillRoundRect(d, w*0.70, h*0.33, w*0.14, 3, 1.5)

			case "farm2d":
				// Tilled plots with growing crop stages + sun
				d.SetFillColor(core.RGBA(0xFBBF24, 0.22))
				fillCircle(d, w*0.84, h*0.22, 18)
				d.SetFillColor(core.RGB(0xFBBF24))
				fillCircle(d, w*0.84, h*0.22, 9)
				for r := 0; r < 2; r++ {
					for c := 0; c < 4; c++ {
						px := w * (0.14 + float32(c)*0.16)
						py := h * (0.36 + float32(r)*0.26)
						d.SetFillColor(core.RGB(0x713F12))
						fillRoundRect(d, px, py, w*0.13, h*0.18, 4)
						if c < 2 {
							d.SetFillColor(core.RGB(0x22C55E))
							fillCircle(d, px+w*0.065, py+h*0.09, 5)
						} else {
							d.SetFillColor(core.RGB(0xFACC15))
							fillCircle(d, px+w*0.065, py+h*0.09, 6.5)
						}
					}
				}

			case "fighting2d":
				// Dual health bars + two facing fighters + impact spark
				d.SetFillColor(core.RGB(0x334155))
				fillRoundRect(d, w*0.08, h*0.14, w*0.36, 8, 3)
				fillRoundRect(d, w*0.56, h*0.14, w*0.36, 8, 3)
				d.SetFillColor(core.RGB(0x22C55E))
				fillRoundRect(d, w*0.08, h*0.14, w*0.28, 8, 3)
				d.SetFillColor(core.RGB(0xF43F5E))
				fillRoundRect(d, w*0.64, h*0.14, w*0.28, 8, 3)
				// Floor
				d.SetFillColor(core.RGB(0x1E293B))
				d.FillRect(0, h*0.78, w, h*0.22)
				// Fighters
				d.SetFillColor(core.RGB(0x38BDF8))
				fillRoundRect(d, w*0.30, h*0.44, 16, h*0.34, 5)
				d.SetFillColor(core.RGB(0xF97316))
				fillRoundRect(d, w*0.62, h*0.44, 16, h*0.34, 5)
				// Impact burst
				d.SetFillColor(core.RGB(0xFACC15))
				fillCircle(d, w*0.50, h*0.54, 7)

			case "versus2d":
				// 1v1 split arena + rollback sync wave
				d.SetStrokeColor(core.RGBA(0x64748B, 0.5))
				d.SetLineWidth(1.5)
				strokeLine(d, w*0.50, h*0.14, w*0.50, h*0.86)
				d.SetFillColor(core.RGB(0x3B82F6))
				fillCircle(d, w*0.28, h*0.52, 11)
				d.SetFillColor(core.RGB(0xEF4444))
				fillCircle(d, w*0.72, h*0.52, 11)
				d.SetStrokeColor(core.RGB(0x38BDF8))
				d.SetLineWidth(2)
				strokeLine(d, w*0.36, h*0.46, w*0.64, h*0.46)
				d.SetStrokeColor(core.RGB(0xFB7185))
				strokeLine(d, w*0.36, h*0.58, w*0.64, h*0.58)

			case "coop2d":
				// 4 player nodes linked to central shared hub
				cx, cy := w*0.50, h*0.50
				pts := [][2]float32{{0.22, 0.28}, {0.78, 0.28}, {0.22, 0.74}, {0.78, 0.74}}
				cols := []uint32{0x38BDF8, 0x4ADE80, 0xFBBF24, 0xC084FC}
				d.SetStrokeColor(core.RGBA(0x94A3B8, 0.45))
				d.SetLineWidth(1.5)
				for _, pt := range pts {
					strokeLine(d, cx, cy, w*pt[0], h*pt[1])
				}
				d.SetFillColor(core.RGB(0x1E293B))
				fillCircle(d, cx, cy, 14)
				d.SetStrokeColor(core.RGB(0x3B82F6))
				d.SetLineWidth(2)
				strokeCircle(d, cx, cy, 14)
				for i, pt := range pts {
					d.SetFillColor(core.RGB(cols[i]))
					fillCircle(d, w*pt[0], h*pt[1], 7)
				}

			case "league2d":
				// Leaderboard podium bars + crown dot
				bars := [][3]float32{{0.30, 0.46, 0x94A3B8}, {0.46, 0.30, 0xFACC15}, {0.62, 0.56, 0xD97706}}
				for _, b := range bars {
					d.SetFillColor(core.RGB(uint32(b[2])))
					fillRoundRect(d, w*b[0], h*b[1], w*0.12, h*(0.84-b[1]), 4)
				}
				d.SetFillColor(core.RGB(0xFACC15))
				fillCircle(d, w*0.52, h*0.20, 6)

			case "cards2d":
				// Suit ladder slots + 5-card hand fan
				for i := 0; i < 4; i++ {
					d.SetFillColor(core.RGB(0x1E293B))
					fillRoundRect(d, w*(0.18+float32(i)*0.17), h*0.16, w*0.13, h*0.28, 4)
				}
				handCols := []uint32{0xEF4444, 0xF8FAFC, 0xEF4444, 0xF8FAFC, 0x38BDF8}
				for i, hc := range handCols {
					x := w * (0.20 + float32(i)*0.12)
					d.SetFillColor(core.RGB(0xF8FAFC))
					fillRoundRect(d, x, h*0.52, w*0.13, h*0.36, 4)
					d.SetFillColor(core.RGB(hc))
					fillCircle(d, x+w*0.065, h*0.70, 4.5)
				}

			case "idle":
				// Hearth fire glow + generator bars
				d.SetFillColor(core.RGBA(0xF97316, 0.22))
				fillCircle(d, w*0.30, h*0.54, 28)
				d.SetFillColor(core.RGB(0xF97316))
				fillCircle(d, w*0.30, h*0.58, 13)
				d.SetFillColor(core.RGB(0xFACC15))
				fillCircle(d, w*0.30, h*0.60, 7)
				// Generator progress bars
				pcts := []float32{0.82, 0.56, 0.34}
				for i, p := range pcts {
					y := h * (0.28 + float32(i)*0.20)
					d.SetFillColor(core.RGB(0x1E293B))
					fillRoundRect(d, w*0.52, y, w*0.38, 10, 4)
					d.SetFillColor(core.RGB(0xF59E0B))
					fillRoundRect(d, w*0.52, y, w*0.38*p, 10, 4)
				}

			case "rhythm":
				// 4 note lanes + hit bar + colored notes
				laneCols := []uint32{0x38BDF8, 0xEC4899, 0xA855F7, 0x22C55E}
				for i := 0; i < 4; i++ {
					lx := w * (0.22 + float32(i)*0.15)
					d.SetStrokeColor(core.RGBA(0x94A3B8, 0.28))
					d.SetLineWidth(1)
					strokeLine(d, lx, 0, lx, h)
					d.SetFillColor(core.RGB(laneCols[i]))
					fillRoundRect(d, lx+4, h*(0.18+float32((i*2)%3)*0.18), w*0.12-4, 9, 4)
				}
				d.SetFillColor(core.RGB(0xF8FAFC))
				d.FillRect(w*0.20, h*0.76, w*0.62, 3)

			case "tap2d":
				// 3-lane vertical runner track
				fw := h * 0.58
				fx := (w - fw) / 2
				d.SetFillColor(core.RGB(0x111827))
				d.FillRect(fx, h*0.06, fw, h*0.88)
				d.SetStrokeColor(core.RGBA(0x64748B, 0.35))
				d.SetLineWidth(1)
				strokeLine(d, fx+fw/3, h*0.06, fx+fw/3, h*0.94)
				strokeLine(d, fx+2*fw/3, h*0.06, fx+2*fw/3, h*0.94)
				// Obstacles + player
				d.SetFillColor(core.RGB(0xF43F5E))
				fillRoundRect(d, fx+4, h*0.24, fw/3-8, 10, 3)
				fillRoundRect(d, fx+2*fw/3+4, h*0.48, fw/3-8, 10, 3)
				d.SetFillColor(core.RGB(0x38BDF8))
				fillCircle(d, fx+fw/2, h*0.76, 6)

			case "visualnovel":
				// Misty river + lantern + character silhouette + dialogue box & 3 choice pills
				d.SetFillColor(core.RGBA(0x38BDF8, 0.14))
				d.FillRect(0, h*0.46, w, h*0.22)
				d.SetFillColor(core.RGB(0x475569))
				fillCircle(d, w*0.30, h*0.34, 11)
				fillRoundRect(d, w*0.22, h*0.46, w*0.16, h*0.22, 6)
				// Choice pills on right
				for i := 0; i < 3; i++ {
					d.SetFillColor(core.RGBA(0x3B82F6, 0.26))
					fillRoundRect(d, w*0.56, h*(0.18+float32(i)*0.15), w*0.32, 11, 4)
				}
				// Dialogue box at bottom
				d.SetFillColor(core.RGBA(0x0F172A, 0.92))
				fillRoundRect(d, w*0.08, h*0.68, w*0.84, h*0.24, 6)
				d.SetStrokeColor(core.RGBA(0x94A3B8, 0.4))
				d.SetLineWidth(1)
				strokeBox(d, w*0.08, h*0.68, w*0.84, h*0.24)
				d.SetFillColor(core.RGB(0xCBD5E1))
				fillRoundRect(d, w*0.13, h*0.76, w*0.56, 4, 2)
				fillRoundRect(d, w*0.13, h*0.83, w*0.38, 4, 2)

			case "shell2d":
				// Native app shell with sidebar + embedded game viewport
				d.SetFillColor(core.RGB(0x1E293B))
				fillRoundRect(d, w*0.10, h*0.12, w*0.80, h*0.76, 6)
				d.SetFillColor(core.RGB(0x0F172A))
				d.FillRect(w*0.10, h*0.12, w*0.20, h*0.76)
				// Embedded game canvas
				d.SetFillColor(core.RGB(0x0B1120))
				fillRoundRect(d, w*0.34, h*0.22, w*0.52, h*0.56, 4)
				d.SetFillColor(core.RGB(0xF59E0B))
				fillCircle(d, w*0.60, h*0.46, 9)
				d.SetFillColor(core.RGB(0x38BDF8))
				fillCircle(d, w*0.48, h*0.56, 5)

			case "action3d":
				// 3D perspective courtyard + glowing temple gate + key
				d.SetStrokeColor(core.RGBA(0xF59E0B, 0.30))
				d.SetLineWidth(1)
				for i := 0; i <= 6; i++ {
					t := float32(i) / 6.0
					strokeLine(d, w*0.50, h*0.28, w*t, h)
				}
				for y := h * 0.48; y < h; y += 14 {
					strokeLine(d, 0, y, w, y)
				}
				// Temple arch
				d.SetStrokeColor(core.RGB(0xFBBF24))
				d.SetLineWidth(2.5)
				strokeBox(d, w*0.38, h*0.18, w*0.24, h*0.38)
				d.SetFillColor(core.RGBA(0xF59E0B, 0.20))
				d.FillRect(w*0.40, h*0.20, w*0.20, h*0.34)
				// Knight dot
				d.SetFillColor(core.RGB(0x38BDF8))
				fillCircle(d, w*0.50, h*0.74, 7)

			case "fps3d":
				// 3D corridor vanishing lines + crosshair + drone targets
				d.SetStrokeColor(core.RGBA(0x64748B, 0.38))
				d.SetLineWidth(1)
				strokeLine(d, 0, 0, w*0.36, h*0.36)
				strokeLine(d, w, 0, w*0.64, h*0.36)
				strokeLine(d, 0, h, w*0.36, h*0.64)
				strokeLine(d, w, h, w*0.64, h*0.64)
				strokeBox(d, w*0.36, h*0.36, w*0.28, h*0.28)
				// Drones
				d.SetFillColor(core.RGB(0xF43F5E))
				fillCircle(d, w*0.42, h*0.44, 5)
				fillCircle(d, w*0.60, h*0.48, 4.5)
				// Reticle
				d.SetStrokeColor(core.RGB(0x22C55E))
				d.SetLineWidth(1.5)
				strokeCircle(d, w*0.50, h*0.50, 10)
				strokeLine(d, w*0.50-15, h*0.50, w*0.50-6, h*0.50)
				strokeLine(d, w*0.50+6, h*0.50, w*0.50+15, h*0.50)

			case "racing3d":
				// Perspective track + red/white curbs + race cars
				d.SetFillColor(core.RGB(0x1E293B))
				d.FillRect(0, h*0.42, w, h*0.58)
				d.SetStrokeColor(core.RGB(0xEF4444))
				d.SetLineWidth(3)
				strokeLine(d, w*0.42, h*0.42, w*0.12, h)
				strokeLine(d, w*0.58, h*0.42, w*0.88, h)
				d.SetStrokeColor(core.RGBA(0xF8FAFC, 0.6))
				d.SetLineWidth(1.5)
				strokeLine(d, w*0.50, h*0.44, w*0.50, h*0.96)
				// Cars
				d.SetFillColor(core.RGB(0x38BDF8))
				fillRoundRect(d, w*0.44, h*0.74, w*0.12, 14, 4)
				d.SetFillColor(core.RGB(0xF59E0B))
				fillRoundRect(d, w*0.52, h*0.54, w*0.09, 10, 3)

			// --- 7 NSGo App wireframe schematics ---
			case "nsgo-go":
				drawMiniWindowFrame(d, w, h, 0.14, 0.14, 0.72, 0.72)
				d.SetFillColor(core.RGB(0x1E293B))
				fillRoundRect(d, w*0.26, h*0.34, w*0.48, h*0.20, 4)
				d.SetFillColor(core.RGB(0x2563EB))
				fillRoundRect(d, w*0.38, h*0.62, w*0.24, h*0.14, 4)

			case "nsgo-desktop":
				drawMiniWindowFrame(d, w, h, 0.10, 0.12, 0.80, 0.76)
				// Sidebar + toolbar + main pane
				d.SetFillColor(core.RGB(0x111827))
				d.FillRect(w*0.10, h*0.24, w*0.20, h*0.64)
				d.SetFillColor(core.RGB(0x3B82F6))
				fillRoundRect(d, w*0.13, h*0.32, w*0.14, 7, 3)
				d.SetFillColor(core.RGB(0x334155))
				fillRoundRect(d, w*0.13, h*0.44, w*0.12, 6, 3)
				fillRoundRect(d, w*0.13, h*0.54, w*0.13, 6, 3)
				// Main workspace cards
				d.SetFillColor(core.RGB(0x1E293B))
				fillRoundRect(d, w*0.34, h*0.30, w*0.52, h*0.22, 4)
				fillRoundRect(d, w*0.34, h*0.58, w*0.24, h*0.22, 4)
				fillRoundRect(d, w*0.62, h*0.58, w*0.24, h*0.22, 4)

			case "nsgo-notes":
				drawMiniWindowFrame(d, w, h, 0.10, 0.12, 0.80, 0.76)
				// Left note list + right editor lines
				d.SetFillColor(core.RGB(0x111827))
				d.FillRect(w*0.10, h*0.24, w*0.26, h*0.64)
				d.SetFillColor(core.RGBA(0x2563EB, 0.35))
				fillRoundRect(d, w*0.12, h*0.29, w*0.22, 14, 3)
				d.SetFillColor(core.RGB(0x1E293B))
				fillRoundRect(d, w*0.12, h*0.47, w*0.22, 12, 3)
				fillRoundRect(d, w*0.12, h*0.63, w*0.22, 12, 3)
				// Editor document lines
				d.SetFillColor(core.RGB(0xE2E8F0))
				fillRoundRect(d, w*0.42, h*0.32, w*0.28, 6, 2)
				d.SetFillColor(core.RGB(0x64748B))
				fillRoundRect(d, w*0.42, h*0.45, w*0.42, 4, 2)
				fillRoundRect(d, w*0.42, h*0.54, w*0.38, 4, 2)
				fillRoundRect(d, w*0.42, h*0.63, w*0.32, 4, 2)

			case "nsgo-tabs":
				// Desktop frame + mobile phone frame with bottom tab bar
				drawMiniWindowFrame(d, w, h, 0.08, 0.14, 0.54, 0.72)
				d.SetFillColor(core.RGB(0x111827))
				d.FillRect(w*0.08, h*0.26, w*0.14, h*0.60)
				d.SetFillColor(core.RGB(0x1E293B))
				fillRoundRect(d, w*0.26, h*0.32, w*0.32, h*0.44, 4)
				// Phone frame
				d.SetFillColor(core.RGB(0x0F172A))
				fillRoundRect(d, w*0.68, h*0.16, w*0.24, h*0.68, 6)
				d.SetStrokeColor(core.RGB(0x475569))
				d.SetLineWidth(1.5)
				strokeBox(d, w*0.68, h*0.16, w*0.24, h*0.68)
				// Bottom mobile tab dots
				d.SetFillColor(core.RGB(0x3B82F6))
				fillCircle(d, w*0.74, h*0.76, 3.5)
				d.SetFillColor(core.RGB(0x64748B))
				fillCircle(d, w*0.80, h*0.76, 3.5)
				fillCircle(d, w*0.86, h*0.76, 3.5)

			case "nsgo-fetch":
				drawMiniWindowFrame(d, w, h, 0.10, 0.12, 0.80, 0.76)
				// 3 KPI cards + sparkline
				for i := 0; i < 3; i++ {
					d.SetFillColor(core.RGB(0x1E293B))
					fillRoundRect(d, w*(0.14+float32(i)*0.25), h*0.30, w*0.22, h*0.20, 4)
				}
				d.SetStrokeColor(core.RGB(0x22C55E))
				d.SetLineWidth(2)
				strokeLine(d, w*0.16, h*0.74, w*0.34, h*0.64)
				strokeLine(d, w*0.34, h*0.64, w*0.52, h*0.70)
				strokeLine(d, w*0.52, h*0.70, w*0.72, h*0.56)
				strokeLine(d, w*0.72, h*0.56, w*0.84, h*0.60)

			case "nsgo-server-todolist":
				// Client checklist + API arrow + server stack
				drawMiniWindowFrame(d, w, h, 0.08, 0.16, 0.44, 0.68)
				for i := 0; i < 3; i++ {
					y := h * (0.34 + float32(i)*0.14)
					d.SetFillColor(core.RGB(0x22C55E))
					fillRoundRect(d, w*0.13, y, 8, 8, 2)
					d.SetFillColor(core.RGB(0x94A3B8))
					fillRoundRect(d, w*0.18, y+2, w*0.28, 4, 2)
				}
				// Arrow
				d.SetStrokeColor(core.RGB(0x38BDF8))
				d.SetLineWidth(2)
				strokeLine(d, w*0.54, h*0.50, w*0.68, h*0.50)
				// Server stack
				for i := 0; i < 3; i++ {
					y := h * (0.28 + float32(i)*0.16)
					d.SetFillColor(core.RGB(0x1E293B))
					fillRoundRect(d, w*0.70, y, w*0.22, 12, 3)
					d.SetFillColor(core.RGB(0x38BDF8))
					fillCircle(d, w*0.74, y+6, 2.5)
				}

			case "nsgo-tsx":
				drawMiniWindowFrame(d, w, h, 0.10, 0.12, 0.80, 0.76)
				// Left TSX syntax bars + right live preview
				d.SetFillColor(core.RGB(0x38BDF8))
				fillRoundRect(d, w*0.14, h*0.32, w*0.18, 5, 2)
				d.SetFillColor(core.RGB(0xC084FC))
				fillRoundRect(d, w*0.18, h*0.44, w*0.24, 5, 2)
				d.SetFillColor(core.RGB(0x4ADE80))
				fillRoundRect(d, w*0.18, h*0.56, w*0.20, 5, 2)
				d.SetFillColor(core.RGB(0x38BDF8))
				fillRoundRect(d, w*0.14, h*0.68, w*0.16, 5, 2)
				// Divider + preview card
				d.SetStrokeColor(core.RGB(0x334155))
				d.SetLineWidth(1)
				strokeLine(d, w*0.50, h*0.24, w*0.50, h*0.88)
				d.SetFillColor(core.RGB(0x1E293B))
				fillRoundRect(d, w*0.56, h*0.32, w*0.28, h*0.26, 4)
				d.SetFillColor(core.RGB(0x2563EB))
				fillRoundRect(d, w*0.60, h*0.64, w*0.20, 12, 4)

			default:
				d.SetFillColor(core.RGBA(0x3B82F6, 0.25))
				fillCircle(d, w*0.50, h*0.50, h*0.28)
				d.SetFillColor(core.RGB(0x3B82F6))
				fillCircle(d, w*0.50, h*0.50, h*0.14)
			}
		},
	}
}

func drawMiniWindowFrame(d *core.Drawing, w, h, rx, ry, rw, rh float32) {
	x, y, bw, bh := w*rx, h*ry, w*rw, h*rh
	d.SetFillColor(core.RGB(0x0F172A))
	fillRoundRect(d, x, y, bw, bh, 6)
	d.SetStrokeColor(core.RGB(0x334155))
	d.SetLineWidth(1.5)
	strokeBox(d, x, y, bw, bh)
	// Titlebar
	d.SetFillColor(core.RGB(0x1E293B))
	d.FillRect(x, y, bw, h*0.12)
	// Traffic light dots
	d.SetFillColor(core.RGB(0xEF4444))
	fillCircle(d, x+8, y+h*0.06, 2.2)
	d.SetFillColor(core.RGB(0xF59E0B))
	fillCircle(d, x+15, y+h*0.06, 2.2)
	d.SetFillColor(core.RGB(0x22C55E))
	fillCircle(d, x+22, y+h*0.06, 2.2)
}
