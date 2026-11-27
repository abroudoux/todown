package tools

// Tool is an external binary todown can download.
type Tool struct {
	Name    string
	Version string
	URL     string
	SHA256  string // hex, of the archive at URL
	Bin     string // path of the binary inside the archive
}

// ffmpegVersion is the version of ffmpeg and ffprobe todown downloads.
const ffmpegVersion = "9.1"

// Static builds of ffmpeg 9.1 from known distributors, at fixed addresses,
// each archive checked against its SHA-256 before use:
//   - macOS and Linux: Martin Riedl (ffmpeg.martin-riedl.de), one zip per
//     tool, the binary at its root;
//   - Windows: Gyan Doshi (gyan.dev, published on GitHub), one zip for both.
//
// To update: take the new release URLs and their published .sha256 (GitHub
// gives the digest of a release asset), download the archives once and
// check that their SHA-256 matches before changing them here.
const riedl = "https://ffmpeg.martin-riedl.de/download/"

var manifests = map[string][]Tool{
	"darwin/arm64": {
		{Name: "ffmpeg", URL: riedl + "macos/arm64/1795207104_9.1/ffmpeg.zip", SHA256: "1f66e9a690a7f1c9e60b012379f8869c11818d1797f45b21dbb2f2564ba61ae1", Bin: "ffmpeg"},
		{Name: "ffprobe", URL: riedl + "macos/arm64/1795207104_9.1/ffprobe.zip", SHA256: "6ef2df5f575042923a28537ab37adf936f28bf3e7b85de23a1447ed447ec1dbd", Bin: "ffprobe"},
	},
	"darwin/amd64": {
		{Name: "ffmpeg", URL: riedl + "macos/amd64/1795212433_9.1/ffmpeg.zip", SHA256: "35b3d82cccc2c1d644d49d15f5e57eb913a08ef68f798042c90eecec62c51f1e", Bin: "ffmpeg"},
		{Name: "ffprobe", URL: riedl + "macos/amd64/1795212433_9.1/ffprobe.zip", SHA256: "41ca7b7cba7992e33f1da3f1bf54db8ec103a4d387b1bfac3162062e8b1074ad", Bin: "ffprobe"},
	},
	"linux/amd64": {
		{Name: "ffmpeg", URL: riedl + "linux/amd64/1795205506_9.1/ffmpeg.zip", SHA256: "707d4fa675932cc310e39e1506ac9224049786119689e345fed1c453a8a0896e", Bin: "ffmpeg"},
		{Name: "ffprobe", URL: riedl + "linux/amd64/1795205506_9.1/ffprobe.zip", SHA256: "5e4c53c9c86d6371027efa83d62c2cea00e02ded0234d8cc952d06c9259e4b33", Bin: "ffprobe"},
	},
	"linux/arm64": {
		{Name: "ffmpeg", URL: riedl + "linux/arm64/1795204341_9.1/ffmpeg.zip", SHA256: "e42242dd20b01cf9fe6cff1902b6e5e72be07c2b551d95abc8f332cdb0ff7d86", Bin: "ffmpeg"},
		{Name: "ffprobe", URL: riedl + "linux/arm64/1795204341_9.1/ffprobe.zip", SHA256: "a1561aa2136bce9f51dac9b13be4480466a3031f82907d551619dcdc3b867ccc", Bin: "ffprobe"},
	},
	"windows/amd64": {
		{Name: "ffmpeg", URL: gyan, SHA256: gyanSHA256, Bin: "ffmpeg-9.1-essentials_build/bin/ffmpeg.exe"},
		{Name: "ffprobe", URL: gyan, SHA256: gyanSHA256, Bin: "ffmpeg-9.1-essentials_build/bin/ffprobe.exe"},
	},
}

const (
	gyan       = "https://github.com/GyanD/codexffmpeg/releases/download/9.1/ffmpeg-9.1-essentials_build.zip"
	gyanSHA256 = "b9bbbb3acece000cbeec994f856649354e52c773807841e78908374b24d658fd"
)

// Manifest returns the tools to install on goos/goarch, or nil when no
// build is known for the platform.
func Manifest(goos, goarch string) []Tool {
	m := manifests[goos+"/"+goarch]
	if m == nil {
		return nil
	}
	out := make([]Tool, len(m))
	for i, t := range m {
		t.Version = ffmpegVersion
		out[i] = t
	}
	return out
}
