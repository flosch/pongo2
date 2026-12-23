package fix

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"iter"
	"slices"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

var (
	// ErrOverlappingEdit reports that two edits touch overlapping source bytes
	// or that an insertion falls strictly inside a non-empty replacement span.
	ErrOverlappingEdit = errors.New("overlapping source edits")
	// ErrInvalidSpan reports an edit span whose offsets fall outside [0, len(src)]
	// or whose End precedes Start.
	ErrInvalidSpan = errors.New("invalid edit span")
)

// InsertSide classifies how an [Edit] attaches to its owning [Edit.Scope] when
// multiple edits share the same starting byte offset.
type InsertSide uint8

const (
	// SideReplace represents a non-empty span replacement [Start, End) or a
	// neutral zero-width insertion between neighboring spans.
	SideReplace InsertSide = iota + 1
	// SideClose represents a zero-width closing suffix attached to Scope.End
	// (for example ")", "|safe", or "{% endwith %}").
	SideClose
	// SideOpen represents a zero-width opening prefix attached to Scope.Start
	// (for example "(" or "{% with ... %}").
	SideOpen
)

// String returns a human-readable label for the insertion side.
func (s InsertSide) String() string {
	switch s {
	case SideReplace:
		return "replace"
	case SideClose:
		return "close"
	case SideOpen:
		return "open"
	default:
		return "invalid"
	}
}

// EditLayer orders concentric edits that attach at the same byte offset, from
// innermost expression rewrites to outermost statement wrappers.
type EditLayer uint8

const (
	// LayerExpr is the innermost layer for expression-level edits such as
	// parentheses, filter chains, and operators.
	LayerExpr EditLayer = iota + 1
	// LayerTag is the middle layer for tag keyword and delimiter rewrites.
	LayerTag
	// LayerTagWrapper is the outermost layer for wrapping an entire {{ ... }}
	// or {% ... %} node with enclosing tags.
	LayerTagWrapper
)

// String returns a human-readable label for the edit layer.
func (l EditLayer) String() string {
	switch l {
	case LayerExpr:
		return "expr"
	case LayerTag:
		return "tag"
	case LayerTagWrapper:
		return "tag-wrapper"
	default:
		return "invalid"
	}
}

// Edit describes a single surgical replacement or zero-width insertion over a
// template source buffer. When multiple zero-width edits share an offset,
// [ApplyEdits] orders them deterministically by Side, Layer, Scope length, and
// Order so nested rewrites compose in a single pass.
type Edit struct {
	// Span is the half-open byte interval [Start, End) in the original source.
	Span syntax.Span
	// NewText is the exact UTF-8 replacement text substituted for Span.
	NewText string
	// Scope is the owning AST node or expression span used to nest same-offset insertions.
	Scope syntax.Span
	// Side determines attachment order at shared offsets (defaults to SideReplace if zero).
	Side InsertSide
	// Layer separates concentric expression, tag, and wrapper edits (defaults to LayerExpr if zero).
	Layer EditLayer
	// Order is a stable tie-breaker preserving rule emission order when all other keys match.
	Order int
	// GuardSpan is an optional source byte range that must not be touched or
	// modified by another edit in the same pass (used when a rewrite copies or
	// regroups an interior expression and needs inner edits to settle first).
	GuardSpan syntax.Span
}

func normalizeSide(s InsertSide) InsertSide {
	if s == 0 {
		return SideReplace
	}
	return s
}

func normalizeLayer(l EditLayer) EditLayer {
	if l == 0 {
		return LayerExpr
	}
	return l
}

func sideRank(s InsertSide) int {
	switch normalizeSide(s) {
	case SideClose:
		return 0
	case SideReplace:
		return 1
	case SideOpen:
		return 2
	default:
		return 1
	}
}

// compareEdits defines a strict weak total order over edits so same-offset
// nested insertions compose predictably before any non-empty replacement at
// that offset:
//  1. Span.Start ascending.
//  2. Zero-width insertions before non-empty replacements at the same offset
//     so closing suffixes on a left neighbor and opening prefixes on a right
//     neighbor both emit before a replacement starting at that byte.
//  3. Among zero-width edits: SideClose before SideReplace before SideOpen.
//     - Two SideClose edits: innermost first (Layer asc, Scope.Len asc, Order asc).
//     - Two SideOpen edits: outermost first (Layer desc, Scope.Len desc, Order asc).
//     - Two SideReplace edits: Order asc.
//  4. Among non-empty edits: Span.End ascending, then Order ascending.
func compareEdits(a, b Edit) int {
	if c := cmp.Compare(a.Span.Start, b.Span.Start); c != 0 {
		return c
	}

	aEmpty := a.Span.IsEmpty()
	bEmpty := b.Span.IsEmpty()
	if aEmpty != bEmpty {
		if aEmpty {
			return -1
		}
		return 1
	}

	if !aEmpty {
		if c := cmp.Compare(a.Span.End, b.Span.End); c != 0 {
			return c
		}
		return cmp.Compare(a.Order, b.Order)
	}

	aSide := normalizeSide(a.Side)
	bSide := normalizeSide(b.Side)
	if c := cmp.Compare(sideRank(aSide), sideRank(bSide)); c != 0 {
		return c
	}

	switch aSide {
	case SideClose:
		if c := cmp.Compare(normalizeLayer(a.Layer), normalizeLayer(b.Layer)); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Scope.Len(), b.Scope.Len()); c != 0 {
			return c
		}
		return cmp.Compare(a.Order, b.Order)
	case SideOpen:
		if c := cmp.Compare(normalizeLayer(b.Layer), normalizeLayer(a.Layer)); c != 0 {
			return c
		}
		if c := cmp.Compare(b.Scope.Len(), a.Scope.Len()); c != 0 {
			return c
		}
		return cmp.Compare(a.Order, b.Order)
	case SideReplace:
		return cmp.Compare(a.Order, b.Order)
	default:
		return cmp.Compare(a.Order, b.Order)
	}
}

// ApplyEdits validates, sorts a defensive copy of edits, and applies them to
// src in a single linear pass, returning a newly allocated byte slice without
// mutating src or edits. It returns [ErrInvalidSpan] if any span is out of
// bounds or inverted, and [ErrOverlappingEdit] if any edits overlap.
func ApplyEdits(src []byte, edits []Edit) ([]byte, error) {
	if len(edits) == 0 {
		return bytes.Clone(src), nil
	}

	for _, e := range edits {
		if e.Span.Start < 0 || e.Span.End < e.Span.Start || e.Span.End > len(src) {
			return nil, fmt.Errorf("edit span [%d,%d) out of range [0,%d]: %w",
				e.Span.Start, e.Span.End, len(src), ErrInvalidSpan)
		}
	}

	sorted := slices.Clone(edits)
	slices.SortStableFunc(sorted, compareEdits)

	cursor := 0
	outLen := len(src)
	for _, e := range sorted {
		if e.Span.Start < cursor {
			return nil, fmt.Errorf("edit span [%d,%d) overlaps previous edit ending at %d: %w",
				e.Span.Start, e.Span.End, cursor, ErrOverlappingEdit)
		}
		outLen += len(e.NewText) - e.Span.Len()
		cursor = e.Span.End
	}

	out := make([]byte, 0, max(0, outLen))
	cursor = 0
	for _, e := range sorted {
		out = append(out, src[cursor:e.Span.Start]...)
		out = append(out, e.NewText...)
		cursor = e.Span.End
	}
	out = append(out, src[cursor:]...)
	return out, nil
}

// EditsConflict reports whether any edit in a conflicts with any edit in b.
// Two edits conflict when:
//   - their non-empty spans overlap,
//   - a zero-width insertion falls strictly inside the other edit's non-empty span,
//   - a SideOpen zero-width insertion sits at the start boundary of a non-empty
//     SideReplace edit (preventing prefix hijacking such as unary '-' vs '('), or
//   - either edit's non-empty GuardSpan is touched or overlapped by the other's Span.
func EditsConflict(a, b []Edit) bool {
	var accepted editSet
	accepted.add(a)
	return accepted.conflicts(b)
}

// editBucketBytes is the size of the source regions editSet indexes edits by.
const editBucketBytes = 64

// editSet is a list of edits that finds those near a source position fast.
type editSet struct {
	all     []Edit
	buckets map[int][]int // indexes of the edits that touch each region
}

// add appends edits to s.
func (s *editSet) add(edits []Edit) {
	if s.buckets == nil {
		s.buckets = make(map[int][]int)
	}
	for _, e := range edits {
		sp := e.extent()
		for b := sp.Start / editBucketBytes; b <= sp.End/editBucketBytes; b++ {
			s.buckets[b] = append(s.buckets[b], len(s.all))
		}
		s.all = append(s.all, e)
	}
}

// near returns at least all edits in s whose extent touches sp.
func (s *editSet) near(sp syntax.Span) iter.Seq[Edit] {
	first, last := sp.Start/editBucketBytes, sp.End/editBucketBytes
	if last-first >= len(s.all) {
		return slices.Values(s.all)
	}
	return func(yield func(Edit) bool) {
		for b := first; b <= last; b++ {
			for _, i := range s.buckets[b] {
				if !yield(s.all[i]) {
					return
				}
			}
		}
	}
}

// conflicts reports whether any of edits conflicts with one in s.
func (s *editSet) conflicts(edits []Edit) bool {
	for _, y := range edits {
		for x := range s.near(y.extent()) {
			if editsConflictPair(x, y) {
				return true
			}
		}
	}
	return false
}

// extent returns the source range that e changes or guards.
func (e Edit) extent() syntax.Span {
	sp := e.Span
	if !e.GuardSpan.IsEmpty() {
		sp.Start = min(sp.Start, e.GuardSpan.Start)
		sp.End = max(sp.End, e.GuardSpan.End)
	}
	return sp
}

func editsConflictPair(x, y Edit) bool {
	if x.Span.Overlaps(y.Span) {
		return true
	}
	if !x.Span.IsEmpty() && y.Span.IsEmpty() && x.Span.Start < y.Span.Start && y.Span.Start < x.Span.End {
		return true
	}
	if !y.Span.IsEmpty() && x.Span.IsEmpty() && y.Span.Start < x.Span.Start && x.Span.Start < y.Span.End {
		return true
	}
	if startBoundaryConflict(x, y) || startBoundaryConflict(y, x) {
		return true
	}
	if guardSpanConflict(x.GuardSpan, y.Span) || guardSpanConflict(y.GuardSpan, x.Span) {
		return true
	}
	return false
}

func startBoundaryConflict(openEdit, replEdit Edit) bool {
	return openEdit.Span.IsEmpty() &&
		normalizeSide(openEdit.Side) == SideOpen &&
		!replEdit.Span.IsEmpty() &&
		normalizeSide(replEdit.Side) == SideReplace &&
		openEdit.Span.Start == replEdit.Span.Start
}

func guardSpanConflict(guard, target syntax.Span) bool {
	if guard.IsEmpty() {
		return false
	}
	if target.IsEmpty() {
		return target.Start >= guard.Start && target.Start <= guard.End
	}
	return target.Overlaps(guard)
}
