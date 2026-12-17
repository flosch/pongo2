package fix

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

// TestApplyEdits_NestedSameOffsetComposition verifies deterministic same-offset
// composition across SideClose, SideOpen, SideReplace, EditLayer, and Scope.Len
// regardless of the order in which rules emit edits.
func TestApplyEdits_NestedSameOffsetComposition(t *testing.T) {
	t.Parallel()

	t.Run("and-or and safe-not-last compose in one pass", func(t *testing.T) {
		t.Parallel()
		src := []byte("{{ a and b or c|safe|upper }}")
		bStart := strings.Index(string(src), "b")
		cStart := strings.Index(string(src), "c")
		safeStart := strings.Index(string(src), "|safe")
		safeEnd := safeStart + len("|safe")
		upperEnd := strings.Index(string(src), "|upper") + len("|upper")

		andOrOpen := Edit{
			Span:    syntax.Span{Start: bStart, End: bStart},
			NewText: "(",
			Scope:   syntax.Span{Start: bStart, End: upperEnd},
			Side:    SideOpen,
			Layer:   LayerExpr,
		}
		andOrClose := Edit{
			Span:    syntax.Span{Start: upperEnd, End: upperEnd},
			NewText: ")",
			Scope:   syntax.Span{Start: bStart, End: upperEnd},
			Side:    SideClose,
			Layer:   LayerExpr,
		}
		safeDelete := Edit{
			Span:    syntax.Span{Start: safeStart, End: safeEnd},
			NewText: "",
			Scope:   syntax.Span{Start: cStart, End: upperEnd},
			Side:    SideReplace,
			Layer:   LayerExpr,
		}
		safeAppend := Edit{
			Span:    syntax.Span{Start: upperEnd, End: upperEnd},
			NewText: "|safe",
			Scope:   syntax.Span{Start: cStart, End: upperEnd},
			Side:    SideClose,
			Layer:   LayerExpr,
		}

		want := "{{ a and (b or c|upper|safe) }}"
		orders := [][]Edit{
			{andOrOpen, andOrClose, safeDelete, safeAppend},
			{safeAppend, andOrClose, safeDelete, andOrOpen},
			{andOrClose, safeAppend, andOrOpen, safeDelete},
		}
		for i, edits := range orders {
			beforeEdits := slices.Clone(edits)
			beforeSrc := bytes.Clone(src)

			got, err := ApplyEdits(src, edits)
			if err != nil {
				t.Fatalf("order %d: ApplyEdits error: %v", i, err)
			}
			if string(got) != want {
				t.Errorf("order %d: got %q, want %q", i, string(got), want)
			}
			if !bytes.Equal(src, beforeSrc) {
				t.Errorf("order %d: src was mutated", i)
			}
			if !slices.Equal(edits, beforeEdits) {
				t.Errorf("order %d: edits slice was mutated", i)
			}
		}
	})

	t.Run("add-filter and safe-not-last compose at shared boundary", func(t *testing.T) {
		t.Parallel()
		src := []byte("{{ a|add:b|safe|upper }}")
		aStart := strings.Index(string(src), "a")
		addStart := strings.Index(string(src), "|add:")
		addEnd := addStart + len("|add:")
		bEnd := addEnd + 1
		safeStart := strings.Index(string(src), "|safe")
		safeEnd := safeStart + len("|safe")
		upperEnd := strings.Index(string(src), "|upper") + len("|upper")

		edits := []Edit{
			{
				Span:    syntax.Span{Start: safeStart, End: safeEnd},
				NewText: "",
				Scope:   syntax.Span{Start: aStart, End: upperEnd},
				Side:    SideReplace,
				Layer:   LayerExpr,
			},
			{
				Span:    syntax.Span{Start: upperEnd, End: upperEnd},
				NewText: "|safe",
				Scope:   syntax.Span{Start: aStart, End: upperEnd},
				Side:    SideClose,
				Layer:   LayerExpr,
			},
			{
				Span:    syntax.Span{Start: aStart, End: aStart},
				NewText: "(",
				Scope:   syntax.Span{Start: aStart, End: bEnd},
				Side:    SideOpen,
				Layer:   LayerExpr,
			},
			{
				Span:    syntax.Span{Start: addStart, End: addEnd},
				NewText: " + ",
				Scope:   syntax.Span{Start: aStart, End: bEnd},
				Side:    SideReplace,
				Layer:   LayerExpr,
			},
			{
				Span:    syntax.Span{Start: bEnd, End: bEnd},
				NewText: ")",
				Scope:   syntax.Span{Start: aStart, End: bEnd},
				Side:    SideClose,
				Layer:   LayerExpr,
			},
		}

		got, err := ApplyEdits(src, edits)
		if err != nil {
			t.Fatalf("ApplyEdits error: %v", err)
		}
		const want = "{{ (a + b)|upper|safe }}"
		if string(got) != want {
			t.Errorf("got %q, want %q", string(got), want)
		}
	})

	t.Run("concentric LayerTagWrapper, LayerTag, and LayerExpr nest symmetrically", func(t *testing.T) {
		t.Parallel()
		src := []byte("body")
		full := syntax.Span{Start: 0, End: len(src)}

		edits := []Edit{
			{Span: syntax.Span{Start: 0, End: 0}, NewText: "(", Scope: full, Side: SideOpen, Layer: LayerExpr},
			{Span: syntax.Span{Start: 0, End: 0}, NewText: "{% with %}", Scope: full, Side: SideOpen, Layer: LayerTagWrapper},
			{Span: syntax.Span{Start: 0, End: 0}, NewText: "<tag>", Scope: full, Side: SideOpen, Layer: LayerTag},
			{Span: syntax.Span{Start: 4, End: 4}, NewText: "{% endwith %}", Scope: full, Side: SideClose, Layer: LayerTagWrapper},
			{Span: syntax.Span{Start: 4, End: 4}, NewText: "</tag>", Scope: full, Side: SideClose, Layer: LayerTag},
			{Span: syntax.Span{Start: 4, End: 4}, NewText: ")", Scope: full, Side: SideClose, Layer: LayerExpr},
		}

		got, err := ApplyEdits(src, edits)
		if err != nil {
			t.Fatalf("ApplyEdits error: %v", err)
		}
		const want = "{% with %}<tag>(body)</tag>{% endwith %}"
		if string(got) != want {
			t.Errorf("got %q, want %q", string(got), want)
		}
	})

	t.Run("same offset orders SideClose, neutral insert, SideOpen, then non-empty replacement", func(t *testing.T) {
		t.Parallel()
		src := []byte("XY")
		edits := []Edit{
			{Span: syntax.Span{Start: 1, End: 2}, NewText: "Z", Side: SideReplace},
			{Span: syntax.Span{Start: 1, End: 1}, NewText: "(", Scope: syntax.Span{Start: 1, End: 2}, Side: SideOpen},
			{Span: syntax.Span{Start: 1, End: 1}, NewText: ",", Side: SideReplace},
			{Span: syntax.Span{Start: 1, End: 1}, NewText: ")", Scope: syntax.Span{Start: 0, End: 1}, Side: SideClose},
		}

		got, err := ApplyEdits(src, edits)
		if err != nil {
			t.Fatalf("ApplyEdits error: %v", err)
		}
		const want = "X),(Z"
		if string(got) != want {
			t.Errorf("got %q, want %q", string(got), want)
		}
	})

	t.Run("preserves BOM, CRLF, and untouched UTF-8 bytes", func(t *testing.T) {
		t.Parallel()
		src := []byte("\xEF\xBB\xBFcafé\r\n{{ x }}\r\n")
		xPos := bytes.Index(src, []byte("x"))
		got, err := ApplyEdits(src, []Edit{
			{Span: syntax.Span{Start: xPos, End: xPos + 1}, NewText: "y"},
		})
		if err != nil {
			t.Fatalf("ApplyEdits error: %v", err)
		}
		want := []byte("\xEF\xBB\xBFcafé\r\n{{ y }}\r\n")
		if !bytes.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

// TestApplyEdits_Errors verifies out-of-bounds spans, inverted spans, and
// overlapping edit rejections.
func TestApplyEdits_Errors(t *testing.T) {
	t.Parallel()

	src := []byte("0123456789")
	tests := []struct {
		name    string
		edits   []Edit
		wantErr error
	}{
		{
			name:    "negative start",
			edits:   []Edit{{Span: syntax.Span{Start: -1, End: 2}, NewText: "x"}},
			wantErr: ErrInvalidSpan,
		},
		{
			name:    "inverted span",
			edits:   []Edit{{Span: syntax.Span{Start: 5, End: 3}, NewText: "x"}},
			wantErr: ErrInvalidSpan,
		},
		{
			name:    "end past length",
			edits:   []Edit{{Span: syntax.Span{Start: 5, End: 11}, NewText: "x"}},
			wantErr: ErrInvalidSpan,
		},
		{
			name: "overlapping non-empty spans",
			edits: []Edit{
				{Span: syntax.Span{Start: 2, End: 6}, NewText: "A"},
				{Span: syntax.Span{Start: 4, End: 8}, NewText: "B"},
			},
			wantErr: ErrOverlappingEdit,
		},
		{
			name: "identical non-empty spans",
			edits: []Edit{
				{Span: syntax.Span{Start: 2, End: 5}, NewText: "A"},
				{Span: syntax.Span{Start: 2, End: 5}, NewText: "B"},
			},
			wantErr: ErrOverlappingEdit,
		},
		{
			name: "zero-width insert strictly inside non-empty replacement",
			edits: []Edit{
				{Span: syntax.Span{Start: 2, End: 8}, NewText: "A"},
				{Span: syntax.Span{Start: 5, End: 5}, NewText: "B", Side: SideOpen},
			},
			wantErr: ErrOverlappingEdit,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := ApplyEdits(src, tt.edits)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("ApplyEdits error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

// TestEditsConflict verifies conflict detection aligns with ApplyEdits
// composability guarantees across overlapping, interior, boundary, and
// same-offset edits.
func TestEditsConflict(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		a    []Edit
		b    []Edit
		want bool
	}{
		{
			name: "overlapping non-empty spans conflict",
			a:    []Edit{{Span: syntax.Span{Start: 2, End: 6}}},
			b:    []Edit{{Span: syntax.Span{Start: 5, End: 9}}},
			want: true,
		},
		{
			name: "zero-width strictly inside non-empty conflicts",
			a:    []Edit{{Span: syntax.Span{Start: 2, End: 8}}},
			b:    []Edit{{Span: syntax.Span{Start: 5, End: 5}}},
			want: true,
		},
		{
			name: "symmetric zero-width strictly inside non-empty conflicts",
			a:    []Edit{{Span: syntax.Span{Start: 5, End: 5}}},
			b:    []Edit{{Span: syntax.Span{Start: 2, End: 8}}},
			want: true,
		},
		{
			name: "adjacent non-empty spans do not conflict",
			a:    []Edit{{Span: syntax.Span{Start: 0, End: 3}}},
			b:    []Edit{{Span: syntax.Span{Start: 3, End: 6}}},
			want: false,
		},
		{
			name: "SideOpen zero-width at start boundary of non-empty SideReplace conflicts",
			a:    []Edit{{Span: syntax.Span{Start: 3, End: 6}}},
			b:    []Edit{{Span: syntax.Span{Start: 3, End: 3}, Side: SideOpen}},
			want: true,
		},
		{
			name: "SideClose zero-width at start boundary of non-empty SideReplace does not conflict",
			a:    []Edit{{Span: syntax.Span{Start: 3, End: 6}}},
			b:    []Edit{{Span: syntax.Span{Start: 3, End: 3}, Side: SideClose}},
			want: false,
		},
		{
			name: "GuardSpan conflicts with interior zero-width or overlapping edit",
			a:    []Edit{{Span: syntax.Span{Start: 0, End: 0}, Side: SideOpen, GuardSpan: syntax.Span{Start: 4, End: 10}}},
			b:    []Edit{{Span: syntax.Span{Start: 10, End: 10}, Side: SideClose}},
			want: true,
		},
		{
			name: "GuardSpan does not conflict with disjoint edit outside guard",
			a:    []Edit{{Span: syntax.Span{Start: 0, End: 0}, Side: SideOpen, GuardSpan: syntax.Span{Start: 4, End: 10}}},
			b:    []Edit{{Span: syntax.Span{Start: 10, End: 12}, Side: SideReplace}},
			want: false,
		},
		{
			name: "zero-width at end boundary of non-empty does not conflict",
			a:    []Edit{{Span: syntax.Span{Start: 3, End: 6}}},
			b:    []Edit{{Span: syntax.Span{Start: 6, End: 6}, Side: SideClose}},
			want: false,
		},
		{
			name: "same-offset zero-width edits do not conflict",
			a:    []Edit{{Span: syntax.Span{Start: 5, End: 5}, Side: SideClose}},
			b:    []Edit{{Span: syntax.Span{Start: 5, End: 5}, Side: SideClose}},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := EditsConflict(tt.a, tt.b); got != tt.want {
				t.Errorf("EditsConflict() = %v, want %v", got, tt.want)
			}
		})
	}
}
