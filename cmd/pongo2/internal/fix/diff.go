package fix

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

const (
	diffContextLines = 3
	maxMyersD        = 4096
	noNewlineMarker  = "\\ No newline at end of file\n"
)

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

type diffOpKind uint8

const (
	opEqual diffOpKind = iota + 1
	opDelete
	opInsert
)

type diffLine struct {
	raw     string
	display string
	hasNL   bool
}

type diffOp struct {
	kind    diffOpKind
	line    diffLine
	oldLine int
	newLine int
}

type diffHunk struct {
	start int
	end   int
}

// UnifiedDiff formats a standard unified diff ("--- a/<path>", "+++ b/<path>",
// "@@ -l,c +l,c @@") with 3 lines of context and coalesced overlapping hunks.
// It returns an empty string when orig and rewritten are byte-identical.
// Lines keep their bytes, including the CR of CRLF line endings, so that the
// diff can be applied.
func UnifiedDiff(path string, orig, rewritten []byte) string {
	if bytes.Equal(orig, rewritten) {
		return ""
	}

	origLines := splitDiffLines(orig)
	newLines := splitDiffLines(rewritten)
	ops := computeDiffOps(origLines, newLines)
	hunks := buildHunks(ops, diffContextLines)
	if len(hunks) == 0 {
		return ""
	}

	label := path
	if label == "" {
		label = "template"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "--- %s\n", quoteDiffPath("a/"+label))
	fmt.Fprintf(&b, "+++ %s\n", quoteDiffPath("b/"+label))
	for _, h := range hunks {
		writeHunk(&b, ops[h.start:h.end])
	}
	return b.String()
}

// quoteDiffPath quotes a path with special characters like git does.
func quoteDiffPath(path string) string {
	special := func(c byte) bool { return c < ' ' || c == '"' || c == '\\' || c == '\x7f' }
	var b strings.Builder
	quoted := false
	for i := range len(path) {
		if c := path[i]; special(c) {
			quoted = true
			fmt.Fprintf(&b, "\\%03o", c)
		} else {
			b.WriteByte(c)
		}
	}
	if !quoted {
		return path
	}
	return `"` + b.String() + `"`
}

// PreviewChoice applies edits to the minimal affected line range of src and
// returns a compact "-" / "+" line preview suitable for interactive prompt
// menus. It returns an empty string if edits is empty, fails to apply, or
// produces no visible change.
func PreviewChoice(src []byte, edits []Edit) string {
	if len(edits) == 0 {
		return ""
	}

	minStart := edits[0].Span.Start
	maxEnd := edits[0].Span.End
	for _, e := range edits[1:] {
		if e.Span.Start < minStart {
			minStart = e.Span.Start
		}
		if e.Span.End > maxEnd {
			maxEnd = e.Span.End
		}
	}
	if minStart < 0 || maxEnd > len(src) || maxEnd < minStart {
		return ""
	}

	regionStart := lineStartOffset(src, minStart)
	regionEnd := lineEndOffset(src, maxEnd)

	shifted := make([]Edit, len(edits))
	for i, e := range edits {
		shifted[i] = Edit{
			Span:    syntax.Span{Start: e.Span.Start - regionStart, End: e.Span.End - regionStart},
			NewText: e.NewText,
			Scope:   syntax.Span{Start: e.Scope.Start - regionStart, End: e.Scope.End - regionStart},
			Side:    e.Side,
			Layer:   e.Layer,
			Order:   e.Order,
		}
	}

	origRegion := src[regionStart:regionEnd]
	newRegion, err := ApplyEdits(origRegion, shifted)
	if err != nil || bytes.Equal(origRegion, newRegion) {
		return ""
	}

	ops := computeDiffOps(splitDiffLines(origRegion), splitDiffLines(newRegion))
	return formatPreviewOps(ops)
}

func lineStartOffset(src []byte, pos int) int {
	start := pos
	for start > 0 && src[start-1] != '\n' {
		start--
	}
	if start == 0 && bytes.HasPrefix(src, utf8BOM) && pos >= len(utf8BOM) {
		return len(utf8BOM)
	}
	return start
}

func lineEndOffset(src []byte, pos int) int {
	end := pos
	for end < len(src) && src[end] != '\n' {
		end++
	}
	if end < len(src) && src[end] == '\n' {
		end++
	}
	return end
}

func formatPreviewOps(ops []diffOp) string {
	var out []string
	equalRun := 0
	seenChange := false

	for i, op := range ops {
		switch op.kind {
		case opDelete:
			if seenChange && equalRun > 0 {
				out = appendGap(out, ops, i-equalRun, equalRun)
			}
			equalRun = 0
			seenChange = true
			out = append(out, "- "+op.line.display)
		case opInsert:
			if seenChange && equalRun > 0 {
				out = appendGap(out, ops, i-equalRun, equalRun)
			}
			equalRun = 0
			seenChange = true
			out = append(out, "+ "+op.line.display)
		case opEqual:
			if seenChange {
				equalRun++
			}
		default:
		}
	}

	return strings.Join(out, "\n")
}

func appendGap(out []string, ops []diffOp, start, count int) []string {
	if count <= 2 {
		for j := start; j < start+count; j++ {
			out = append(out, "  "+ops[j].line.display)
		}
		return out
	}
	return append(out, "  ...")
}

func splitDiffLines(src []byte) []diffLine {
	if len(src) == 0 {
		return nil
	}

	var lines []diffLine
	start := 0
	for i, b := range src {
		if b != '\n' {
			continue
		}
		lines = append(lines, makeDiffLine(src[start:i+1], true))
		start = i + 1
	}
	if start < len(src) {
		lines = append(lines, makeDiffLine(src[start:], false))
	}
	return lines
}

func makeDiffLine(rawBytes []byte, hasNL bool) diffLine {
	disp := rawBytes
	if hasNL && len(disp) > 0 && disp[len(disp)-1] == '\n' {
		disp = disp[:len(disp)-1]
	}
	if len(disp) > 0 && disp[len(disp)-1] == '\r' {
		disp = disp[:len(disp)-1]
	}
	return diffLine{
		raw:     string(rawBytes),
		display: string(disp),
		hasNL:   hasNL,
	}
}

func computeDiffOps(orig, rewritten []diffLine) []diffOp {
	prefix := 0
	for prefix < len(orig) && prefix < len(rewritten) && orig[prefix].raw == rewritten[prefix].raw {
		prefix++
	}

	origEnd := len(orig)
	newEnd := len(rewritten)
	for origEnd > prefix && newEnd > prefix && orig[origEnd-1].raw == rewritten[newEnd-1].raw {
		origEnd--
		newEnd--
	}

	mid := myersDiff(orig[prefix:origEnd], rewritten[prefix:newEnd])

	ops := make([]diffOp, 0, prefix+len(mid)+(len(orig)-origEnd))
	for i := range prefix {
		ops = append(ops, diffOp{kind: opEqual, line: orig[i]})
	}
	ops = append(ops, mid...)
	for i := origEnd; i < len(orig); i++ {
		ops = append(ops, diffOp{kind: opEqual, line: orig[i]})
	}

	normalizeChangeRuns(ops)
	assignLineNumbers(ops)
	return ops
}

func myersDiff(a, b []diffLine) []diffOp {
	n, m := len(a), len(b)
	if n == 0 && m == 0 {
		return nil
	}
	if n == 0 {
		return allInsertOps(b)
	}
	if m == 0 {
		return allDeleteOps(a)
	}

	maxD := n + m
	if maxD > maxMyersD {
		ops := make([]diffOp, 0, n+m)
		ops = append(ops, allDeleteOps(a)...)
		ops = append(ops, allInsertOps(b)...)
		return ops
	}

	offset := maxD
	v := make([]int, 2*maxD+1)
	trace := make([][]int, 0, min(maxD+1, 64))

	foundD := -1
	for d := 0; d <= maxD; d++ {
		for k := -d; k <= d; k += 2 {
			var x int
			if d == 0 {
				x = 0
			} else if k == -d || (k != d && v[offset+k-1] < v[offset+k+1]) {
				x = v[offset+k+1]
			} else {
				x = v[offset+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x].raw == b[y].raw {
				x++
				y++
			}
			v[offset+k] = x
			if x >= n && y >= m {
				foundD = d
				break
			}
		}
		snap := slices.Clone(v[offset-d : offset+d+1])
		trace = append(trace, snap)
		if foundD >= 0 {
			break
		}
	}

	return backtrackMyers(a, b, trace, foundD)
}

func backtrackMyers(a, b []diffLine, trace [][]int, finalD int) []diffOp {
	x, y := len(a), len(b)
	var ops []diffOp

	for d := finalD; d > 0; d-- {
		prev := trace[d-1]
		k := x - y

		var prevK int
		if k == -d || (k != d && prev[(k-1)+(d-1)] < prev[(k+1)+(d-1)]) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}

		prevX := prev[prevK+(d-1)]
		prevY := prevX - prevK

		for x > prevX && y > prevY {
			ops = append(ops, diffOp{kind: opEqual, line: a[x-1]})
			x--
			y--
		}

		if x > prevX {
			ops = append(ops, diffOp{kind: opDelete, line: a[prevX]})
		} else {
			ops = append(ops, diffOp{kind: opInsert, line: b[prevY]})
		}
		x, y = prevX, prevY
	}

	for x > 0 && y > 0 {
		ops = append(ops, diffOp{kind: opEqual, line: a[x-1]})
		x--
		y--
	}

	slices.Reverse(ops)
	return ops
}

func allDeleteOps(lines []diffLine) []diffOp {
	ops := make([]diffOp, len(lines))
	for i, l := range lines {
		ops[i] = diffOp{kind: opDelete, line: l}
	}
	return ops
}

func allInsertOps(lines []diffLine) []diffOp {
	ops := make([]diffOp, len(lines))
	for i, l := range lines {
		ops[i] = diffOp{kind: opInsert, line: l}
	}
	return ops
}

// normalizeChangeRuns places all deletions before insertions inside every
// contiguous non-equal run so unified diff blocks match standard diff -u order.
func normalizeChangeRuns(ops []diffOp) {
	i := 0
	for i < len(ops) {
		if ops[i].kind == opEqual {
			i++
			continue
		}
		j := i
		for j < len(ops) && ops[j].kind != opEqual {
			j++
		}
		slices.SortStableFunc(ops[i:j], func(a, b diffOp) int {
			if a.kind == b.kind {
				return 0
			}
			if a.kind == opDelete {
				return -1
			}
			return 1
		})
		i = j
	}
}

func assignLineNumbers(ops []diffOp) {
	oldLine, newLine := 1, 1
	for i := range ops {
		ops[i].oldLine = oldLine
		ops[i].newLine = newLine
		switch ops[i].kind {
		case opEqual:
			oldLine++
			newLine++
		case opDelete:
			oldLine++
		case opInsert:
			newLine++
		default:
		}
	}
}

func buildHunks(ops []diffOp, context int) []diffHunk {
	var hunks []diffHunk
	for i, op := range ops {
		if op.kind == opEqual {
			continue
		}
		start := max(0, i-context)
		end := min(len(ops), i+context+1)
		if len(hunks) > 0 && start <= hunks[len(hunks)-1].end {
			hunks[len(hunks)-1].end = max(hunks[len(hunks)-1].end, end)
		} else {
			hunks = append(hunks, diffHunk{start: start, end: end})
		}
	}
	return hunks
}

func writeHunk(b *strings.Builder, ops []diffOp) {
	oldCount, newCount := 0, 0
	for _, op := range ops {
		switch op.kind {
		case opEqual:
			oldCount++
			newCount++
		case opDelete:
			oldCount++
		case opInsert:
			newCount++
		default:
		}
	}

	oldStart := ops[0].oldLine
	if oldCount == 0 {
		oldStart--
	}
	newStart := ops[0].newLine
	if newCount == 0 {
		newStart--
	}

	fmt.Fprintf(b, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
	for _, op := range ops {
		switch op.kind {
		case opEqual:
			b.WriteByte(' ')
		case opDelete:
			b.WriteByte('-')
		case opInsert:
			b.WriteByte('+')
		default:
		}
		b.WriteString(strings.TrimSuffix(op.line.raw, "\n"))
		b.WriteByte('\n')
		if !op.line.hasNL {
			b.WriteString(noNewlineMarker)
		}
	}
}
