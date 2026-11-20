package version

import "testing"

func TestCompare(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0},
		{"1.0.0", "1.0.1", -1},
		{"1.10.0", "1.9.0", 1},
		{"v2.0.0", "1.9.9", 1},
		{"1.2", "1.2.0", 0},
		{"1.0.0-rc", "1.0.0", -1},
		{"1.0.0-rc.2", "1.0.0-rc.1", 1},
		{"dev", "0.0.1", -1},
		{"", "0.1.0", -1},
		{"0.1.0", "dev", 1},
		{"dev", "", 0},
		{"1.0.0-rc.10", "1.0.0-rc.9", 1},
		{"1.0.0-rc.2", "1.0.0-rc.10", -1},
		{"1.0.0-alpha", "1.0.0-beta", -1},
		{"1.0.0-rc.1", "1.0.0-rc", 1},
		{"1.2.0+build.5", "1.2.0", 0},
		{"1.2.0+abc", "1.2.0+def", 0},
		{"v1.2.0-3-gabc1234", "1.2.0", 1}, // git describe: 3 commits after v1.2.0
		{"v1.2.0-3-gabc1234", "1.2.1", -1},
		{"v1.2.0-3-gabc1234-dirty", "v1.2.0-3-gabc1234", 0},
		{"1.2.0-dirty", "1.2.0", 0},
	} {
		if got := Compare(c.a, c.b); got != c.want {
			t.Errorf("Compare(%q, %q) = %d, attendu %d", c.a, c.b, got, c.want)
		}
	}
}
