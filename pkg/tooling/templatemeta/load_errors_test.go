package templatemeta_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/templatemeta"
)

func TestParseLoadErrors(t *testing.T) {
	const valid = "version: 1\nid: x\ntitle: {en: X}\nsummary: {en: An x}\ngenre: puzzle\ndimension: 2d\norientation: any\nplayers: {min: 1, max: 1}\n"
	t.Run("unknown field", func(t *testing.T) {
		_, err := templatemeta.Parse([]byte(valid + "extra: true\n"))
		loaderrtest.Expect(t, err, "", 9)
	})
	t.Run("unsupported version", func(t *testing.T) {
		data := []byte("version: 2\nid: x\ntitle: {en: X}\nsummary: {en: An x}\ngenre: puzzle\ndimension: 2d\norientation: any\nplayers: {min: 1, max: 1}\n")
		_, err := templatemeta.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})
	t.Run("genre outside the vocabulary", func(t *testing.T) {
		data := []byte("version: 1\nid: x\ntitle: {en: X}\nsummary: {en: An x}\ngenre: sandbox\ndimension: 2d\norientation: any\nplayers: {min: 1, max: 1}\n")
		_, err := templatemeta.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "genre")
	})
}
