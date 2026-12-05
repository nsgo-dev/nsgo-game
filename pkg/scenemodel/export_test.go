package scenemodel

import "testing"

func TestExportOptionsValidate(t *testing.T) {
	if err := (ExportOptions{Generator: "nsgo"}).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (ExportOptions{Generator: "bad\nvalue"}).Validate(); err == nil {
		t.Fatal("expected control character error")
	}
}
