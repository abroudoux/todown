// Package version is todown's build version, set at build time:
//
//	go build -ldflags "-X github.com/abroudoux/todown/internal/version.Version=1.2.0"
//
// The desktop app and the todown it ships are built with the same value,
// so the app can tell a host of another version (see client.RequireVersion).
package version

import (
	"strconv"
	"strings"
)

// Version is "dev" for a build without the flag.
var Version = "dev"

// IsDev reports whether v is a development build (no version set).
func IsDev(v string) bool { return v == "" || v == "dev" }

// Compare orders two versions: -1 when a is older than b, 0 when equal, 1
// when newer. Versions are "1.2.3" (a leading "v" is allowed, missing parts
// count as 0); "1.2.3-rc" is older than "1.2.3". A dev build ("" or "dev")
// is older than any release.
func Compare(a, b string) int {
	switch da, db := IsDev(a), IsDev(b); {
	case da && db:
		return 0
	case da:
		return -1
	case db:
		return 1
	}
	na, pa := split(a)
	nb, pb := split(b)
	for i := 0; i < max(len(na), len(nb)); i++ {
		x, y := part(na, i), part(nb, i)
		if x != y {
			return cmp(x, y)
		}
	}
	switch {
	case pa == pb:
		return 0
	case pa == "": // a release is newer than its pre-releases
		return 1
	case pb == "":
		return -1
	case pa < pb:
		return -1
	}
	return 1
}

// split cuts "v1.2.3-rc.1" into [1 2 3] and "rc.1".
func split(v string) ([]int, string) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	v, pre, _ := strings.Cut(v, "-")
	var nums []int
	for _, f := range strings.Split(v, ".") {
		n, _ := strconv.Atoi(f)
		nums = append(nums, n)
	}
	return nums, pre
}

func part(n []int, i int) int {
	if i < len(n) {
		return n[i]
	}
	return 0
}

func cmp(x, y int) int {
	if x < y {
		return -1
	}
	return 1
}
