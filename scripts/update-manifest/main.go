// Command update-manifest rewrites the SHA-256 table of internal/tools/manifest.go
// from a SHA256SUMS file (output of `sha256sum`, one "<hex>  <archive>" per line).
//
// Usage: go run ./scripts/update-manifest SHA256SUMS [internal/tools/manifest.go]
package main

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
)

const (
	beginMarker = "// BEGIN CHECKSUMS"
	endMarker   = "// END CHECKSUMS"
)

var (
	hexRe     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	archiveRe = regexp.MustCompile(`^(ffmpeg|ffprobe)-[0-9.]+-(darwin|linux|windows)-(amd64|arm64)\.(tar\.xz|zip)$`)
)

// parseSums reads sha256sum output into archive name -> hex digest.
func parseSums(data string) (map[string]string, error) {
	out := map[string]string{}
	for i, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 2 {
			return nil, fmt.Errorf("ligne %d : format inattendu %q", i+1, line)
		}
		sum, name := strings.ToLower(f[0]), strings.TrimPrefix(f[1], "*")
		if !hexRe.MatchString(sum) {
			return nil, fmt.Errorf("ligne %d : empreinte invalide %q", i+1, f[0])
		}
		if !archiveRe.MatchString(name) {
			continue // fichier étranger à ffmpeg/ffprobe
		}
		if prev, dup := out[name]; dup && prev != sum {
			return nil, fmt.Errorf("ligne %d : %s apparaît avec deux empreintes", i+1, name)
		}
		out[name] = sum
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("aucune archive ffmpeg/ffprobe trouvée")
	}
	return out, nil
}

// rewrite replaces the block between the markers in src with sums.
func rewrite(src string, sums map[string]string) (string, error) {
	b := strings.Index(src, beginMarker)
	e := strings.Index(src, endMarker)
	if b < 0 || e < b {
		return "", fmt.Errorf("marqueurs %q / %q introuvables", beginMarker, endMarker)
	}
	names := make([]string, 0, len(sums))
	for n := range sums {
		names = append(names, n)
	}
	sort.Strings(names)
	var sb strings.Builder
	sb.WriteString(beginMarker + "\n")
	for _, n := range names {
		fmt.Fprintf(&sb, "\t%q: %q,\n", n, sums[n])
	}
	sb.WriteString("\t")
	return src[:b] + sb.String() + src[e:], nil
}

func main() {
	if len(os.Args) < 2 || len(os.Args) > 3 {
		fmt.Fprintln(os.Stderr, "usage : go run ./scripts/update-manifest SHA256SUMS [manifest.go]")
		os.Exit(2)
	}
	target := "internal/tools/manifest.go"
	if len(os.Args) == 3 {
		target = os.Args[2]
	}
	raw, err := os.ReadFile(os.Args[1])
	if err != nil {
		fail(err)
	}
	sums, err := parseSums(string(raw))
	if err != nil {
		fail(err)
	}
	src, err := os.ReadFile(target)
	if err != nil {
		fail(err)
	}
	out, err := rewrite(string(src), sums)
	if err != nil {
		fail(err)
	}
	if err := os.WriteFile(target, []byte(out), 0o644); err != nil {
		fail(err)
	}
	fmt.Printf("%d empreintes écrites dans %s (lance gofmt -l puis go test ./internal/tools)\n", len(sums), target)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "erreur :", err)
	os.Exit(1)
}
