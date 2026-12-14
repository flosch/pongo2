package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runIn writes files into a new working directory and runs the command there.
func runIn(t *testing.T, files map[string]string, stdin string, args ...string) (string, error) {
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
	return stdout.String(), err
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
			name: "json integers stay integers",
			files: map[string]string{
				"t":      `{{ port }} {{ port + 1 }} {{ tags|join:"," }}`,
				"d.json": `{"port": 8080, "tags": ["a", "b"]}`,
			},
			args: []string{"t", "d.json"},
			want: "8080 8081 a,b",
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
			name: "toml",
			files: map[string]string{
				"t":      `{{ title }} {{ db.port + 1 }} {% for u in users %}{{ u.name }}{% endfor %}`,
				"d.toml": "title = \"t\"\n[db]\nport = 5432\n[[users]]\nname = \"a\"\n[[users]]\nname = \"b\"\n",
			},
			args: []string{"t", "d.toml"},
			want: "t 5433 ab",
		},
		{
			name: "xml maps like xmltodict",
			files: map[string]string{
				"t": `{{ cfg["@id"] }} {{ cfg.mode }} {% for s in cfg.server %}{{ s["@name"] }}={{ s["#text"] }};{% endfor %}` +
					`{{ cfg.empty|default:"none" }}`,
				"d.xml": `<cfg id="7"><server name="s1">x</server><server name="s2"/><mode>prod</mode><empty/></cfg>`,
			},
			args: []string{"t", "d.xml"},
			want: "7 prod s1=x;s2=;none",
		},
		{
			name: "env file",
			files: map[string]string{
				"t":     `{{ A }}|{{ B }}|{{ C }}|{{ D }}`,
				"d.env": "# comment\n\nexport A=1\nB = \"line\\tnext\"\nC='raw\\t'\nD=x=y\r\n",
			},
			args: []string{"t", "d.env"},
			want: "1|line\tnext|raw\\t|x=y",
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
			name:  "-trim-blocks",
			files: map[string]string{"t": "{% if true %}\nx{% endif %}"},
			args:  []string{"-trim-blocks", "t"},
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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := runIn(t, tt.files, tt.stdin, tt.args...)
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
	stdout, err := runIn(t, map[string]string{"t": "hi"}, "", "-o", "out.txt", "t")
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

// TestErrors checks that invalid arguments and data fail with a message naming the problem.
func TestErrors(t *testing.T) {
	tests := []struct {
		name    string
		files   map[string]string
		stdin   string
		args    []string
		wantErr string
	}{
		{name: "no arguments", wantErr: errUsage.Error()},
		{name: "unknown flag", args: []string{"-nope", "t"}, wantErr: errUsage.Error()},
		{name: "help", args: []string{"-h"}, wantErr: "help requested"},
		{name: "stdin twice", args: []string{"-", "-"}, wantErr: "can be read only once"},
		{name: "unknown format", args: []string{"-f", "ini", "t"}, wantErr: `unknown format "ini"`},
		{
			name:    "unknown extension",
			files:   map[string]string{"t": "", "d.txt": "a=1"},
			args:    []string{"t", "d.txt"},
			wantErr: "d.txt: unknown data format",
		},
		{
			name:    "top level is not a mapping",
			files:   map[string]string{"t": "", "d.yaml": "- 1"},
			args:    []string{"t", "d.yaml"},
			wantErr: "d.yaml: the data must be a mapping",
		},
		{
			name:    "data after the json value",
			files:   map[string]string{"t": "", "d.json": `{"a": 1} {"b": 2}`},
			args:    []string{"t", "d.json"},
			wantErr: "unexpected data after",
		},
		{
			name:    "env line without =",
			files:   map[string]string{"t": "", "d.env": "A=1\nB\n"},
			args:    []string{"t", "d.env"},
			wantErr: "line 2: want KEY=VALUE",
		},
		{name: "template syntax error from stdin", stdin: "{{ x", args: []string{"-"}, wantErr: "parse template"},
		{name: "template syntax error from file", files: map[string]string{"t": "{{ x"}, args: []string{"t"}, wantErr: "parse template"},
		{name: "-D without =", files: map[string]string{"t": ""}, args: []string{"-D", "a", "t"}, wantErr: "want key=value"},
		{name: "-D with empty key part", files: map[string]string{"t": ""}, args: []string{"-D", "a..b=1", "t"}, wantErr: "want key=value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := runIn(t, tt.files, tt.stdin, tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("run() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}
