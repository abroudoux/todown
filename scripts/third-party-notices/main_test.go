package main

import (
	"strings"
	"testing"
)

func TestClassify(t *testing.T) {
	cases := map[string]string{
		"Permission is hereby granted, free of charge, to any person":                                     "MIT",
		"Redistribution and use in source and binary forms ... Neither the name of Google":                "BSD-3-Clause",
		"Redistribution and use in source and binary forms, with or without\nmodification, are permitted": "BSD-2-Clause",
		"Apache License\n  Version 2.0, January 2004":                                                     "Apache-2.0",
		// The MPL names the GNU licences as secondary licenses.
		"Mozilla Public License Version 2.0 ... GNU Lesser General Public License": "MPL-2.0",
		"Permission to use, copy, modify, and/or distribute this software":         "ISC",
		"GNU LESSER GENERAL PUBLIC LICENSE Version 2.1":                            "LGPL",
		"something else": "voir le texte",
		noLicence:        "aucune licence fournie",
	}
	for text, want := range cases {
		if got := classify(text); got != want {
			t.Errorf("classify(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestWriteDeduplicatesTexts(t *testing.T) {
	var b strings.Builder
	err := write(&b, []entry{
		{name: "a v1", text: "Apache License Version 2.0\nlong text\n"},
		{name: "b v2", text: "Apache License Version 2.0\nlong text\n"},
		{name: "c v3", licence: "MIT", text: "note\n"},
	})
	if err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"- a v1 : Apache-2.0\n", "- b v2 : Apache-2.0\n", "- c v3 : MIT\n", "Même texte que a v1.", "FFmpeg 7.1"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Count(out, "long text") != 1 {
		t.Errorf("the licence text is not deduplicated")
	}
}
