package main

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// runIn writes files into a new working directory, runs the command there and
// returns what it wrote to stdout and stderr.
func runIn(t *testing.T, files map[string]string, stdin string, args ...string) (string, string, error) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	var stdout, stderr bytes.Buffer
	err := run(args, strings.NewReader(stdin), &stdout, &stderr)
	return stdout.String(), stderr.String(), err
}

// TestRender checks the rendered output for each data source and flag.
func TestRender(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		stdin string
		args  []string
		want  string
	}{
		{
			name:  "signed filter argument and include binding named only",
			files: map[string]string{"part.html": "{{ only|add:+3 }}"},
			stdin: `{% include "part.html" with only=5 %}`,
			args:  []string{"-"},
			want:  "8",
		},
		{
			name: "json numbers",
			files: map[string]string{
				"t":      `{{ port }} {{ port + 1 }} {{ ratio }} {{ huge }} {{ tags|join:"," }}`,
				"d.json": `{"port": 8080, "ratio": 0.5, "huge": 1e400, "tags": ["a", "b"]}`,
			},
			args: []string{"t", "d.json"},
			want: "8080 8081 0.500000 1e400 a,b",
		},
		{
			name: "yaml",
			files: map[string]string{
				"t":     `{{ name }} {{ replicas + 1 }} {{ env|join:"," }}`,
				"d.yml": "name: web\nreplicas: 3\nenv:\n  - a\n  - b\n",
			},
			args: []string{"t", "d.yml"},
			want: "web 4 a,b",
		},
		{
			name:  "yaml with only comments",
			files: map[string]string{"t": "ok", "d.yaml": "# nothing here\n"},
			args:  []string{"t", "d.yaml"},
			want:  "ok",
		},
		{
			name: "yaml with aliases, merge keys, and binary scalar",
			files: map[string]string{
				"t":      `{{ svc.host }} {{ svc.port }} {{ bin }}|{{ ref }}`,
				"d.yaml": "base: &b\n  host: db\n  port: 5432\nsvc:\n  <<: *b\n  port: 5433\nbin: &bin !!binary \"aGk=\"\nref: *bin\n",
			},
			args: []string{"t", "d.yaml"},
			want: "db 5433 hi|hi",
		},
		{
			name: "toml",
			files: map[string]string{
				"t":      `{{ title }} {{ db.port + 1 }} {% for u in users %}{{ u.name }}{% endfor %}`,
				"d.toml": "title = \"t\"\n[db]\nport = 5432\n[[users]]\nname = \"a\"\n[[users]]\nname = \"b\"\n",
			},
			args: []string{"t", "d.toml"},
			want: "t 5433 ab",
		},
		{
			name: "toml ignores brackets inside strings and comments",
			files: map[string]string{
				"t": `{{ s|length }} {{ lit|length }} {{ ok }}`,
				"d.toml": "# [" + strings.Repeat("a", 5000) + "]\n" +
					"s = \"\"\"\n[" + strings.Repeat("b", 5000) + "]\n" + strings.Repeat("[[", 200) + "\n\"\"\"\n" +
					"lit = '''[" + strings.Repeat("c", 5000) + "]'''\n" +
					"ok = 1\n",
			},
			args: []string{"t", "d.toml"},
			want: "5404 5002 1",
		},
		{
			name: "xml maps like xmltodict",
			files: map[string]string{
				"t": `{{ cfg["@id"] }} {{ cfg.mode }} {% for s in cfg.server %}{{ s["@name"] }}={{ s["#text"] }};{% endfor %}` +
					`{{ cfg.empty|default:"none" }} {{ cfg.p["#text"] }}/{{ cfg.p.b }} {{ cfg.item }}`,
				"d.xml": `<cfg xmlns:x="urn:x" id="7"><server name="s1">x</server><server name="s2"/><server name="s3">z</server>` +
					`<mode>prod</mode><empty/><p>text<b>bold</b></p><x:item>ns</x:item></cfg>`,
			},
			args: []string{"t", "d.xml"},
			want: "7 prod s1=x;s2=;s3=z;none text/bold ns",
		},
		{
			name: "xml allows trailing comment and whitespace",
			files: map[string]string{
				"t":     `{{ a }}`,
				"d.xml": "<a>1</a> <!-- trailing comment --> \n",
			},
			args: []string{"t", "d.xml"},
			want: "1",
		},
		{
			name: "env file",
			files: map[string]string{
				"t":     `{{ A }}|{{ B }}|{{ C }}|{{ D }}|{{ E }}`,
				"d.env": "# comment\n\nexport A=1\nB = \"line\\tnext\"\nC='raw\\t'\nD=x=y\r\nE=aba\n",
			},
			args: []string{"t", "d.env"},
			want: "1|line\tnext|raw\\t|x=y|aba",
		},
		{
			name: "later files and -D override, nested maps merge",
			files: map[string]string{
				"t":      `{{ db.host }} {{ db.user }} {{ db.port }} {{ extra.key }}`,
				"a.yaml": "db:\n  host: a\n  user: u\n  port: 1\n",
				"b.json": `{"db": {"host": "b"}}`,
			},
			args: []string{"t", "a.yaml", "b.json", "-D", "db.port=9", "-D", "extra.key=x"},
			want: "b u 9 x",
		},
		{
			name: "plain values and maps replace each other",
			files: map[string]string{
				"t":      `{{ db }} {{ name.first }} {{ v.w }}`,
				"a.yaml": "db:\n  host: a\nname: x\n",
				"b.json": `{"db": "plain", "name": {"first": "y"}}`,
			},
			args: []string{"t", "a.yaml", "b.json", "-D", "v=1", "-D", "v.w=2"},
			want: "plain y 2",
		},
		{
			name:  "template from stdin",
			files: map[string]string{"d.yaml": "name: web"},
			stdin: "hi {{ name }}",
			args:  []string{"-", "d.yaml"},
			want:  "hi web",
		},
		{
			name:  "data from stdin reads json",
			files: map[string]string{"t": "{{ name }}"},
			stdin: `{"name": "json"}`,
			args:  []string{"t", "-"},
			want:  "json",
		},
		{
			name:  "empty data file",
			files: map[string]string{"t": "ok", "d.json": ""},
			args:  []string{"t", "d.json"},
			want:  "ok",
		},
		{
			name:  "-format overrides the extension",
			files: map[string]string{"t": "{{ A }}", "vars.txt": "A=1"},
			args:  []string{"-format", "env", "t", "vars.txt"},
			want:  "1",
		},
		{
			name:  "arguments after -- are files",
			files: map[string]string{"t": "{{ name }}", "-d.yaml": "name: dash"},
			args:  []string{"t", "--", "-d.yaml"},
			want:  "dash",
		},
		{
			name:  "flag value -- does not disable trailing flags",
			files: map[string]string{"t": "{{ q }}"},
			args:  []string{"-D", "k=--", "t", "-autoescape", "-D", "q=<b>"},
			want:  "&lt;b&gt;",
		},
		{
			name:  "separate flag value -- does not disable trailing flags",
			files: map[string]string{"t": "{{ q }}"},
			args:  []string{"-format", "auto", "-o", "--", "t", "-autoescape", "-D", "q=<b>"},
			want:  "",
		},
		{
			name:  "no autoescape by default",
			files: map[string]string{"t": "{{ q }}"},
			args:  []string{"t", "-D", "q=<b>"},
			want:  "<b>",
		},
		{
			name:  "-autoescape",
			files: map[string]string{"t": "{{ q }}"},
			args:  []string{"-autoescape", "t", "-D", "q=<b>"},
			want:  "&lt;b&gt;",
		},
		{
			name:  "-autoescape=false turns autoescape off again",
			files: map[string]string{"t": "{{ q }}"},
			args:  []string{"-autoescape", "-autoescape=false", "t", "-D", "q=<b>"},
			want:  "<b>",
		},
		{
			name:  "-sandbox leaves autoescape and safe alone",
			files: map[string]string{"t": "{{ q }}{{ q|safe }}"},
			args:  []string{"-sandbox", "t", "-D", "q=<b>"},
			want:  "<b><b>",
		},
		{
			name:  "explicit flags before -sandbox win",
			files: map[string]string{"t": fourLoops},
			args:  []string{"-max-steps", "0", "-sandbox", "t", "-D", letters32},
			want:  strings.Repeat(".", 32*32*32*32),
		},
		{
			name:  "-sandbox -ban-method-calls=false",
			files: map[string]string{"t": "{{ d.Year }}", "d.toml": "d = 1979-05-27T07:32:00Z"},
			args:  []string{"-sandbox", "-ban-method-calls=false", "t", "d.toml"},
			want:  "1979",
		},
		{
			name: "-root resolves the template, extends and includes inside the root",
			files: map[string]string{
				"tpl/main.tpl":    `{% extends "base.tpl" %}{% block b %}{% include "parts/p.tpl" %}{% endblock %}`,
				"tpl/base.tpl":    "[{% block b %}{% endblock %}]",
				"tpl/parts/p.tpl": "{{ name }}",
			},
			args: []string{"-root", "tpl", "main.tpl", "-D", "name=x"},
			want: "[x]",
		},
		{
			name: "-sandbox -root allows file tags inside the root",
			files: map[string]string{
				"tpl/main.tpl":    `{% extends "base.tpl" %}{% block b %}{% include "parts/p.tpl" %}{% endblock %}`,
				"tpl/base.tpl":    "[{% block b %}{% endblock %}]",
				"tpl/parts/p.tpl": "{{ name }}",
			},
			args: []string{"-sandbox", "-root", "tpl", "main.tpl", "-D", "name=x"},
			want: "[x]",
		},
		{
			name:  "-root reads absolute names inside the root",
			files: map[string]string{"tpl/main.tpl": `{% ssi "/etc/hosts" %}`, "tpl/etc/hosts": "inside"},
			args:  []string{"-root", "tpl", "main.tpl"},
			want:  "inside",
		},
		{
			name:  "-root resolves includes of a template from stdin and from data",
			files: map[string]string{"tpl/a.tpl": "a", "tpl/b.tpl": "b"},
			stdin: `{% include "a.tpl" %}{% include page %}`,
			args:  []string{"-root", "tpl", "-", "-D", "page=b.tpl"},
			want:  "ab",
		},
		{
			name:  "-trim-blocks",
			files: map[string]string{"t": "{% if true %}\nx{% endif %}"},
			args:  []string{"-trim-blocks", "t"},
			want:  "x",
		},
		{
			name:  "-lstrip-blocks",
			files: map[string]string{"t": "  {% if true %}x{% endif %}"},
			args:  []string{"-lstrip-blocks", "t"},
			want:  "x",
		},
		{
			name: "include resolves relative to the including template",
			files: map[string]string{
				"sub/main.tpl": `{% include "part.tpl" %}`,
				"sub/part.tpl": "part {{ name }}",
			},
			args: []string{"sub/main.tpl", "-D", "name=web"},
			want: "part web",
		},
		{
			name:  "-ban-filter accepts e and escape aliases together",
			files: map[string]string{"t": "{{ q }}"},
			args:  []string{"-ban-filter", "e,escape", "-ban-filter", "e", "t", "-D", "q=ok"},
			want:  "ok",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _, err := runIn(t, tt.files, tt.stdin, tt.args...)
			if err != nil {
				t.Fatalf("run() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("output = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestOutputFile checks that -o writes the output to the file instead of stdout.
func TestOutputFile(t *testing.T) {
	stdout, _, err := runIn(t, map[string]string{"t": "hi"}, "", "-o", "out.txt", "t")
	if err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want nothing", stdout)
	}
	got, err := os.ReadFile("out.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "hi" {
		t.Errorf("out.txt = %q, want %q", got, "hi")
	}
}

// TestExitStatus checks the exit status of runs that do not render, the usage
// text for -h and invalid usage, and the error message for failures.
// fourLoops renders one dot for each of the len(l)^4 iterations of four nested loops.
const fourLoops = "{% for a in l %}{% for b in l %}{% for c in l %}{% for d in l %}.{% endfor %}{% endfor %}{% endfor %}{% endfor %}"

// letters32 makes fourLoops run 1,048,576 iterations, more than the -sandbox step limit.
const letters32 = "l=abcdefghijklmnopqrstuvwxyzABCDEF"

func TestRootRefusesSymlinksOutOfTheRoot(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "tpl"), 0o750); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"secret.txt": "s3cr3t", "tpl/main.tpl": `{% include "link.txt" %}`} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(dir, "secret.txt"), filepath.Join(dir, "tpl", "link.txt")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	var stdout bytes.Buffer
	if err := run([]string{"tpl/main.tpl"}, strings.NewReader(""), &stdout, io.Discard); err != nil || stdout.String() != "s3cr3t" {
		t.Fatalf("without -root: output = %q, error = %v; want the symlink to work", stdout.String(), err)
	}
	stdout.Reset()
	// tpl/link.txt exists inside the root, so only its target outside can make it fail.
	err := run([]string{"-root", "tpl", "main.tpl"}, strings.NewReader(""), &stdout, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "unable to resolve template") {
		t.Errorf("with -root: error = %v, want it to refuse the symlink", err)
	}
	if strings.Contains(stdout.String(), "s3cr3t") {
		t.Errorf("with -root: output = %q leaks the file outside the root", stdout.String())
	}
}

func TestExitStatus(t *testing.T) {
	bigData := `{"big": "` + strings.Repeat("x", 1<<20) + `"}`
	tests := []struct {
		name     string
		files    map[string]string
		stdin    string
		args     []string
		wantCode int
		wantErr  string // part of the message on stderr for status 1
		secret   string // must not appear on stderr
	}{
		{name: "help", args: []string{"-h"}, wantCode: 0},
		{name: "no arguments", wantCode: 2},
		{name: "unknown flag", args: []string{"-nope", "t"}, wantCode: 2},
		{
			name:     "control characters in names",
			files:    map[string]string{"t": `{% include "` + "\x1b[2K" + `" %}`},
			args:     []string{"t"},
			wantCode: 1,
			wantErr:  "␛[2K",
			secret:   "\x1b",
		},
		{
			name:     "empty root",
			files:    map[string]string{"t": "x"},
			args:     []string{"-root", "", "t"},
			wantCode: 1,
			wantErr:  "-root: the directory must not be empty",
		},
		{name: "stdin twice", args: []string{"-", "-"}, wantCode: 1, wantErr: "can be read only once"},
		{name: "unknown format", args: []string{"-f", "ini", "t"}, wantCode: 1, wantErr: `unknown format "ini"`},
		{
			name:     "missing data file",
			files:    map[string]string{"t": ""},
			args:     []string{"t", "d.json"},
			wantCode: 1,
			wantErr:  "read data: open d.json",
		},
		{
			name:     "unknown extension",
			files:    map[string]string{"t": "", "d.txt": "a=1"},
			args:     []string{"t", "d.txt"},
			wantCode: 1,
			wantErr:  "d.txt: unknown data format",
		},
		{
			name:     "top level is not a mapping",
			files:    map[string]string{"t": "", "d.yaml": "- 1"},
			args:     []string{"t", "d.yaml"},
			wantCode: 1,
			wantErr:  "d.yaml: the data must be a mapping",
		},
		{
			name:     "broken json",
			files:    map[string]string{"t": "", "d.json": `{"a": `},
			args:     []string{"t", "d.json"},
			wantCode: 1,
			wantErr:  "d.json: json:",
		},
		{
			name:     "broken yaml",
			files:    map[string]string{"t": "", "d.yaml": "a: ["},
			args:     []string{"t", "d.yaml"},
			wantCode: 1,
			wantErr:  "d.yaml: yaml: line 1:",
		},
		{
			name:     "yaml excessive binary alias expansion rejected",
			files:    map[string]string{"t": "", "d.yaml": buildYAMLBinaryAliasBomb(4096, 1365)},
			args:     []string{"t", "d.yaml"},
			wantCode: 1,
			wantErr:  "d.yaml: yaml: document contains excessive aliasing",
		},
		{
			name:     "yaml excessive binary alias expansion on stdin rejected",
			files:    map[string]string{"t": ""},
			stdin:    buildYAMLBinaryAliasBomb(4096, 1365),
			args:     []string{"t", "-"},
			wantCode: 1,
			wantErr:  "stdin: yaml: document contains excessive aliasing",
		},
		{
			name:     "broken toml",
			files:    map[string]string{"t": "", "d.toml": "a ="},
			args:     []string{"t", "d.toml"},
			wantCode: 1,
			wantErr:  "d.toml: toml: line 1",
		},
		{
			name:     "toml inline tables nested too deeply",
			files:    map[string]string{"t": "", "d.toml": "r = " + strings.Repeat("{a = ", 200) + "1" + strings.Repeat("}", 200)},
			args:     []string{"t", "d.toml"},
			wantCode: 1,
			wantErr:  "d.toml: toml: line 1: too many nested tables",
		},
		{
			name:     "toml dotted key with too many parts",
			files:    map[string]string{"t": "", "d.toml": "r" + strings.Repeat(".a", 200) + " = 1"},
			args:     []string{"t", "d.toml"},
			wantCode: 1,
			wantErr:  "d.toml: toml: line 1: too many nested tables",
		},
		{
			name:     "toml arrays nested too deeply",
			files:    map[string]string{"t": "", "d.toml": "a = " + strings.Repeat("[", 200) + strings.Repeat("]", 200)},
			args:     []string{"t", "d.toml"},
			wantCode: 1,
			wantErr:  "d.toml: toml: arrays nested deeper than 128 levels",
		},
		{
			name:     "toml long table with many keys rejected",
			files:    map[string]string{"t": "", "d.toml": buildLongTOMLTableKeys(4096, 512)},
			args:     []string{"t", "d.toml"},
			wantCode: 1,
			wantErr:  "d.toml: toml:",
		},
		{
			name:     "toml long table with many empty arrays rejected",
			files:    map[string]string{"t": "", "d.toml": "[" + strings.Repeat("a", 4096) + "]\nx = [" + strings.Repeat("[],", 1365) + "]"},
			args:     []string{"t", "d.toml"},
			wantCode: 1,
			wantErr:  "d.toml: toml:",
		},
		{
			name:     "toml long table with many inline tables rejected",
			files:    map[string]string{"t": "", "d.toml": "[" + strings.Repeat("a", 4096) + "]\nx = [" + strings.Repeat("{},", 1365) + "]"},
			args:     []string{"t", "d.toml"},
			wantCode: 1,
			wantErr:  "d.toml: toml:",
		},
		{
			name:     "broken xml",
			files:    map[string]string{"t": "", "d.xml": "<a><b></a>"},
			args:     []string{"t", "d.xml"},
			wantCode: 1,
			wantErr:  "d.xml: xml:",
		},
		{
			name:     "xml without root element",
			files:    map[string]string{"t": "", "d.xml": `<?xml version="1.0"?>`},
			args:     []string{"t", "d.xml"},
			wantCode: 1,
			wantErr:  "d.xml: xml: no root element",
		},
		{
			name:     "xml nested too deeply",
			files:    map[string]string{"t": "", "d.xml": strings.Repeat("<a>", 10001) + strings.Repeat("</a>", 10001)},
			args:     []string{"t", "d.xml"},
			wantCode: 1,
			wantErr:  "d.xml: xml: elements nested deeper than 10000 levels",
		},
		{
			name:     "xml with multiple root elements",
			files:    map[string]string{"t": "", "d.xml": "<a>1</a><b>2</b>"},
			args:     []string{"t", "d.xml"},
			wantCode: 1,
			wantErr:  "d.xml: xml: unexpected data after the root element",
		},
		{
			name:     "xml with trailing malformed markup",
			files:    map[string]string{"t": "", "d.xml": "<a>1</a><<<GARBAGE"},
			args:     []string{"t", "d.xml"},
			wantCode: 1,
			wantErr:  "d.xml: xml:",
		},
		{
			name:     "xml with trailing text",
			files:    map[string]string{"t": "", "d.xml": "<a>1</a>trailing"},
			args:     []string{"t", "d.xml"},
			wantCode: 1,
			wantErr:  "d.xml: xml: unexpected data after the root element",
		},
		{
			name:     "data after the json value",
			files:    map[string]string{"t": "", "d.json": `{"a": 1} {"b": 2}`},
			args:     []string{"t", "d.json"},
			wantCode: 1,
			wantErr:  "unexpected data after",
		},
		{
			name:     "trailing closing braces after json value",
			files:    map[string]string{"t": "", "d.json": `{"a": 1}}}`},
			args:     []string{"t", "d.json"},
			wantCode: 1,
			wantErr:  "unexpected data after",
		},
		{
			name:     "trailing closing bracket after json value",
			files:    map[string]string{"t": "", "d.json": `{"a": 1}]`},
			args:     []string{"t", "d.json"},
			wantCode: 1,
			wantErr:  "unexpected data after",
		},
		{
			name:     "env line without =",
			files:    map[string]string{"t": "", "d.env": "A=1\nB\n"},
			args:     []string{"t", "d.env"},
			wantCode: 1,
			wantErr:  "line 2: want KEY=VALUE",
		},
		{
			name:     "env value with invalid escape",
			files:    map[string]string{"t": "", "d.env": `PW="s3cr3t\q"`},
			args:     []string{"t", "d.env"},
			wantCode: 1,
			wantErr:  "line 1: invalid quoted value",
			secret:   "s3cr3t",
		},
		{
			name:     "-D without =",
			files:    map[string]string{"t": ""},
			args:     []string{"-D", "a", "t"},
			wantCode: 1,
			wantErr:  "want key=value",
		},
		{
			name:     "-D without = does not echo secret",
			files:    map[string]string{"t": ""},
			args:     []string{"-D", "API_TOKEN:s3cr3tVal", "t"},
			wantCode: 1,
			wantErr:  "-D: want key=value",
			secret:   "s3cr3tVal",
		},
		{
			name:     "-D bare value without = does not echo secret",
			files:    map[string]string{"t": ""},
			args:     []string{"-D", "s3cr3tBare", "t"},
			wantCode: 1,
			wantErr:  "-D: want key=value",
			secret:   "s3cr3tBare",
		},
		{
			name:     "-D mistyped delimiter with = in secret does not echo secret",
			files:    map[string]string{"t": ""},
			args:     []string{"-D", "VAL:s3cr3tVal=", "t"},
			wantCode: 1,
			wantErr:  "-D: invalid key name",
			secret:   "s3cr3tVal",
		},
		{
			name:     "env mistyped delimiter with = in secret does not echo secret",
			files:    map[string]string{"t": "", "d.env": "VAL:s3cr3tVal=\n"},
			args:     []string{"t", "d.env"},
			wantCode: 1,
			wantErr:  "line 1: invalid key name",
			secret:   "s3cr3tVal",
		},
		{
			name:     "-D with empty key part",
			files:    map[string]string{"t": ""},
			args:     []string{"-D", "a..b=s3cr3t", "t"},
			wantCode: 1,
			wantErr:  "-D: want key=value",
			secret:   "s3cr3t",
		},
		{
			name:     "template syntax error from stdin",
			stdin:    "{{ x",
			args:     []string{"-"},
			wantCode: 1,
			wantErr:  "parse template",
		},
		{
			name:     "template syntax error from file",
			files:    map[string]string{"t": "{{ x"},
			args:     []string{"t"},
			wantCode: 1,
			wantErr:  "parse template",
		},
		{
			name:     "-ban-tag refuses repeated and comma-separated tags",
			files:    map[string]string{"t": `{% include "p" %}`, "p": ""},
			args:     []string{"-ban-tag", "include", "-ban-tag", "ssi,include", "t"},
			wantCode: 1,
			wantErr:  "Usage of tag 'include' is not allowed",
		},
		{
			name:     "-ban-tag with an unknown tag",
			files:    map[string]string{"t": ""},
			args:     []string{"-ban-tag", "nope", "t"},
			wantCode: 1,
			wantErr:  "-ban-tag: tag 'nope' not found",
		},
		{
			name:     "-ban-filter refuses the filter",
			files:    map[string]string{"t": "{{ q|safe }}"},
			args:     []string{"-ban-filter", "safe", "t"},
			wantCode: 1,
			wantErr:  "Usage of filter 'safe' is not allowed",
		},
		{
			name:     "-ban-filter e,escape bans both aliases",
			files:    map[string]string{"t": "{{ q|e }}"},
			args:     []string{"-ban-filter", "e,escape", "t"},
			wantCode: 1,
			wantErr:  "Usage of filter 'e' is not allowed",
		},
		{
			name:     "-ban-method-calls refuses methods of values",
			files:    map[string]string{"t": "{{ d.Year }}", "d.toml": "d = 1979-05-27T07:32:00Z"},
			args:     []string{"-ban-method-calls", "t", "d.toml"},
			wantCode: 1,
			wantErr:  "calling method 'Year' is not allowed",
		},
		{
			name:     "-max-steps",
			files:    map[string]string{"t": "{% for i in l %}{{ i }}{% endfor %}"},
			args:     []string{"-max-steps", "5", "t", "-D", "l=abcdefgh"},
			wantCode: 1,
			wantErr:  "render limit exceeded: more than 5 steps",
		},
		{
			name:     "-max-output-bytes",
			files:    map[string]string{"t": "hello"},
			args:     []string{"-max-output-bytes", "4", "t"},
			wantCode: 1,
			wantErr:  "render limit exceeded: more than 4 bytes of output",
		},
		{
			name:     "-max-value-bytes",
			files:    map[string]string{"t": `{% set s = "ab" + "cd" %}`},
			args:     []string{"-max-value-bytes", "3", "t"},
			wantCode: 1,
			wantErr:  "render limit exceeded: value larger than 3 bytes",
		},
		{
			name:     "negative limit",
			files:    map[string]string{"t": ""},
			args:     []string{"-max-steps", "-1", "t"},
			wantCode: 1,
			wantErr:  "limits must not be negative",
		},
		{
			name:     "-sandbox bans include",
			files:    map[string]string{"t": `{% include "p" %}`, "p": ""},
			args:     []string{"-sandbox", "t"},
			wantCode: 1,
			wantErr:  "Usage of tag 'include' is not allowed",
		},
		{
			name:     "-o -- before trailing -sandbox still enforces sandbox",
			files:    map[string]string{"t": `{% include "p" %}`, "p": ""},
			args:     []string{"-o", "--", "t", "-sandbox"},
			wantCode: 1,
			wantErr:  "Usage of tag 'include' is not allowed",
		},
		{
			name:     "-sandbox bans import",
			files:    map[string]string{"t": `{% import "p" m %}`, "p": ""},
			args:     []string{"-sandbox", "t"},
			wantCode: 1,
			wantErr:  "Usage of tag 'import' is not allowed",
		},
		{
			name:     "-sandbox bans ssi",
			files:    map[string]string{"t": `{% ssi "p" %}`, "p": ""},
			args:     []string{"-sandbox", "t"},
			wantCode: 1,
			wantErr:  "Usage of tag 'ssi' is not allowed",
		},
		{
			name:     "-sandbox -root still bans deprecated ssi",
			files:    map[string]string{"tpl/t": `{% ssi "p" %}`, "tpl/p": "secret"},
			args:     []string{"-sandbox", "-root", "tpl", "t"},
			wantCode: 1,
			wantErr:  "Usage of tag 'ssi' is not allowed",
		},
		{
			name:     "-sandbox bans extends",
			files:    map[string]string{"t": `{% extends "p" %}`, "p": ""},
			args:     []string{"-sandbox", "t"},
			wantCode: 1,
			wantErr:  "Usage of tag 'extends' is not allowed",
		},
		{
			name:     "-ban-tag adds to the -sandbox bans",
			files:    map[string]string{"t": `{% include "p" %}`, "p": ""},
			args:     []string{"-sandbox", "-ban-tag", "ssi,now", "t"},
			wantCode: 1,
			wantErr:  "Usage of tag 'include' is not allowed",
		},
		{
			name:     "-sandbox bans method calls",
			files:    map[string]string{"t": "{{ d.Year }}", "d.toml": "d = 1979-05-27T07:32:00Z"},
			args:     []string{"-sandbox", "t", "d.toml"},
			wantCode: 1,
			wantErr:  "calling method 'Year' is not allowed",
		},
		{
			name:     "-sandbox -autoescape bans safe",
			files:    map[string]string{"t": "{{ q|safe }}"},
			args:     []string{"-sandbox", "-autoescape", "t", "-D", "q=<b>"},
			wantCode: 1,
			wantErr:  "Usage of filter 'safe' is not allowed",
		},
		{
			name:     "-sandbox -autoescape bans the autoescape tag",
			files:    map[string]string{"t": "{% autoescape off %}{{ q }}{% endautoescape %}"},
			args:     []string{"-sandbox", "-autoescape", "t", "-D", "q=<b>"},
			wantCode: 1,
			wantErr:  "Usage of tag 'autoescape' is not allowed",
		},
		{
			name:     "-sandbox limits steps",
			files:    map[string]string{"t": fourLoops},
			args:     []string{"-sandbox", "t", "-D", letters32},
			wantCode: 1,
			wantErr:  "render limit exceeded: more than 1000000 steps",
		},
		{
			name:     "-sandbox limits output",
			files:    map[string]string{"t": "{% for i in l %}{{ big }}{% endfor %}", "d.json": bigData},
			args:     []string{"-sandbox", "t", "d.json", "-D", "l=abcdefghijklmnopq"},
			wantCode: 1,
			wantErr:  "render limit exceeded: more than 16777216 bytes of output",
		},
		{
			name:     "-sandbox limits values",
			files:    map[string]string{"t": `{% set s = big + "x" %}`, "d.json": bigData},
			args:     []string{"-sandbox", "t", "d.json"},
			wantCode: 1,
			wantErr:  "render limit exceeded: value larger than 1048576 bytes",
		},
		{
			name:     "-root refuses .. above the root",
			files:    map[string]string{"secret.txt": "s3cr3t", "tpl/main.tpl": `{% include "../secret.txt" %}`},
			args:     []string{"-root", "tpl", "main.tpl"},
			wantCode: 1,
			wantErr:  "unable to resolve template",
			secret:   "s3cr3t",
		},
		{
			name:     "-root with a missing directory",
			files:    map[string]string{"t": ""},
			args:     []string{"-root", "missing", "t"},
			wantCode: 1,
			wantErr:  "-root: open missing: no such file or directory",
		},
		{
			name:     "output file cannot be created",
			files:    map[string]string{"t": ""},
			args:     []string{"-o", "missing/out.txt", "t"},
			wantCode: 1,
			wantErr:  "create output",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, runStderr, err := runIn(t, tt.files, tt.stdin, tt.args...)
			var stderr bytes.Buffer
			code := exitCode(err, &stderr)
			if code != tt.wantCode {
				t.Fatalf("exit status = %d, want %d (error: %v)", code, tt.wantCode, err)
			}
			if code != 1 {
				if !strings.Contains(runStderr, "Usage: pongo2") {
					t.Errorf("stderr = %q, want the usage text", runStderr)
				}
				return
			}
			msg := stderr.String()
			if !strings.HasPrefix(msg, "pongo2: ") || !strings.Contains(msg, tt.wantErr) {
				t.Errorf("stderr = %q, want a pongo2 error containing %q", msg, tt.wantErr)
			}
			if tt.secret != "" && strings.Contains(msg, tt.secret) {
				t.Errorf("stderr = %q leaks the value %q", msg, tt.secret)
			}
		})
	}
}

func buildLongTOMLTableKeys(nameLen, keys int) string {
	var b strings.Builder
	b.WriteByte('[')
	b.WriteString(strings.Repeat("a", nameLen))
	b.WriteString("]\n")
	for i := range keys {
		b.WriteByte('k')
		b.WriteString(strconv.Itoa(i))
		b.WriteString(" = 1\n")
	}
	return b.String()
}

func buildYAMLBinaryAliasBomb(b64Len, refs int) string {
	var b strings.Builder
	b.WriteString("a: &a !!binary \"")
	b.WriteString(strings.Repeat("A", b64Len))
	b.WriteString("\"\nb: [")
	for i := range refs {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString("*a")
	}
	b.WriteString("]\n")
	return b.String()
}

// TestMergeYAMLKeys verifies that mappings with keys other than strings are
// merged with other files and -D like all others.
func TestMergeYAMLKeys(t *testing.T) {
	const tpl = "{% for k, v in svc sorted %}{{ k }}={{ v }};{% endfor %}"
	files := map[string]string{
		"t":      tpl,
		"a.yaml": "svc: {80: web, 443: tls, name: a}",
		"b.yaml": "svc: {name: b, 80: http}",
		"c.yaml": "svc: {name: c, port: x}",
	}
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "define", args: []string{"t", "a.yaml", "-D", "svc.name=x"}, want: "80=web;443=tls;name=x;"},
		{name: "define number key", args: []string{"t", "a.yaml", "-D", "svc.80=x"}, want: "80=x;443=tls;name=a;"},
		{name: "both with number keys", args: []string{"t", "a.yaml", "b.yaml"}, want: "80=http;443=tls;name=b;"},
		{name: "string keys into number keys", args: []string{"t", "a.yaml", "c.yaml"}, want: "80=web;443=tls;name=c;port=x;"},
		{name: "number keys into string keys", args: []string{"t", "c.yaml", "a.yaml"}, want: "80=web;443=tls;name=a;port=x;"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _, err := runIn(t, files, "", tt.args...)
			if err != nil {
				t.Fatalf("run() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("output = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestDecodeYAMLDirectives verifies that many %TAG directives, which take
// yaml/v3 quadratic time, are rejected, and that text that looks like one isn't.
func TestDecodeYAMLDirectives(t *testing.T) {
	var many strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&many, "%%TAG !t%d! t\n", i)
	}
	utf16 := []byte{0xFE, 0xFF}
	for _, c := range []byte(many.String()) {
		utf16 = append(utf16, 0, c)
	}
	for name, src := range map[string]string{
		"plain":            many.String() + "---\na: 1\n",
		"after comment":    "\uFEFF# x\n  \n" + many.String() + "---\na: 1\n",
		"carriage returns": strings.ReplaceAll(many.String(), "\n", "\r") + "---\ra: 1\r",
		"UTF-16":           string(utf16),
	} {
		if _, err := decodeYAML([]byte(src)); err == nil || !strings.Contains(err.Error(), "more than 100 directives") {
			t.Errorf("%s: err = %v, want too many directives", name, err)
		}
	}
	for _, src := range []string{
		"%YAML 1.1\n%TAG !t! tag:example.com,2000:\n---\na: 1\n",
		"---\na: |\n  " + strings.ReplaceAll(many.String(), "\n", "\n  ") + "\n",
	} {
		if _, err := decodeYAML([]byte(src)); err != nil {
			t.Errorf("decodeYAML(%.30q...) error = %v", src, err)
		}
	}
}

func TestDecodeYAMLLinearKeysAndDuplicates(t *testing.T) {
	t.Run("large mapping decodes in linear time", func(t *testing.T) {
		build := func(n int) []byte {
			var b strings.Builder
			for i := range n {
				b.WriteByte('k')
				b.WriteString(strconv.Itoa(i))
				b.WriteString(": 1\n")
			}
			return []byte(b.String())
		}
		measure := func(n int) time.Duration {
			src := build(n)
			fastest := time.Duration(math.MaxInt64) // the least disturbed by other processes
			for range 5 {
				start := time.Now()
				m, err := decodeYAML(src)
				fastest = min(fastest, time.Since(start))
				if err != nil {
					t.Fatalf("decodeYAML(%d): %v", n, err)
				}
				if len(m) != n {
					t.Fatalf("len(m) = %d, want %d", len(m), n)
				}
			}
			return fastest
		}
		// Warm up once, then compare 4x key growth: O(K) scales ~4x while O(K^2) scales ~16x.
		_ = measure(500)
		dSmall := measure(2000)
		dLarge := measure(8000)
		base := max(dSmall, 2*time.Millisecond)
		if dLarge > base*10 {
			t.Errorf("decodeYAML scaling looks superlinear: 2000 keys=%v, 8000 keys=%v", dSmall, dLarge)
		}
	})

	t.Run("duplicate keys are rejected", func(t *testing.T) {
		for _, src := range []string{
			"a: 1\na: 2\n",
			"nested:\n  x: 1\n  x: 2\n",
		} {
			if _, err := decodeYAML([]byte(src)); err == nil || !strings.Contains(err.Error(), "already defined") {
				t.Errorf("decodeYAML(%q) err = %v, want duplicate key error", src, err)
			}
		}
	})

	t.Run("merge keys preserve precedence", func(t *testing.T) {
		src := "a: &a\n  x: 1\n  y: 2\nb: &b\n  y: 20\n  z: 30\nout:\n  <<: [*a, *b]\n  x: 100\n"
		m, err := decodeYAML([]byte(src))
		if err != nil {
			t.Fatalf("decodeYAML: %v", err)
		}
		out, ok := m["out"].(map[string]any)
		if !ok {
			t.Fatalf("out = %T, want map[string]any", m["out"])
		}
		if out["x"] != 100 || out["y"] != 2 || out["z"] != 30 {
			t.Errorf("out = %v, want x=100 y=2 z=30", out)
		}
	})
}
