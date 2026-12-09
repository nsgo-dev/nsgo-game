package launcher

import (
	"embed"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

//go:embed assets/demos/*.jpg
var demoArtworkFS embed.FS

//go:embed assets/components/*.jpg
var componentArtworkFS embed.FS

var (
	demoArtOnce      sync.Once
	demoArtMap       map[string][]byte
	componentArtOnce sync.Once
	componentArtMap  map[string][]byte
)

func loadComponentArtwork(id, slug string) ([]byte, bool) {
	componentArtOnce.Do(func() {
		componentArtMap = make(map[string][]byte, 36)
		entries, err := componentArtworkFS.ReadDir("assets/components")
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
			data, rerr := componentArtworkFS.ReadFile("assets/components/" + name)
			if rerr == nil && len(data) > 0 {
				componentArtMap[name[:len(name)-4]] = data
			}
		}
	})
	if id == "module:terminal" {
		if data, ok := componentArtMap["base-terminal"]; ok {
			return data, true
		}
	}
	data, ok := componentArtMap[slug]
	return data, ok
}

func loadDemoArtwork(id string) ([]byte, bool) {
	demoArtOnce.Do(func() {
		demoArtMap = make(map[string][]byte, 8)
		entries, err := demoArtworkFS.ReadDir("assets/demos")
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
			data, rerr := demoArtworkFS.ReadFile("assets/demos/" + name)
			if rerr == nil && len(data) > 0 {
				demoArtMap[name[:len(name)-4]] = data
			}
		}
	})
	data, ok := demoArtMap[id]
	return data, ok
}

var (
	nsgoLogoDarkSVG  = core.MustParseSVG([]byte(`<svg viewBox="-16.51 -2.63 129.26 129.26" xmlns="http://www.w3.org/2000/svg"><g transform="skewX(-10)" fill="#7cc0ff"><rect x="12.5" y="40.5" width="26" height="11" rx="5.5"/><rect x="2.5" y="56.5" width="36" height="11" rx="5.5"/><rect x="16.5" y="72.5" width="22" height="11" rx="5.5"/></g><g transform="skewX(-10)"><path d="M68 23H88A25 25 0 0 1 113 48V76A25 25 0 0 1 88 101H68A25 25 0 0 1 43 76V48A25 25 0 0 1 68 23ZM68 37A11 11 0 0 0 57 48V76A11 11 0 0 0 68 87H88A11 11 0 0 0 99 76V48A11 11 0 0 0 88 37Z" fill="#60AEFF"/></g></svg>`))
	nsgoLogoLightSVG = core.MustParseSVG([]byte(`<svg viewBox="-16.51 -2.63 129.26 129.26" xmlns="http://www.w3.org/2000/svg"><g transform="skewX(-10)" fill="#3b82f6"><rect x="12.5" y="40.5" width="26" height="11" rx="5.5"/><rect x="2.5" y="56.5" width="36" height="11" rx="5.5"/><rect x="16.5" y="72.5" width="22" height="11" rx="5.5"/></g><g transform="skewX(-10)"><path d="M68 23H88A25 25 0 0 1 113 48V76A25 25 0 0 1 88 101H68A25 25 0 0 1 43 76V48A25 25 0 0 1 68 23ZM68 37A11 11 0 0 0 57 48V76A11 11 0 0 0 68 87H88A11 11 0 0 0 99 76V48A11 11 0 0 0 88 37Z" fill="#2563eb"/></g></svg>`))
)

func nsgoBrandLogo(size core.Points) core.Node {
	svg := nsgoLogoDarkSVG
	if !paletteDark {
		svg = nsgoLogoLightSVG
	}
	return core.Icon{
		SVG: svg,
		Style: core.Style{
			Width:      core.Pt(size),
			Height:     core.Pt(size),
			FlexShrink: core.Shrink(0),
		},
	}
}

func fillCircle(d *core.Drawing, cx, cy, r float32) {
	d.BeginPath()
	d.Arc(cx, cy, r, 0, float32(2*math.Pi), false)
	d.Fill()
}

func strokeCircle(d *core.Drawing, cx, cy, r float32) {
	d.BeginPath()
	d.Arc(cx, cy, r, 0, float32(2*math.Pi), false)
	d.Stroke()
}

func strokeLine(d *core.Drawing, x1, y1, x2, y2 float32) {
	d.BeginPath()
	d.MoveTo(x1, y1)
	d.LineTo(x2, y2)
	d.Stroke()
}

func fillRoundRect(d *core.Drawing, x, y, w, h, r float32) {
	d.BeginPath()
	d.RoundRect(x, y, w, h, r)
	d.Fill()
}

func strokeBox(d *core.Drawing, x, y, w, h float32) {
	d.BeginPath()
	d.Rect(x, y, w, h)
	d.Stroke()
}

type cachedProjectIcon struct {
	modTime time.Time
	size    int64
	svg     *core.SVG
	data    []byte
}

var (
	projectIconCacheMu sync.Mutex
	projectIconCache   = map[string]cachedProjectIcon{}
)

const maxProjectIconBytes = 4 * 1024 * 1024

func loadProjectIconAsset(iconPath string) (core.ImageSource, *core.SVG, bool) {
	p := strings.TrimSpace(iconPath)
	if p == "" {
		return core.ImageSource{}, nil, false
	}
	info, err := os.Stat(p)
	if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > maxProjectIconBytes {
		return core.ImageSource{}, nil, false
	}
	projectIconCacheMu.Lock()
	if cached, ok := projectIconCache[p]; ok && cached.modTime.Equal(info.ModTime()) && cached.size == info.Size() {
		projectIconCacheMu.Unlock()
		if cached.svg != nil {
			return core.ImageSource{}, cached.svg, true
		}
		if len(cached.data) > 0 {
			return core.ImageSource{Data: cached.data}, nil, true
		}
		return core.ImageSource{}, nil, false
	}
	projectIconCacheMu.Unlock()

	raw, err := os.ReadFile(p)
	if err != nil || len(raw) == 0 {
		return core.ImageSource{}, nil, false
	}
	entry := cachedProjectIcon{modTime: info.ModTime(), size: info.Size()}
	if strings.EqualFold(filepath.Ext(p), ".svg") {
		svg, serr := core.ParseSVG(raw)
		if serr != nil {
			return core.ImageSource{}, nil, false
		}
		entry.svg = svg
	} else {
		entry.data = raw
	}
	projectIconCacheMu.Lock()
	projectIconCache[p] = entry
	projectIconCacheMu.Unlock()
	if entry.svg != nil {
		return core.ImageSource{}, entry.svg, true
	}
	return core.ImageSource{Data: entry.data}, nil, true
}

// projectIconFor renders the project's real icon file from disk (nsgo.yaml / game.yaml / assets)
// when available, falling back to the procedural projectIcon artwork.
func projectIconFor(p Project, size core.Points, radius core.Points) core.Node {
	return projectIconWithPath(p.IconPath, p.ID, p.Name, p.AccentColor, size, radius)
}

func projectIconWithPath(iconPath, id, initial string, accent uint32, size core.Points, radius core.Points) core.Node {
	if src, svg, ok := loadProjectIconAsset(iconPath); ok {
		if svg != nil {
			return core.View{
				Style: core.Style{
					Width:          core.Pt(size),
					Height:         core.Pt(size),
					CornerRadius:   radius,
					Overflow:       core.Hidden,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					FlexShrink:     core.Shrink(0),
				},
				Children: []core.Node{
					core.Icon{SVG: svg, Style: core.Style{Width: core.Pt(size), Height: core.Pt(size)}},
				},
			}
		}
		return core.Image{
			Source:     src,
			ResizeMode: core.Contain,
			Style: core.Style{
				Width:        core.Pt(size),
				Height:       core.Pt(size),
				CornerRadius: radius,
				Overflow:     core.Hidden,
				FlexShrink:   core.Shrink(0),
			},
		}
	}
	return projectIcon(id, initial, accent, size, radius)
}

// projectIcon renders a stylized rounded app icon for a project using procedural vector drawing.
func projectIcon(id string, initial string, accent uint32, size core.Points, radius core.Points) core.Node {
	if accent == 0 {
		accent = 0x2563EB
	}
	return core.Canvas{
		Style: core.Style{
			Width:        core.Pt(size),
			Height:       core.Pt(size),
			CornerRadius: radius,
			Overflow:     core.Hidden,
			FlexShrink:   core.Shrink(0),
		},
		Draw: func(d *core.Drawing, s core.Size) {
			w, h := float32(s.Width), float32(s.Height)
			switch id {
			case "sandial":
				d.SetFillColor(core.RGB(0x88E5CC))
				d.FillRect(0, 0, w, h)
				d.SetFillColor(core.RGB(0xFF8368))
				fillCircle(d, w*0.36, h*0.50, w*0.20)
				d.SetFillColor(core.RGB(0x473324))
				d.BeginPath()
				d.MoveTo(w*0.64, h*0.26)
				d.LineTo(w*0.72, h*0.72)
				d.LineTo(w*0.57, h*0.72)
				d.ClosePath()
				d.Fill()
				d.SetFillColor(core.RGB(0xE8CF96))
				d.FillRect(0, h*0.58, w, h*0.18)
				d.SetFillColor(core.RGB(0xC98D4F))
				d.FillRect(0, h*0.72, w, h*0.28)
			case "orbit":
				d.SetFillColor(core.RGB(0x162C75))
				d.FillRect(0, 0, w, h)
				d.SetStrokeColor(core.RGB(0xFFD56B))
				d.SetLineWidth(max(1.5, w*0.06))
				strokeCircle(d, w*0.50, h*0.52, w*0.34)
				d.SetFillColor(core.RGB(0xB8A4FF))
				fillCircle(d, w*0.50, h*0.52, w*0.20)
				d.SetFillColor(core.RGB(0x38BDF8))
				fillCircle(d, w*0.78, h*0.28, w*0.09)
			case "ember":
				d.SetFillColor(core.RGB(0x1C1418))
				d.FillRect(0, 0, w, h)
				d.SetFillColor(core.RGBA(0xE05A47, 0.35))
				fillCircle(d, w*0.50, h*0.56, w*0.36)
				d.SetFillColor(core.RGB(0xF97316))
				fillCircle(d, w*0.50, h*0.58, w*0.21)
				d.SetFillColor(core.RGB(0xFDE047))
				fillCircle(d, w*0.50, h*0.60, w*0.10)
			default:
				d.SetFillColor(core.RGB(0x1C2433))
				d.FillRect(0, 0, w, h)
				d.SetFillColor(core.RGBA(accent, 0.25))
				fillCircle(d, w*0.5, h*0.5, w*0.36)
				d.SetStrokeColor(core.RGB(accent))
				d.SetLineWidth(max(1.5, w*0.07))
				strokeCircle(d, w*0.5, h*0.5, w*0.24)
			}
		},
	}
}

// coverArtCanvas renders embedded 16:9 key art for official demos when present,
// falling back to procedural atmospheric artwork for dynamic game covers.
func coverArtCanvas(id string, accent uint32, style core.Style) core.Node {
	if data, ok := loadDemoArtwork(id); ok {
		return core.Image{
			Source:     core.ImageSource{Data: data},
			ResizeMode: core.Cover,
			Style:      style,
		}
	}
	if accent == 0 {
		accent = 0x2563EB
	}
	return core.Canvas{
		Style: style,
		Draw: func(d *core.Drawing, s core.Size) {
			w, h := float32(s.Width), float32(s.Height)
			d.SetFillColor(core.RGB(0x0E1320))
			d.FillRect(0, 0, w, h)

			d.SetFillColor(core.RGBA(accent, 0.20))
			fillCircle(d, w*0.68, h*0.34, min(w, h)*0.55)
			d.SetFillColor(core.RGBA(accent, 0.12))
			fillCircle(d, w*0.25, h*0.72, min(w, h)*0.45)

			d.SetStrokeColor(core.RGBA(0xEEF1F6, 0.08))
			d.SetLineWidth(1)
			horizon := h * 0.66
			for i := 0; i <= 5; i++ {
				y := horizon + float32(i)*(h-horizon)/5
				strokeLine(d, 0, y, w, y)
			}
			for i := 0; i <= 8; i++ {
				x := float32(i) * w / 8
				strokeLine(d, w*0.5+(x-w*0.5)*0.35, horizon, x, h)
			}

			switch id {
			case "caverun":
				d.SetFillColor(core.RGB(0x2B1D14))
				d.FillRect(0, h*0.72, w, h*0.28)
				d.SetFillColor(core.RGB(0xFF5A1F))
				d.FillRect(w*0.35, h*0.80, w*0.30, h*0.10)
				d.SetFillColor(core.RGB(0x38BDF8))
				fillCircle(d, w*0.48, h*0.48, min(w, h)*0.07)
				d.SetFillColor(core.RGB(0xFBBF24))
				fillCircle(d, w*0.66, h*0.42, min(w, h)*0.05)
			case "cryptquest":
				d.SetFillColor(core.RGB(0x1E1B30))
				d.FillRect(w*0.18, h*0.22, w*0.64, h*0.56)
				d.SetStrokeColor(core.RGB(0x8B5CF6))
				d.SetLineWidth(2)
				strokeBox(d, w*0.18, h*0.22, w*0.64, h*0.56)
				d.SetFillColor(core.RGB(0x3DDC84))
				for i := 0; i < 6; i++ {
					t := float32(i) / 5
					fillCircle(d, w*(0.28+t*0.44), h*(0.62-t*0.26), 3.5)
				}
			case "starburst":
				cx, cy := w*0.5, h*0.5
				d.SetFillColor(core.RGB(0x38BDF8))
				fillCircle(d, cx, cy, min(w, h)*0.08)
				for i := 0; i < 12; i++ {
					ang := float64(i) * math.Pi / 6
					r := float64(min(w, h)) * 0.30
					px := cx + float32(math.Cos(ang)*r)
					py := cy + float32(math.Sin(ang)*r*0.7)
					d.SetFillColor(core.RGB(0xF472B6))
					fillCircle(d, px, py, 4)
				}
			case "slidegem":
				colors := []uint32{0xEC4899, 0x38BDF8, 0xF59E0B, 0x3DDC84}
				cell := min(w, h) * 0.13
				sx := w*0.5 - cell*2
				sy := h*0.5 - cell*2
				for r := 0; r < 4; r++ {
					for c := 0; c < 4; c++ {
						d.SetFillColor(core.RGB(colors[(r*3+c)%len(colors)]))
						fillRoundRect(d, sx+float32(c)*cell+2, sy+float32(r)*cell+2, cell-4, cell-4, 4)
					}
				}
			case "lantern3d":
				cx, cy := w*0.5, h*0.46
				r := min(w, h) * 0.22
				d.SetStrokeColor(core.RGB(0xF59E0B))
				d.SetLineWidth(2)
				strokeBox(d, cx-r, cy-r*0.7, r*2, r*1.4)
				strokeBox(d, cx-r*0.7, cy-r, r*2, r*1.4)
				d.SetFillColor(core.RGB(0xFDE047))
				fillCircle(d, cx, cy, r*0.28)
			case "showcase3d":
				// A setting sun over a gabled roof, with two lanterns lit beside it.
				cx, cy := w*0.5, h*0.5
				r := min(w, h) * 0.22
				d.SetFillColor(core.RGB(0xFB923C))
				fillCircle(d, cx, cy-r*0.35, r*0.55)
				d.SetStrokeColor(core.RGB(0xFDE68A))
				d.SetLineWidth(2)
				strokeBox(d, cx-r, cy, r*2, r*0.9)
				d.SetFillColor(core.RGB(0xFDE047))
				fillCircle(d, cx-r*1.35, cy+r*0.2, r*0.12)
				fillCircle(d, cx+r*1.35, cy+r*0.2, r*0.12)
			case "fountain":
				for i := 0; i < 4; i++ {
					fx := w * (0.2 + float32(i)*0.2)
					d.SetFillColor(core.RGB(0x38BDF8))
					for j := 0; j < 7; j++ {
						y := h*0.78 - float32(j)*h*0.07
						dx := float32((j%3)-1) * 7
						fillCircle(d, fx+dx, y, 2.5)
					}
				}
			default:
				d.SetStrokeColor(core.RGB(accent))
				d.SetLineWidth(2.5)
				strokeCircle(d, w*0.5, h*0.46, min(w, h)*0.24)
				d.SetFillColor(core.RGBA(accent, 0.55))
				fillCircle(d, w*0.5, h*0.46, min(w, h)*0.12)
			}
		},
	}
}

// kilnViewportCanvas renders the interactive Kiln 3D pelican-on-bicycle viewport
// reflecting active shading mode, orbit azimuth, object isolation, skeleton overlay, and animation frame.
func kilnViewportCanvas(ks KilnState) core.Node {
	return core.Canvas{
		Style: core.Style{
			Width:  core.Pct(100),
			Height: core.Pt(312),
		},
		Draw: func(d *core.Drawing, s core.Size) {
			w, h := float32(s.Width), float32(s.Height)
			switch ks.Shading {
			case "clay":
				d.SetFillColor(core.RGB(0x161922))
			case "normal":
				d.SetFillColor(core.RGB(0x12132A))
			case "wire":
				d.SetFillColor(core.RGB(0x090C12))
			default:
				d.SetFillColor(core.RGB(0x0E131D))
			}
			d.FillRect(0, 0, w, h)

			horizon := h * 0.62
			if ks.Shading == "lit" && ks.IsolateKey == "" {
				d.SetFillColor(core.RGB(0x232B24))
				d.FillRect(0, horizon, w, h-horizon)
			}
			if ks.Skeleton || ks.Shading == "wire" || ks.Camera == "orbit" {
				d.SetStrokeColor(core.RGBA(0x7DB9FF, 0.16))
				d.SetLineWidth(1)
				for i := 0; i <= 6; i++ {
					y := horizon + float32(i)*(h-horizon)/6
					strokeLine(d, 0, y, w, y)
				}
				for i := -4; i <= 4; i++ {
					strokeLine(d, w*0.5+float32(i)*w*0.06, horizon, w*0.5+float32(i)*w*0.14, h)
				}
			}

			azRad := float64(ks.Azimuth) * math.Pi / 180.0
			scaleX := float32(1.0)
			if ks.Camera == "orbit" {
				scaleX = float32(math.Cos(azRad))
				if scaleX >= 0 && scaleX < 0.25 {
					scaleX = 0.25
				} else if scaleX < 0 && scaleX > -0.25 {
					scaleX = -0.25
				}
			}
			phase := float64(ks.Frame-1) / 24.0 * 2.0 * math.Pi
			cx, cy := w*0.5, h*0.64

			frameCol := core.RGB(0xC8323C)
			tireCol := core.RGB(0x282A33)
			steelCol := core.RGB(0xC4C8CF)
			featherCol := core.RGB(0xF4F1EA)
			beakCol := core.RGB(0xF2A93A)
			pouchCol := core.RGB(0xEE8A4A)
			switch ks.Shading {
			case "clay":
				frameCol, tireCol, steelCol = core.RGB(0xB8BDC7), core.RGB(0x8A909B), core.RGB(0xCED3DC)
				featherCol, beakCol, pouchCol = core.RGB(0xDCDFE6), core.RGB(0xC5CAD3), core.RGB(0xB0B6C2)
			case "normal":
				frameCol, tireCol, steelCol = core.RGB(0x7B8DFF), core.RGB(0x6C63FF), core.RGB(0xA78BFA)
				featherCol, beakCol, pouchCol = core.RGB(0x88E5CC), core.RGB(0xF472B6), core.RGB(0x60A5FA)
			}

			if ks.IsolateKey == "" && ks.Shading != "wire" {
				shadowAlpha := float32(0.28)
				if ks.CheckFixed {
					shadowAlpha = 0.42
				}
				d.SetFillColor(core.RGBA(0x000000, shadowAlpha))
				fillRoundRect(d, cx-115, cy+46, 230, 14, 7)
			}

			showBike := ks.IsolateKey == "" || ks.IsolateKey == "bike" || ks.IsolateKey == "wheel_rear" || ks.IsolateKey == "crank"
			showPelican := ks.IsolateKey == "" || ks.IsolateKey == "pelican" || ks.IsolateKey == "head"

			if showBike {
				rearX := cx - 72*scaleX
				frontX := cx + 72*scaleX
				wheelY := cy + 12
				wheelR := float32(38)

				d.SetStrokeColor(tireCol)
				if ks.Shading == "wire" {
					d.SetStrokeColor(core.RGB(0x7DB9FF))
				}
				d.SetLineWidth(6)
				strokeCircle(d, rearX, wheelY, wheelR)
				d.SetStrokeColor(steelCol)
				d.SetLineWidth(1.5)
				for i := 0; i < 6; i++ {
					ang := phase + float64(i)*math.Pi/3
					strokeLine(d, rearX, wheelY, rearX+float32(math.Cos(ang))*wheelR*scaleX, wheelY+float32(math.Sin(ang))*wheelR)
				}

				if ks.IsolateKey != "wheel_rear" {
					if ks.IsolateKey != "crank" {
						d.SetStrokeColor(tireCol)
						if ks.Shading == "wire" {
							d.SetStrokeColor(core.RGB(0x7DB9FF))
						}
						d.SetLineWidth(6)
						strokeCircle(d, frontX, wheelY, wheelR)
						d.SetStrokeColor(steelCol)
						d.SetLineWidth(1.5)
						for i := 0; i < 6; i++ {
							ang := phase + float64(i)*math.Pi/3
							strokeLine(d, frontX, wheelY, frontX+float32(math.Cos(ang))*wheelR*scaleX, wheelY+float32(math.Sin(ang))*wheelR)
						}
						d.SetStrokeColor(frameCol)
						if ks.Shading == "wire" {
							d.SetStrokeColor(core.RGB(0x3DDC84))
						}
						d.SetLineWidth(4.5)
						strokeLine(d, rearX, wheelY, cx-8*scaleX, wheelY+4)
						strokeLine(d, cx-8*scaleX, wheelY+4, cx+48*scaleX, cy-38)
						strokeLine(d, rearX, wheelY, cx-26*scaleX, cy-36)
						strokeLine(d, cx-26*scaleX, cy-36, cx+48*scaleX, cy-38)
						strokeLine(d, frontX, wheelY, cx+44*scaleX, cy-54)
						d.SetStrokeColor(steelCol)
						d.SetLineWidth(3.5)
						strokeLine(d, cx+44*scaleX, cy-54, cx+32*scaleX, cy-58)
					}
					crankX, crankY := cx-8*scaleX, wheelY+4
					pedalX := crankX + float32(math.Cos(phase))*18*scaleX
					pedalY := crankY + float32(math.Sin(phase))*18
					d.SetStrokeColor(steelCol)
					d.SetLineWidth(3)
					strokeLine(d, crankX, crankY, pedalX, pedalY)
					d.SetFillColor(core.RGB(0xF5C518))
					fillCircle(d, pedalX, pedalY, 4)
				}
			}

			if showPelican {
				bob := float32(math.Sin(phase*2)) * 3.5
				bodyX, bodyY := cx-24*scaleX, cy-68+bob
				if ks.IsolateKey != "head" {
					if ks.Shading == "wire" {
						d.SetStrokeColor(core.RGB(0xEEF1F6))
						d.SetLineWidth(2)
						strokeCircle(d, bodyX, bodyY, 26)
					} else {
						d.SetFillColor(featherCol)
						fillCircle(d, bodyX, bodyY, 26)
					}
					d.SetStrokeColor(featherCol)
					d.SetLineWidth(10)
					strokeLine(d, bodyX+10*scaleX, bodyY-14, bodyX+24*scaleX, bodyY-50)
				}
				headX, headY := bodyX+26*scaleX, bodyY-54
				if ks.Shading == "wire" {
					d.SetStrokeColor(core.RGB(0xFFD27F))
					d.SetLineWidth(2)
					strokeCircle(d, headX, headY, 15)
				} else {
					d.SetFillColor(featherCol)
					fillCircle(d, headX, headY, 15)
					d.SetFillColor(beakCol)
					d.BeginPath()
					d.MoveTo(headX+10*scaleX, headY-4)
					d.LineTo(headX+52*scaleX, headY+4)
					d.LineTo(headX+10*scaleX, headY+6)
					d.ClosePath()
					d.Fill()
					d.SetFillColor(pouchCol)
					fillCircle(d, headX+24*scaleX, headY+10, 9)
					d.SetFillColor(core.RGB(0x121214))
					fillCircle(d, headX+5*scaleX, headY-4, 2.8)
				}
				if ks.Skeleton {
					d.SetStrokeColor(core.RGB(0x3DDC84))
					d.SetLineWidth(2)
					strokeLine(d, bodyX, bodyY, bodyX+24*scaleX, bodyY-50)
					strokeLine(d, bodyX+24*scaleX, bodyY-50, headX, headY)
					strokeLine(d, bodyX, bodyY+12, cx-8*scaleX+float32(math.Cos(phase))*18*scaleX, cy+16+float32(math.Sin(phase))*18)
					d.SetFillColor(core.RGB(0xFFD27F))
					fillCircle(d, bodyX, bodyY, 4)
					fillCircle(d, headX, headY, 4)
				}
			}
		},
	}
}

// kilnRealSceneCanvas renders a real structural schematic preview of a loaded `.scene.yaml` file (layers, objects, active selection, and shading grid) instead of the seeded pelican showcase.
func kilnRealSceneCanvas(ks KilnState) core.Node {
	return core.Canvas{
		Style: core.Style{
			Width:  core.Pct(100),
			Height: core.Pt(312),
		},
		Draw: func(d *core.Drawing, s core.Size) {
			drawKilnRealSceneSchematic(d, ks, float32(s.Width), float32(s.Height))
		},
	}
}

func drawKilnRealSceneSchematic(d *core.Drawing, ks KilnState, w, h float32) {
			bg := core.RGB(0x0D111A)
			switch ks.Shading {
			case "clay":
				bg = core.RGB(0x161922)
			case "normal":
				bg = core.RGB(0x12132A)
			case "wire":
				bg = core.RGB(0x090C12)
			}
			d.SetFillColor(bg)
			d.FillRect(0, 0, w, h)

			// Perspective / orthographic grid
			d.SetStrokeColor(core.RGBA(0x7DB9FF, 0.11))
			d.SetLineWidth(1)
			const cols, rows = 12, 8
			for i := 1; i < cols; i++ {
				x := w * float32(i) / cols
				strokeLine(d, x, 0, x, h)
			}
			for j := 1; j < rows; j++ {
				y := h * float32(j) / rows
				strokeLine(d, 0, y, w, y)
			}
			// Axes crosshairs
			d.SetStrokeColor(core.RGBA(0x3DDC84, 0.28))
			strokeLine(d, w*0.5, 16, w*0.5, h-16)
			d.SetStrokeColor(core.RGBA(0xFF5C7A, 0.28))
			strokeLine(d, 16, h*0.55, w-16, h*0.55)

			// Collect renderable scene object nodes (depth >= 1, excluding layer headers unless only layers exist).
			var objs []KilnNode
			for _, n := range ks.Nodes {
				if n.Depth >= 2 || (n.Depth == 1 && n.Kind != "layer") {
					objs = append(objs, n)
				}
			}
			if len(objs) == 0 {
				// Draw centered wireframe bounding box representing an empty/layer-only scene.
				d.SetStrokeColor(core.RGBA(0x7DB9FF, 0.50))
				d.SetLineWidth(1.5)
				strokeBox(d, w*0.35, h*0.32, w*0.30, h*0.36)
				return
			}

			// Lay out real scene objects cleanly across the viewport, highlighting selected/isolated object.
			n := len(objs)
			az := float64(ks.Azimuth) * math.Pi / 180.0
			for i, obj := range objs {
				if ks.IsolateKey != "" && obj.ID != ks.IsolateKey {
					continue
				}
				selected := obj.ID == ks.SelectedNode.ID
				t := float32(i+1) / float32(n+1)
				px := w*(0.16+0.68*t) + float32(math.Sin(az+float64(i)))*14
				py := h*0.52 + float32(math.Cos(float64(i)*1.3))*h*0.14
				if ks.IsolateKey != "" {
					px, py = w*0.5, h*0.50
				}
				boxW, boxH := float32(54), float32(42)
				if obj.Kind == "mesh" {
					boxW, boxH = 74, 58
				}
				if selected {
					d.SetFillColor(core.RGBA(0x2563EB, 0.26))
					fillRoundRect(d, px-boxW*0.5-6, py-boxH*0.5-6, boxW+12, boxH+12, 8)
				}
				fillCol := core.RGBA(0x60A5FA, 0.22)
				strokeCol := core.RGB(0x7DB9FF)
				switch ks.Shading {
				case "clay":
					fillCol = core.RGBA(0xCBD5E1, 0.28)
					strokeCol = core.RGB(0xE2E8F0)
				case "normal":
					fillCol = core.RGBA(0xA78BFA, 0.30)
					strokeCol = core.RGB(0xC084FC)
				case "wire":
					fillCol = core.RGBA(0x000000, 0)
					strokeCol = core.RGB(0x3DDC84)
				}
				if selected {
					strokeCol = core.RGB(0x38BDF8)
				}
				d.SetFillColor(fillCol)
				if ks.Shading != "wire" {
					fillRoundRect(d, px-boxW*0.5, py-boxH*0.5, boxW, boxH, 6)
				}
				d.SetStrokeColor(strokeCol)
				d.SetLineWidth(1.8)
				strokeBox(d, px-boxW*0.5, py-boxH*0.5, boxW, boxH)
				if obj.Kind == "mesh" {
					// Draw isometric depth offset box for 3D glTF/mesh objects.
					strokeBox(d, px-boxW*0.5+10, py-boxH*0.5-10, boxW, boxH)
					strokeLine(d, px-boxW*0.5, py-boxH*0.5, px-boxW*0.5+10, py-boxH*0.5-10)
					strokeLine(d, px+boxW*0.5, py-boxH*0.5, px+boxW*0.5+10, py-boxH*0.5-10)
					strokeLine(d, px+boxW*0.5, py+boxH*0.5, px+boxW*0.5+10, py+boxH*0.5-10)
				}
				// Pivot marker
				d.SetFillColor(core.RGB(0xF59E0B))
				fillCircle(d, px, py, 3.2)
			}
}

func materialSphereCanvas(colorHex uint32, metallic string, size core.Points) core.Node {
	return core.Canvas{
		Style: core.Style{
			Width:        core.Pt(size),
			Height:       core.Pt(size),
			CornerRadius: 6,
			Overflow:     core.Hidden,
			FlexShrink:   core.Shrink(0),
		},
		Draw: func(d *core.Drawing, s core.Size) {
			w, h := float32(s.Width), float32(s.Height)
			d.SetFillColor(core.RGB(0x0B0D12))
			d.FillRect(0, 0, w, h)
			r := min(w, h) * 0.40
			d.SetFillColor(core.RGB(colorHex))
			fillCircle(d, w*0.5, h*0.5, r)
			hlAlpha := float32(0.32)
			if metallic != "0" && metallic != "" {
				hlAlpha = 0.60
			}
			d.SetFillColor(core.RGBA(0xFFFFFF, hlAlpha))
			fillCircle(d, w*0.38, h*0.36, r*0.30)
		},
	}
}
