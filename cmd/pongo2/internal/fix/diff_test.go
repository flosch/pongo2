package fix

import (
	"strings"
	"testing"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

// TestUnifiedDiff verifies unified diff formatting, context coalescing, CRLF
// display handling, missing-trailing-newline markers, and empty-file boundaries.
func TestUnifiedDiff(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		path string
		orig string
		next string
		want string
	}{
		{
			name: "identical inputs produce empty diff",
			path: "page.html",
			orig: "a\nb\n",
			next: "a\nb\n",
			want: "",
		},
		{
			name: "single line LF change with context",
			path: "templates/page.html",
			orig: "line1\nline2\nline3\nold\nline5\nline6\nline7\nline8\n",
			next: "line1\nline2\nline3\nnew\nline5\nline6\nline7\nline8\n",
			want: strings.Join([]string{
				"--- a/templates/page.html",
				"+++ b/templates/page.html",
				"@@ -1,7 +1,7 @@",
				" line1",
				" line2",
				" line3",
				"-old",
				"+new",
				" line5",
				" line6",
				" line7",
				"",
			}, "\n"),
		},
		{
			name: "CRLF lines keep their CR so that the diff applies",
			path: "win.html",
			orig: "a\r\nb\r\nc\r\n",
			next: "a\r\nB\r\nc\r\n",
			want: strings.Join([]string{
				"--- a/win.html",
				"+++ b/win.html",
				"@@ -1,3 +1,3 @@",
				" a\r",
				"-b\r",
				"+B\r",
				" c\r",
				"",
			}, "\n"),
		},
		{
			name: "special characters in the path are quoted",
			path: "a\n+++ \"x\"\x1b.html",
			orig: "a\n",
			next: "b\n",
			want: strings.Join([]string{
				`--- "a/a\012+++ \042x\042\033.html"`,
				`+++ "b/a\012+++ \042x\042\033.html"`,
				"@@ -1,1 +1,1 @@",
				"-a",
				"+b",
				"",
			}, "\n"),
		},
		{
			name: "missing trailing newline emits marker on both sides",
			path: "nonl.html",
			orig: "a\nold",
			next: "a\nnew",
			want: strings.Join([]string{
				"--- a/nonl.html",
				"+++ b/nonl.html",
				"@@ -1,2 +1,2 @@",
				" a",
				"-old",
				`\ No newline at end of file`,
				"+new",
				`\ No newline at end of file`,
				"",
			}, "\n"),
		},
		{
			name: "adding trailing newline marks last line changed",
			path: "addnl.html",
			orig: "hello",
			next: "hello\n",
			want: strings.Join([]string{
				"--- a/addnl.html",
				"+++ b/addnl.html",
				"@@ -1,1 +1,1 @@",
				"-hello",
				`\ No newline at end of file`,
				"+hello",
				"",
			}, "\n"),
		},
		{
			name: "empty file to non-empty uses 0,0 old header",
			path: "new.html",
			orig: "",
			next: "first\nsecond\n",
			want: strings.Join([]string{
				"--- a/new.html",
				"+++ b/new.html",
				"@@ -0,0 +1,2 @@",
				"+first",
				"+second",
				"",
			}, "\n"),
		},
		{
			name: "non-empty to empty uses 0,0 new header",
			path: "del.html",
			orig: "first\nsecond\n",
			next: "",
			want: strings.Join([]string{
				"--- a/del.html",
				"+++ b/del.html",
				"@@ -1,2 +0,0 @@",
				"-first",
				"-second",
				"",
			}, "\n"),
		},
		{
			name: "two changes separated by 6 equal lines coalesce into one hunk",
			path: "coalesce.html",
			orig: "c1\n2\n3\n4\n5\n6\n7\nc8\n",
			next: "C1\n2\n3\n4\n5\n6\n7\nC8\n",
			want: strings.Join([]string{
				"--- a/coalesce.html",
				"+++ b/coalesce.html",
				"@@ -1,8 +1,8 @@",
				"-c1",
				"+C1",
				" 2",
				" 3",
				" 4",
				" 5",
				" 6",
				" 7",
				"-c8",
				"+C8",
				"",
			}, "\n"),
		},
		{
			name: "two changes separated by 7 equal lines emit two hunks",
			path: "split.html",
			orig: "c1\n2\n3\n4\n5\n6\n7\n8\nc9\n",
			next: "C1\n2\n3\n4\n5\n6\n7\n8\nC9\n",
			want: strings.Join([]string{
				"--- a/split.html",
				"+++ b/split.html",
				"@@ -1,4 +1,4 @@",
				"-c1",
				"+C1",
				" 2",
				" 3",
				" 4",
				"@@ -6,4 +6,4 @@",
				" 6",
				" 7",
				" 8",
				"-c9",
				"+C9",
				"",
			}, "\n"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := UnifiedDiff(tt.path, []byte(tt.orig), []byte(tt.next))
			if got != tt.want {
				t.Errorf("UnifiedDiff mismatch:\n--- got ---\n%s--- want ---\n%s", got, tt.want)
			}
		})
	}
}

// TestPreviewChoice verifies compact prompt diff previews for single-line edits,
// multi-line wrappers, BOM-prefixed sources, and no-op edits.
func TestPreviewChoice(t *testing.T) {
	t.Parallel()

	t.Run("single-line filter move matches prompt format", func(t *testing.T) {
		t.Parallel()
		src := []byte("<div class=\"bio\">\n  {{ user.bio|safe|upper }}\n</div>\n")
		safeStart := strings.Index(string(src), "|safe")
		upperEnd := strings.Index(string(src), "|upper") + len("|upper")

		got := PreviewChoice(src, []Edit{
			{Span: syntax.Span{Start: safeStart, End: safeStart + len("|safe")}, NewText: ""},
			{Span: syntax.Span{Start: upperEnd, End: upperEnd}, NewText: "|safe", Side: SideClose},
		})
		const want = "-   {{ user.bio|safe|upper }}\n+   {{ user.bio|upper|safe }}"
		if got != want {
			t.Errorf("got:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("multi-line wrapper collapses long unchanged interior", func(t *testing.T) {
		t.Parallel()
		src := []byte("line1\nline2\nline3\nline4\nline5\n")

		got := PreviewChoice(src, []Edit{
			{Span: syntax.Span{Start: 0, End: 0}, NewText: "{% with x=1 %}\n", Side: SideOpen, Layer: LayerTagWrapper},
			{Span: syntax.Span{Start: len(src), End: len(src)}, NewText: "{% endwith %}\n", Side: SideClose, Layer: LayerTagWrapper},
		})
		const want = "+ {% with x=1 %}\n  ...\n+ {% endwith %}"
		if got != want {
			t.Errorf("got:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("BOM excluded on line 1 and empty edits return empty string", func(t *testing.T) {
		t.Parallel()
		src := []byte("\xEF\xBB\xBF{{ a }}\n")
		if got := PreviewChoice(src, nil); got != "" {
			t.Errorf("empty edits preview = %q, want empty", got)
		}

		aIdx := strings.Index(string(src), "a")
		got := PreviewChoice(src, []Edit{
			{Span: syntax.Span{Start: aIdx, End: aIdx + 1}, NewText: "b"},
		})
		const want = "- {{ a }}\n+ {{ b }}"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}
