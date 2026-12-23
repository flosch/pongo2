package fix

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

// maxPasses limits how often a file is rewritten; each pass resolves at least
// one more level of nested findings.
const maxPasses = 100

// ErrPromptRequired is returned when [Engine.Process] encounters a
// [SeverityPrompt] finding under [ModeAsk] without [Options.CheckOnly] and no
// [PromptFunc] was provided.
var ErrPromptRequired = errors.New("interactive prompt required")

// AppliedFinding summarizes one automatic or user-resolved finding whose
// decision was accepted by [Engine.Process].
type AppliedFinding struct {
	// RuleID is the identifier of the rule that emitted the finding.
	RuleID string
	// Category is the rule category (for example "syntax", "expr", or "escape").
	Category string
	// Severity is the original finding severity (SeverityAuto or SeverityPrompt).
	Severity Severity
	// ChoiceKey is the resolved choice key for prompt findings, or empty for auto findings.
	ChoiceKey ChoiceKey
	// Pos is the 1-based line and UTF-8 rune column of the finding in the pass where it applied.
	Pos syntax.Pos
	// Summary is the concise explanation of the applied migration change.
	Summary string
}

// Result captures the complete outcome of processing a single template through
// [Engine.Process].
type Result struct {
	// Filename is the template path or label supplied to Engine.Process.
	Filename string
	// Original is a copy of the original input template bytes.
	Original []byte
	// Rewritten is the final rewritten template bytes (equal to Original when unchanged or aborted).
	Rewritten []byte
	// Changed reports whether Rewritten differs byte-for-byte from Original.
	Changed bool
	// Aborted reports whether processing stopped early due to an interactive quit or EOF.
	Aborted bool
	// Applied lists every automatic and prompt finding accepted during processing.
	Applied []AppliedFinding
	// Warnings holds advisory SeverityWarn findings when Options.IncludeWarnings is true,
	// and always a note if the engine gave up with findings left.
	Warnings []Finding
	// SkippedPrompts holds SeverityPrompt findings skipped by mode or interactive choice.
	SkippedPrompts []Finding
	// PendingPrompts holds unresolved SeverityPrompt findings collected when Options.CheckOnly is true.
	PendingPrompts []Finding
}

// Engine orchestrates rule execution, conflict-safe multi-pass editing,
// interactive or mode-based prompt resolution, and optional v8 verification.
//
// An Engine retains rule-scoped remembered prompt decisions across sequential
// [Engine.Process] calls so "apply to all" carries across files. It is not
// safe for concurrent use without external synchronization.
type Engine struct {
	rules    []Rule
	opts     Options
	mode     Mode
	prompt   PromptFunc
	remember map[string]ChoiceKey
}

// NewEngine validates mode and rule filters in opts and returns an [Engine]
// backed by reg (or [DefaultRegistry] when reg is nil). A zero mode defaults
// to [ModeAsk] and a zero opts.From defaults to [VersionV6].
func NewEngine(reg *Registry, opts Options, mode Mode, prompt PromptFunc) (*Engine, error) {
	if reg == nil {
		reg = DefaultRegistry()
	}

	if mode == 0 {
		mode = ModeAsk
	}
	switch mode {
	case ModeAsk, ModeCompat, ModeV8, ModeSafe:
	default:
		return nil, fmt.Errorf("invalid resolution mode %d", mode)
	}

	if opts.From == 0 {
		opts.From = VersionV6
	}

	selected, err := reg.Select(opts)
	if err != nil {
		return nil, err
	}

	return &Engine{
		rules:    selected,
		opts:     opts,
		mode:     mode,
		prompt:   prompt,
		remember: make(map[string]ChoiceKey),
	}, nil
}

type skipKey struct {
	ruleID string
	text   string
	span   syntax.Span
}

type orderedFinding struct {
	finding   Finding
	ruleOrder int
}

type passOutcome struct {
	edits            editSet
	applied          []AppliedFinding
	warnings         []Finding
	skipped          []Finding
	pending          []Finding
	deferred         bool
	aborted          bool
	hasUnfixedSyntax bool
}

// Process parses src, runs all selected rules, resolves automatic and prompt
// findings across convergence passes (for conflicting or cascading rewrites), and optionally verifies rewritten templates with
// [VerifyV8].
//
// If an interactive prompt returns [DecisionQuit], Process aborts the file
// transactionally and returns Aborted=true, Changed=false, and Rewritten equal
// to Original without mutating src.
func (e *Engine) Process(filename string, src []byte) (Result, error) {
	orig := bytes.Clone(src)
	current := bytes.Clone(src)

	res := Result{
		Filename:  filename,
		Original:  orig,
		Rewritten: orig,
	}

	// Track per-file interactive decisions and already-recorded no-op choices
	// keyed by (ruleID, text, translated span) so convergence passes neither
	// re-prompt skipped occurrences nor duplicate no-op AppliedFinding entries.
	fileNoOp := make(map[skipKey]Decision)
	recordedNoOp := make(map[skipKey]bool)
	finalHasUnfixedSyntax := false
	converged := false

	for pass := range maxPasses {
		doc, err := syntax.Parse(filename, current)
		if err != nil {
			return Result{}, fmt.Errorf("parse %s: %w", filename, err)
		}

		outcome, err := e.runPass(filename, doc, pass, fileNoOp, recordedNoOp)
		if err != nil {
			return Result{}, err
		}
		if outcome.aborted {
			return Result{
				Filename:  filename,
				Original:  orig,
				Rewritten: orig,
				Changed:   false,
				Aborted:   true,
			}, nil
		}

		res.Warnings = outcome.warnings
		res.SkippedPrompts = outcome.skipped
		res.PendingPrompts = outcome.pending
		finalHasUnfixedSyntax = outcome.hasUnfixedSyntax
		res.Applied = append(res.Applied, outcome.applied...)

		if len(outcome.edits.all) == 0 {
			converged = true
			break
		}

		next, err := ApplyEdits(current, outcome.edits.all)
		if err != nil {
			return Result{}, fmt.Errorf("apply edits to %s: %w", filename, err)
		}
		sortedEdits := slices.Clone(outcome.edits.all)
		slices.SortStableFunc(sortedEdits, compareEdits)
		fileNoOp = translateSkipMap(fileNoOp, sortedEdits)
		recordedNoOp = translateSkipMap(recordedNoOp, sortedEdits)
		current = next
	}

	res.Rewritten = current
	res.Changed = !bytes.Equal(orig, current)
	if !converged {
		res.Warnings = append(res.Warnings, Finding{
			RuleID:   "incomplete",
			Category: categorySyntax,
			Severity: SeverityWarn,
			Pos:      syntax.Pos{Line: 1, Col: 1},
			Summary:  fmt.Sprintf("Stopped after %d passes, findings may be left; run the command again on the result.", maxPasses),
		})
	}

	if res.Changed && e.opts.Verify {
		if err := VerifyV8(filename, current); err != nil {
			if !e.allowPreexistingVerifyFailure(filename, orig, current, finalHasUnfixedSyntax) {
				return Result{}, fmt.Errorf("rewrite produced invalid v8 template %s: %w", filename, err)
			}
			if e.opts.IncludeWarnings {
				res.Warnings = append(res.Warnings, Finding{
					RuleID:   "verify-v8",
					Category: categorySyntax,
					Severity: SeverityWarn,
					Pos:      syntax.Pos{Line: 1, Col: 1},
					Summary:  fmt.Sprintf("Rewritten template still has pre-existing v8 syntax error(s) from unfixed/skipped syntax findings: %v", err),
				})
			}
		}
	}

	return res, nil
}

func (e *Engine) allowPreexistingVerifyFailure(
	filename string,
	orig, current []byte,
	hasUnfixedSyntax bool,
) bool {
	if _, err := syntax.Parse(filename, current); err != nil {
		return false
	}
	if _, err := syntax.ParseStrictV8(filename, orig); err == nil {
		return false
	}
	return hasUnfixedSyntax || len(e.opts.OnlyRules) > 0 || len(e.opts.ExcludeRules) > 0
}

func (e *Engine) runPass(
	filename string,
	doc *syntax.Document,
	pass int,
	fileNoOp map[skipKey]Decision,
	recordedNoOp map[skipKey]bool,
) (passOutcome, error) {
	findings := orderDeferredWrappers(e.collectFindings(doc))

	var out passOutcome
	for _, finding := range findings {
		switch finding.Severity {
		case SeverityWarn:
			if finding.Category == categorySyntax {
				out.hasUnfixedSyntax = true
			}
			if e.opts.IncludeWarnings {
				out.warnings = append(out.warnings, finding)
			}
		case SeverityAuto:
			e.handleAutoFinding(doc, finding, &out)
		case SeverityPrompt:
			if err := e.handlePromptFinding(filename, doc, finding, pass, fileNoOp, recordedNoOp, &out); err != nil {
				return passOutcome{}, err
			}
			if out.aborted {
				return out, nil
			}
		default:
		}
	}
	return out, nil
}

func (e *Engine) collectFindings(doc *syntax.Document) []Finding {
	var ordered []orderedFinding
	for ruleIdx, rule := range e.rules {
		if rule.Check == nil {
			continue
		}
		for _, f := range rule.Check(doc, e.opts) {
			f.Pos = doc.Lines.Pos(f.Span.Start)
			ordered = append(ordered, orderedFinding{
				finding:   f,
				ruleOrder: ruleIdx,
			})
		}
	}
	slices.SortStableFunc(ordered, compareOrderedFindings)
	findings := make([]Finding, len(ordered))
	for i := range ordered {
		findings[i] = ordered[i].finding
	}
	return findings
}

func compareOrderedFindings(a, b orderedFinding) int {
	if c := cmp.Compare(a.finding.Span.Start, b.finding.Span.Start); c != 0 {
		return c
	}
	// Longer (enclosing) spans run before shorter inner prefixes at the same
	// start offset (e.g. unary-minus-filter before inner add-filter).
	if c := cmp.Compare(b.finding.Span.End, a.finding.Span.End); c != 0 {
		return c
	}
	return cmp.Compare(a.ruleOrder, b.ruleOrder)
}

// orderDeferredWrappers reorders findings marked deferToInner immediately after
// any nested findings contained within their Span while preserving top-to-bottom
// file order relative to all subsequent findings.
func orderDeferredWrappers(findings []Finding) []Finding {
	hasDeferred := false
	for i := range findings {
		if findings[i].deferToInner {
			hasDeferred = true
			break
		}
	}
	if !hasDeferred {
		return findings
	}

	out := make([]Finding, 0, len(findings))
	var stack []Finding
	for _, f := range findings {
		for len(stack) > 0 && f.Span.Start >= stack[len(stack)-1].Span.End {
			out = append(out, stack[len(stack)-1])
			stack = stack[:len(stack)-1]
		}
		if f.deferToInner {
			stack = append(stack, f)
			continue
		}
		out = append(out, f)
	}
	for len(stack) > 0 {
		out = append(out, stack[len(stack)-1])
		stack = stack[:len(stack)-1]
	}
	return out
}

func (e *Engine) handleAutoFinding(doc *syntax.Document, finding Finding, out *passOutcome) {
	if len(finding.AutoEdits) == 0 {
		return
	}
	if out.edits.conflicts(finding.AutoEdits) {
		out.deferred = true
		return
	}
	pos := finding.Pos
	if pos.Line == 0 {
		pos = doc.Lines.Pos(finding.Span.Start)
	}
	out.edits.add(finding.AutoEdits)
	out.applied = append(out.applied, AppliedFinding{
		RuleID:   finding.RuleID,
		Category: finding.Category,
		Severity: finding.Severity,
		Pos:      pos,
		Summary:  finding.Summary,
	})
}

func (e *Engine) handlePromptFinding(
	filename string,
	doc *syntax.Document,
	finding Finding,
	pass int,
	fileNoOp map[skipKey]Decision,
	recordedNoOp map[skipKey]bool,
	out *passOutcome,
) error {
	switch e.mode {
	case ModeSafe:
		out.skipped = append(out.skipped, finding)
		if finding.Category == categorySyntax {
			out.hasUnfixedSyntax = true
		}
		return nil
	case ModeCompat:
		ch, ok := selectCompatChoice(finding.Choices)
		if !ok {
			out.skipped = append(out.skipped, finding)
			if finding.Category == categorySyntax {
				out.hasUnfixedSyntax = true
			}
			return nil
		}
		queueChoice(doc, finding, ch, recordedNoOp, out)
		return nil
	case ModeV8:
		ch, ok := selectV8Choice(finding.Choices)
		if !ok && finding.Category == categorySyntax {
			ch, ok = selectCompatChoice(finding.Choices)
		}
		if !ok {
			out.skipped = append(out.skipped, finding)
			if finding.Category == categorySyntax {
				out.hasUnfixedSyntax = true
			}
			return nil
		}
		queueChoice(doc, finding, ch, recordedNoOp, out)
		return nil
	case ModeAsk:
		return e.handleAskPrompt(filename, doc, finding, pass, fileNoOp, recordedNoOp, out)
	default:
		return fmt.Errorf("invalid resolution mode %d", e.mode)
	}
}

func (e *Engine) handleAskPrompt(
	filename string,
	doc *syntax.Document,
	finding Finding,
	pass int,
	fileNoOp map[skipKey]Decision,
	recordedNoOp map[skipKey]bool,
	out *passOutcome,
) error {
	if findingConflictsWithPending(finding, &out.edits) {
		out.deferred = true
		return nil
	}

	if ch, isSkip, matched := e.resolveRemembered(finding); matched {
		if isSkip {
			out.skipped = append(out.skipped, finding)
			if finding.Category == categorySyntax {
				out.hasUnfixedSyntax = true
			}
			return nil
		}
		queueChoice(doc, finding, ch, recordedNoOp, out)
		return nil
	}

	key := makeSkipKey(doc.Source, finding)
	if pass > 0 {
		if prev, ok := fileNoOp[key]; ok {
			return applyAskDecision(doc, finding, prev, recordedNoOp, out)
		}
	}

	if e.opts.CheckOnly {
		out.pending = append(out.pending, finding)
		if finding.Category == categorySyntax {
			out.hasUnfixedSyntax = true
		}
		return nil
	}

	if e.prompt == nil {
		return fmt.Errorf("interactive prompt required for [%s] on non-terminal stdin; re-run with -mode=compat, -mode=v8, or -mode=safe: %w",
			finding.RuleID, ErrPromptRequired)
	}

	dec, err := e.prompt(filename, doc, finding)
	if err != nil {
		return fmt.Errorf("prompt for [%s]: %w", finding.RuleID, err)
	}

	if dec.Kind == DecisionSkip {
		if dec.Remember {
			e.remember[finding.RuleID] = ChoiceSkip
		} else {
			fileNoOp[key] = dec
		}
	}
	if dec.Kind == DecisionApply {
		if dec.Remember && dec.Choice.Key != "" {
			e.remember[finding.RuleID] = dec.Choice.Key
		}
		if len(dec.Choice.Edits) == 0 && !dec.Remember {
			fileNoOp[key] = dec
		}
	}

	return applyAskDecision(doc, finding, dec, recordedNoOp, out)
}

func applyAskDecision(
	doc *syntax.Document,
	finding Finding,
	dec Decision,
	recordedNoOp map[skipKey]bool,
	out *passOutcome,
) error {
	switch dec.Kind {
	case DecisionQuit:
		out.aborted = true
		return nil
	case DecisionSkip:
		out.skipped = append(out.skipped, finding)
		if finding.Category == categorySyntax {
			out.hasUnfixedSyntax = true
		}
		return nil
	case DecisionApply:
		queueChoice(doc, finding, dec.Choice, recordedNoOp, out)
		return nil
	default:
		return fmt.Errorf("invalid prompt decision kind %d", dec.Kind)
	}
}

func (e *Engine) resolveRemembered(finding Finding) (Choice, bool, bool) {
	key, ok := e.remember[finding.RuleID]
	if !ok {
		return Choice{}, false, false
	}
	if key == ChoiceSkip {
		return Choice{}, true, true
	}
	for _, ch := range finding.Choices {
		if ch.Key == key {
			return ch, false, true
		}
	}
	return Choice{}, false, false
}

func queueChoice(
	doc *syntax.Document,
	finding Finding,
	ch Choice,
	recordedNoOp map[skipKey]bool,
	out *passOutcome,
) {
	if len(ch.Edits) > 0 {
		if out.edits.conflicts(ch.Edits) {
			out.deferred = true
			return
		}
		pos := finding.Pos
		if pos.Line == 0 {
			pos = doc.Lines.Pos(finding.Span.Start)
		}
		out.edits.add(ch.Edits)
		out.applied = append(out.applied, AppliedFinding{
			RuleID:    finding.RuleID,
			Category:  finding.Category,
			Severity:  finding.Severity,
			ChoiceKey: ch.Key,
			Pos:       pos,
			Summary:   finding.Summary,
		})
		return
	}

	if spanTouchesAccepted(finding.Span, &out.edits) {
		out.deferred = true
		return
	}
	key := makeSkipKey(doc.Source, finding)
	if recordedNoOp[key] {
		return
	}
	recordedNoOp[key] = true
	pos := finding.Pos
	if pos.Line == 0 {
		pos = doc.Lines.Pos(finding.Span.Start)
	}
	out.applied = append(out.applied, AppliedFinding{
		RuleID:    finding.RuleID,
		Category:  finding.Category,
		Severity:  finding.Severity,
		ChoiceKey: ch.Key,
		Pos:       pos,
		Summary:   finding.Summary,
	})
}

func selectCompatChoice(choices []Choice) (Choice, bool) {
	if len(choices) == 0 {
		return Choice{}, false
	}
	for _, ch := range choices {
		if ch.Key == ChoiceCompat {
			return ch, true
		}
	}
	return choices[0], true
}

func selectV8Choice(choices []Choice) (Choice, bool) {
	for _, ch := range choices {
		if ch.Key == ChoiceV8 {
			return ch, true
		}
	}
	return Choice{}, false
}

func findingConflictsWithPending(finding Finding, accepted *editSet) bool {
	if len(accepted.all) == 0 {
		return false
	}
	if spanTouchesAccepted(finding.Span, accepted) {
		return true
	}
	for _, ch := range finding.Choices {
		if len(ch.Edits) > 0 && accepted.conflicts(ch.Edits) {
			return true
		}
	}
	return false
}

func spanTouchesAccepted(sp syntax.Span, accepted *editSet) bool {
	for e := range accepted.near(sp) {
		if !e.Span.IsEmpty() && e.Span.Overlaps(sp) {
			return true
		}
		if e.Span.IsEmpty() && e.Span.Start > sp.Start && e.Span.Start < sp.End {
			return true
		}
		if guardSpanConflict(e.GuardSpan, sp) {
			return true
		}
	}
	return false
}

func makeSkipKey(src []byte, finding Finding) skipKey {
	return skipKey{
		ruleID: finding.RuleID,
		text:   spanText(src, finding.Span),
		span:   finding.Span,
	}
}

// translateSkipMap moves the keys of m to their positions after sortedEdits and
// drops those whose text was edited.
func translateSkipMap[V any](m map[skipKey]V, sortedEdits []Edit) map[skipKey]V {
	if len(m) == 0 {
		return m
	}
	// shifts[i] is by how much the first i edits move the text after them.
	shifts := make([]int, len(sortedEdits)+1)
	for i, e := range sortedEdits {
		shifts[i+1] = shifts[i] + len(e.NewText) - e.Span.Len()
	}
	next := make(map[skipKey]V, len(m))
	for k, v := range m {
		before := sort.Search(len(sortedEdits), func(i int) bool { return sortedEdits[i].Span.End > k.span.Start })
		if before < len(sortedEdits) && sortedEdits[before].Span.Start < k.span.End {
			continue
		}
		k.span.Start += shifts[before]
		k.span.End += shifts[before]
		next[k] = v
	}
	return next
}

func spanText(src []byte, span syntax.Span) string {
	if span.Start < 0 || span.End < span.Start || span.End > len(src) {
		return ""
	}
	return string(span.Slice(src))
}
