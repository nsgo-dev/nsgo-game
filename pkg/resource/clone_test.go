package resource_test

import (
	"bytes"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

func f32(v float32) *float32 { return &v }
func bp(v bool) *bool        { return &v }

const testCloneUID = "0123456789abc"

const kindClonePlugin resource.Kind = "clonekit.card"

type clonePluginCard struct {
	resource.Header `yaml:",inline"`
	Title           string            `yaml:"title"`
	Tags            []string          `yaml:"tags,omitempty"`
	Stats           map[string]int    `yaml:"stats,omitempty"`
	Meta            map[string]any    `yaml:"meta,omitempty"`
	Weight          *float32          `yaml:"weight,omitempty"`
	Nested          *clonePluginInner `yaml:"nested,omitempty"`
}

type clonePluginInner struct {
	Items []int             `yaml:"items,omitempty"`
	Flags map[string]string `yaml:"flags,omitempty"`
}

func (c *clonePluginCard) Kind() resource.Kind { return kindClonePlugin }
func (c *clonePluginCard) Validate() error     { return c.Header.Validate(kindClonePlugin) }

var registerClonePluginOnce sync.Once

func ensureClonePluginRegistered(t *testing.T) {
	t.Helper()
	var regErr error
	registerClonePluginOnce.Do(func() {
		if _, ok := resource.LookupKind(kindClonePlugin); !ok {
			regErr = resource.RegisterKind(resource.KindSpec{
				Kind: kindClonePlugin,
				New:  func(h resource.Header) resource.Resource { return &clonePluginCard{Header: h} },
			})
		}
	})
	if regErr != nil {
		t.Fatalf("RegisterKind(%q): %v", kindClonePlugin, regErr)
	}
}

func assertCloneEncodeAndIsolation[T resource.Resource](t *testing.T, orig T, mutate func(T)) {
	t.Helper()

	origYAML, err := resource.Encode(orig)
	if err != nil {
		t.Fatalf("Encode(orig): %v", err)
	}

	cloned := resource.Clone(orig)
	if reflect.ValueOf(cloned).Pointer() == reflect.ValueOf(orig).Pointer() {
		t.Fatalf("Clone returned the same pointer as orig")
	}

	clonedYAML, err := resource.Encode(cloned)
	if err != nil {
		t.Fatalf("Encode(clone): %v", err)
	}
	if !bytes.Equal(origYAML, clonedYAML) {
		t.Fatalf("Encode(Clone(r)) != Encode(r)\n--- orig ---\n%s--- clone ---\n%s", origYAML, clonedYAML)
	}
	if !reflect.DeepEqual(orig, cloned) {
		t.Fatalf("Clone(r) not deep-equal to r")
	}

	// Also verify cloning through the Resource interface preserves concrete type and bytes.
	asIface := resource.Clone[resource.Resource](orig)
	ifaceYAML, err := resource.Encode(asIface)
	if err != nil {
		t.Fatalf("Encode(Clone[Resource](orig)): %v", err)
	}
	if !bytes.Equal(origYAML, ifaceYAML) {
		t.Fatalf("interface Clone round-trip mismatch")
	}

	mutate(cloned)

	afterYAML, err := resource.Encode(orig)
	if err != nil {
		t.Fatalf("Encode(orig) after mutating clone: %v", err)
	}
	if !bytes.Equal(origYAML, afterYAML) {
		t.Fatalf("mutating clone changed orig!\n--- before ---\n%s--- after ---\n%s", origYAML, afterYAML)
	}
}

func TestCloneNil(t *testing.T) {
	if got := resource.Clone[*resource.Material](nil); got != nil {
		t.Fatalf("Clone(nil *Material) = %v, want nil", got)
	}
	if got := resource.Clone[resource.Resource](nil); got != nil {
		t.Fatalf("Clone(nil Resource) = %v, want nil", got)
	}
	var typedNil *resource.Curve
	if got := resource.Clone[resource.Resource](typedNil); got != nil {
		t.Fatalf("Clone(Resource((*Curve)(nil))) = %v, want nil", got)
	}
}

func TestCloneEveryBuiltinKindAndPluginKind(t *testing.T) {
	ensureClonePluginRegistered(t)

	// Register a custom bus effect so BusLayout with CustomEffect validates.
	const customEffectName = "clonefx.gain"
	_ = sound.RegisterEffect(customEffectName, func(params map[string]any) (sound.BusEffect, error) {
		return sound.Gain(1), nil
	})

	covered := map[resource.Kind]bool{}

	t.Run("material_pbr", func(t *testing.T) {
		covered[resource.KindMaterial] = true
		h := resource.NewHeader(resource.KindMaterial)
		h.UID = testCloneUID
		orig := &resource.Material{
			Header:           h,
			Name:             "Stone",
			BaseColor:        "#8899aa",
			Texture:          "textures/stone.png",
			Opacity:          f32(0.75),
			Blend:            "multiply",
			Metallic:         0.2,
			Roughness:        f32(0.6),
			Emissive:         "#112233",
			EmissiveStrength: f32(2.5),
			DoubleSided:      true,
			NormalMap:        &resource.TextureMap{Texture: "textures/stone_n.png", Scale: f32(1.2), Strength: f32(0.8)},
			ORMMap:           "textures/stone_orm.png",
			EmissiveMap:      &resource.TextureMap{Texture: "textures/stone_e.png", Strength: f32(2.0)},
			Alpha:            resource.AlphaSettings{Mode: "cutout", Cutoff: f32(0.4)},
			Cull:             "none",
			Depth:            resource.DepthSettings{Write: "on", Test: bp(true)},
			UV:               resource.UVSettings{Scale: [2]float32{2, 2}, Offset: [2]float32{0.1, 0.2}, Triplanar: true},
			Filter:           "linear",
			Repeat:           bp(true),
			VertexColors:     true,
			Shading:          "toon",
			Toon:             resource.ToonSettings{Bands: 3, Rim: 0.5, Smoothness: 0.2, Threshold: f32(0.1), ShadowColor: "#6a7fb0", Specular: "#ffffff", SpecularSize: 0.4, SpecularSmoothness: 0.1, SpecularStrands: true, FaceShadow: &resource.ToonFaceShadowSettings{Texture: "textures/face_sdf.png", Forward: &[3]float32{0, 0, 1}, Right: &[3]float32{-1, 0, 0}, Node: "Head", Smoothness: 0.02}},
			Outline:          &resource.OutlineSettings{Color: "#101018", Width: 2, Space: "screen"},
		}
		assertCloneEncodeAndIsolation(t, orig, func(c *resource.Material) {
			if c.UID != testCloneUID {
				t.Errorf("UID = %q, want %q", c.UID, testCloneUID)
			}
			c.BaseColor = "#ff0000"
			*c.Opacity = 0.1
			*c.Roughness = 0.9
			c.NormalMap.Texture = "textures/other.png"
			*c.NormalMap.Scale = 9
			*c.NormalMap.Strength = 9
			*c.EmissiveStrength = 0.3
			*c.EmissiveMap.Strength = 0.1
			*c.Alpha.Cutoff = 0.9
			*c.Depth.Test = false
			*c.Repeat = false
			*c.Toon.Threshold = 0.7
			c.Toon.ShadowColor = "#000000"
			c.Toon.FaceShadow.Texture = "textures/other.png"
			c.Toon.FaceShadow.Forward[2] = -1
			c.Toon.FaceShadow.Right[0] = 1
			c.Outline.Color = "#ffffff"
			c.Outline.Width = 5
			c.Outline.Space = "world"
		})
	})

	t.Run("material_procedural", func(t *testing.T) {
		h := resource.NewHeader(resource.KindMaterial)
		h.UID = testCloneUID
		orig := &resource.Material{
			Header:     h,
			Name:       "Marble",
			Procedural: &resource.ProceduralTexture{Kind: "noise", Size: 64, Scale: 4, Colors: []string{"#f2efe9", "#4a4744"}, Seed: 42, Octaves: 3},
		}
		assertCloneEncodeAndIsolation(t, orig, func(c *resource.Material) {
			c.Procedural.Colors[0] = "#000000"
			c.Procedural.Seed = 7
		})
	})

	t.Run("material_shader", func(t *testing.T) {
		h := resource.NewHeader(resource.KindMaterial)
		h.UID = testCloneUID
		orig := &resource.Material{
			Header: h,
			Name:   "Dissolve",
			Shader: "shaders/dissolve.wgsl",
			Params: resource.ShaderParams{
				Scalars:  map[string]float32{"amount": 0.5},
				Vec2:     map[string][2]float32{"scroll": {1, 2}},
				Vec3:     map[string][3]float32{"dir": {0, 1, 0}},
				Vec4:     map[string][4]float32{"rect": {0, 0, 1, 1}},
				Colors:   map[string]string{"edge": "#ffaa00"},
				Textures: map[string]resource.ShaderTexture{"noise": {Path: "textures/noise.png"}},
			},
		}
		assertCloneEncodeAndIsolation(t, orig, func(c *resource.Material) {
			c.Params.Scalars["amount"] = 0.9
			c.Params.Scalars["extra"] = 1.0
			c.Params.Vec2["scroll"] = [2]float32{9, 9}
			c.Params.Vec3["dir"] = [3]float32{1, 0, 0}
			c.Params.Vec4["rect"] = [4]float32{1, 2, 3, 4}
			c.Params.Colors["edge"] = "#000000"
			c.Params.Textures["noise"] = resource.ShaderTexture{Path: "textures/changed.png"}
		})
	})

	t.Run("curve", func(t *testing.T) {
		covered[resource.KindCurve] = true
		h := resource.NewHeader(resource.KindCurve)
		h.UID = testCloneUID
		orig := &resource.Curve{
			Header: h,
			Name:   "Jump",
			Keys: []resource.Key{
				{Time: 0, Value: 0, Interp: resource.InterpSmooth},
				{Time: 1, Value: 1},
			},
		}
		assertCloneEncodeAndIsolation(t, orig, func(c *resource.Curve) {
			c.Keys[0].Value = 99
			c.Keys = append(c.Keys, resource.Key{Time: 2, Value: 0})
		})
	})

	t.Run("gradient", func(t *testing.T) {
		covered[resource.KindGradient] = true
		h := resource.NewHeader(resource.KindGradient)
		h.UID = testCloneUID
		orig := &resource.Gradient{
			Header: h,
			Name:   "Sky",
			Stops: []resource.GradientStop{
				{Offset: 0, Color: "#ff8800"},
				{Offset: 1, Color: "#112233"},
			},
		}
		assertCloneEncodeAndIsolation(t, orig, func(c *resource.Gradient) {
			c.Stops[0].Color = "#000000"
			c.Stops = append(c.Stops, resource.GradientStop{Offset: 1, Color: "#ffffff"})
		})
	})

	t.Run("animation", func(t *testing.T) {
		covered[resource.KindAnimation] = true
		h := resource.NewHeader(resource.KindAnimation)
		h.UID = testCloneUID
		orig := &resource.Animation{
			Header: h,
			Name:   "Walk",
			Length: 1.0,
			Loop:   true,
			Tracks: []resource.Track{
				{Target: "body", Property: "x", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 10}}},
				{Property: "sprite.frame", Frames: []resource.FrameKey{{Time: 0, Frame: "walk_0"}, {Time: 0.5, Frame: "walk_1"}}},
			},
			Events: []resource.Event{
				{Time: 0.5, Name: "step", Args: map[string]any{"surface": "stone", "loud": true}},
			},
			Sounds: []resource.SoundKey{{Time: 0.5, Sound: "sounds/step.sound.yaml"}},
			Clips:  []resource.ClipKey{{Time: 0.25, Target: "cape", Clip: "anims/flutter.animation.yaml"}},
		}
		assertCloneEncodeAndIsolation(t, orig, func(c *resource.Animation) {
			c.Tracks[0].Keys[0].Value = 42
			c.Tracks[1].Frames[0].Frame = "mutated"
			c.Events[0].Args["surface"] = "mud"
			c.Events[0].Args["added"] = 7
			c.Sounds[0].Sound = "sounds/other.sound.yaml"
			c.Clips[0].Clip = "anims/other.animation.yaml"
		})
	})

	t.Run("theme", func(t *testing.T) {
		covered[resource.KindTheme] = true
		h := resource.NewHeader(resource.KindTheme)
		h.UID = testCloneUID
		orig := &resource.Theme{
			Header:       h,
			Name:         "Dark",
			Colors:       resource.ThemeColors{Accent: "#f97316", Text: "#ffffff"},
			Padding:      f32(8),
			CornerRadius: f32(4),
			BorderWidth:  f32(1),
			FocusWidth:   f32(2),
			Font:         &resource.ThemeFont{Family: "Inter", Size: 16, Weight: "bold", Italic: bp(true)},
			Outline:      f32(1),
			OutlineColor: "#000000",
			Shadow:       &resource.TextOffset{X: 1, Y: 2},
			ShadowColor:  "#00000088",
			ShadowBlur:   f32(2),
			Underline:    bp(true),
			Strike:       bp(false),
			StyleBoxes: map[string]resource.StyleBox{
				"panel": {Kind: "flat", Fill: "#111111", Border: &resource.StyleBorder{Width: 1, Color: "#333333", Top: f32(2)}, Radius: 4, Corners: &resource.StyleCorners{TopLeft: f32(8)}, Shadow: &resource.StyleShadow{Color: "#00000080", Size: 2, Offset: &resource.TextOffset{Y: 2}}, Expand: &resource.StyleSides{Top: 1}},
			},
			Types: map[string]resource.WidgetStyle{
				"button": {
					Normal:   &resource.ThemeStateStyle{Box: "panel", TextColor: "#222222"},
					Hover:    &resource.ThemeStateStyle{TextColor: "#333333"},
					Pressed:  &resource.ThemeStateStyle{Offset: &resource.TextOffset{Y: 1}},
					Disabled: &resource.ThemeStateStyle{TextColor: "#111111"},
					Focus:    &resource.ThemeStateStyle{Box: "panel"},
					Font:     &resource.ThemeFont{Family: "Inter", Size: 14, Italic: bp(false)},
				},
			},
			Variations: map[string]resource.ThemeVariation{
				"danger": {Base: "button", WidgetStyle: resource.WidgetStyle{Normal: &resource.ThemeStateStyle{TextColor: "#aa0000"}, Font: &resource.ThemeFont{Size: 15, Italic: bp(true)}}},
			},
		}
		assertCloneEncodeAndIsolation(t, orig, func(c *resource.Theme) {
			*c.Padding = 99
			*c.CornerRadius = 99
			*c.BorderWidth = 99
			*c.FocusWidth = 99
			*c.Font.Italic = false
			*c.Outline = 99
			c.Shadow.X = 99
			*c.ShadowBlur = 99
			*c.Underline = false
			*c.Strike = true
			c.StyleBoxes["panel"].Border.Width = 50
			*c.StyleBoxes["panel"].Border.Top = 50
			*c.StyleBoxes["panel"].Corners.TopLeft = 50
			c.StyleBoxes["panel"].Shadow.Offset.Y = 50
			c.StyleBoxes["panel"].Expand.Top = 50
			c.Types["button"].Normal.TextColor = "#ff00ff"
			c.Types["button"].Hover.TextColor = "#ff00ff"
			c.Types["button"].Pressed.Offset.Y = 50
			c.Types["button"].Disabled.TextColor = "#ff00ff"
			c.Types["button"].Focus.Box = ""
			*c.Types["button"].Font.Italic = true
			c.Variations["danger"].Normal.TextColor = "#00ff00"
			*c.Variations["danger"].Font.Italic = false
		})
	})

	t.Run("busLayout", func(t *testing.T) {
		covered[resource.KindBusLayout] = true
		h := resource.NewHeader(resource.KindBusLayout)
		h.UID = testCloneUID
		orig := &resource.BusLayout{
			Header:      h,
			Name:        "Master",
			SpatialMode: "hrtf",
			Buses: []resource.Bus{{
				Name: "sfx",
				Effects: []resource.BusEffect{
					{LowPass: &resource.FilterEffect{CutoffHz: 4000, Q: 0.7}},
					{HighPass: &resource.FilterEffect{CutoffHz: 80}},
					{Delay: &resource.DelayEffect{Seconds: 0.25, Feedback: 0.4, Wet: 0.3}},
					{Reverb: &resource.ReverbEffect{RoomSize: 0.5, Damping: 0.3, Wet: 0.2}},
					{Gain: &resource.GainEffect{Factor: 0.8}},
					{Bitcrush: &resource.BitcrushEffect{Bits: 8, Downsample: 2}},
					{BandPass: &resource.BandFilterEffect{Hz: 1000, Q: 1}},
					{Notch: &resource.BandFilterEffect{Hz: 60, Q: 4}},
					{PeakingEQ: &resource.GainFilterEffect{Hz: 500, GainDB: 3, Q: 1}},
					{LowShelf: &resource.GainFilterEffect{Hz: 200, GainDB: -2}},
					{HighShelf: &resource.GainFilterEffect{Hz: 6000, GainDB: 2}},
					{EQ: &resource.EQEffect{Bands: []resource.EQBandEffect{{Hz: 250, GainDB: -3, Q: 1}}}},
					{Compressor: &resource.CompressorEffect{ThresholdDB: -12, Ratio: 4, AttackMs: 5, ReleaseMs: 50}},
					{Limiter: &resource.LimiterEffect{CeilingDB: -1}},
					{Distortion: &resource.DistortionEffect{Shape: "tanh", DriveDB: 6, Mix: 0.5}},
					{Chorus: &resource.ChorusEffect{RateHz: 1.5, DepthMs: 4, Mix: 0.3}},
					{Phaser: &resource.PhaserEffect{RateHz: 0.8, Mix: 0.5, Feedback: 0.3}},
					{PitchShift: &resource.PitchShiftEffect{Semitones: 2}},
					{Panner: &resource.PannerEffect{Pan: -0.25}},
					{StereoWidth: &resource.StereoWidthEffect{Width: 1.2}},
					{Binaural: &resource.BinauralEffect{AzimuthDeg: 45, ElevationDeg: 15}},
					{Custom: &resource.CustomEffect{Type: customEffectName, Params: map[string]any{
						"nested": map[string]any{"level": 2},
						"list":   []any{"a", "b"},
					}}},
				},
			}},
		}
		assertCloneEncodeAndIsolation(t, orig, func(c *resource.BusLayout) {
			fx := c.Buses[0].Effects
			fx[0].LowPass.CutoffHz = 100
			fx[1].HighPass.CutoffHz = 999
			fx[2].Delay.Seconds = 1.0
			fx[3].Reverb.RoomSize = 0.9
			fx[4].Gain.Factor = 0.1
			fx[5].Bitcrush.Bits = 4
			fx[6].BandPass.Hz = 200
			fx[7].Notch.Hz = 120
			fx[8].PeakingEQ.GainDB = -6
			fx[9].LowShelf.GainDB = 6
			fx[10].HighShelf.GainDB = -6
			fx[11].EQ.Bands[0].GainDB = 9
			fx[12].Compressor.Ratio = 8
			fx[13].Limiter.CeilingDB = -6
			fx[14].Distortion.DriveDB = 12
			fx[15].Chorus.RateHz = 3
			fx[16].Phaser.RateHz = 2
			fx[17].PitchShift.Semitones = -5
			fx[18].Panner.Pan = 0.9
			fx[19].StereoWidth.Width = 0.1
			fx[20].Binaural.AzimuthDeg = -90
			fx[20].Binaural.ElevationDeg = -30
			fx[21].Custom.Params["nested"].(map[string]any)["level"] = 99
			fx[21].Custom.Params["list"].([]any)[0] = "z"
		})
	})

	t.Run("physicsMaterial", func(t *testing.T) {
		covered[resource.KindPhysicsMaterial] = true
		h := resource.NewHeader(resource.KindPhysicsMaterial)
		h.UID = testCloneUID
		orig := &resource.PhysicsMaterial{
			Header:         h,
			Name:           "Ice",
			Friction:       f32(0.05),
			Restitution:    f32(0.2),
			LinearDamping:  f32(0.1),
			AngularDamping: f32(0.3),
		}
		assertCloneEncodeAndIsolation(t, orig, func(c *resource.PhysicsMaterial) {
			*c.Friction = 0.9
			*c.Restitution = 0.9
			*c.LinearDamping = 5
			*c.AngularDamping = 5
		})
	})

	t.Run("animgraph", func(t *testing.T) {
		covered[resource.KindAnimGraph] = true
		h := resource.NewHeader(resource.KindAnimGraph)
		h.UID = testCloneUID
		orig := &resource.AnimGraph{
			Header: h,
			Name:   "Hero",
			Model:  "models/hero.glb",
			Params: []resource.AnimGraphParam{
				{Name: "speed", Type: "float"},
				{Name: "attack", Type: "trigger"},
			},
			Root: resource.AnimGraphRoot{
				Layers: []resource.AnimGraphLayer{
					{
						Name: "base",
						Machine: &resource.AnimGraphMachine{
							Entry: "idle",
							States: []resource.AnimGraphState{
								{Name: "idle", Clip: "Idle"},
								{Name: "loco", Blend1D: &resource.AnimGraphBlend1D{
									Param:   "speed",
									Samples: []resource.AnimGraphSample{{At: 0, Clip: "Walk"}, {At: 1, Clip: "Run"}},
								}},
							},
							Transitions: []resource.AnimGraphTransition{{From: "idle", To: "loco", When: "speed > 0.1", XFade: 0.2}},
						},
					},
					{
						Name:    "upper",
						OneShot: &resource.AnimGraphOneShot{Clip: "Slash", Fire: "attack", FadeIn: 0.05, FadeOut: 0.1},
						Mask:    &resource.AnimGraphMask{Branch: "Spine", Weight: 1},
						Mode:    "override",
					},
				},
			},
		}
		assertCloneEncodeAndIsolation(t, orig, func(c *resource.AnimGraph) {
			c.Params[0].Name = "changed"
			c.Root.Layers[0].Machine.States[1].Blend1D.Samples[0].Clip = "Mutated"
			c.Root.Layers[0].Machine.Transitions[0].XFade = 9
			c.Root.Layers[1].OneShot.Clip = "Other"
			c.Root.Layers[1].Mask.Weight = 0.2
		})
	})

	t.Run("sound", func(t *testing.T) {
		covered[resource.KindSound] = true
		h := resource.NewHeader(resource.KindSound)
		h.UID = testCloneUID
		orig := &resource.Sound{
			Header:   h,
			Name:     "Footstep",
			Bus:      "sfx",
			Limit:    4,
			Mode:     "randomNoRepeat",
			Pitch:    [2]float32{0.9, 1.1},
			Volume:   [2]float32{0.7, 1.0},
			Variants: []resource.SoundVariant{{Source: "audio/step1.wav", Weight: 1}, {Source: "audio/step2.wav", Weight: 2}},
			Spatial:  &resource.SoundSpatial{Near: 2, Far: 20, Rolloff: "inverse", Cone: &resource.SoundCone{Inner: 0.5, Outer: 1.5, OuterGain: 0.3}},
			Caption:  &resource.SoundCaption{Key: "sfx.step", Kind: "sfx", MinInterval: 250 * time.Millisecond},
		}
		assertCloneEncodeAndIsolation(t, orig, func(c *resource.Sound) {
			c.Variants[0].Source = "audio/other.wav"
			c.Spatial.Far = 99
			c.Spatial.Cone.OuterGain = 0.9
			c.Caption.Key = "sfx.other"
		})
	})

	t.Run("music", func(t *testing.T) {
		covered[resource.KindMusic] = true
		h := resource.NewHeader(resource.KindMusic)
		h.UID = testCloneUID
		orig := &resource.Music{
			Header:      h,
			Name:        "Battle",
			BPM:         128,
			BeatsPerBar: 4,
			Clips: []resource.MusicClip{
				{Name: "explore", Stems: []string{"music/base.ogg", "music/strings.ogg"}, Loop: true},
				{Name: "combat", Source: "music/combat.ogg", Loop: true},
			},
			Transitions: []resource.MusicTransition{{From: "explore", To: "combat", At: "bar", Enter: "sameTime", FadeOut: 0.5, FadeIn: 0.5}},
			Stingers:    []resource.MusicStinger{{Clip: "hit", At: "bar"}},
			Playlist:    &resource.MusicPlaylist{Order: "shuffle", Crossfade: 1.0, Seed: 42},
		}
		orig.Clips = append(orig.Clips, resource.MusicClip{Name: "hit", Source: "music/hit.ogg"})
		assertCloneEncodeAndIsolation(t, orig, func(c *resource.Music) {
			c.Clips[0].Stems[0] = "music/changed.ogg"
			c.Transitions[0].FadeIn = 9
			c.Stingers[0].At = "beat"
			c.Playlist.Seed = 99
		})
	})

	t.Run("labelStyle", func(t *testing.T) {
		covered[resource.KindLabelStyle] = true
		h := resource.NewHeader(resource.KindLabelStyle)
		h.UID = testCloneUID
		orig := &resource.LabelStyle{
			Header:       h,
			Name:         "Title",
			Font:         "Inter",
			Size:         24,
			Weight:       "bold",
			Color:        "#ffffff",
			Outline:      2,
			OutlineColor: "#000000",
			Shadow:       &resource.TextOffset{X: 2, Y: 3},
			ShadowColor:  "#00000088",
			ShadowBlur:   1,
			Underline:    true,
		}
		assertCloneEncodeAndIsolation(t, orig, func(c *resource.LabelStyle) {
			c.Shadow.X = 99
			c.Color = "#ff0000"
		})
	})

	t.Run("soundBlend", func(t *testing.T) {
		covered[resource.KindSoundBlend] = true
		h := resource.NewHeader(resource.KindSoundBlend)
		h.UID = testCloneUID
		orig := &resource.SoundBlend{
			Header:             h,
			Name:               "v8",
			Parameter:          "rpm",
			CrossfadeParameter: "throttle",
			Curve:              "linear",
			Pitch:              true,
			Sets: []resource.SoundBlendSet{
				{Name: "off", Layers: []resource.SoundBlendLayer{{Source: "engine/off-1000.wav", Value: 1000, Range: []float32{800, 2000}, FadeOut: 500}}},
				{Name: "on", Layers: []resource.SoundBlendLayer{{Source: "engine/on-1000.wav", Value: 1000, Range: []float32{800, 2000}, FadeOut: 500}}},
			},
		}
		assertCloneEncodeAndIsolation(t, orig, func(c *resource.SoundBlend) {
			c.Sets[0].Layers[0].Range[1] = 9000
			c.Sets[1].Layers[0].Source = "engine/changed.wav"
		})
	})

	t.Run("plugin_kind", func(t *testing.T) {
		h := resource.NewHeader(kindClonePlugin)
		h.UID = testCloneUID
		orig := &clonePluginCard{
			Header: h,
			Title:  "Fireball",
			Tags:   []string{"fire", "aoe"},
			Stats:  map[string]int{"damage": 10, "cost": 3},
			Meta: map[string]any{
				"nested": map[string]any{"burn": 2},
				"list":   []any{"x", "y"},
			},
			Weight: f32(1.5),
			Nested: &clonePluginInner{
				Items: []int{1, 2, 3},
				Flags: map[string]string{"rarity": "rare"},
			},
		}
		assertCloneEncodeAndIsolation(t, orig, func(c *clonePluginCard) {
			if c.UID != testCloneUID {
				t.Errorf("plugin UID = %q, want %q", c.UID, testCloneUID)
			}
			c.Tags[0] = "ice"
			c.Stats["damage"] = 999
			c.Meta["nested"].(map[string]any)["burn"] = 99
			c.Meta["list"].([]any)[0] = "z"
			*c.Weight = 99
			c.Nested.Items[0] = 99
			c.Nested.Flags["rarity"] = "common"
		})
	})

	// Ensure every built-in kind was tested.
	for _, k := range []resource.Kind{
		resource.KindMaterial, resource.KindCurve, resource.KindGradient,
		resource.KindAnimation, resource.KindTheme, resource.KindBusLayout,
		resource.KindPhysicsMaterial, resource.KindAnimGraph, resource.KindSound,
		resource.KindMusic, resource.KindLabelStyle, resource.KindSoundBlend,
	} {
		if !covered[k] {
			t.Errorf("built-in kind %q not covered by TestCloneEveryBuiltinKindAndPluginKind", k)
		}
	}
}
