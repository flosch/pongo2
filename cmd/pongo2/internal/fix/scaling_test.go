package fix

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

// TestProcessMemoryGrowsLinearly verifies that the names of a scope aren't
// copied for each tag that adds one.
func TestProcessMemoryGrowsLinearly(t *testing.T) { //nolint:paralleltest // Measures the allocations of the process.
	for name, tag := range map[string]string{
		"set":   `{%% set v%d = 1 %%}`,
		"macro": `{%% macro m%d(a) %%}{%% endmacro %%}`,
		"join":  `{%% set x%d = a|join:"<b>"|safe %%}`,
	} {
		measure := func(n int) uint64 {
			var src strings.Builder
			for i := range n {
				fmt.Fprintf(&src, tag, i)
			}
			e, err := NewEngine(DefaultRegistry(), Options{Autoescape: true}, ModeCompat, nil)
			if err != nil {
				t.Fatal(err)
			}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			if _, err := e.Process("t.html", []byte(src.String())); err != nil {
				t.Fatal(err)
			}
			runtime.ReadMemStats(&after)
			return after.TotalAlloc - before.TotalAlloc
		}
		if small, large := measure(250), measure(2000); large > 12*small {
			t.Errorf("%s: 8 times the tags allocate %d times the memory", name, large/small)
		}
	}
}

// TestEditSetNear verifies that only edits close to a position are compared
// and that none that touches it is missed.
func TestEditSetNear(t *testing.T) {
	t.Parallel()
	var s editSet
	for i := range 1000 {
		s.add([]Edit{{Span: syntax.Span{Start: i * 100, End: i*100 + 10}, NewText: "x"}})
	}
	s.add([]Edit{{Span: syntax.Span{Start: 50000, End: 50000}, GuardSpan: syntax.Span{Start: 49000, End: 51000}}})
	for pos := range 100001 {
		sp := syntax.Span{Start: pos, End: pos}
		near, touching := 0, 0
		for e := range s.near(sp) {
			near++
			if ext := e.extent(); ext.Start <= pos && pos <= ext.End {
				touching++
			}
		}
		want := 0
		if pos%100 <= 10 && pos < 100000 {
			want++
		}
		if pos >= 49000 && pos <= 51000 {
			want++
		}
		if touching != want || near > 4 {
			t.Fatalf("near(%d) returned %d edits, %d touching; want at most 4, %d touching", pos, near, touching, want)
		}
	}
}

// TestProcessDeepNesting verifies that findings nested in others are all
// resolved, however many passes that takes, or else reported.
func TestProcessDeepNesting(t *testing.T) {
	t.Parallel()
	e, err := NewEngine(DefaultRegistry(), Options{Autoescape: true}, ModeCompat, nil)
	if err != nil {
		t.Fatal(err)
	}
	process := func(src []byte) Result {
		res, err := e.Process("t.html", src)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	for _, tt := range []struct {
		depth          int
		wantIncomplete bool
	}{{12, false}, {maxPasses + 10, true}} {
		src := "{{ " + strings.Repeat("f(", tt.depth) + "a" + strings.Repeat(" or b)", tt.depth) + " }}"
		res := process([]byte(src))
		incomplete := slices.ContainsFunc(res.Warnings, func(f Finding) bool { return f.RuleID == "incomplete" })
		if incomplete != tt.wantIncomplete {
			t.Errorf("depth %d: incomplete = %v, want %v", tt.depth, incomplete, tt.wantIncomplete)
		}
		if changes := process(res.Rewritten).Changed; changes != tt.wantIncomplete {
			t.Errorf("depth %d: a second run changes the result = %v, want %v", tt.depth, changes, tt.wantIncomplete)
		}
	}
}
