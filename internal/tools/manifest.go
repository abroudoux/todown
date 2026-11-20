package tools

import "fmt"

// Tool is an external binary todown can download.
type Tool struct {
	Name    string
	Version string
	URL     string
	SHA256  string // hex; empty means the archive is not published yet
	Bin     string // path of the binary inside the archive
}

const (
	ffmpegVersion = "7.1"
	releaseBase   = "https://github.com/abroudoux/todown/releases/download"
)

// supported lists the platforms with a ffmpeg build (goos/goarch).
var supported = map[string]bool{
	"darwin/arm64":  true,
	"darwin/amd64":  true,
	"windows/amd64": true,
	"linux/amd64":   true,
	"linux/arm64":   true,
}

// Manifest returns the tools to install on goos/goarch, or nil when the
// platform is not supported. SHA256 stays empty until the archives are
// published: Install refuses a tool without checksum.
func Manifest(goos, goarch string) []Tool {
	if !supported[goos+"/"+goarch] {
		return nil
	}
	ext, exe := "tar.xz", ""
	if goos == "windows" {
		ext, exe = "zip", ".exe"
	}
	var out []Tool
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		out = append(out, Tool{
			Name:    name,
			Version: ffmpegVersion,
			URL: fmt.Sprintf("%s/tools-ffmpeg-%s/%s-%s-%s-%s.%s",
				releaseBase, ffmpegVersion, name, ffmpegVersion, goos, goarch, ext),
			Bin: name + exe,
		})
	}
	return out
}
