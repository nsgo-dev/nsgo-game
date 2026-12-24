package resource

import (
	"maps"
	"reflect"
	"slices"
)

// Clone returns a deep copy of r with no shared slices, maps or nested pointers.
// The copy keeps Header.UID so tools still identify the source file.
// Passing a nil Resource or a typed nil pointer returns the zero value of T.
func Clone[T Resource](r T) T {
	var zero T
	rv := reflect.ValueOf(r)
	if !rv.IsValid() || (rv.Kind() == reflect.Pointer && rv.IsNil()) {
		return zero
	}
	var copied Resource
	switch v := any(r).(type) {
	case *Material:
		copied = cloneMaterial(v)
	case *Curve:
		copied = cloneCurve(v)
	case *Gradient:
		copied = cloneGradient(v)
	case *Animation:
		copied = cloneAnimation(v)
	case *Theme:
		copied = cloneTheme(v)
	case *BusLayout:
		copied = cloneBusLayout(v)
	case *PhysicsMaterial:
		copied = clonePhysicsMaterial(v)
	case *AnimGraph:
		copied = cloneAnimGraph(v)
	case *Sound:
		copied = cloneSound(v)
	case *Music:
		copied = cloneMusic(v)
	case *LabelStyle:
		copied = cloneLabelStyle(v)
	case *SoundBlend:
		copied = cloneSoundBlend(v)
	default:
		copied = cloneReflect(r)
	}
	return copied.(T)
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneTextureMap(m *TextureMap) *TextureMap {
	if m == nil {
		return nil
	}
	return &TextureMap{
		Texture:  m.Texture,
		Scale:    clonePtr(m.Scale),
		Strength: clonePtr(m.Strength),
		Repeat:   clonePtr(m.Repeat),
		UVSet:    m.UVSet,
		UV:       clonePtr(m.UV),
	}
}

func cloneShaderParams(p ShaderParams) ShaderParams {
	return ShaderParams{
		Scalars:          maps.Clone(p.Scalars),
		Vec2:             maps.Clone(p.Vec2),
		Vec3:             maps.Clone(p.Vec3),
		Vec4:             maps.Clone(p.Vec4),
		Colors:           maps.Clone(p.Colors),
		Bools:            maps.Clone(p.Bools),
		Textures:         maps.Clone(p.Textures),
		TexturePrecision: maps.Clone(p.TexturePrecision),
	}
}

func cloneBacklightSettings(b *BacklightSettings) *BacklightSettings {
	if b == nil {
		return nil
	}
	return &BacklightSettings{
		Color:    b.Color,
		Strength: clonePtr(b.Strength),
	}
}

func cloneMaterial(m *Material) *Material {
	if m == nil {
		return nil
	}
	out := *m
	out.Opacity = clonePtr(m.Opacity)
	out.Roughness = clonePtr(m.Roughness)
	out.EmissiveStrength = clonePtr(m.EmissiveStrength)
	out.Params = cloneShaderParams(m.Params)
	out.VertexInputs = slices.Clone(m.VertexInputs)
	if m.Procedural != nil {
		p := *m.Procedural
		p.Colors = slices.Clone(m.Procedural.Colors)
		out.Procedural = &p
	}
	out.NormalMap = cloneTextureMap(m.NormalMap)
	out.EmissiveMap = cloneTextureMap(m.EmissiveMap)
	out.ClearcoatMap = cloneTextureMap(m.ClearcoatMap)
	out.ClearcoatRoughnessMap = cloneTextureMap(m.ClearcoatRoughnessMap)
	out.ClearcoatNormalMap = cloneTextureMap(m.ClearcoatNormalMap)
	out.TextureUV, out.ORMMapUV = clonePtr(m.TextureUV), clonePtr(m.ORMMapUV)
	out.TransmissionMap = cloneTextureMap(m.TransmissionMap)
	if m.HeightMap != nil {
		h := *m.HeightMap
		h.Scale = clonePtr(m.HeightMap.Scale)
		out.HeightMap = &h
	}
	if m.TintMask != nil {
		t := *m.TintMask
		t.Colors = slices.Clone(m.TintMask.Colors)
		out.TintMask = &t
	}
	if m.Displacement != nil {
		d := *m.Displacement
		d.Scale, d.Midlevel = clonePtr(d.Scale), clonePtr(d.Midlevel)
		out.Displacement = &d
	}
	out.Alpha.Cutoff = clonePtr(m.Alpha.Cutoff)
	out.Depth.Test = clonePtr(m.Depth.Test)
	out.Repeat = clonePtr(m.Repeat)
	out.Toon.Threshold = clonePtr(m.Toon.Threshold)
	out.Toon.RimThreshold = clonePtr(m.Toon.RimThreshold)
	out.Toon.RimSmoothness = clonePtr(m.Toon.RimSmoothness)
	if f := m.Toon.FaceShadow; f != nil {
		c := *f
		c.Forward, c.Right = clonePtr(f.Forward), clonePtr(f.Right)
		out.Toon.FaceShadow = &c
	}
	out.Outline = clonePtr(m.Outline)
	out.Rim = clonePtr(m.Rim)
	out.Backlight = cloneBacklightSettings(m.Backlight)
	if m.Anisotropy != nil {
		a := *m.Anisotropy
		a.Map = cloneTextureMap(a.Map)
		out.Anisotropy = &a
	}
	if m.Specular != nil {
		s := *m.Specular
		s.Factor, s.Map, s.ColorMap = clonePtr(s.Factor), cloneTextureMap(s.Map), cloneTextureMap(s.ColorMap)
		out.Specular = &s
	}
	if m.Volume != nil {
		v := *m.Volume
		v.ThicknessMap, v.AttenuationDistance = cloneTextureMap(v.ThicknessMap), clonePtr(v.AttenuationDistance)
		out.Volume = &v
	}
	if m.Sheen != nil {
		out.Sheen = &SheenSettings{Color: m.Sheen.Color, Strength: clonePtr(m.Sheen.Strength), Roughness: clonePtr(m.Sheen.Roughness), ColorMap: cloneTextureMap(m.Sheen.ColorMap), RoughnessMap: cloneTextureMap(m.Sheen.RoughnessMap)}
	}
	out.Subsurface = clonePtr(m.Subsurface)
	out.Bevel = clonePtr(m.Bevel)
	if a := m.AmbientOcclusion; a != nil {
		c := *a
		c.Strength = clonePtr(a.Strength)
		out.AmbientOcclusion = &c
	}
	return &out
}

func cloneCurve(c *Curve) *Curve {
	if c == nil {
		return nil
	}
	out := *c
	out.Keys = slices.Clone(c.Keys)
	out.Noise = cloneNoise(c.Noise)
	return &out
}

// cloneNoise copies a noise block's parameters into a new TrackNoise, leaving its generator cache to be rebuilt.
func cloneNoise(n *TrackNoise) *TrackNoise {
	if n == nil {
		return nil
	}
	return &TrackNoise{Amplitude: n.Amplitude, Frequency: n.Frequency, Seed: n.Seed, Octaves: n.Octaves}
}

func cloneGradient(g *Gradient) *Gradient {
	if g == nil {
		return nil
	}
	out := *g
	out.Stops = slices.Clone(g.Stops)
	return &out
}

func cloneAnimation(a *Animation) *Animation {
	if a == nil {
		return nil
	}
	out := *a
	if a.Tracks != nil {
		out.Tracks = make([]Track, len(a.Tracks))
		for i, tr := range a.Tracks {
			tr.Keys = slices.Clone(tr.Keys)
			tr.Frames = slices.Clone(tr.Frames)
			tr.Colors = slices.Clone(tr.Colors)
			tr.Noise = cloneNoise(tr.Noise)
			out.Tracks[i] = tr
		}
	}
	if a.Events != nil {
		out.Events = make([]Event, len(a.Events))
		for i, ev := range a.Events {
			ev.Args = cloneAnyMap(ev.Args)
			out.Events[i] = ev
		}
	}
	if a.Sounds != nil {
		out.Sounds = make([]SoundKey, len(a.Sounds))
		for i, sk := range a.Sounds {
			sk.Volume = clonePtr(sk.Volume)
			sk.Pitch = clonePtr(sk.Pitch)
			out.Sounds[i] = sk
		}
	}
	out.Clips = slices.Clone(a.Clips)
	return &out
}

func cloneThemeFont(f *ThemeFont) *ThemeFont {
	if f == nil {
		return nil
	}
	out := *f
	out.Italic = clonePtr(f.Italic)
	return &out
}

func cloneTheme(t *Theme) *Theme {
	if t == nil {
		return nil
	}
	out := *t
	out.Padding = clonePtr(t.Padding)
	out.CornerRadius = clonePtr(t.CornerRadius)
	out.BorderWidth = clonePtr(t.BorderWidth)
	out.FocusWidth = clonePtr(t.FocusWidth)
	out.Font = cloneThemeFont(t.Font)
	out.Outline = clonePtr(t.Outline)
	out.Shadow = clonePtr(t.Shadow)
	out.ShadowBlur = clonePtr(t.ShadowBlur)
	out.Underline = clonePtr(t.Underline)
	out.Strike = clonePtr(t.Strike)
	if t.StyleBoxes != nil {
		out.StyleBoxes = make(map[string]StyleBox, len(t.StyleBoxes))
		for k, sb := range t.StyleBoxes {
			if sb.Border != nil {
				br := *sb.Border
				br.Top, br.Right, br.Bottom, br.Left = clonePtr(br.Top), clonePtr(br.Right), clonePtr(br.Bottom), clonePtr(br.Left)
				sb.Border = &br
			}
			if sb.Corners != nil {
				c := *sb.Corners
				c.TopLeft, c.TopRight, c.BottomRight, c.BottomLeft = clonePtr(c.TopLeft), clonePtr(c.TopRight), clonePtr(c.BottomRight), clonePtr(c.BottomLeft)
				sb.Corners = &c
			}
			if sb.Shadow != nil {
				sh := *sb.Shadow
				sh.Offset = clonePtr(sh.Offset)
				sb.Shadow = &sh
			}
			sb.Expand = clonePtr(sb.Expand)
			out.StyleBoxes[k] = sb
		}
	}
	if t.Types != nil {
		out.Types = make(map[string]WidgetStyle, len(t.Types))
		for k, ws := range t.Types {
			out.Types[k] = cloneWidgetStyle(ws)
		}
	}
	if t.Variations != nil {
		out.Variations = make(map[string]ThemeVariation, len(t.Variations))
		for k, v := range t.Variations {
			out.Variations[k] = ThemeVariation{Base: v.Base, WidgetStyle: cloneWidgetStyle(v.WidgetStyle)}
		}
	}
	return &out
}

func cloneWidgetStyle(ws WidgetStyle) WidgetStyle {
	state := func(s *ThemeStateStyle) *ThemeStateStyle {
		if s == nil {
			return nil
		}
		out := *s
		out.Offset = clonePtr(s.Offset)
		return &out
	}
	return WidgetStyle{
		Normal:   state(ws.Normal),
		Hover:    state(ws.Hover),
		Pressed:  state(ws.Pressed),
		Disabled: state(ws.Disabled),
		Focus:    state(ws.Focus),
		Font:     cloneThemeFont(ws.Font),
		Parts:    maps.Clone(ws.Parts),
	}
}

func cloneBusEffect(e BusEffect) BusEffect {
	var eq *EQEffect
	if e.EQ != nil {
		eq = &EQEffect{Bands: slices.Clone(e.EQ.Bands)}
	}
	var custom *CustomEffect
	if e.Custom != nil {
		custom = &CustomEffect{
			Type:   e.Custom.Type,
			Params: cloneAnyMap(e.Custom.Params),
		}
	}
	return BusEffect{
		LowPass:     clonePtr(e.LowPass),
		HighPass:    clonePtr(e.HighPass),
		Delay:       clonePtr(e.Delay),
		Reverb:      clonePtr(e.Reverb),
		Convolution: clonePtr(e.Convolution),
		Gain:        clonePtr(e.Gain),
		Bitcrush:    clonePtr(e.Bitcrush),
		BandPass:    clonePtr(e.BandPass),
		Notch:       clonePtr(e.Notch),
		PeakingEQ:   clonePtr(e.PeakingEQ),
		LowShelf:    clonePtr(e.LowShelf),
		HighShelf:   clonePtr(e.HighShelf),
		EQ:          eq,
		Compressor:  clonePtr(e.Compressor),
		Limiter:     clonePtr(e.Limiter),
		Distortion:  clonePtr(e.Distortion),
		Chorus:      clonePtr(e.Chorus),
		Phaser:      clonePtr(e.Phaser),
		PitchShift:  clonePtr(e.PitchShift),
		Panner:      clonePtr(e.Panner),
		StereoWidth: clonePtr(e.StereoWidth),
		Binaural:    clonePtr(e.Binaural),
		Custom:      custom,
	}
}

func cloneBusLayout(b *BusLayout) *BusLayout {
	if b == nil {
		return nil
	}
	out := *b
	if b.Buses != nil {
		out.Buses = make([]Bus, len(b.Buses))
		for i, bus := range b.Buses {
			if bus.Effects != nil {
				effects := make([]BusEffect, len(bus.Effects))
				for j, e := range bus.Effects {
					effects[j] = cloneBusEffect(e)
				}
				bus.Effects = effects
			}
			out.Buses[i] = bus
		}
	}
	return &out
}

func clonePhysicsMaterial(p *PhysicsMaterial) *PhysicsMaterial {
	if p == nil {
		return nil
	}
	out := *p
	out.Friction = clonePtr(p.Friction)
	out.Restitution = clonePtr(p.Restitution)
	out.LinearDamping = clonePtr(p.LinearDamping)
	out.AngularDamping = clonePtr(p.AngularDamping)
	out.StaticFriction = clonePtr(p.StaticFriction)
	return &out
}

func cloneAnimGraph(a *AnimGraph) *AnimGraph {
	if a == nil {
		return nil
	}
	out := *a
	out.Params = slices.Clone(a.Params)
	if a.Root.Layers != nil {
		out.Root.Layers = make([]AnimGraphLayer, len(a.Root.Layers))
		for i, l := range a.Root.Layers {
			if l.Machine != nil {
				m := &AnimGraphMachine{
					Entry:       l.Machine.Entry,
					Transitions: slices.Clone(l.Machine.Transitions),
				}
				if l.Machine.States != nil {
					m.States = make([]AnimGraphState, len(l.Machine.States))
					for j, st := range l.Machine.States {
						if st.Blend1D != nil {
							st.Blend1D = &AnimGraphBlend1D{
								Param:   st.Blend1D.Param,
								Samples: slices.Clone(st.Blend1D.Samples),
							}
						}
						m.States[j] = st
					}
				}
				l.Machine = m
			}
			l.OneShot = clonePtr(l.OneShot)
			l.Mask = clonePtr(l.Mask)
			out.Root.Layers[i] = l
		}
	}
	return &out
}

func cloneSound(s *Sound) *Sound {
	if s == nil {
		return nil
	}
	out := *s
	out.Variants = slices.Clone(s.Variants)
	if s.Spatial != nil {
		sp := *s.Spatial
		sp.Cone = clonePtr(s.Spatial.Cone)
		sp.Occlusion = clonePtr(s.Spatial.Occlusion)
		out.Spatial = &sp
	}
	out.Caption = clonePtr(s.Caption)
	return &out
}

func cloneMusic(m *Music) *Music {
	if m == nil {
		return nil
	}
	out := *m
	if m.Clips != nil {
		out.Clips = make([]MusicClip, len(m.Clips))
		for i, c := range m.Clips {
			c.Stems = slices.Clone(c.Stems)
			out.Clips[i] = c
		}
	}
	out.Transitions = slices.Clone(m.Transitions)
	out.Stingers = slices.Clone(m.Stingers)
	out.Playlist = clonePtr(m.Playlist)
	return &out
}

func cloneSoundBlend(b *SoundBlend) *SoundBlend {
	if b == nil {
		return nil
	}
	out := *b
	if b.Sets != nil {
		out.Sets = make([]SoundBlendSet, len(b.Sets))
		for i, s := range b.Sets {
			if s.Layers != nil {
				s.Layers = slices.Clone(s.Layers)
				for j := range s.Layers {
					s.Layers[j].Range = slices.Clone(s.Layers[j].Range)
				}
			}
			out.Sets[i] = s
		}
	}
	return &out
}

func cloneLabelStyle(s *LabelStyle) *LabelStyle {
	if s == nil {
		return nil
	}
	out := *s
	out.Shadow = clonePtr(s.Shadow)
	return &out
}

func cloneAnyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneAnyValue(v)
	}
	return out
}

func cloneAnyValue(v any) any {
	switch x := v.(type) {
	case nil, bool, string,
		int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64, uintptr,
		float32, float64:
		return x
	case map[string]any:
		return cloneAnyMap(x)
	case []any:
		if x == nil {
			return []any(nil)
		}
		out := make([]any, len(x))
		for i, elem := range x {
			out[i] = cloneAnyValue(elem)
		}
		return out
	default:
		rv := reflect.ValueOf(v)
		if !rv.IsValid() {
			return nil
		}
		visited := map[visitKey]reflect.Value{}
		return deepCloneReflectValue(rv, visited).Interface()
	}
}

type visitKey struct {
	ptr uintptr
	typ reflect.Type
}

func cloneReflect(r Resource) Resource {
	rv := reflect.ValueOf(r)
	if !rv.IsValid() {
		return nil
	}
	visited := map[visitKey]reflect.Value{}
	cloned := deepCloneReflectValue(rv, visited)
	return cloned.Interface().(Resource)
}

func deepCloneReflectValue(src reflect.Value, visited map[visitKey]reflect.Value) reflect.Value {
	if !src.IsValid() {
		return src
	}
	switch src.Kind() {
	case reflect.Pointer:
		if src.IsNil() {
			return reflect.Zero(src.Type())
		}
		key := visitKey{ptr: src.Pointer(), typ: src.Type()}
		if prev, ok := visited[key]; ok {
			return prev
		}
		dst := reflect.New(src.Type().Elem())
		visited[key] = dst
		dst.Elem().Set(deepCloneReflectValue(src.Elem(), visited))
		return dst
	case reflect.Struct:
		dst := reflect.New(src.Type()).Elem()
		dst.Set(src)
		for i := range src.NumField() {
			f := dst.Field(i)
			if !f.CanSet() {
				continue
			}
			f.Set(deepCloneReflectValue(src.Field(i), visited))
		}
		return dst
	case reflect.Slice:
		if src.IsNil() {
			return reflect.Zero(src.Type())
		}
		dst := reflect.MakeSlice(src.Type(), src.Len(), src.Len())
		for i := range src.Len() {
			dst.Index(i).Set(deepCloneReflectValue(src.Index(i), visited))
		}
		return dst
	case reflect.Array:
		dst := reflect.New(src.Type()).Elem()
		for i := range src.Len() {
			dst.Index(i).Set(deepCloneReflectValue(src.Index(i), visited))
		}
		return dst
	case reflect.Map:
		if src.IsNil() {
			return reflect.Zero(src.Type())
		}
		dst := reflect.MakeMapWithSize(src.Type(), src.Len())
		iter := src.MapRange()
		for iter.Next() {
			k := deepCloneReflectValue(iter.Key(), visited)
			v := deepCloneReflectValue(iter.Value(), visited)
			dst.SetMapIndex(k, v)
		}
		return dst
	case reflect.Interface:
		if src.IsNil() {
			return reflect.Zero(src.Type())
		}
		dst := reflect.New(src.Type()).Elem()
		dst.Set(deepCloneReflectValue(src.Elem(), visited))
		return dst
	default:
		return src
	}
}
