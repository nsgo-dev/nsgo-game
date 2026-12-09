package launcher

import "testing"

func TestAllOfficialTemplatesHaveEmbeddedArtwork(t *testing.T) {
	all := append(DefaultTemplates(), DefaultAppTemplates()...)
	if len(all) != 34 {
		t.Fatalf("official template count = %d, want 34", len(all))
	}
	for _, tpl := range all {
		data, ok := loadTemplateArtwork(tpl.ID)
		if !ok || len(data) < 1024 {
			t.Errorf("template %q missing embedded artwork (ok=%v bytes=%d)", tpl.ID, ok, len(data))
		}
	}
}
