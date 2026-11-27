// Package version is todown's build version, set at build time:
//
//	go build -ldflags "-X github.com/abroudoux/todown/internal/version.Version=1.2.0"
//
// The desktop app and the todown it ships are built with the same value,
// so the app can tell a host of another version (see client.RequireVersion).
package version

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
)

// Version is "dev" for a build without the flag.
var Version = "dev"

// Fingerprint identifies the sources this binary was built from (see
// internal/devbuild), set by scripts/build.sh; "" otherwise.
var Fingerprint string

// IsDev reports whether v is a development build (no version set).
func IsDev(v string) bool { return v == "" || v == "dev" }

var releaseRe = regexp.MustCompile(`^v?\d+\.\d+\.\d+$`)

// IsRelease reports whether v is a published release: exactly "1.2.3" (or
// "v1.2.3"), never a pre-release, a snapshot, a git describe or "+…" build.
func IsRelease(v string) bool { return releaseRe.MatchString(v) }

// Compare orders two versions: -1 when a is older than b, 0 when equal, 1
// when newer. Versions are semver "1.2.3" (a leading "v" is allowed,
// missing parts count as 0):
//   - "1.2.3-rc.2" is older than "1.2.3", and pre-release identifiers
//     compare like semver (rc.10 is newer than rc.9);
//   - build metadata ("+…") and a "-dirty" suffix are ignored;
//   - a git describe suffix ("1.2.3-4-gabc1234": 4 commits after 1.2.3) is
//     newer than its tag and older than the next version.
//
// A dev build ("" or "dev") is older than any release.
func Compare(a, b string) int {
	switch da, db := IsDev(a), IsDev(b); {
	case da && db:
		return 0
	case da:
		return -1
	case db:
		return 1
	}
	x, y := parse(a), parse(b)
	for i := 0; i < max(len(x.nums), len(y.nums)); i++ {
		if c := cmp.Compare(part(x.nums, i), part(y.nums, i)); c != 0 {
			return c
		}
	}
	if c := comparePre(x.pre, y.pre); c != 0 {
		return c
	}
	return cmp.Compare(x.commits, y.commits)
}

type parsed struct {
	nums    []int
	pre     string // pre-release, "" for a release
	commits int    // git describe: commits after the tag
}

var describe = regexp.MustCompile(`-(\d+)-g[0-9a-f]+$`)

func parse(v string) parsed {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	v, _, _ = strings.Cut(v, "+")
	v = strings.TrimSuffix(v, "-dirty")
	var p parsed
	if m := describe.FindStringSubmatchIndex(v); m != nil {
		p.commits, _ = strconv.Atoi(v[m[2]:m[3]])
		v = v[:m[0]]
	}
	v, p.pre, _ = strings.Cut(v, "-")
	for _, f := range strings.Split(v, ".") {
		n, _ := strconv.Atoi(f)
		p.nums = append(p.nums, n)
	}
	return p
}

func part(n []int, i int) int {
	if i < len(n) {
		return n[i]
	}
	return 0
}

// comparePre orders pre-releases like semver; "" (a release) is the newest.
func comparePre(a, b string) int {
	switch {
	case a == b:
		return 0
	case a == "":
		return 1
	case b == "":
		return -1
	}
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < min(len(x), len(y)); i++ {
		nx, ex := strconv.Atoi(x[i])
		ny, ey := strconv.Atoi(y[i])
		var c int
		switch {
		case ex == nil && ey == nil:
			c = cmp.Compare(nx, ny)
		case ex == nil: // numeric identifiers come first
			c = -1
		case ey == nil:
			c = 1
		default:
			c = strings.Compare(x[i], y[i])
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(x), len(y))
}
