package main

import (
	"slices"
	"testing"
)

func TestCLIArgs(t *testing.T) {
	cases := map[string]struct{ in, want []string }{
		"app":      {nil, nil},
		"finder":   {[]string{"-psn_0_12345"}, nil},
		"xcode":    {[]string{"-NSDocumentRevisionsDebugMode", "YES"}, nil},
		"hôte":     {[]string{"__serve"}, []string{"__serve"}},
		"commande": {[]string{"status"}, []string{"status"}},
	}
	for name, c := range cases {
		if got := cliArgs(c.in); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, attendu %q", name, got, c.want)
		}
	}
}
