package main

import (
	"strings"
	"testing"
)

const sumA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const sumB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func TestParseSums(t *testing.T) {
	in := sumA + "  ffmpeg-7.1-linux-arm64.tar.xz\n" +
		strings.ToUpper(sumB) + " *ffprobe-7.1-windows-amd64.zip\n\n" +
		sumA + "  autre-fichier.txt\n"
	got, err := parseSums(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["ffmpeg-7.1-linux-arm64.tar.xz"] != sumA || got["ffprobe-7.1-windows-amd64.zip"] != sumB {
		t.Fatalf("%v", got)
	}
}

func TestParseSumsErrors(t *testing.T) {
	for name, in := range map[string]string{
		"vide":         "",
		"hex court":    "abc  ffmpeg-7.1-linux-arm64.tar.xz\n",
		"format":       sumA + "\n",
		"conflit":      sumA + "  ffmpeg-7.1-linux-arm64.tar.xz\n" + sumB + "  ffmpeg-7.1-linux-arm64.tar.xz\n",
		"que étranger": sumA + "  autre.txt\n",
	} {
		if _, err := parseSums(in); err == nil {
			t.Errorf("%s : erreur attendue", name)
		}
	}
}

func TestRewrite(t *testing.T) {
	src := "var checksums = map[string]string{\n\t// BEGIN CHECKSUMS\n\t\"old\": \"x\",\n\t// END CHECKSUMS\n}\n"
	out, err := rewrite(src, map[string]string{"b.zip": sumB, "a.tar.xz": sumA})
	if err != nil {
		t.Fatal(err)
	}
	want := "var checksums = map[string]string{\n\t// BEGIN CHECKSUMS\n\t\"a.tar.xz\": \"" + sumA + "\",\n\t\"b.zip\": \"" + sumB + "\",\n\t// END CHECKSUMS\n}\n"
	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
	again, _ := rewrite(out, map[string]string{"b.zip": sumB, "a.tar.xz": sumA})
	if again != out {
		t.Fatal("pas idempotent")
	}
	if _, err := rewrite("rien", nil); err == nil {
		t.Fatal("erreur attendue sans marqueurs")
	}
}
