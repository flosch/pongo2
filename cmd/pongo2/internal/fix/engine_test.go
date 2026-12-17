package fix

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

// TestRegistry_Select verifies filtering by rule ID, category, exclusions, and
// source version bounds, as well as rejecting unknown rule/category names.
func TestRegistry_Select(t *testing.T) {
	t.Parallel()

	reg := NewRegistry(
		Rule{ID: "r-v6-only", Category: "expr", Severity: SeverityAuto, MinFrom: VersionV6, MaxFrom: VersionV6},
		Rule{ID: "r-all-expr", Category: "expr", Severity: SeverityPrompt, MinFrom: VersionV6, MaxFrom: VersionV6_1},
		Rule{ID: "r-escape", Category: "escape", Severity: SeverityPrompt, MinFrom: VersionV6, MaxFrom: VersionV6_1},
		Rule{ID: "r-warn", Category: "tag", Severity: SeverityWarn},
	)

	tests := []struct {
		name    string
		opts    Options
		wantIDs []string
		wantErr bool
	}{
		{
			name:    "default selects v6 rules",
			opts:    Options{},
			wantIDs: []string{"r-v6-only", "r-all-expr", "r-escape", "r-warn"},
		},
		{
			name:    "v6.1 excludes v6-only rule",
			opts:    Options{From: VersionV6_1},
			wantIDs: []string{"r-all-expr", "r-escape", "r-warn"},
		},
		{
			name:    "only category minus excluded rule ID",
			opts:    Options{OnlyRules: []string{"expr"}, ExcludeRules: []string{"r-v6-only"}},
			wantIDs: []string{"r-all-expr"},
		},
		{
			name:    "only explicit rule IDs across categories",
			opts:    Options{OnlyRules: []string{"r-escape", "r-warn"}},
			wantIDs: []string{"r-escape", "r-warn"},
		},
		{
			name:    "unknown OnlyRules fails fast",
			opts:    Options{OnlyRules: []string{"does-not-exist"}},
			wantErr: true,
		},
		{
			name:    "unknown ExcludeRules fails fast",
			opts:    Options{ExcludeRules: []string{"no-such-category"}},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := reg.Select(tt.opts)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Select error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if len(got) != len(tt.wantIDs) {
				t.Fatalf("Select returned %d rules, want %d", len(got), len(tt.wantIDs))
			}
			for i, wantID := range tt.wantIDs {
				if got[i].ID != wantID {
					t.Errorf("rule[%d].ID = %q, want %q", i, got[i].ID, wantID)
				}
			}
		})
	}
}

func makeTestSafeNotLastRule() Rule {
	return Rule{
		ID:       "safe-not-last",
		Category: "escape",
		Severity: SeverityPrompt,
		Check: func(doc *syntax.Document, _ Options) []Finding {
			var findings []Finding
			syntax.Walk(doc, syntax.WalkOptions{}, nil, func(_ syntax.WalkContext, expr *syntax.Expr) {
				if expr.Kind != syntax.ExprFiltered || len(expr.Filters) < 2 {
					return
				}
				for i := range len(expr.Filters) - 1 {
					fc := expr.Filters[i]
					if fc.Name != "safe" {
						continue
					}
					end := expr.Span.End
					findings = append(findings, Finding{
						RuleID:   "safe-not-last",
						Category: "escape",
						Severity: SeverityPrompt,
						Span:     expr.Span,
						Summary:  "|safe before another filter loses safety in v8.",
						Choices: []Choice{
							{
								Key:   ChoiceCompat,
								Label: "Move |safe to end",
								Edits: []Edit{
									{Span: fc.Span, NewText: "", Scope: expr.Span, Side: SideReplace, Layer: LayerExpr},
									{Span: syntax.Span{Start: end, End: end}, NewText: "|safe", Scope: expr.Span, Side: SideClose, Layer: LayerExpr},
								},
							},
							{
								Key:   ChoiceV8,
								Label: "Remove |safe",
								Edits: []Edit{
									{Span: fc.Span, NewText: "", Scope: expr.Span, Side: SideReplace, Layer: LayerExpr},
								},
							},
						},
					})
				}
			})
			return findings
		},
	}
}

func makeTestAndOrAutoRule() Rule {
	return Rule{
		ID:       "and-or-prec",
		Category: "expr",
		Severity: SeverityAuto,
		Check: func(doc *syntax.Document, _ Options) []Finding {
			var findings []Finding
			syntax.Walk(doc, syntax.WalkOptions{}, nil, func(_ syntax.WalkContext, expr *syntax.Expr) {
				if expr.Kind != syntax.ExprLogicChain || len(expr.Ops) != 2 {
					return
				}
				if expr.Ops[0].Val == "and" && expr.Ops[1].Val == "or" {
					rhs := syntax.Span{Start: expr.Terms[1].Span.Start, End: expr.Terms[2].Span.End}
					findings = append(findings, Finding{
						RuleID:   "and-or-prec",
						Category: "expr",
						Severity: SeverityAuto,
						Span:     rhs,
						Summary:  "Parenthesize right-hand or group to match v6 precedence.",
						AutoEdits: []Edit{
							{Span: syntax.Span{Start: rhs.Start, End: rhs.Start}, NewText: "(", Scope: rhs, Side: SideOpen, Layer: LayerExpr},
							{Span: syntax.Span{Start: rhs.End, End: rhs.End}, NewText: ")", Scope: rhs, Side: SideClose, Layer: LayerExpr},
						},
					})
				}
			})
			return findings
		},
	}
}

// TestEngine_Modes verifies ModeCompat, ModeV8, ModeSafe, ModeAsk with
// CheckOnly, ErrPromptRequired, and IncludeWarnings behavior.
func TestEngine_Modes(t *testing.T) {
	t.Parallel()

	warnRule := Rule{
		ID:       "advisory-warn",
		Category: "tag",
		Severity: SeverityWarn,
		Check: func(doc *syntax.Document, _ Options) []Finding {
			return []Finding{{
				RuleID:   "advisory-warn",
				Category: "tag",
				Severity: SeverityWarn,
				Span:     syntax.Span{Start: 0, End: min(2, len(doc.Source))},
				Summary:  "Manual check recommended.",
			}}
		},
	}
	noV8PromptRule := Rule{
		ID:       "compat-only-prompt",
		Category: "tag",
		Severity: SeverityPrompt,
		Check: func(doc *syntax.Document, _ Options) []Finding {
			idx := bytes.Index(doc.Source, []byte("LEGACY"))
			if idx < 0 {
				return nil
			}
			sp := syntax.Span{Start: idx, End: idx + len("LEGACY")}
			return []Finding{{
				RuleID:   "compat-only-prompt",
				Category: "tag",
				Severity: SeverityPrompt,
				Span:     sp,
				Summary:  "Replace LEGACY marker.",
				Choices: []Choice{{
					Key:   ChoiceCompatFloat,
					Label: "Fallback first choice",
					Edits: []Edit{{Span: sp, NewText: "MODERN"}},
				}},
			}}
		},
	}

	reg := NewRegistry(makeTestAndOrAutoRule(), makeTestSafeNotLastRule(), warnRule, noV8PromptRule)
	src := []byte("{{ a and b or c|safe|upper }} LEGACY")

	t.Run("ModeCompat composes auto + compat + fallback first choice", func(t *testing.T) {
		t.Parallel()
		eng, err := NewEngine(reg, Options{IncludeWarnings: true, Verify: true}, ModeCompat, nil)
		if err != nil {
			t.Fatalf("NewEngine error: %v", err)
		}
		res, err := eng.Process("t.html", src)
		if err != nil {
			t.Fatalf("Process error: %v", err)
		}
		const want = "{{ a and (b or c|upper|safe) }} MODERN"
		if string(res.Rewritten) != want || !res.Changed {
			t.Errorf("got %q (changed=%v), want %q", string(res.Rewritten), res.Changed, want)
		}
		if len(res.Warnings) != 1 || res.Warnings[0].RuleID != "advisory-warn" {
			t.Errorf("Warnings = %+v, want 1 advisory-warn", res.Warnings)
		}
	})

	t.Run("ModeV8 picks ChoiceV8 and skips prompts lacking ChoiceV8", func(t *testing.T) {
		t.Parallel()
		eng, err := NewEngine(reg, Options{IncludeWarnings: false, Verify: true}, ModeV8, nil)
		if err != nil {
			t.Fatalf("NewEngine error: %v", err)
		}
		res, err := eng.Process("t.html", src)
		if err != nil {
			t.Fatalf("Process error: %v", err)
		}
		const want = "{{ a and (b or c|upper) }} LEGACY"
		if string(res.Rewritten) != want {
			t.Errorf("got %q, want %q", string(res.Rewritten), want)
		}
		if len(res.SkippedPrompts) != 1 || res.SkippedPrompts[0].RuleID != "compat-only-prompt" {
			t.Errorf("SkippedPrompts = %+v, want compat-only-prompt", res.SkippedPrompts)
		}
		if len(res.Warnings) != 0 {
			t.Errorf("Warnings = %+v, want none when IncludeWarnings=false", res.Warnings)
		}
	})

	t.Run("ModeSafe applies only auto edits and skips all prompts", func(t *testing.T) {
		t.Parallel()
		eng, err := NewEngine(reg, Options{Verify: true}, ModeSafe, nil)
		if err != nil {
			t.Fatalf("NewEngine error: %v", err)
		}
		res, err := eng.Process("t.html", src)
		if err != nil {
			t.Fatalf("Process error: %v", err)
		}
		const want = "{{ a and (b or c|safe|upper) }} LEGACY"
		if string(res.Rewritten) != want {
			t.Errorf("got %q, want %q", string(res.Rewritten), want)
		}
		if len(res.SkippedPrompts) != 2 {
			t.Errorf("SkippedPrompts = %d, want 2", len(res.SkippedPrompts))
		}
	})

	t.Run("ModeAsk CheckOnly collects PendingPrompts without hanging when prompt is nil", func(t *testing.T) {
		t.Parallel()
		eng, err := NewEngine(reg, Options{CheckOnly: true, Verify: true}, ModeAsk, nil)
		if err != nil {
			t.Fatalf("NewEngine error: %v", err)
		}
		res, err := eng.Process("t.html", src)
		if err != nil {
			t.Fatalf("Process error: %v", err)
		}
		if len(res.PendingPrompts) != 2 {
			t.Errorf("PendingPrompts = %d, want 2", len(res.PendingPrompts))
		}
	})

	t.Run("ModeAsk without CheckOnly and nil prompt returns ErrPromptRequired", func(t *testing.T) {
		t.Parallel()
		eng, err := NewEngine(reg, Options{}, ModeAsk, nil)
		if err != nil {
			t.Fatalf("NewEngine error: %v", err)
		}
		_, err = eng.Process("t.html", src)
		if !errors.Is(err, ErrPromptRequired) {
			t.Errorf("Process error = %v, want ErrPromptRequired", err)
		}
	})
}

// TestEngine_InteractiveRememberAndAbort verifies cross-file "apply to all"
// (1a / sa), fallback prompting when a remembered key is absent, and
// transactional rollback on interactive quit.
func TestEngine_InteractiveRememberAndAbort(t *testing.T) {
	t.Parallel()

	t.Run("1a applies across current and subsequent files without reprompting", func(t *testing.T) {
		t.Parallel()
		reg := NewRegistry(makeTestSafeNotLastRule())
		var promptOut bytes.Buffer
		tp := NewTerminalPrompter(strings.NewReader("1a\n"), &promptOut)

		promptCount := 0
		eng, err := NewEngine(reg, Options{Verify: true}, ModeAsk, func(f string, d *syntax.Document, fn Finding) (Decision, error) {
			promptCount++
			return tp.Prompt(f, d, fn)
		})
		if err != nil {
			t.Fatalf("NewEngine error: %v", err)
		}

		r1, err := eng.Process("a.html", []byte("{{ a|safe|upper }} {{ b|safe|lower }}"))
		if err != nil {
			t.Fatalf("Process a.html error: %v", err)
		}
		if string(r1.Rewritten) != "{{ a|upper|safe }} {{ b|lower|safe }}" {
			t.Errorf("a.html got %q", string(r1.Rewritten))
		}

		r2, err := eng.Process("b.html", []byte("{{ c|safe|upper }}"))
		if err != nil {
			t.Fatalf("Process b.html error: %v", err)
		}
		if string(r2.Rewritten) != "{{ c|upper|safe }}" {
			t.Errorf("b.html got %q", string(r2.Rewritten))
		}
		if promptCount != 1 {
			t.Errorf("promptCount = %d, want 1", promptCount)
		}
	})

	t.Run("sa remembers skip across files", func(t *testing.T) {
		t.Parallel()
		reg := NewRegistry(makeTestSafeNotLastRule())
		var promptOut bytes.Buffer
		tp := NewTerminalPrompter(strings.NewReader("sa\n"), &promptOut)

		promptCount := 0
		eng, err := NewEngine(reg, Options{Verify: true}, ModeAsk, func(f string, d *syntax.Document, fn Finding) (Decision, error) {
			promptCount++
			return tp.Prompt(f, d, fn)
		})
		if err != nil {
			t.Fatalf("NewEngine error: %v", err)
		}

		r1, err := eng.Process("a.html", []byte("{{ a|safe|upper }} {{ b|safe|lower }}"))
		if err != nil {
			t.Fatalf("Process a.html error: %v", err)
		}
		if r1.Changed || len(r1.SkippedPrompts) != 2 {
			t.Errorf("a.html changed=%v skipped=%d, want false/2", r1.Changed, len(r1.SkippedPrompts))
		}

		r2, err := eng.Process("b.html", []byte("{{ c|safe|upper }}"))
		if err != nil {
			t.Fatalf("Process b.html error: %v", err)
		}
		if r2.Changed || len(r2.SkippedPrompts) != 1 {
			t.Errorf("b.html changed=%v skipped=%d, want false/1", r2.Changed, len(r2.SkippedPrompts))
		}
		if promptCount != 1 {
			t.Errorf("promptCount = %d, want 1", promptCount)
		}
	})

	t.Run("remembered key missing on later occurrence falls back to prompting", func(t *testing.T) {
		t.Parallel()
		varyingRule := Rule{
			ID:       "varying-choices",
			Category: "expr",
			Severity: SeverityPrompt,
			Check: func(doc *syntax.Document, _ Options) []Finding {
				var out []Finding
				if idx := bytes.Index(doc.Source, []byte("FIRST")); idx >= 0 {
					sp := syntax.Span{Start: idx, End: idx + len("FIRST")}
					out = append(out, Finding{
						RuleID:   "varying-choices",
						Category: "expr",
						Severity: SeverityPrompt,
						Span:     sp,
						Choices: []Choice{
							{Key: ChoiceCompatFloat, Label: "float", Edits: []Edit{{Span: sp, NewText: "ONE"}}},
						},
					})
				}
				if idx := bytes.Index(doc.Source, []byte("SECOND")); idx >= 0 {
					sp := syntax.Span{Start: idx, End: idx + len("SECOND")}
					out = append(out, Finding{
						RuleID:   "varying-choices",
						Category: "expr",
						Severity: SeverityPrompt,
						Span:     sp,
						Choices: []Choice{
							{Key: ChoiceV8, Label: "v8", Edits: []Edit{{Span: sp, NewText: "TWO"}}},
						},
					})
				}
				return out
			},
		}

		var promptOut bytes.Buffer
		tp := NewTerminalPrompter(strings.NewReader("1a\n1\n"), &promptOut)
		prompts := 0
		eng, err := NewEngine(NewRegistry(varyingRule), Options{Verify: true}, ModeAsk, func(f string, d *syntax.Document, fn Finding) (Decision, error) {
			prompts++
			return tp.Prompt(f, d, fn)
		})
		if err != nil {
			t.Fatalf("NewEngine error: %v", err)
		}
		res, err := eng.Process("vary.html", []byte("FIRST SECOND"))
		if err != nil {
			t.Fatalf("Process error: %v", err)
		}
		if string(res.Rewritten) != "ONE TWO" || prompts != 2 {
			t.Errorf("got %q with %d prompts, want %q with 2 prompts", string(res.Rewritten), prompts, "ONE TWO")
		}
	})

	t.Run("quit mid-file rolls back earlier auto and prompt edits transactionally", func(t *testing.T) {
		t.Parallel()
		reg := NewRegistry(makeTestAndOrAutoRule(), makeTestSafeNotLastRule())
		var promptOut bytes.Buffer
		tp := NewTerminalPrompter(strings.NewReader("1\nq\n"), &promptOut)

		eng, err := NewEngine(reg, Options{Verify: true}, ModeAsk, tp.Prompt)
		if err != nil {
			t.Fatalf("NewEngine error: %v", err)
		}

		orig := []byte("{{ a and b or c }} {{ x|safe|upper }} {{ y|safe|upper }}")
		res, err := eng.Process("abort.html", orig)
		if err != nil {
			t.Fatalf("Process error: %v", err)
		}
		if !res.Aborted {
			t.Errorf("Aborted = false, want true")
		}
		if res.Changed {
			t.Errorf("Changed = true, want false on abort")
		}
		if !bytes.Equal(res.Rewritten, orig) {
			t.Errorf("Rewritten = %q, want original %q", string(res.Rewritten), string(orig))
		}
		if len(res.Applied) != 0 {
			t.Errorf("Applied = %+v, want empty on abort", res.Applied)
		}
	})
}

// TestEngine_MultiPassConflictConvergence verifies that genuinely conflicting
// edits defer cleanly to a subsequent re-parse pass, converge without
// duplicating warnings, and terminate under maxPasses when conflicts persist.
func TestEngine_MultiPassConflictConvergence(t *testing.T) {
	t.Parallel()

	t.Run("overlapping edits converge across two passes without duplicate warnings", func(t *testing.T) {
		t.Parallel()
		outerRule := Rule{
			ID:       "outer-rewrite",
			Category: "tag",
			Severity: SeverityAuto,
			Check: func(doc *syntax.Document, _ Options) []Finding {
				idx := bytes.Index(doc.Source, []byte("OLD_WRAP(inner)"))
				if idx < 0 {
					return nil
				}
				sp := syntax.Span{Start: idx, End: idx + len("OLD_WRAP(inner)")}
				return []Finding{{
					RuleID:    "outer-rewrite",
					Category:  "tag",
					Severity:  SeverityAuto,
					Span:      sp,
					Summary:   "Rewrite outer call.",
					AutoEdits: []Edit{{Span: sp, NewText: "NEW_WRAP(inner)"}},
				}}
			},
		}
		innerRule := Rule{
			ID:       "inner-rewrite",
			Category: "expr",
			Severity: SeverityAuto,
			Check: func(doc *syntax.Document, _ Options) []Finding {
				idx := bytes.Index(doc.Source, []byte("inner"))
				if idx < 0 {
					return nil
				}
				sp := syntax.Span{Start: idx, End: idx + len("inner")}
				return []Finding{{
					RuleID:    "inner-rewrite",
					Category:  "expr",
					Severity:  SeverityAuto,
					Span:      sp,
					Summary:   "Rewrite inner identifier.",
					AutoEdits: []Edit{{Span: sp, NewText: "updated"}},
				}}
			},
		}
		warnRule := Rule{
			ID:       "once-warn",
			Category: "tag",
			Severity: SeverityWarn,
			Check: func(_ *syntax.Document, _ Options) []Finding {
				return []Finding{{
					RuleID:   "once-warn",
					Category: "tag",
					Severity: SeverityWarn,
					Span:     syntax.Span{Start: 0, End: 1},
					Summary:  "Advisory.",
				}}
			},
		}

		eng, err := NewEngine(NewRegistry(outerRule, innerRule, warnRule), Options{IncludeWarnings: true, Verify: true}, ModeCompat, nil)
		if err != nil {
			t.Fatalf("NewEngine error: %v", err)
		}

		res, err := eng.Process("conv.html", []byte("{{ OLD_WRAP(inner) }}"))
		if err != nil {
			t.Fatalf("Process error: %v", err)
		}
		const want = "{{ NEW_WRAP(updated) }}"
		if string(res.Rewritten) != want {
			t.Errorf("Rewritten = %q, want %q", string(res.Rewritten), want)
		}
		if len(res.Warnings) != 1 {
			t.Errorf("Warnings count = %d, want 1 (no duplicates across passes)", len(res.Warnings))
		}
		if len(res.Applied) != 2 {
			t.Errorf("Applied count = %d, want 2", len(res.Applied))
		}
	})

	t.Run("VerifyV8 rejects rule producing broken v8 syntax", func(t *testing.T) {
		t.Parallel()
		brokenRule := Rule{
			ID:       "broken-rule",
			Category: "syntax",
			Severity: SeverityAuto,
			Check: func(doc *syntax.Document, _ Options) []Finding {
				return []Finding{{
					RuleID:    "broken-rule",
					Category:  "syntax",
					Severity:  SeverityAuto,
					Span:      syntax.Span{Start: 0, End: len(doc.Source)},
					Summary:   "Intentionally emits invalid v8.",
					AutoEdits: []Edit{{Span: syntax.Span{Start: 0, End: len(doc.Source)}, NewText: "{% filter %}bad{% endfilter %}"}},
				}}
			},
		}

		eng, err := NewEngine(NewRegistry(brokenRule), Options{Verify: true}, ModeCompat, nil)
		if err != nil {
			t.Fatalf("NewEngine error: %v", err)
		}
		if _, err := eng.Process("bad.html", []byte("{{ ok }}")); err == nil {
			t.Fatal("Process succeeded on invalid v8 rewrite, want verification error")
		}
	})
}
