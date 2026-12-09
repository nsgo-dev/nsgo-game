package gamewidget

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestHealthAdvisoryScreenRendersAdvisoryBadgeAndDisclosure(t *testing.T) {
	dismissed := 0
	screen := NewHealthAdvisoryScreen(HealthAdvisoryConfig{
		AgeRating: CADPAAge12Plus,
		Disclosure: HealthAdvisoryDisclosure{
			ApprovalNumber: "国新出审〔2026〕0001号",
			ISBN:           "ISBN 978-7-000-00000-0",
			Publisher:      "示例出版单位",
			FilingNumber:   "京ICP备00000000号-1A",
		},
		OnDismiss: func() { dismissed++ },
	})

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return screen.View(cx) })
	app.Find("id:health-advisory-screen")
	app.Find("id:health-advisory-title")
	app.Find("id:health-advisory-body")
	app.Find("id:health-advisory-age-badge")
	app.Find("id:health-advisory-age-label")
	app.Find("id:health-advisory-disclosure")

	if !screen.Visible() {
		t.Fatal("screen should be visible before continue")
	}
	app.Press("id:health-advisory-continue")
	if screen.Visible() || dismissed != 1 {
		t.Fatalf("after dismiss: visible=%v dismissed=%d", screen.Visible(), dismissed)
	}
	if app.Exists("id:health-advisory-screen") {
		t.Fatal("overlay still mounted after Dismiss")
	}
	// Second Dismiss is a no-op.
	screen.Dismiss()
	if dismissed != 1 {
		t.Fatalf("OnDismiss called %d times, want 1", dismissed)
	}
}

func TestHealthAdvisoryScreenCustomAgeBadgeSlotAndMinDuration(t *testing.T) {
	screen := NewHealthAdvisoryScreen(HealthAdvisoryConfig{
		MinDuration: 2 * time.Second,
		AgeBadgeSlot: func(_ *core.Scope) core.Node {
			return core.Text{TestID: "custom-cadpa-badge", Content: "CADPA 16+"}
		},
	})
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return screen.View(cx) })
	app.Find("id:health-advisory-age-slot")
	app.Find("id:custom-cadpa-badge")
	if app.Exists("id:health-advisory-age-badge") {
		t.Fatal("default age badge should not render when AgeBadgeSlot is set")
	}

	// Press before MinDuration elapses does not dismiss.
	app.Press("id:health-advisory-continue")
	if !screen.Visible() {
		t.Fatal("dismissed before MinDuration elapsed")
	}
	screen.Advance(2 * time.Second)
	app.Press("id:health-advisory-continue")
	if screen.Visible() {
		t.Fatal("failed to dismiss after MinDuration elapsed")
	}
}

func TestHealthAdvisoryScreenOmitsOptionalBadgeAndDisclosure(t *testing.T) {
	screen := NewHealthAdvisoryScreen(HealthAdvisoryConfig{})
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return screen.View(cx) })
	app.Find("id:health-advisory-screen")
	if app.Exists("id:health-advisory-age-badge") {
		t.Fatal("age badge rendered with empty AgeRating")
	}
	if app.Exists("id:health-advisory-disclosure") {
		t.Fatal("disclosure rendered when all fields are empty")
	}
}
