package fix

import (
	"fmt"
	"slices"
	"strings"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

// Version identifies the source pongo2 version being migrated to v8.
type Version uint8

const (
	// VersionV6 targets templates written for pongo2 v6.0.x.
	VersionV6 Version = iota + 1
	// VersionV6_1 targets templates written for pongo2 v6.1.x.
	VersionV6_1
)

// ParseVersion parses a CLI -from version flag value ("v6", "v6.0", "v6.0.0",
// "v6.1", "v6.1.0", with or without a leading "v").
func ParseVersion(s string) (Version, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "v6", "v6.0", "v6.0.0", "6", "6.0", "6.0.0":
		return VersionV6, nil
	case "v6.1", "v6.1.0", "6.1", "6.1.0":
		return VersionV6_1, nil
	default:
		return 0, fmt.Errorf("unknown source version %q (expected v6 or v6.1)", s)
	}
}

// String returns the canonical short version label ("v6" or "v6.1").
func (v Version) String() string {
	switch v {
	case VersionV6:
		return "v6"
	case VersionV6_1:
		return "v6.1"
	default:
		return "invalid"
	}
}

// Severity classifies whether a finding can be applied automatically, requires
// a choice between migration strategies, or is diagnostic-only.
type Severity uint8

const (
	// SeverityAuto marks unambiguous lossless rewrites and v8 syntax repairs.
	SeverityAuto Severity = iota + 1
	// SeverityPrompt marks ambiguous rewrites requiring a choice or resolution mode.
	SeverityPrompt
	// SeverityWarn marks advisory diagnostics with no automatic rewrite.
	SeverityWarn
)

// String returns the lowercase severity label ("auto", "prompt", or "warn").
func (s Severity) String() string {
	switch s {
	case SeverityAuto:
		return "auto"
	case SeverityPrompt:
		return "prompt"
	case SeverityWarn:
		return "warn"
	default:
		return "invalid"
	}
}

// ChoiceKey stably identifies a resolution option on a [SeverityPrompt]
// finding for non-interactive [-mode] selection and rule-scoped "apply to all".
type ChoiceKey string

const (
	// ChoiceCompat preserves pongo2 v6 rendering semantics as closely as possible.
	ChoiceCompat ChoiceKey = "compat"
	// ChoiceV8 adopts idiomatic or security-hardened pongo2 v8 behavior.
	ChoiceV8 ChoiceKey = "v8"
	// ChoiceSkip leaves the occurrence unchanged.
	ChoiceSkip ChoiceKey = "skip"
	// ChoiceCompatFloat preserves v6 floating-point semantics where integer and float differ.
	ChoiceCompatFloat ChoiceKey = "compat-float"
	// ChoiceCompatInt preserves v6 integer coercion when float coercion is the primary compat choice.
	ChoiceCompatInt ChoiceKey = "compat-int"
	// ChoiceEscapeAll escapes all values explicitly instead of selectively marking safe.
	ChoiceEscapeAll ChoiceKey = "escape-all"
	// ChoiceMoveBeforeElse moves a misplaced elif clause ahead of the else branch.
	ChoiceMoveBeforeElse ChoiceKey = "move-before-else"
)

// Choice represents one selectable rewrite option on a [SeverityPrompt] finding.
type Choice struct {
	// Key identifies the option for -mode resolution and cross-file "apply to all".
	Key ChoiceKey
	// Label is the concise single-line menu label displayed in interactive prompts.
	Label string
	// Description is an optional secondary explanation of the choice's effect.
	Description string
	// Edits holds the surgical edits applied when this choice is selected (may be empty).
	Edits []Edit
}

// Finding represents a single migration diagnostic or rewrite candidate emitted
// by a [Rule] for one occurrence in a [syntax.Document].
type Finding struct {
	// RuleID is the unique kebab-case identifier of the emitting rule.
	RuleID string
	// Category groups related rules (for example "syntax", "expr", "escape", "filter", "tag", "whitespace").
	Category string
	// Severity determines whether the finding auto-applies, prompts, or warns.
	Severity Severity
	// Span highlights the source bytes reported in file:line:col and prompt carets.
	Span syntax.Span
	// Pos is the 1-based line and UTF-8 rune column of Span.Start in the pass
	// where the finding was collected (populated by Engine.Process).
	Pos syntax.Pos
	// Summary is a concise one- or two-line explanation of the v6-to-v8 change.
	Summary string
	// LongHelp provides extended migration guidance displayed on "?" in interactive prompts.
	LongHelp string
	// AutoEdits holds the surgical edits applied when Severity is SeverityAuto.
	AutoEdits []Edit
	// Choices lists the available rewrite options when Severity is SeverityPrompt.
	Choices []Choice
	// deferToInner causes Engine to process findings nested inside Span before
	// this finding so inner expression rewrites settle before tag-level wrappers.
	deferToInner bool
}

// Options configures template environment assumptions, rule filtering, and
// verification behavior for [Registry.Select] and [Engine.Process].
type Options struct {
	// From selects the source pongo2 version being migrated (defaults to VersionV6 if zero).
	From Version
	// Autoescape sets the initial HTML autoescaping assumption outside {% autoescape %} tags.
	Autoescape bool
	// TrimBlocks enables rules affected by pongo2's Options.TrimBlocks behavior changes.
	TrimBlocks bool
	// LStripBlocks enables rules affected by pongo2's Options.LStripBlocks behavior changes.
	LStripBlocks bool
	// OnlyRules restricts execution to these rule IDs or category names when non-empty.
	OnlyRules []string
	// ExcludeRules disables these rule IDs or category names, taking precedence over OnlyRules.
	ExcludeRules []string
	// IncludeWarnings controls whether SeverityWarn findings are collected into Result.Warnings.
	IncludeWarnings bool
	// Verify re-parses rewritten templates with VerifyV8 before accepting changes.
	Verify bool
	// CheckOnly records unresolved prompts in Result.PendingPrompts instead of prompting interactively.
	CheckOnly bool
}

// Rule is a pure migration check registered in a [Registry].
// Check must not mutate doc or perform I/O.
type Rule struct {
	// ID is the unique kebab-case rule identifier used by -rules and -exclude.
	ID string
	// Category is the rule group name (also accepted by -rules and -exclude).
	Category string
	// Severity is the primary classification advertised by -list-rules.
	Severity Severity
	// MinFrom is the earliest source version to which this rule applies (0 means no lower bound).
	MinFrom Version
	// MaxFrom is the latest source version to which this rule applies (0 means no upper bound).
	MaxFrom Version
	// Summary is the single-line description printed by -list-rules.
	Summary string
	// Check inspects doc under opts and returns any findings discovered.
	Check func(doc *syntax.Document, opts Options) []Finding
}

// Registry stores an ordered set of migration rules and resolves rule filters.
type Registry struct {
	rules []Rule
}

// NewRegistry returns a Registry containing a defensive copy of rules.
func NewRegistry(rules ...Rule) *Registry {
	return &Registry{
		rules: slices.Clone(rules),
	}
}

// DefaultRegistry returns a Registry preloaded with all built-in migration rules.
func DefaultRegistry() *Registry {
	return NewRegistry(allBuiltinRules()...)
}

// Rules returns a defensive copy of every rule registered in r in registration order.
func (r *Registry) Rules() []Rule {
	if r == nil {
		return nil
	}
	return slices.Clone(r.rules)
}

// Select validates opts.OnlyRules and opts.ExcludeRules against known rule IDs
// and category names, then returns the subset of rules applicable to opts.From.
// Unknown rule or category names return an actionable error.
func (r *Registry) Select(opts Options) ([]Rule, error) {
	if r == nil {
		if len(opts.OnlyRules) > 0 {
			return nil, fmt.Errorf("unknown rule or category %q", opts.OnlyRules[0])
		}
		if len(opts.ExcludeRules) > 0 {
			return nil, fmt.Errorf("unknown rule or category %q", opts.ExcludeRules[0])
		}
		return nil, nil
	}

	knownIDs := make(map[string]bool, len(r.rules))
	knownCats := make(map[string]bool)
	for _, rule := range r.rules {
		if rule.ID != "" {
			knownIDs[rule.ID] = true
		}
		if rule.Category != "" {
			knownCats[rule.Category] = true
		}
	}

	onlySet, err := buildFilterSet(opts.OnlyRules, knownIDs, knownCats)
	if err != nil {
		return nil, err
	}
	excludeSet, err := buildFilterSet(opts.ExcludeRules, knownIDs, knownCats)
	if err != nil {
		return nil, err
	}

	from := opts.From
	if from == 0 {
		from = VersionV6
	}

	var selected []Rule
	for _, rule := range r.rules {
		if !ruleMatchesVersion(rule, from) {
			continue
		}
		if len(onlySet) > 0 && !onlySet[rule.ID] && !onlySet[rule.Category] {
			continue
		}
		if excludeSet[rule.ID] || excludeSet[rule.Category] {
			continue
		}
		selected = append(selected, rule)
	}
	return selected, nil
}

func buildFilterSet(names []string, knownIDs, knownCats map[string]bool) (map[string]bool, error) {
	if len(names) == 0 {
		return nil, nil
	}
	set := make(map[string]bool, len(names))
	for _, raw := range names {
		name := strings.TrimSpace(raw)
		if name == "" || (!knownIDs[name] && !knownCats[name]) {
			return nil, fmt.Errorf("unknown rule or category %q", raw)
		}
		set[name] = true
	}
	return set, nil
}

func ruleMatchesVersion(rule Rule, from Version) bool {
	if rule.MinFrom != 0 && from < rule.MinFrom {
		return false
	}
	if rule.MaxFrom != 0 && from > rule.MaxFrom {
		return false
	}
	return true
}
