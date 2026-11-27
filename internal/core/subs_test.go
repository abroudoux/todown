package core

import "testing"

func TestMkvNameRe(t *testing.T) {
	for name, want := range map[string][2]string{
		"(2012) Después de Lucía - 1h38.mkv":  {"2012", "Después de Lucía"},
		"(1974) La Grande Extase - 45min.mkv": {"1974", "La Grande Extase"},
		"(2001) Sans durée.mkv":               {"2001", "Sans durée"},
	} {
		m := mkvNameRe.FindStringSubmatch(name)
		if m == nil || m[1] != want[0] || m[2] != want[1] {
			t.Errorf("%s: %q", name, m)
		}
	}
	if mkvNameRe.MatchString("film.mkv") {
		t.Error("nom sans année accepté")
	}
}
