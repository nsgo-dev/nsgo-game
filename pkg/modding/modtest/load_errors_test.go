package modtest_test

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/modding/modtest"
)

func TestParseSuiteErrorsReportFileLineFieldAndFix(t *testing.T) {
	cases := []struct {
		name  string
		yaml  string
		field string
		line  int
	}{
		{
			name:  "wrong version",
			yaml:  "version: 2\nname: Bad\ncases:\n  - name: a\n",
			field: "version",
			line:  1,
		},
		{
			name:  "empty name",
			yaml:  "version: 1\nname: \"\"\ncases:\n  - name: a\n",
			field: "name",
			line:  2,
		},
		{
			name:  "empty cases",
			yaml:  "version: 1\nname: Suite\ncases: []\n",
			field: "cases",
			line:  3,
		},
		{
			name:  "unknown field",
			yaml:  "version: 1\nname: Suite\nextra: true\ncases:\n  - name: a\n",
			field: "",
			line:  3,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(tc.yaml)
			_, err := modtest.ParseSuite(data)
			if !errors.Is(err, modtest.ErrInvalidSuite) {
				t.Fatalf("ParseSuite = %v, want ErrInvalidSuite", err)
			}
			located := loaderr.WithFile(err, "mod.test.yaml")
			if tc.field != "" {
				loaderrtest.ExpectField(t, located, "mod.test.yaml", data, tc.field)
			} else {
				loaderrtest.Expect(t, located, "mod.test.yaml", tc.line)
			}
		})
	}
}
