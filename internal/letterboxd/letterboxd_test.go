package letterboxd

import "testing"

const ogMeta = `<meta property="og:title" content="Fanny and Alexander (1982)" />`

func TestParseRuntime(t *testing.T) {
	f, err := Parse(ogMeta + "\n<p class=\"text-link text-footer\">\n 157&nbsp;mins &nbsp;")
	if err != nil {
		t.Fatal(err)
	}
	if f.Runtime != 157 {
		t.Errorf("Runtime = %d, want 157", f.Runtime)
	}
	f, err = Parse(ogMeta)
	if err != nil {
		t.Fatal(err)
	}
	if f.Runtime != 0 {
		t.Errorf("Runtime = %d, want 0", f.Runtime)
	}
}

func TestParseOriginalTitle(t *testing.T) {
	f, err := Parse(ogMeta + `<h2 class="originalname"><em class="quoted-creative-work-title">Fanny och Alexander</em></h2>`)
	if err != nil {
		t.Fatal(err)
	}
	if f.OriginalTitle != "Fanny och Alexander" {
		t.Errorf("OriginalTitle = %q", f.OriginalTitle)
	}
	f, err = Parse(ogMeta)
	if err != nil {
		t.Fatal(err)
	}
	if f.OriginalTitle != "" {
		t.Errorf("OriginalTitle = %q, want empty", f.OriginalTitle)
	}
}

func TestParseRuntimeIgnoresDecoy(t *testing.T) {
	f, err := Parse(ogMeta + "\n<p>42&nbsp;mins</p>\n<p class=\"text-link text-footer\">\n 157&nbsp;mins &nbsp;")
	if err != nil {
		t.Fatal(err)
	}
	if f.Runtime != 157 {
		t.Errorf("Runtime = %d, want 157", f.Runtime)
	}
}

func TestParseOriginalTitleVariants(t *testing.T) {
	cases := map[string]string{
		"newlines":    "<h2 class=\"originalname\">\n  <em class=\"quoted-creative-work-title\">\n    Fanny och Alexander\n  </em>\n</h2>",
		"multi-class": `<h2 class="originalname prettify"><em>Fanny och Alexander</em></h2>`,
		"escaped":     `<h2 class="originalname"><em>L&#39;Atalante</em></h2>`,
	}
	want := map[string]string{"newlines": "Fanny och Alexander", "multi-class": "Fanny och Alexander", "escaped": "L'Atalante"}
	for name, markup := range cases {
		f, err := Parse(ogMeta + markup)
		if err != nil {
			t.Fatal(err)
		}
		if f.OriginalTitle != want[name] {
			t.Errorf("%s: OriginalTitle = %q, want %q", name, f.OriginalTitle, want[name])
		}
	}
}
