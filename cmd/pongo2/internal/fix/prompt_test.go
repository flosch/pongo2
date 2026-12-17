package fix

import (
	"bytes"
	"strings"
	"testing"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

// TestParseModeAndVersion verifies CLI flag parsing for -mode and -from.
func TestParseModeAndVersion(t *testing.T) {
	t.Parallel()

	modeTests := []struct {
		give    string
		want    Mode
		wantErr bool
	}{
		{give: "ask", want: ModeAsk},
		{give: " COMPAT ", want: ModeCompat},
		{give: "v8", want: ModeV8},
		{give: "safe", want: ModeSafe},
		{give: "yes", wantErr: true},
		{give: "", wantErr: true},
	}
	for _, tt := range modeTests {
		got, err := ParseMode(tt.give)
		if (err != nil) != tt.wantErr {
			t.Errorf("ParseMode(%q) err = %v, wantErr %v", tt.give, err, tt.wantErr)
			continue
		}
		if !tt.wantErr && got != tt.want {
			t.Errorf("ParseMode(%q) = %v, want %v", tt.give, got, tt.want)
		}
	}

	versionTests := []struct {
		give    string
		want    Version
		wantErr bool
	}{
		{give: "v6", want: VersionV6},
		{give: "v6.0.0", want: VersionV6},
		{give: "6.0", want: VersionV6},
		{give: "v6.1", want: VersionV6_1},
		{give: "V6.1.0", want: VersionV6_1},
		{give: "6.1", want: VersionV6_1},
		{give: "v5", wantErr: true},
		{give: "v8", wantErr: true},
	}
	for _, tt := range versionTests {
		got, err := ParseVersion(tt.give)
		if (err != nil) != tt.wantErr {
			t.Errorf("ParseVersion(%q) err = %v, wantErr %v", tt.give, err, tt.wantErr)
			continue
		}
		if !tt.wantErr && got != tt.want {
			t.Errorf("ParseVersion(%q) = %v, want %v", tt.give, got, tt.want)
		}
	}
}

func makeSafeNotLastPromptFixture(t *testing.T, src string) (*syntax.Document, Finding) {
	t.Helper()
	doc, err := syntax.Parse("templates/profile.html", []byte(src))
	if err != nil {
		t.Fatalf("syntax.Parse error: %v", err)
	}
	exprStart := strings.Index(src, `"naïve"|safe|upper`)
	if exprStart < 0 {
		exprStart = strings.Index(src, "user.bio|safe|upper")
	}
	safeStart := strings.Index(src, "|safe")
	safeEnd := safeStart + len("|safe")
	upperEnd := strings.Index(src, "|upper") + len("|upper")

	finding := Finding{
		RuleID:   "safe-not-last",
		Category: "escape",
		Severity: SeverityPrompt,
		Span:     syntax.Span{Start: exprStart, End: upperEnd},
		Summary:  "In v8, |upper clears the safe flag, so the output will be HTML-escaped.",
		LongHelp: "Move |safe to the end only when the value is trusted HTML.",
		Choices: []Choice{
			{
				Key:   ChoiceCompat,
				Label: "Move |safe to end (keep v6 unescaped HTML)",
				Edits: []Edit{
					{Span: syntax.Span{Start: safeStart, End: safeEnd}, NewText: ""},
					{Span: syntax.Span{Start: upperEnd, End: upperEnd}, NewText: "|safe", Side: SideClose},
				},
			},
			{
				Key:   ChoiceV8,
				Label: "Remove |safe (adopt v8 HTML escaping)",
				Edits: []Edit{
					{Span: syntax.Span{Start: safeStart, End: safeEnd}, NewText: ""},
				},
			},
		},
	}
	return doc, finding
}

// TestTerminalPrompter_DisplayAndUTF8Carets verifies header formatting, context
// lines, rune-accurate caret underlining over multibyte UTF-8 text, and diff
// previews under each choice.
func TestTerminalPrompter_DisplayAndUTF8Carets(t *testing.T) {
	t.Parallel()

	src := "<div class=\"bio\">\n  café {{ \"naïve\"|safe|upper }}\n</div>\n"
	doc, finding := makeSafeNotLastPromptFixture(t, src)

	var out bytes.Buffer
	p := NewTerminalPrompter(strings.NewReader("1\n"), &out)
	dec, err := p.Prompt("templates/profile.html", doc, finding)
	if err != nil {
		t.Fatalf("Prompt error: %v", err)
	}
	if dec.Kind != DecisionApply || dec.Choice.Key != ChoiceCompat || dec.Remember {
		t.Fatalf("unexpected decision: %+v", dec)
	}

	got := out.String()
	// "  café {{ " is 10 runes (11 UTF-8 bytes), so the span starts at col 11.
	// `"naïve"|safe|upper` is 18 runes (19 UTF-8 bytes); carets must match rune
	// column (10 leading spaces) and rune width (18 carets), not byte counts.
	wantSubstrings := []string{
		"templates/profile.html:2:11 [safe-not-last] (prompt)\n",
		"   1 | <div class=\"bio\">\n",
		"   2 |   café {{ \"naïve\"|safe|upper }}\n",
		"     |           ^^^^^^^^^^^^^^^^^^\n",
		"   3 | </div>\n",
		"  [1] Move |safe to end (keep v6 unescaped HTML) [compat]\n",
		"      -   café {{ \"naïve\"|safe|upper }}\n",
		"      +   café {{ \"naïve\"|upper|safe }}\n",
		"  [2] Remove |safe (adopt v8 HTML escaping) [v8]\n",
		"      -   café {{ \"naïve\"|safe|upper }}\n",
		"      +   café {{ \"naïve\"|upper }}\n",
		"  [1a/2a/sa] Apply choice to all remaining [safe-not-last] occurrences\n",
		"Choice [1/2/s/a/q/?]: ",
	}
	for _, want := range wantSubstrings {
		if !strings.Contains(got, want) {
			t.Errorf("prompt output missing %q\nfull output:\n%s", want, got)
		}
	}
}

// TestTerminalPrompter_ScriptedInputs verifies all interactive commands,
// help re-prompting, invalid input handling, two-step apply-all, and EOF.
func TestTerminalPrompter_ScriptedInputs(t *testing.T) {
	t.Parallel()

	src := "<p>\n  {{ user.bio|safe|upper }}\n</p>\n"
	doc, finding := makeSafeNotLastPromptFixture(t, src)

	tests := []struct {
		name        string
		input       string
		wantKind    DecisionKind
		wantKey     ChoiceKey
		wantRem     bool
		wantOutputs []string
	}{
		{
			name:     "select choice 1",
			input:    "1\n",
			wantKind: DecisionApply,
			wantKey:  ChoiceCompat,
		},
		{
			name:     "select choice 2 without trailing newline",
			input:    "2",
			wantKind: DecisionApply,
			wantKey:  ChoiceV8,
		},
		{
			name:     "direct apply-all 1a",
			input:    "1a\n",
			wantKind: DecisionApply,
			wantKey:  ChoiceCompat,
			wantRem:  true,
		},
		{
			name:        "two-step apply-all a then 2",
			input:       "a\n2\n",
			wantKind:    DecisionApply,
			wantKey:     ChoiceV8,
			wantRem:     true,
			wantOutputs: []string{"Apply which choice to all remaining [safe-not-last] occurrences? [1/2/s]: "},
		},
		{
			name:     "two-step skip-all",
			input:    "all\ns\n",
			wantKind: DecisionSkip,
			wantRem:  true,
		},
		{
			name:     "skip single occurrence",
			input:    "s\n",
			wantKind: DecisionSkip,
		},
		{
			name:     "skip all sa",
			input:    "sa\n",
			wantKind: DecisionSkip,
			wantRem:  true,
		},
		{
			name:     "quit",
			input:    "q\n",
			wantKind: DecisionQuit,
		},
		{
			name:        "help prints LongHelp then reprompts",
			input:       "?\n1\n",
			wantKind:    DecisionApply,
			wantKey:     ChoiceCompat,
			wantOutputs: []string{"Move |safe to the end only when the value is trusted HTML."},
		},
		{
			name:        "empty and invalid inputs reprompt without picking a default",
			input:       "\nbogus\n99\n2\n",
			wantKind:    DecisionApply,
			wantKey:     ChoiceV8,
			wantOutputs: []string{`Invalid choice ""`, `Invalid choice "bogus"`, `Invalid choice "99"`},
		},
		{
			name:        "immediate EOF returns clean quit",
			input:       "",
			wantKind:    DecisionQuit,
			wantOutputs: []string{"EOF on input; stopping review."},
		},
		{
			name:        "EOF during two-step apply-all returns clean quit",
			input:       "a\n",
			wantKind:    DecisionQuit,
			wantOutputs: []string{"EOF on input; stopping review."},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			p := NewTerminalPrompter(strings.NewReader(tt.input), &out)
			dec, err := p.Prompt("templates/profile.html", doc, finding)
			if err != nil {
				t.Fatalf("Prompt error: %v", err)
			}
			if dec.Kind != tt.wantKind {
				t.Errorf("Kind = %v, want %v", dec.Kind, tt.wantKind)
			}
			if dec.Choice.Key != tt.wantKey {
				t.Errorf("Choice.Key = %q, want %q", dec.Choice.Key, tt.wantKey)
			}
			if dec.Remember != tt.wantRem {
				t.Errorf("Remember = %v, want %v", dec.Remember, tt.wantRem)
			}
			for _, want := range tt.wantOutputs {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output missing %q\nfull output:\n%s", want, out.String())
				}
			}
		})
	}
}

// TestTerminalPrompter_SequentialPromptsPreserveBufferedLines verifies that
// one TerminalPrompter reads successive lines from a piped reader without
// dropping buffered input between Prompt calls.
func TestTerminalPrompter_SequentialPromptsPreserveBufferedLines(t *testing.T) {
	t.Parallel()

	src := "<p>{{ user.bio|safe|upper }}</p>\n"
	doc, finding := makeSafeNotLastPromptFixture(t, src)

	var out bytes.Buffer
	p := NewTerminalPrompter(strings.NewReader("1\n2a\n"), &out)

	d1, err := p.Prompt("a.html", doc, finding)
	if err != nil {
		t.Fatalf("first Prompt error: %v", err)
	}
	if d1.Kind != DecisionApply || d1.Choice.Key != ChoiceCompat || d1.Remember {
		t.Fatalf("first decision = %+v, want compat/non-remember", d1)
	}

	d2, err := p.Prompt("b.html", doc, finding)
	if err != nil {
		t.Fatalf("second Prompt error: %v", err)
	}
	if d2.Kind != DecisionApply || d2.Choice.Key != ChoiceV8 || !d2.Remember {
		t.Fatalf("second decision = %+v, want v8/remember", d2)
	}
}

// TestTerminalPrompter_SingleLineNewlineSpanCaret verifies that a single-line
// finding whose span includes the trailing newline underlines the entire line
// rather than collapsing to a single '^' caret.
func TestTerminalPrompter_SingleLineNewlineSpanCaret(t *testing.T) {
	t.Parallel()

	src := "hello\nworld\n"
	doc, err := syntax.Parse("nl.html", []byte(src))
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	finding := Finding{
		RuleID:   "test-rule",
		Category: "syntax",
		Severity: SeverityPrompt,
		Span:     syntax.Span{Start: 0, End: len("hello\n")},
		Summary:  "Full line span ending at newline.",
		Choices:  []Choice{{Key: ChoiceCompat, Label: "No-op"}},
	}

	var out bytes.Buffer
	p := NewTerminalPrompter(strings.NewReader("1\n"), &out)
	if _, err := p.Prompt("nl.html", doc, finding); err != nil {
		t.Fatalf("Prompt error: %v", err)
	}
	const want = "   1 | hello\n     | ^^^^^\n"
	if !strings.Contains(out.String(), want) {
		t.Errorf("single-line newline caret mismatch; want %q in:\n%s", want, out.String())
	}
}
