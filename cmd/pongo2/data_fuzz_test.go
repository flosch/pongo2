package main

import (
	"strings"
	"testing"
)

// FuzzDecodeEnv checks that decodeEnv never panics and returns only keys that
// a KEY=VALUE line can produce.
func FuzzDecodeEnv(f *testing.F) {
	for _, seed := range []string{
		"A=1",
		"# c\n\nexport B=\"x\\ny\"\r\nC='z'\n",
		"D",
		"=1",
		`E="`,
		"F='",
		`G="\q"`,
		"export =1",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, src string) {
		m, err := decodeEnv([]byte(src))
		if err != nil {
			return
		}
		for k := range m {
			if k == "" || strings.ContainsAny(k, "=\n") || strings.TrimSpace(k) != k {
				t.Errorf("decodeEnv(%q) returned key %q", src, k)
			}
		}
	})
}

// FuzzDecodeXML checks that decodeXML never panics and returns only the root element.
func FuzzDecodeXML(f *testing.F) {
	for _, seed := range []string{
		`<a/>`,
		`<?xml version="1.0"?><a id="1">t<b>x</b><b/><b>y</b></a>`,
		`<x:a xmlns:x="urn:x"><x:b>1</x:b></x:a>`,
		`<a><![CDATA[<b>]]></a>`,
		`<a><b></a>`,
		``,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, src string) {
		m, err := decodeXML([]byte(src))
		if err == nil && len(m) != 1 {
			t.Errorf("decodeXML(%q) = %v, want one root element", src, m)
		}
	})
}
