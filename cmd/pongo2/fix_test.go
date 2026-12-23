package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestSubcommandDispatch verifies literal args[0] dispatch for "fix", "help",
// render-mode escapes ("-- fix", "./fix", leading flags), and exit code 3.
func TestSubcommandDispatch(t *testing.T) {
	t.Run("render mode escapes preserve literal fix and help filenames", func(t *testing.T) {
		tests := []struct {
			name  string
			files map[string]string
			args  []string
			want  string
		}{
			{
				name:  "double dash before fix renders literal file with data",
				files: map[string]string{"fix": "hi {{ name }}", "d.yaml": "name: world\n"},
				args:  []string{"--", "fix", "d.yaml"},
				want:  "hi world",
			},
			{
				name:  "flag before double dash and fix renders literal file",
				files: map[string]string{"fix": "hi {{ name }}"},
				args:  []string{"-D", "name=world", "--", "fix"},
				want:  "hi world",
			},
			{
				name:  "relative path ./fix renders literal file",
				files: map[string]string{"fix": "rel {{ name }}"},
				args:  []string{"./fix", "-D", "name=ok"},
				want:  "rel ok",
			},
			{
				name:  "leading flag before fix renders literal file",
				files: map[string]string{"fix": "{{ q }}"},
				args:  []string{"-autoescape", "fix", "-D", "q=<b>"},
				want:  "&lt;b&gt;",
			},
			{
				name:  "double dash before help renders literal file",
				files: map[string]string{"help": "doc {{ x }}", "d.json": `{"x": 1}`},
				args:  []string{"--", "help", "d.json"},
				want:  "doc 1",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got, stderr, err := runIn(t, tt.files, "", tt.args...)
				if err != nil {
					t.Fatalf("run(%v) error = %v (stderr: %q)", tt.args, err, stderr)
				}
				if got != tt.want {
					t.Errorf("stdout = %q, want %q", got, tt.want)
				}
			})
		}
	})

	t.Run("help subcommand and -h exit codes and usage text", func(t *testing.T) {
		tests := []struct {
			name          string
			args          []string
			wantCode      int
			wantFirstLine string
			wantContains  []string
		}{
			{
				name:          "root -h keeps backward-compatible first line and lists fix",
				args:          []string{"-h"},
				wantCode:      0,
				wantFirstLine: "Usage: pongo2 [flags] <template|-> [data...]",
				wantContains:  []string{"pongo2 fix", "pongo2 -- fix"},
			},
			{
				name:          "help prints root usage",
				args:          []string{"help"},
				wantCode:      0,
				wantFirstLine: "Usage: pongo2 [flags] <template|-> [data...]",
				wantContains:  []string{"Subcommands:", "pongo2 -- fix"},
			},
			{
				name:          "help fix prints fix usage",
				args:          []string{"help", "fix"},
				wantCode:      0,
				wantFirstLine: "Usage: pongo2 fix [flags] <path|-> [path...]",
				wantContains:  []string{"-autoescape", "-mode", "-check", "-list-rules"},
			},
			{
				name:          "fix -h prints fix usage",
				args:          []string{"fix", "-h"},
				wantCode:      0,
				wantFirstLine: "Usage: pongo2 fix [flags] <path|-> [path...]",
				wantContains:  []string{"-autoescape", "-mode", "-check"},
			},
			{
				name:         "help with unknown topic exits 2",
				args:         []string{"help", "nope"},
				wantCode:     2,
				wantContains: []string{`unknown help topic "nope"`, "Usage: pongo2 [flags] <template|-> [data...]"},
			},
			{
				name:         "help fix with trailing topic exits 2",
				args:         []string{"help", "fix", "extra"},
				wantCode:     2,
				wantContains: []string{`unknown help topic "fix extra"`, "Usage: pongo2"},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				stdout, runStderr, err := runIn(t, nil, "", tt.args...)
				var exitStderr bytes.Buffer
				code := exitCode(err, &exitStderr)
				if code != tt.wantCode {
					t.Fatalf("exitCode = %d, want %d (err=%v, stderr=%q)", code, tt.wantCode, err, runStderr)
				}
				if stdout != "" {
					t.Errorf("stdout = %q, want empty", stdout)
				}
				if exitStderr.Len() != 0 {
					t.Errorf("exitCode wrote %q to stderr, want empty", exitStderr.String())
				}
				if tt.wantFirstLine != "" {
					firstLine, _, _ := strings.Cut(runStderr, "\n")
					if firstLine != tt.wantFirstLine {
						t.Errorf("first usage line = %q, want %q", firstLine, tt.wantFirstLine)
					}
				}
				for _, want := range tt.wantContains {
					if !strings.Contains(runStderr, want) {
						t.Errorf("stderr = %q, want substring %q", runStderr, want)
					}
				}
			})
		}
	})

	t.Run("errChangesNeeded exits 3 without pongo2 error prefix", func(t *testing.T) {
		var stderr bytes.Buffer
		code := exitCode(errChangesNeeded, &stderr)
		if code != 3 {
			t.Fatalf("exitCode(errChangesNeeded) = %d, want 3", code)
		}
		if stderr.Len() != 0 {
			t.Errorf("stderr = %q, want empty (no pongo2: prefix)", stderr.String())
		}
	})
}

// TestFixCLIValidation verifies invalid flag combinations, unknown options,
// missing inputs, and syntax failures return the documented exit codes.
func TestFixCLIValidation(t *testing.T) {
	tests := []struct {
		name     string
		files    map[string]string
		stdin    string
		args     []string
		wantCode int
		wantMsg  string
	}{
		{
			name:     "no paths prints usage and exits 2",
			args:     []string{"fix"},
			wantCode: 2,
			wantMsg:  "Usage: pongo2 fix",
		},
		{
			name:     "unknown flag exits 2",
			files:    map[string]string{"a.html": "{{ x }}"},
			args:     []string{"fix", "-nope", "a.html"},
			wantCode: 2,
			wantMsg:  "Usage: pongo2 fix",
		},
		{
			name:     "unknown -mode exits 2",
			files:    map[string]string{"a.html": "{{ x }}"},
			args:     []string{"fix", "-mode", "yolo", "a.html"},
			wantCode: 2,
			wantMsg:  `unknown mode "yolo"`,
		},
		{
			name:     "unknown -from exits 2",
			files:    map[string]string{"a.html": "{{ x }}"},
			args:     []string{"fix", "-from", "v9", "a.html"},
			wantCode: 2,
			wantMsg:  `unknown source version "v9"`,
		},
		{
			name:     "empty -ext exits 2",
			files:    map[string]string{"a.html": "{{ x }}"},
			args:     []string{"fix", "-ext", "", "a.html"},
			wantCode: 2,
			wantMsg:  "-ext must specify",
		},
		{
			name:     "-w combined with -check exits 2",
			files:    map[string]string{"a.html": "{{ x }}"},
			args:     []string{"fix", "-w", "-check", "a.html"},
			wantCode: 2,
			wantMsg:  "cannot combine -w with -check",
		},
		{
			name:     "-w combined with -o exits 2",
			files:    map[string]string{"a.html": "{{ x }}"},
			args:     []string{"fix", "-w", "-o", "out.html", "a.html"},
			wantCode: 2,
			wantMsg:  "cannot combine -w with -o",
		},
		{
			name:     "-w combined with stdin exits 2",
			stdin:    "{{ x }}",
			args:     []string{"fix", "-w", "-"},
			wantCode: 2,
			wantMsg:  `cannot combine -w with stdin ("-")`,
		},
		{
			name:     "-o combined with -check exits 2",
			files:    map[string]string{"a.html": "{{ x }}"},
			args:     []string{"fix", "-o", "out.html", "-check", "a.html"},
			wantCode: 2,
			wantMsg:  "cannot combine -o with -check",
		},
		{
			name:     "-d combined with -o - exits 2",
			files:    map[string]string{"a.html": "{{ x }}"},
			args:     []string{"fix", "-d", "-o", "-", "a.html"},
			wantCode: 2,
			wantMsg:  `cannot combine -d with -o "-"`,
		},
		{
			name:     "-o with multiple inputs exits 2",
			files:    map[string]string{"a.html": "{{ a }}", "b.html": "{{ b }}"},
			args:     []string{"fix", "-o", "out.html", "a.html", "b.html"},
			wantCode: 2,
			wantMsg:  "-o requires a single input file",
		},
		{
			name:     "-o with directory exits 2",
			files:    map[string]string{"dir/a.html": "{{ a }}"},
			args:     []string{"fix", "-o", "out.html", "dir"},
			wantCode: 2,
			wantMsg:  "-o cannot be used with a directory",
		},
		{
			name:     "stdin passed twice exits 2",
			stdin:    "{{ x }}",
			args:     []string{"fix", "-", "-"},
			wantCode: 2,
			wantMsg:  "only once",
		},
		{
			name:     "stdin mixed with file exits 2",
			files:    map[string]string{"a.html": "{{ x }}"},
			stdin:    "{{ x }}",
			args:     []string{"fix", "-", "a.html"},
			wantCode: 2,
			wantMsg:  `cannot mix stdin ("-")`,
		},
		{
			name:     "unknown -rules exits 1",
			files:    map[string]string{"a.html": "{{ x }}"},
			args:     []string{"fix", "-rules", "no-such-rule", "a.html"},
			wantCode: 1,
			wantMsg:  `unknown rule or category "no-such-rule"`,
		},
		{
			name:     "unknown -exclude exits 1",
			files:    map[string]string{"a.html": "{{ x }}"},
			args:     []string{"fix", "-exclude", "no-such-cat", "a.html"},
			wantCode: 1,
			wantMsg:  `unknown rule or category "no-such-cat"`,
		},
		{
			name:     "-list-rules with unknown -rules exits 1",
			args:     []string{"fix", "-list-rules", "-rules", "no-such-rule"},
			wantCode: 1,
			wantMsg:  `unknown rule or category "no-such-rule"`,
		},
		{
			name:     "missing input file exits 1",
			args:     []string{"fix", "missing.html"},
			wantCode: 1,
			wantMsg:  "missing.html",
		},
		{
			name:     "parse error in file exits 1",
			files:    map[string]string{"bad.html": "{{ unclosed"},
			args:     []string{"fix", "bad.html"},
			wantCode: 1,
			wantMsg:  "parse bad.html",
		},
		{
			name:     "parse error on stdin exits 1",
			stdin:    "{{ unclosed",
			args:     []string{"fix", "-"},
			wantCode: 1,
			wantMsg:  "parse stdin",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, runStderr, err := runIn(t, tt.files, tt.stdin, tt.args...)
			var exitStderr bytes.Buffer
			code := exitCode(err, &exitStderr)
			if code != tt.wantCode {
				t.Fatalf("exitCode = %d, want %d (err=%v, runStderr=%q)", code, tt.wantCode, err, runStderr)
			}
			combined := runStderr + exitStderr.String()
			if !strings.Contains(combined, tt.wantMsg) {
				t.Errorf("stderr = %q, want substring %q", combined, tt.wantMsg)
			}
			if tt.wantCode == 1 && !strings.HasPrefix(exitStderr.String(), "pongo2: ") {
				t.Errorf("exit stderr = %q, want pongo2: prefix", exitStderr.String())
			}
			if tt.wantCode == 2 && exitStderr.Len() != 0 {
				t.Errorf("exit stderr = %q, want usage printed directly without pongo2: prefix", exitStderr.String())
			}
		})
	}
}

// TestFixListRules verifies -list-rules prints the rule table header to stdout
// without requiring path arguments and exits 0.
func TestFixListRules(t *testing.T) {
	stdout, stderr, err := runIn(t, nil, "", "fix", "-list-rules")
	if err != nil {
		t.Fatalf("run(fix -list-rules) error = %v (stderr: %q)", err, stderr)
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want empty", stderr)
	}
	firstLine, _, _ := strings.Cut(stdout, "\n")
	for _, col := range []string{"ID", "SEVERITY", "CATEGORY", "SUMMARY"} {
		if !strings.Contains(firstLine, col) {
			t.Errorf("header line %q missing column %q", firstLine, col)
		}
	}
}

// TestFixStdinAndOutput verifies byte-exact stdin passthrough, -o file/stdout
// output, -n dry-run protection, -check on clean input, and trailing flags.
func TestFixStdinAndOutput(t *testing.T) {
	const sample = "\xEF\xBB\xBF{# keep comment #}\r\n{% verbatim %}{{ raw }}{% endverbatim %}\r\nHello {{ name }}"

	t.Run("stdin default writes byte-exact template to stdout", func(t *testing.T) {
		stdout, stderr, err := runIn(t, nil, sample, "fix", "-")
		if err != nil {
			t.Fatalf("run(fix -) error = %v", err)
		}
		if stdout != sample {
			t.Errorf("stdout = %q, want %q", stdout, sample)
		}
		if stderr != "" {
			t.Errorf("stderr = %q, want empty", stderr)
		}
	})

	t.Run("stdin -d suppresses unchanged template body", func(t *testing.T) {
		stdout, stderr, err := runIn(t, nil, sample, "fix", "-d", "-")
		if err != nil {
			t.Fatalf("run(fix -d -) error = %v", err)
		}
		if stdout != "" || stderr != "" {
			t.Errorf("stdout=%q stderr=%q, want both empty", stdout, stderr)
		}
	})

	t.Run("stdin -check succeeds quietly on clean template", func(t *testing.T) {
		stdout, stderr, err := runIn(t, nil, sample, "fix", "-check", "-")
		if err != nil {
			t.Fatalf("run(fix -check -) error = %v", err)
		}
		if stdout != "" || stderr != "" {
			t.Errorf("stdout=%q stderr=%q, want both empty", stdout, stderr)
		}
	})

	t.Run("stdin -o writes output file", func(t *testing.T) {
		stdout, _, err := runIn(t, nil, sample, "fix", "-o", "out.html", "-")
		if err != nil {
			t.Fatalf("run(fix -o out.html -) error = %v", err)
		}
		if stdout != "" {
			t.Errorf("stdout = %q, want empty", stdout)
		}
		got, err := os.ReadFile("out.html")
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != sample {
			t.Errorf("out.html = %q, want %q", string(got), sample)
		}
	})

	t.Run("file -o - writes to stdout and -n prevents writing -o file", func(t *testing.T) {
		stdout, _, err := runIn(t, map[string]string{"in.html": sample}, "", "fix", "-o", "-", "in.html")
		if err != nil {
			t.Fatalf("run(fix -o - in.html) error = %v", err)
		}
		if stdout != sample {
			t.Errorf("stdout = %q, want %q", stdout, sample)
		}

		stdout, _, err = runIn(t, map[string]string{"in.html": sample}, "", "fix", "-n", "-o", "out.html", "in.html")
		if err != nil {
			t.Fatalf("run(fix -n -o out.html in.html) error = %v", err)
		}
		if stdout != "" {
			t.Errorf("stdout = %q, want empty", stdout)
		}
		if _, statErr := os.Stat("out.html"); !os.IsNotExist(statErr) {
			t.Errorf("out.html exists under -n dry-run (stat err = %v)", statErr)
		}
	})

	t.Run("all valid fix flags and trailing flags parse cleanly", func(t *testing.T) {
		_, _, err := runIn(t, map[string]string{"in.html": "{{ ok }}"}, "",
			"fix", "in.html", "-from", "v6.1", "-mode", "compat", "-autoescape=false",
			"-trim-blocks", "-lstrip-blocks", "-warnings=false", "-verify=false", "-d=false")
		if err != nil {
			t.Fatalf("run(fix with all flags) error = %v", err)
		}
	})
}

// TestFixDirectoryWalkAndFilters verifies recursive directory traversal:
// extension matching (case-insensitive, repeatable, wildcard), explicit file
// override, VCS/vendor directory skipping (unless explicitly passed), symlink
// skipping, and deterministic lexicographical processing order.
func TestFixDirectoryWalkAndFilters(t *testing.T) {
	t.Run("default extensions skip unrelated files and match case-insensitively", func(t *testing.T) {
		// Non-template extensions contain invalid syntax to prove they are skipped.
		files := map[string]string{
			"tpl/ok.html":    "{{ a }}",
			"tpl/ok.HTM":     "{{ b }}",
			"tpl/ok.tpl":     "{{ c }}",
			"tpl/ok.tmpl":    "{{ d }}",
			"tpl/ok.pongo2":  "{{ e }}",
			"tpl/ok.django":  "{{ f }}",
			"tpl/ok.j2":      "{{ g }}",
			"tpl/ok.jinja":   "{{ h }}",
			"tpl/ok.jinja2":  "{{ i }}",
			"tpl/notes.txt":  "{{ broken",
			"tpl/README.md":  "{{ broken",
			"tpl/Makefile":   "{{ broken",
			"tpl/sub/ok.TPL": "{{ j }}",
		}
		if _, stderr, err := runIn(t, files, "", "fix", "tpl"); err != nil {
			t.Fatalf("run(fix tpl) error = %v (stderr: %q)", err, stderr)
		}

		// Upper-case matching template extension must be visited and parsed.
		files["tpl/bad.HTML"] = "{{ broken"
		if _, _, err := runIn(t, files, "", "fix", "tpl"); err == nil || !strings.Contains(err.Error(), "bad.HTML") {
			t.Errorf("run(fix tpl) with bad.HTML err = %v, want parse error on bad.HTML", err)
		}
	})

	t.Run("custom -ext replaces defaults and wildcard matches extensionless files", func(t *testing.T) {
		files := map[string]string{
			"tpl/skip.html": "{{ broken",
			"tpl/ok.custom": "{{ a }}",
			"tpl/bad.x":     "{{ broken",
			"tpl/Makefile":  "{{ broken",
		}
		// -ext without leading dot replaces defaults and skips skip.html and bad.x.
		if _, stderr, err := runIn(t, files, "", "fix", "-ext", "custom", "tpl"); err != nil {
			t.Fatalf("run(fix -ext custom tpl) error = %v (stderr: %q)", err, stderr)
		}
		// Repeatable -ext picks up .x and surfaces its parse error.
		if _, _, err := runIn(t, files, "", "fix", "-ext", ".custom", "-ext", "x", "tpl"); err == nil || !strings.Contains(err.Error(), "bad.x") {
			t.Errorf("run(fix -ext .custom -ext x tpl) err = %v, want parse error on bad.x", err)
		}
		// Wildcard -ext * visits extensionless Makefile.
		filesNoExt := map[string]string{"tpl/Makefile": "{{ broken"}
		if _, _, err := runIn(t, filesNoExt, "", "fix", "-ext", "*", "tpl"); err == nil || !strings.Contains(err.Error(), "Makefile") {
			t.Errorf("run(fix -ext * tpl) err = %v, want parse error on Makefile", err)
		}
		// Explicit file argument is always processed regardless of extension.
		if _, _, err := runIn(t, map[string]string{"notes.txt": "{{ broken"}, "", "fix", "notes.txt"); err == nil || !strings.Contains(err.Error(), "notes.txt") {
			t.Errorf("run(fix notes.txt) err = %v, want parse error on explicit non-default extension", err)
		}
	})

	t.Run("VCS and dependency dirs are skipped unless explicitly passed", func(t *testing.T) {
		files := map[string]string{
			"proj/ok.html":                  "{{ ok }}",
			"proj/.git/bad.html":            "{{ broken",
			"proj/.hg/bad.html":             "{{ broken",
			"proj/.svn/bad.html":            "{{ broken",
			"proj/node_modules/a/bad.html":  "{{ broken",
			"proj/vendor/pkg/bad.html":      "{{ broken",
			"proj/vendor/.git/ignored.html": "{{ broken",
		}
		if _, stderr, err := runIn(t, files, "", "fix", "proj"); err != nil {
			t.Fatalf("run(fix proj) error = %v (stderr: %q)", err, stderr)
		}
		// Explicitly naming proj/vendor walks vendor while still skipping proj/vendor/.git.
		if _, _, err := runIn(t, files, "", "fix", "proj/vendor"); err == nil || !strings.Contains(err.Error(), "pkg/bad.html") {
			t.Errorf("run(fix proj/vendor) err = %v, want parse error inside explicitly passed vendor", err)
		}
		// When proj/vendor only has .git broken, explicitly walking proj/vendor still skips .git.
		delete(files, "proj/vendor/pkg/bad.html")
		files["proj/vendor/pkg/ok.html"] = "{{ ok }}"
		if _, stderr, err := runIn(t, files, "", "fix", "proj/vendor"); err != nil {
			t.Fatalf("run(fix proj/vendor) with only .git broken error = %v (stderr: %q)", err, stderr)
		}
	})

	t.Run("directory walk skips file and directory symlinks", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "tpl"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "extdir"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "tpl", "ok.html"), []byte("{{ ok }}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "broken.html"), []byte("{{ broken"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "extdir", "bad.html"), []byte("{{ broken"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(dir, "broken.html"), filepath.Join(dir, "tpl", "file_link.html")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(dir, "extdir"), filepath.Join(dir, "tpl", "dir_link")); err != nil {
			t.Fatal(err)
		}
		t.Chdir(dir)

		var stdout, stderr bytes.Buffer
		if err := run([]string{"fix", "tpl"}, strings.NewReader(""), &stdout, &stderr); err != nil {
			t.Fatalf("run(fix tpl) error = %v (stderr: %q)", err, stderr.String())
		}
	})

	t.Run("targets are processed in deterministic lexicographical order", func(t *testing.T) {
		files := map[string]string{
			"z.html": "{{ broken",
			"a.html": "{{ broken",
		}
		if _, _, err := runIn(t, files, "", "fix", "z.html", "a.html"); err == nil || !strings.Contains(err.Error(), "a.html") {
			t.Errorf("run(fix z.html a.html) err = %v, want a.html processed before z.html", err)
		}
	})
}

// TestFixBinaryAndUTF8Guard verifies binary (NUL byte) and non-UTF-8 inputs
// are skipped with a notice during directory walks and rejected when explicit
// or passed on stdin.
func TestFixBinaryAndUTF8Guard(t *testing.T) {
	files := map[string]string{
		"tpl/ok.html":      "{{ ok }}",
		"tpl/bin.html":     "hello\x00world",
		"tpl/badutf8.html": "hello \xff\xfe world",
	}
	_, stderr, err := runIn(t, files, "", "fix", "tpl")
	if err != nil {
		t.Fatalf("run(fix tpl) error = %v (stderr: %q)", err, stderr)
	}
	if !strings.Contains(stderr, "skipping") || !strings.Contains(stderr, "bin.html") || !strings.Contains(stderr, "badutf8.html") {
		t.Errorf("stderr = %q, want skipping notices for bin.html and badutf8.html", stderr)
	}

	if _, _, err := runIn(t, files, "", "fix", "tpl/bin.html"); err == nil || !strings.Contains(err.Error(), "binary") {
		t.Errorf("explicit binary file err = %v, want binary error", err)
	}
	if _, _, err := runIn(t, files, "", "fix", "tpl/badutf8.html"); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Errorf("explicit invalid UTF-8 file err = %v, want UTF-8 error", err)
	}
	if _, _, err := runIn(t, nil, "abc\x00def", "fix", "-"); err == nil || !strings.Contains(err.Error(), "binary") {
		t.Errorf("binary stdin err = %v, want binary error", err)
	}
	if _, _, err := runIn(t, nil, "abc\xffdef", "fix", "-"); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Errorf("invalid UTF-8 stdin err = %v, want UTF-8 error", err)
	}
}

// TestFixReadOnlyGuard verifies that -w leaves read-only files alone and
// continues with the other files.
func TestFixReadOnlyGuard(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write read-only files")
	}
	t.Chdir(t.TempDir())
	const src, want = "{{ a and b or c }}", "{{ (a and b) or c }}"
	for _, name := range []string{"a.html", "b.html"} {
		if err := os.WriteFile(name, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile("same.html", []byte("{{ ok }}"), 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod("a.html", 0o400); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	err := run([]string{"fix", "-w", "-mode=v8", "a.html", "b.html", "same.html"}, strings.NewReader(""), &stdout, &stderr)
	if !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), "read-only file: open a.html") || strings.Contains(err.Error(), "same.html") {
		t.Errorf("run(fix -w) err = %v, want a refusal for a.html only", err)
	}
	for name, wantSrc := range map[string]string{"a.html": src, "b.html": want} {
		if got, err := os.ReadFile(filepath.Clean(name)); err != nil || string(got) != wantSrc {
			t.Errorf("%s = %q (%v), want %q", name, got, err, wantSrc)
		}
	}
}

// TestFixReportsHardLinks verifies that -w mentions hard links that keep the old
// content.
func TestFixReportsHardLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the number of links is unknown")
	}
	t.Chdir(t.TempDir())
	const src, want = "{{ a and b or c }}", "{{ (a and b) or c }}"
	for _, name := range []string{"a.html", "single.html"} {
		if err := os.WriteFile(name, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link("a.html", "link.txt"); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if err := run([]string{"fix", "-w", "-mode=v8", "a.html", "single.html"}, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	const note = "other hard links to this file keep the old content"
	if out := stderr.String(); !strings.Contains(out, "a.html: "+note) || strings.Count(out, note) != 1 {
		t.Errorf("stderr = %q, want one note for a.html", out)
	}
	for name, wantSrc := range map[string]string{"a.html": want, "link.txt": src} {
		if got, err := os.ReadFile(filepath.Clean(name)); err != nil || string(got) != wantSrc {
			t.Errorf("%s = %q (%v), want %q", name, got, err, wantSrc)
		}
	}
}

// TestFixSymlinkGuard verifies -w refuses to overwrite explicit symlinks while
// read-only modes still inspect symlinked files and explicit symlinked dirs are
// refused rather than silently skipped.
func TestFixSymlinkGuard(t *testing.T) {
	dir := t.TempDir()
	targetPath := filepath.Join(dir, "target.html")
	linkPath := filepath.Join(dir, "link.html")
	if err := os.WriteFile(targetPath, []byte("{{ ok }}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(targetPath, linkPath); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "realdir"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "realdir"), filepath.Join(dir, "dirlink")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	var stdout, stderr bytes.Buffer
	err := run([]string{"fix", "-w", "link.html"}, strings.NewReader(""), &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "refusing to overwrite symlink link.html") {
		t.Fatalf("run(fix -w link.html) err = %v, want symlink refusal", err)
	}
	fi, err := os.Lstat("link.html")
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("link.html is no longer a symlink after refused -w (err=%v, mode=%v)", err, fi.Mode())
	}

	for _, args := range [][]string{
		{"fix", "link.html"},
		{"fix", "-check", "link.html"},
		{"fix", "-w", "-n", "link.html"},
	} {
		stdout.Reset()
		stderr.Reset()
		if err := run(args, strings.NewReader(""), &stdout, &stderr); err != nil {
			t.Errorf("run(%v) on symlink error = %v", args, err)
		}
	}

	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"fix", "dirlink"}, strings.NewReader(""), &stdout, &stderr); err == nil || !strings.Contains(err.Error(), "symlinked directory") {
		t.Errorf("run(fix dirlink) err = %v, want symlinked directory refusal", err)
	}
}

// TestFixFileSizeGuard verifies files over the 32 MiB cap fail when explicitly
// named and are skipped with a notice during directory walks.
func TestFixFileSizeGuard(t *testing.T) {
	dir := t.TempDir()
	tplDir := filepath.Join(dir, "tpl")
	if err := os.MkdirAll(tplDir, 0o750); err != nil {
		t.Fatal(err)
	}
	hugePath := filepath.Join(tplDir, "huge.html")
	if err := os.WriteFile(hugePath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(hugePath, maxTemplateFileBytes+1); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tplDir, "ok.html"), []byte("{{ ok }}"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	var stdout, stderr bytes.Buffer
	if err := run([]string{"fix", "tpl/huge.html"}, strings.NewReader(""), &stdout, &stderr); err == nil || !strings.Contains(err.Error(), "exceeds maximum template size") {
		t.Errorf("explicit oversized file err = %v, want size limit error", err)
	}

	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"fix", "tpl"}, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("walk with oversized file error = %v (stderr: %q)", err, stderr.String())
	}
	if !strings.Contains(stderr.String(), "skipping") || !strings.Contains(stderr.String(), "huge.html") {
		t.Errorf("stderr = %q, want skipping notice for huge.html", stderr.String())
	}
}

// TestFixUnchangedPreservesMtimeAndPerm verifies -w does not rewrite files
// whose contents do not change, preserving mtime and permissions.
func TestFixUnchangedPreservesMtimeAndPerm(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "clean.html")
	if err := os.WriteFile(path, []byte("{{ ok }}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o640); err != nil { //nolint:gosec // Test verifies non-0600 permissions are preserved.
		t.Fatal(err)
	}
	past := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	var stdout, stderr bytes.Buffer
	if err := run([]string{"fix", "-w", "clean.html"}, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("run(fix -w clean.html) error = %v", err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !fi.ModTime().Equal(past) {
		t.Errorf("mtime = %v, want unchanged %v", fi.ModTime(), past)
	}
	if fi.Mode().Perm() != 0o640 {
		t.Errorf("perm = %#o, want 0o640", fi.Mode().Perm())
	}
}

// runInDir writes files into a new working directory, switches to it, runs the
// CLI command, and returns the directory path, stdout, stderr, and error so
// callers can inspect on-disk modifications and permissions.
func runInDir(t *testing.T, files map[string]string, stdin string, args ...string) (string, string, string, error) {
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
	return dir, stdout.String(), stderr.String(), err
}

func readFileText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // Test reads files from its own t.TempDir.
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// TestFixInteractiveCLI verifies end-to-end scripted interactive flows through
// run() with -mode=ask (both -w and dry-run): single choices, apply-to-all
// (1a/2a/sa and two-step a->1) persisting across multiple files, help (?),
// invalid-input recovery, mid-file quit rollback, and mid-file EOF rollback.
func TestFixInteractiveCLI(t *testing.T) {
	t.Run("single choices 1 and 2 with help and invalid-input recovery under -w", func(t *testing.T) {
		files := map[string]string{
			"a.html": "{{ a|safe|upper }}\n{{ b|safe|upper }}\n",
		}
		// Prompt 1: "?" prints LongHelp, "bogus" prints invalid-choice error, "1" picks compat.
		// Prompt 2: "2" picks v8 (remove |safe).
		stdin := "?\nbogus\n1\n2\n"
		dir, stdout, stderr, err := runInDir(t, files, stdin, "fix", "-mode=ask", "-w", "a.html")
		if err != nil {
			t.Fatalf("run error = %v (stderr:\n%s)", err, stderr)
		}
		if stdout != "" {
			t.Errorf("stdout = %q, want empty under -w without -d", stdout)
		}
		wantFile := "{{ a|upper|safe }}\n{{ b|upper }}\n"
		if got := readFileText(t, filepath.Join(dir, "a.html")); got != wantFile {
			t.Errorf("a.html = %q, want %q", got, wantFile)
		}
		for _, want := range []string{
			"In pongo2 v6, |safe disabled HTML autoescaping",
			`Invalid choice "bogus"`,
			"fixed 1 of 1 file(s)",
		} {
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr missing %q\nstderr:\n%s", want, stderr)
			}
		}
	})

	t.Run("dry-run -mode=ask prints unified diff without modifying files", func(t *testing.T) {
		const orig = "{{ a|safe|upper }}\n"
		dir, stdout, stderr, err := runInDir(t, map[string]string{"a.html": orig}, "1\n", "fix", "-mode=ask", "a.html")
		if err != nil {
			t.Fatalf("run error = %v (stderr:\n%s)", err, stderr)
		}
		if got := readFileText(t, filepath.Join(dir, "a.html")); got != orig {
			t.Errorf("a.html modified in dry-run: got %q, want %q", got, orig)
		}
		for _, want := range []string{"--- a/a.html", "+++ b/a.html", "-{{ a|safe|upper }}", "+{{ a|upper|safe }}"} {
			if !strings.Contains(stdout, want) {
				t.Errorf("stdout diff missing %q\nstdout:\n%s", want, stdout)
			}
		}
		if !strings.Contains(stderr, "dry-run: 1 file(s) would change") {
			t.Errorf("stderr missing dry-run summary:\n%s", stderr)
		}
	})

	t.Run("apply-to-all shortcuts 1a, 2a, sa, and two-step a->1 persist across files", func(t *testing.T) {
		tests := []struct {
			name      string
			stdin     string
			wantA     string
			wantB     string
			wantCount int // expected number of interactive prompt headers printed
		}{
			{
				name:      "1a moves safe to end across both files",
				stdin:     "1a\n",
				wantA:     "{{ a|upper|safe }}\n{{ b|upper|safe }}\n",
				wantB:     "{{ c|upper|safe }}\n",
				wantCount: 1,
			},
			{
				name:      "2a removes safe across both files",
				stdin:     "2a\n",
				wantA:     "{{ a|upper }}\n{{ b|upper }}\n",
				wantB:     "{{ c|upper }}\n",
				wantCount: 1,
			},
			{
				name:      "sa skips all occurrences across both files",
				stdin:     "sa\n",
				wantA:     "{{ a|safe|upper }}\n{{ b|safe|upper }}\n",
				wantB:     "{{ c|safe|upper }}\n",
				wantCount: 1,
			},
			{
				name:      "two-step a then 1 remembers compat across both files",
				stdin:     "a\n1\n",
				wantA:     "{{ a|upper|safe }}\n{{ b|upper|safe }}\n",
				wantB:     "{{ c|upper|safe }}\n",
				wantCount: 1,
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				files := map[string]string{
					"a.html": "{{ a|safe|upper }}\n{{ b|safe|upper }}\n",
					"b.html": "{{ c|safe|upper }}\n",
				}
				dir, _, stderr, err := runInDir(t, files, tt.stdin, "fix", "-mode=ask", "-w", "a.html", "b.html")
				if err != nil {
					t.Fatalf("run error = %v (stderr:\n%s)", err, stderr)
				}
				if gotA := readFileText(t, filepath.Join(dir, "a.html")); gotA != tt.wantA {
					t.Errorf("a.html = %q, want %q", gotA, tt.wantA)
				}
				if gotB := readFileText(t, filepath.Join(dir, "b.html")); gotB != tt.wantB {
					t.Errorf("b.html = %q, want %q", gotB, tt.wantB)
				}
				if gotPrompts := strings.Count(stderr, "[safe-not-last] (prompt)"); gotPrompts != tt.wantCount {
					t.Errorf("prompt count = %d, want %d\nstderr:\n%s", gotPrompts, tt.wantCount, stderr)
				}
			})
		}
	})

	t.Run("quit and EOF mid-file keep saved File 1, leave File 2 untouched", func(t *testing.T) {
		const (
			file1Orig = "{{ a|safe|upper }}\n"
			file2Orig = "{#- auto -#}\n{{ b|safe|upper }}\n{{ c|safe|upper }}\n"
		)
		tests := []struct {
			name     string
			stdin    string
			wantMsg  string
			wantCode int
		}{
			{
				name:    "quit on second prompt of File 2",
				stdin:   "1\n1\nq\n",
				wantMsg: "aborted: 1 file(s) modified, remaining files skipped",
			},
			{
				name:    "EOF on second prompt of File 2",
				stdin:   "1\n1\n",
				wantMsg: "EOF on input; stopping review.",
				// Nobody decided to stop, so scripts must see the incomplete run.
				wantCode: 1,
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				files := map[string]string{
					"1.html": file1Orig,
					"2.html": file2Orig,
					"3.html": "{{ d|safe|upper }}\n",
				}
				dir, _, stderr, err := runInDir(t, files, tt.stdin, "fix", "-mode=ask", "-w", "1.html", "2.html", "3.html")
				var exitErrBuf bytes.Buffer
				if code := exitCode(err, &exitErrBuf); code != tt.wantCode {
					t.Fatalf("exitCode = %d, want %d (err=%v, stderr:\n%s)", code, tt.wantCode, err, stderr)
				}
				if got1 := readFileText(t, filepath.Join(dir, "1.html")); got1 != "{{ a|upper|safe }}\n" {
					t.Errorf("1.html = %q, want saved rewrite", got1)
				}
				// File 2 had both an AUTO edit and an accepted prompt before quit/EOF;
				// transactional rollback must keep File 2 completely untouched on disk.
				if got2 := readFileText(t, filepath.Join(dir, "2.html")); got2 != file2Orig {
					t.Errorf("2.html = %q, want untouched %q", got2, file2Orig)
				}
				if got3 := readFileText(t, filepath.Join(dir, "3.html")); got3 != "{{ d|safe|upper }}\n" {
					t.Errorf("3.html = %q, want untouched", got3)
				}
				if !strings.Contains(stderr, tt.wantMsg) {
					t.Errorf("stderr missing %q\nstderr:\n%s", tt.wantMsg, stderr)
				}
			})
		}
	})
}

// editingReader answers a prompt after changing a file, like a user who saves
// the template in an editor while the prompt is open.
type editingReader struct {
	path, content, answer string
}

// Read writes the file and returns the answer.
func (r *editingReader) Read(p []byte) (int, error) {
	if r.answer == "" {
		return 0, io.EOF
	}
	if err := os.WriteFile(r.path, []byte(r.content), 0o600); err != nil {
		return 0, fmt.Errorf("edit template: %w", err)
	}
	n := copy(p, r.answer)
	r.answer = r.answer[n:]
	return n, nil
}

// TestFixKeepsConcurrentEdits verifies that -w doesn't overwrite a file that was
// saved while its prompt was open.
func TestFixKeepsConcurrentEdits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.html")
	if err := os.WriteFile(path, []byte("{{ a|safe|upper }}"), 0o600); err != nil {
		t.Fatal(err)
	}
	const edited = "{{ a|safe|upper }} edited"
	stdin := &editingReader{path: path, content: edited, answer: "1\n"}
	err := run([]string{"fix", "-mode=ask", "-w", path}, stdin, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "was changed while it was being fixed") {
		t.Errorf("err = %v, want a report of the changed file", err)
	}
	if got := readFileText(t, path); got != edited {
		t.Errorf("content = %q, want %q", got, edited)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("directory entries = %v, want only a.html", entries)
	}
}

// TestFixNonTTYSafety verifies that omitting -mode on non-TTY stdin fails fast
// with actionable guidance on PROMPT findings, succeeds cleanly on AUTO-only
// findings, and never hangs under -check.
func TestFixNonTTYSafety(t *testing.T) {
	t.Run("omitting -mode on non-TTY stdin with PROMPT finding exits 1 with mode hint", func(t *testing.T) {
		_, runStderr, err := runIn(t, map[string]string{"a.html": "{{ x|safe|upper }}"}, "", "fix", "a.html")
		var exitStderr bytes.Buffer
		if code := exitCode(err, &exitStderr); code != 1 {
			t.Fatalf("exitCode = %d, want 1 (err=%v, stderr=%q)", code, err, runStderr)
		}
		msg := exitStderr.String()
		for _, want := range []string{"-mode=compat", "-mode=v8", "-mode=safe", "safe-not-last"} {
			if !strings.Contains(msg, want) {
				t.Errorf("error = %q, want substring %q", msg, want)
			}
		}
	})

	t.Run("null device is not a terminal", func(t *testing.T) {
		null, err := os.Open(os.DevNull)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = null.Close() })
		path := filepath.Join(t.TempDir(), "a.html")
		if err := os.WriteFile(path, []byte("{{ x|safe|upper }}"), 0o600); err != nil {
			t.Fatal(err)
		}
		err = run([]string{"fix", "-w", path}, null, io.Discard, io.Discard)
		var exitStderr bytes.Buffer
		if code := exitCode(err, &exitStderr); code != 1 || !strings.Contains(exitStderr.String(), "-mode=compat") {
			t.Errorf("exitCode = %d, stderr = %q; want 1 with a hint to pass -mode", code, exitStderr.String())
		}
	})

	t.Run("stdin template without -mode fails fast on PROMPT finding", func(t *testing.T) {
		_, _, err := runIn(t, nil, "{{ x|safe|upper }}", "fix", "-")
		var exitStderr bytes.Buffer
		if code := exitCode(err, &exitStderr); code != 1 {
			t.Fatalf("exitCode = %d, want 1 (err=%v)", code, err)
		}
		if !strings.Contains(exitStderr.String(), "-mode=compat") {
			t.Errorf("error = %q, want -mode=compat hint", exitStderr.String())
		}
	})

	t.Run("omitting -mode on non-TTY stdin with only AUTO findings exits 0", func(t *testing.T) {
		dir, stdout, stderr, err := runInDir(t,
			map[string]string{"a.html": "{#- hi -#}{% if a == not b %}ok{% endif %}\n"},
			"",
			"fix", "-w", "a.html",
		)
		if err != nil {
			t.Fatalf("run error = %v (stderr=%q)", err, stderr)
		}
		if stdout != "" {
			t.Errorf("stdout = %q, want empty", stdout)
		}
		want := "{# - hi - #}{% if a == (not b) %}ok{% endif %}\n"
		if got := readFileText(t, filepath.Join(dir, "a.html")); got != want {
			t.Errorf("a.html = %q, want %q", got, want)
		}
	})

	t.Run("-check on non-TTY stdin with pending PROMPT findings exits 3 without hanging", func(t *testing.T) {
		stdout, runStderr, err := runIn(t, map[string]string{"a.html": "{{ x|safe|upper }}\n"}, "", "fix", "-check", "a.html")
		var exitStderr bytes.Buffer
		if code := exitCode(err, &exitStderr); code != 3 {
			t.Fatalf("exitCode = %d, want 3 (err=%v, stderr=%q)", code, err, runStderr)
		}
		if stdout != "" {
			t.Errorf("stdout = %q, want empty without -d", stdout)
		}
		if exitStderr.Len() != 0 {
			t.Errorf("exitStderr = %q, want empty (no pongo2: prefix on exit 3)", exitStderr.String())
		}
		for _, want := range []string{"prompt [safe-not-last]", "check: 1 file(s) need changes"} {
			if !strings.Contains(runStderr, want) {
				t.Errorf("stderr = %q, want substring %q", runStderr, want)
			}
		}
	})
}

const (
	cliV6Sample   = "{#- hdr -#}\n{% if a == not b %}{{ x|safe|upper }}{% endif %}\n"
	cliCompatWant = "{# - hdr - #}\n{% if a == (not b) %}{{ x|upper|safe }}{% endif %}\n"
	cliV8Want     = "{# - hdr - #}\n{% if a == (not b) %}{{ x|upper }}{% endif %}\n"
	cliSafeWant   = "{# - hdr - #}\n{% if a == (not b) %}{{ x|safe|upper }}{% endif %}\n"
)

// TestFixActionMatrix exercises the CLI write/diff/check/output/stdin action
// flags on real v6 templates, including atomic 0640 permission preservation.
func TestFixActionMatrix(t *testing.T) {
	t.Run("default dry-run prints unified diff, leaves file untouched, exits 0", func(t *testing.T) {
		dir, stdout, stderr, err := runInDir(t, map[string]string{"t.html": cliV6Sample}, "", "fix", "-mode=compat", "t.html")
		if err != nil {
			t.Fatalf("run error = %v (stderr=%q)", err, stderr)
		}
		if got := readFileText(t, filepath.Join(dir, "t.html")); got != cliV6Sample {
			t.Errorf("file modified during dry-run: got %q", got)
		}
		for _, want := range []string{"--- a/t.html", "+++ b/t.html", "+{# - hdr - #}", "+{% if a == (not b) %}{{ x|upper|safe }}{% endif %}"} {
			if !strings.Contains(stdout, want) {
				t.Errorf("diff missing %q\nstdout:\n%s", want, stdout)
			}
		}
		if !strings.Contains(stderr, "dry-run: 1 file(s) would change") {
			t.Errorf("stderr missing dry-run summary: %q", stderr)
		}
	})

	t.Run("-w atomic write preserves 0640 permissions and follow-up -check exits 0", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "t.html")
		if err := os.WriteFile(path, []byte(cliV6Sample), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o640); err != nil { //nolint:gosec // Test verifies atomic rewrite preserves 0640 permissions.
			t.Fatal(err)
		}
		t.Chdir(dir)

		var stdout, stderr bytes.Buffer
		if err := run([]string{"fix", "-mode=compat", "-w", "t.html"}, strings.NewReader(""), &stdout, &stderr); err != nil {
			t.Fatalf("run(-w) error = %v (stderr=%q)", err, stderr.String())
		}
		if got := readFileText(t, path); got != cliCompatWant {
			t.Errorf("rewritten file = %q, want %q", got, cliCompatWant)
		}
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o640 {
			t.Errorf("perm after atomic write = %#o, want 0o640", fi.Mode().Perm())
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].Name() != "t.html" {
			t.Errorf("unexpected leftover files in dir after atomic write: %v", entries)
		}

		stdout.Reset()
		stderr.Reset()
		if err := run([]string{"fix", "-mode=compat", "-check", "t.html"}, strings.NewReader(""), &stdout, &stderr); err != nil {
			t.Fatalf("follow-up -check error = %v (stderr=%q)", err, stderr.String())
		}
	})

	t.Run("-w -d writes file and prints unified diff; -w -n leaves file untouched", func(t *testing.T) {
		dir, stdout, stderr, err := runInDir(t, map[string]string{"t.html": cliV6Sample}, "", "fix", "-mode=compat", "-w", "-d", "t.html")
		if err != nil {
			t.Fatalf("run(-w -d) error = %v (stderr=%q)", err, stderr)
		}
		if got := readFileText(t, filepath.Join(dir, "t.html")); got != cliCompatWant {
			t.Errorf("file = %q, want %q", got, cliCompatWant)
		}
		if !strings.Contains(stdout, "+{# - hdr - #}") {
			t.Errorf("-w -d stdout missing diff: %q", stdout)
		}

		dir, stdout, stderr, err = runInDir(t, map[string]string{"t.html": cliV6Sample}, "", "fix", "-mode=compat", "-w", "-n", "t.html")
		if err != nil {
			t.Fatalf("run(-w -n) error = %v (stderr=%q)", err, stderr)
		}
		if got := readFileText(t, filepath.Join(dir, "t.html")); got != cliV6Sample {
			t.Errorf("-w -n modified file: got %q", got)
		}
		if !strings.Contains(stdout, "+{# - hdr - #}") {
			t.Errorf("-w -n stdout missing dry-run diff: %q", stdout)
		}
		if !strings.Contains(stderr, "dry-run:") {
			t.Errorf("-w -n stderr missing dry-run notice: %q", stderr)
		}
	})
}

// TestFixCheckFlags verifies -check and -check -d exit code 3 without a
// "pongo2:" error prefix when templates need updates.
func TestFixCheckFlags(t *testing.T) {
	t.Run("-check and -check -d exit 3 without pongo2 prefix", func(t *testing.T) {
		stdout, runStderr, err := runIn(t, map[string]string{"t.html": cliV6Sample}, "", "fix", "-mode=compat", "-check", "t.html")
		var exitStderr bytes.Buffer
		if code := exitCode(err, &exitStderr); code != 3 {
			t.Fatalf("-check exitCode = %d, want 3 (err=%v)", code, err)
		}
		if stdout != "" || exitStderr.Len() != 0 {
			t.Errorf("-check stdout=%q exitStderr=%q, want both empty", stdout, exitStderr.String())
		}
		if !strings.Contains(runStderr, "check: 1 file(s) need changes") {
			t.Errorf("-check stderr = %q", runStderr)
		}

		stdout, runStderr, err = runIn(t, map[string]string{"t.html": cliV6Sample}, "", "fix", "-mode=compat", "-check", "-d", "t.html")
		exitStderr.Reset()
		if code := exitCode(err, &exitStderr); code != 3 {
			t.Fatalf("-check -d exitCode = %d, want 3 (err=%v)", code, err)
		}
		if !strings.Contains(stdout, "+{# - hdr - #}") {
			t.Errorf("-check -d stdout missing diff: %q", stdout)
		}
		if exitStderr.Len() != 0 || !strings.Contains(runStderr, "needs changes") {
			t.Errorf("-check -d stderr=%q exitStderr=%q", runStderr, exitStderr.String())
		}
	})
}

// TestFixOutputAndStdinModes verifies -o file/-o - and stdin "-" under
// -mode=compat, -mode=v8, -mode=safe, -d, and -check on real v6 templates.
func TestFixOutputAndStdinModes(t *testing.T) {
	t.Run("-o file and -o - write upgraded template without mutating input", func(t *testing.T) {
		dir, stdout, stderr, err := runInDir(t, map[string]string{"in.html": cliV6Sample}, "", "fix", "-mode=compat", "-o", "out.html", "in.html")
		if err != nil {
			t.Fatalf("run(-o out.html) error = %v (stderr=%q)", err, stderr)
		}
		if stdout != "" {
			t.Errorf("stdout = %q, want empty", stdout)
		}
		if got := readFileText(t, filepath.Join(dir, "in.html")); got != cliV6Sample {
			t.Errorf("in.html modified: %q", got)
		}
		if got := readFileText(t, filepath.Join(dir, "out.html")); got != cliCompatWant {
			t.Errorf("out.html = %q, want %q", got, cliCompatWant)
		}

		dir, stdout, stderr, err = runInDir(t, map[string]string{"in.html": cliV6Sample}, "", "fix", "-mode=v8", "-o", "-", "in.html")
		if err != nil {
			t.Fatalf("run(-o -) error = %v (stderr=%q)", err, stderr)
		}
		if stdout != cliV8Want {
			t.Errorf("stdout = %q, want %q", stdout, cliV8Want)
		}
		if got := readFileText(t, filepath.Join(dir, "in.html")); got != cliV6Sample {
			t.Errorf("in.html modified under -o -: %q", got)
		}
	})

	t.Run("stdin modes compat, v8, safe, -d, and -check", func(t *testing.T) {
		modeCases := []struct {
			mode string
			want string
		}{
			{mode: "compat", want: cliCompatWant},
			{mode: "v8", want: cliV8Want},
			{mode: "safe", want: cliSafeWant},
		}
		for _, mc := range modeCases {
			stdout, stderr, err := runIn(t, nil, cliV6Sample, "fix", "-mode="+mc.mode, "-")
			if err != nil {
				t.Fatalf("stdin -mode=%s error = %v (stderr=%q)", mc.mode, err, stderr)
			}
			if stdout != mc.want {
				t.Errorf("stdin -mode=%s got %q, want %q", mc.mode, stdout, mc.want)
			}
		}

		stdout, stderr, err := runIn(t, nil, cliV6Sample, "fix", "-mode=compat", "-d", "-")
		if err != nil {
			t.Fatalf("stdin -d error = %v (stderr=%q)", err, stderr)
		}
		if !strings.Contains(stdout, "--- a/stdin") || !strings.Contains(stdout, "+{# - hdr - #}") {
			t.Errorf("stdin -d output = %q", stdout)
		}

		_, runStderr, err := runIn(t, nil, cliV6Sample, "fix", "-mode=compat", "-check", "-")
		var exitStderr bytes.Buffer
		if code := exitCode(err, &exitStderr); code != 3 {
			t.Fatalf("stdin -check exitCode = %d, want 3 (err=%v)", code, err)
		}
		if !strings.Contains(runStderr, "check: stdin needs changes") {
			t.Errorf("stdin -check stderr = %q", runStderr)
		}
	})
}

// TestFixFlagFilters verifies -rules, -exclude, -autoescape=false, -trim-blocks,
// -lstrip-blocks, -from=v6.1, -warnings=false, and -list-rules across all 6 categories.
func TestFixFlagFilters(t *testing.T) {
	t.Run("-rules, -exclude, and -autoescape=false control active rules", func(t *testing.T) {
		// Use a sample whose unselected findings remain valid v8 so -rules/-exclude
		// isolate each rule/category cleanly with default -verify=true.
		const filterSample = "{#- hdr -#}\n{% if a and b or c %}{{ x|safe|upper }}{% endif %}\n"

		stdout, _, err := runIn(t, nil, filterSample, "fix", "-mode=compat", "-rules", "and-or-precedence", "-")
		if err != nil {
			t.Fatalf("-rules single ID error: %v", err)
		}
		if stdout != "{#- hdr -#}\n{% if a and (b or c) %}{{ x|safe|upper }}{% endif %}\n" {
			t.Errorf("-rules and-or-precedence got %q", stdout)
		}

		stdout, _, err = runIn(t, nil, filterSample, "fix", "-mode=compat", "-rules", "escape", "-")
		if err != nil {
			t.Fatalf("-rules escape error: %v", err)
		}
		if stdout != "{#- hdr -#}\n{% if a and b or c %}{{ x|upper|safe }}{% endif %}\n" {
			t.Errorf("-rules escape got %q", stdout)
		}

		stdout, _, err = runIn(t, nil, filterSample, "fix", "-mode=compat", "-exclude", "escape", "-exclude", "comment-trim-marker", "-")
		if err != nil {
			t.Fatalf("-exclude error: %v", err)
		}
		if stdout != "{#- hdr -#}\n{% if a and (b or c) %}{{ x|safe|upper }}{% endif %}\n" {
			t.Errorf("-exclude got %q", stdout)
		}

		stdout, _, err = runIn(t, nil, cliV6Sample, "fix", "-mode=compat", "-autoescape=false", "-")
		if err != nil {
			t.Fatalf("-autoescape=false error: %v", err)
		}
		if stdout != "{# - hdr - #}\n{% if a == (not b) %}{{ x|safe|upper }}{% endif %}\n" {
			t.Errorf("-autoescape=false got %q", stdout)
		}
	})
}

// TestFixEnvFlagsAndListRules verifies -trim-blocks, -lstrip-blocks,
// -from=v6.1, -warnings=false, and -list-rules across all 6 rule categories.
func TestFixEnvFlagsAndListRules(t *testing.T) {
	t.Run("-trim-blocks, -lstrip-blocks, -from=v6.1, and -warnings=false", func(t *testing.T) {
		const wsTpl = "{% extends \"base.html\" %}\n{# note #}\n{% verbatim %}raw{% endverbatim %}\n"
		_, stderrNoWS, err := runIn(t, nil, wsTpl, "fix", "-mode=compat", "-")
		if err != nil {
			t.Fatalf("baseline wsTpl error: %v", err)
		}
		if strings.Contains(stderrNoWS, "whitespace-") {
			t.Errorf("unexpected whitespace warning without flags: %q", stderrNoWS)
		}
		_, stderrTrim, err := runIn(t, nil, wsTpl, "fix", "-mode=compat", "-trim-blocks", "-")
		if err != nil {
			t.Fatalf("-trim-blocks error: %v", err)
		}
		for _, want := range []string{"whitespace-comments-verbatim", "whitespace-extends-import"} {
			if !strings.Contains(stderrTrim, want) {
				t.Errorf("-trim-blocks stderr missing %q:\n%s", want, stderrTrim)
			}
		}
		_, stderrLStrip, err := runIn(t, nil, wsTpl, "fix", "-mode=compat", "-lstrip-blocks", "-")
		if err != nil {
			t.Fatalf("-lstrip-blocks error: %v", err)
		}
		if !strings.Contains(stderrLStrip, "whitespace-comments-verbatim") {
			t.Errorf("-lstrip-blocks stderr missing whitespace-comments-verbatim:\n%s", stderrLStrip)
		}

		const wrTpl = "{% widthratio cur total 100 %}\n"
		stdoutV6, stderrV6, err := runIn(t, nil, wrTpl, "fix", "-mode=compat", "-")
		if err != nil {
			t.Fatalf("-from=v6 widthratio error: %v", err)
		}
		if stdoutV6 != wrTpl || !strings.Contains(stderrV6, "warn [widthratio-changes]") {
			t.Errorf("default v6 widthratio: stdout=%q stderr=%q", stdoutV6, stderrV6)
		}
		stdoutV61, _, err := runIn(t, nil, wrTpl, "fix", "-mode=compat", "-from=v6.1", "-")
		if err != nil {
			t.Fatalf("-from=v6.1 widthratio error: %v", err)
		}
		wantWR := "{% if total != 0 %}{% widthratio cur total 100 %}{% endif %}\n"
		if stdoutV61 != wantWR {
			t.Errorf("-from=v6.1 widthratio = %q, want %q", stdoutV61, wantWR)
		}

		const warnTpl = "{% spaceless %}<p>{{ x|truncatechars:5 }}</p>{% endspaceless %}\n"
		_, stderrWithWarn, err := runIn(t, nil, warnTpl, "fix", "-mode=compat", "-")
		if err != nil {
			t.Fatalf("warnings default error: %v", err)
		}
		if !strings.Contains(stderrWithWarn, "warn [spaceless-trim]") || !strings.Contains(stderrWithWarn, "warn [truncate-ellipsis]") {
			t.Errorf("expected warnings by default, got: %q", stderrWithWarn)
		}
		_, stderrNoWarn, err := runIn(t, nil, warnTpl, "fix", "-mode=compat", "-warnings=false", "-")
		if err != nil {
			t.Fatalf("-warnings=false error: %v", err)
		}
		if stderrNoWarn != "" {
			t.Errorf("-warnings=false stderr = %q, want empty", stderrNoWarn)
		}
	})

	t.Run("-list-rules prints rules from all 6 categories and supports filtering", func(t *testing.T) {
		stdout, stderr, err := runIn(t, nil, "", "fix", "-list-rules")
		if err != nil {
			t.Fatalf("-list-rules error = %v (stderr=%q)", err, stderr)
		}
		for _, cat := range []string{"syntax", "expr", "escape", "filter", "tag", "whitespace"} {
			if !strings.Contains(stdout, cat) {
				t.Errorf("-list-rules output missing category %q", cat)
			}
		}

		filtered, _, err := runIn(t, nil, "", "fix", "-list-rules", "-rules", "whitespace")
		if err != nil {
			t.Fatalf("-list-rules -rules whitespace error = %v", err)
		}
		if !strings.Contains(filtered, "whitespace-comments-verbatim") || strings.Contains(filtered, "safe-not-last") {
			t.Errorf("filtered -list-rules unexpected:\n%s", filtered)
		}
	})
}

// TestFixThenRenderPipeline runs a realistic two-command CLI workflow:
// "pongo2 fix -mode=compat -w page.html" followed by
// "pongo2 -autoescape page.html data.json", asserting exact v6-compatible
// rendered HTML output through the pongo2 CLI itself.
func TestFixThenRenderPipeline(t *testing.T) {
	files := map[string]string{
		"partial.html": `<em>{{ note }}</em>`,
		"page.html": strings.Join([]string{
			`{#--- report ---#}`,
			`<h1>{{ title|safe|upper }}</h1>`,
			`<div class="inc">{% autoescape off %}{% include "partial.html" with %}|{{ raw_badge }}{% endautoescape %}</div>`,
			`<div class="join">{{ items|join:"<br>"|safe }}</div>`,
			`<div class="bio">{{ bio|linebreaks|safe }}</div>`,
			`<div class="cond">{% if flag == not disabled and "10" > "9" %}{{ "10"|add:5 }}{% endif %}</div>`,
			`<div class="fmt">[{{ code|rjust:-4 }}]|{{ price|floatformat:"" }}|{{ maybe_flag|yesno:"Y,N" }}</div>`,
		}, "\n") + "\n",
		"data.json": `{
			"title": "<b>News</b>",
			"note": "<script>x</script>",
			"raw_badge": "<span>OK</span>",
			"items": ["<i>a</i>", "b"],
			"bio": "Line <b>1</b>",
			"flag": true,
			"disabled": false,
			"code": "go",
			"price": 7.6,
			"maybe_flag": null
		}`,
	}

	dir, _, fixStderr, err := runInDir(t, files, "", "fix", "-mode=compat", "-w", "page.html")
	if err != nil {
		t.Fatalf("pongo2 fix error = %v (stderr:\n%s)", err, fixStderr)
	}

	var renderOut, renderErr bytes.Buffer
	if err := run([]string{"-autoescape", "page.html", "data.json"}, strings.NewReader(""), &renderOut, &renderErr); err != nil {
		t.Fatalf("pongo2 render error = %v (stderr:\n%s)\npage.html:\n%s",
			err, renderErr.String(), readFileText(t, filepath.Join(dir, "page.html")))
	}

	want := strings.Join([]string{
		``,
		`<h1><B>NEWS</B></h1>`,
		`<div class="inc"><em>&lt;script&gt;x&lt;/script&gt;</em>|<span>OK</span></div>`,
		`<div class="join"><i>a</i><br>b</div>`,
		`<div class="bio"><p>Line <b>1</b></p></div>`,
		`<div class="cond">105</div>`,
		`<div class="fmt">[go  ]|8|maybe</div>`,
	}, "\n") + "\n"

	if renderOut.String() != want {
		t.Errorf("pipeline render mismatch:\ngot:\n%s\nwant:\n%s\nupgraded page.html:\n%s",
			renderOut.String(), want, readFileText(t, filepath.Join(dir, "page.html")))
	}
}

// TestFixWave5CLIRegressions covers CLI regressions from Wave 4 QA/review:
// P0-11.3 (multi-pass warning line/col accuracy), P0-12.1 (partial migration
// verify degradation), P1-6 (-check -mode=safe exit code 3 on skipped prompts),
// and P1-9 (tailored stdin -mode=ask error and -list-rules -warnings=false).
func TestFixWave5CLIRegressions(t *testing.T) {
	t.Run("P0-11.3 multi-pass line shift reports accurate post-rewrite warning line", func(t *testing.T) {
		const tpl = "{% if a %}1\n{% else %}2\n{% elif b %}\nline4\nline5\n{% endif %}\n{{ x|truncatechars:5 }}\n"
		_, stderr, err := runIn(t, map[string]string{"a.html": tpl}, "", "fix", "-mode=compat", "a.html")
		if err != nil {
			t.Fatalf("run error = %v (stderr:\n%s)", err, stderr)
		}
		// Deleting the unreachable elif branch removes 3 lines, moving
		// {{ x|truncatechars:5 }} from line 7 to line 4.
		if !strings.Contains(stderr, "a.html:4:") || !strings.Contains(stderr, "warn [truncate-ellipsis]") {
			t.Errorf("expected warning at post-rewrite line 4, got stderr:\n%s", stderr)
		}
		if strings.Contains(stderr, "a.html:7:") {
			t.Errorf("stderr reported stale pre-rewrite line 7:\n%s", stderr)
		}
	})

	t.Run("P1-6 -check -mode=safe exits 3 on skipped prompts for files and stdin", func(t *testing.T) {
		_, stderr, err := runIn(t, map[string]string{"a.html": "{{ x|safe|upper }}\n"}, "", "fix", "-check", "-mode=safe", "a.html")
		var exitStderr bytes.Buffer
		if code := exitCode(err, &exitStderr); code != 3 {
			t.Fatalf("file -check -mode=safe exitCode = %d, want 3 (err=%v, stderr=%q)", code, err, stderr)
		}
		if exitStderr.Len() != 0 {
			t.Errorf("exitStderr = %q, want empty", exitStderr.String())
		}
		if !strings.Contains(stderr, "skipped [safe-not-last]") || !strings.Contains(stderr, "check: 1 file(s) need changes") {
			t.Errorf("file -check -mode=safe stderr = %q", stderr)
		}

		_, stderrStdin, err := runIn(t, nil, "{{ x|safe|upper }}\n", "fix", "-check", "-mode=safe", "-")
		exitStderr.Reset()
		if code := exitCode(err, &exitStderr); code != 3 {
			t.Fatalf("stdin -check -mode=safe exitCode = %d, want 3 (err=%v, stderr=%q)", code, err, stderrStdin)
		}
		if !strings.Contains(stderrStdin, "skipped [safe-not-last]") || !strings.Contains(stderrStdin, "check: stdin needs changes") {
			t.Errorf("stdin -check -mode=safe stderr = %q", stderrStdin)
		}

		// Warnings alone without changes or skipped/pending prompts must still exit 0.
		_, stderrWarnOnly, err := runIn(t, map[string]string{"w.html": "{{ x|truncatechars:5 }}\n"}, "", "fix", "-check", "-mode=safe", "w.html")
		if err != nil {
			t.Fatalf("warn-only -check -mode=safe error = %v (stderr=%q)", err, stderrWarnOnly)
		}
	})

	t.Run("P1-9 stdin -mode=ask reports tailored stdin guidance and -list-rules respects -warnings=false", func(t *testing.T) {
		_, _, err := runIn(t, nil, "{{ x|safe|upper }}\n", "fix", "-mode=ask", "-")
		var exitStderr bytes.Buffer
		if code := exitCode(err, &exitStderr); code != 1 {
			t.Fatalf("-mode=ask - exitCode = %d, want 1 (err=%v)", code, err)
		}
		msg := exitStderr.String()
		for _, want := range []string{`stdin ("-")`, "-mode=compat", "-mode=v8", "-mode=safe"} {
			if !strings.Contains(msg, want) {
				t.Errorf("-mode=ask - error = %q, want substring %q", msg, want)
			}
		}
		if strings.Contains(msg, "non-terminal stdin") {
			t.Errorf("-mode=ask - error should not blame non-terminal stdin: %q", msg)
		}

		stdout, stderr, err := runIn(t, nil, "", "fix", "-list-rules", "-warnings=false")
		if err != nil {
			t.Fatalf("-list-rules -warnings=false error = %v (stderr=%q)", err, stderr)
		}
		for _, mustHave := range []string{"not-precedence", "safe-not-last"} {
			if !strings.Contains(stdout, mustHave) {
				t.Errorf("-list-rules -warnings=false missing %q", mustHave)
			}
		}
		for _, mustOmit := range []string{"truncate-ellipsis", "spaceless-trim", "whitespace-comments-verbatim"} {
			if strings.Contains(stdout, mustOmit) {
				t.Errorf("-list-rules -warnings=false should omit warn rule %q", mustOmit)
			}
		}
	})

	t.Run("P0-12.1 partial migrations via -mode=safe and -rules emit verify-v8 warning instead of aborting", func(t *testing.T) {
		const tpl = "{% if a %}1{% else %}2{% elif b %}3{% endif %}{{ x == not y }}\n"
		stdoutSafe, stderrSafe, err := runIn(t, map[string]string{"a.html": tpl}, "", "fix", "-mode=safe", "a.html")
		if err != nil {
			t.Fatalf("-mode=safe partial migration error = %v (stderr:\n%s)", err, stderrSafe)
		}
		if !strings.Contains(stdoutSafe, "+{% if a %}1{% else %}2{% elif b %}3{% endif %}{{ x == (not y) }}") {
			t.Errorf("-mode=safe diff missing fixed expression:\n%s", stdoutSafe)
		}
		if !strings.Contains(stderrSafe, "warn [verify-v8]") {
			t.Errorf("-mode=safe stderr missing verify-v8 warning:\n%s", stderrSafe)
		}

		stdoutFiltered, stderrFiltered, err := runIn(t, nil, tpl, "fix", "-mode=compat", "-rules", "expr", "-")
		if err != nil {
			t.Fatalf("-rules expr partial migration error = %v (stderr:\n%s)", err, stderrFiltered)
		}
		if stdoutFiltered != "{% if a %}1{% else %}2{% elif b %}3{% endif %}{{ x == (not y) }}\n" {
			t.Errorf("-rules expr output = %q", stdoutFiltered)
		}
		if !strings.Contains(stderrFiltered, "warn [verify-v8]") {
			t.Errorf("-rules expr stderr missing verify-v8 warning:\n%s", stderrFiltered)
		}
	})
}

// TestFixContinuesAfterFailedFiles verifies that a file that can't be fixed is
// reported without keeping the others from being processed.
func TestFixContinuesAfterFailedFiles(t *testing.T) {
	files := map[string]string{
		"a.html": "{% if %}",
		"b.html": "{{ x|safe|upper }}",
		"c.html": "{{ ",
		"d.html": "{{ z|safe|upper }}",
	}
	dir, stdout, _, err := runInDir(t, files, "", "fix", "-mode=compat", "-w", ".")
	if err == nil || !strings.Contains(err.Error(), "a.html") || !strings.Contains(err.Error(), "c.html") {
		t.Fatalf("run() = %q, error = %v, want errors for a.html and c.html", stdout, err)
	}
	if code := exitCode(err, io.Discard); code != 1 {
		t.Errorf("exit status = %d, want 1", code)
	}
	for name, want := range map[string]string{"a.html": files["a.html"], "b.html": "{{ x|upper|safe }}", "d.html": "{{ z|upper|safe }}"} {
		if got := readFileText(t, filepath.Join(dir, name)); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}

	_, _, stderr, err := runInDir(t, files, "", "fix", "-mode=compat", "-check", ".")
	if code := exitCode(err, io.Discard); code != 1 {
		t.Errorf("-check: exit status = %d, want 1 as not all files could be checked", code)
	}
	if !strings.Contains(stderr, "2 file(s) need changes") {
		t.Errorf("-check: stderr = %q, want both other files", stderr)
	}
}
