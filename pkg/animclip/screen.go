package animclip

var screenProperties = []Property{
	{Name: "x", Kind: KindFloat, Doc: "Horizontal transform offset in virtual points."},
	{Name: "y", Kind: KindFloat, Doc: "Vertical transform offset in virtual points."},
	{Name: "scaleX", Kind: KindFloat, Doc: "Horizontal scale about the node's pivot; negative mirrors."},
	{Name: "scaleY", Kind: KindFloat, Doc: "Vertical scale about the node's pivot; negative mirrors."},
	{Name: "rotation", Kind: KindFloat, Doc: "Clockwise rotation in radians about the node's pivot."},
	{Name: "alpha", Kind: KindFloat, Min: ptr(0), Max: ptr(1), Doc: "Opacity from 0 to 1."},
	{Name: "visible", Kind: KindBool, Doc: "Whether the node is visible (1) or hidden (0)."},
}

// ScreenProperties returns the gameui screen node properties an animation clip can key:
// x, y, scaleX, scaleY, rotation, alpha, and visible. uiassets.BindScreen binds them to a built screen.
func ScreenProperties() []Property {
	out := make([]Property, len(screenProperties))
	for i, p := range screenProperties {
		out[i] = cloneProperty(p)
	}
	return out
}
