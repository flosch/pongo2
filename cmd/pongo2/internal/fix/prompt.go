package fix

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

const maxSnippetTargetLines = 6

// Mode controls how [Engine] resolves ambiguous [SeverityPrompt] findings.
type Mode uint8

const (
	// ModeAsk prompts interactively on each ambiguous finding unless a choice was remembered.
	ModeAsk Mode = iota + 1
	// ModeCompat non-interactively selects ChoiceCompat (or the first choice) for every prompt.
	ModeCompat
	// ModeV8 non-interactively selects ChoiceV8 for every prompt, skipping if none exists.
	ModeV8
	// ModeSafe applies only SeverityAuto findings and skips all SeverityPrompt findings.
	ModeSafe
)

// ParseMode parses a CLI -mode value ("ask", "compat", "v8", or "safe").
func ParseMode(s string) (Mode, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "ask":
		return ModeAsk, nil
	case "compat":
		return ModeCompat, nil
	case "v8":
		return ModeV8, nil
	case "safe":
		return ModeSafe, nil
	default:
		return 0, fmt.Errorf("unknown mode %q (expected ask, compat, v8, or safe)", s)
	}
}

// String returns the canonical lowercase mode label ("ask", "compat", "v8", or "safe").
func (m Mode) String() string {
	switch m {
	case ModeAsk:
		return "ask"
	case ModeCompat:
		return "compat"
	case ModeV8:
		return "v8"
	case ModeSafe:
		return "safe"
	default:
		return "invalid"
	}
}

// DecisionKind classifies the outcome of resolving a single [SeverityPrompt] finding.
type DecisionKind uint8

const (
	// DecisionApply applies the selected Choice.
	DecisionApply DecisionKind = iota + 1
	// DecisionSkip leaves the current occurrence unchanged.
	DecisionSkip
	// DecisionQuit aborts processing of the current file and stops remaining files.
	DecisionQuit
)

// String returns the canonical lowercase decision label ("apply", "skip", or "quit").
func (k DecisionKind) String() string {
	switch k {
	case DecisionApply:
		return "apply"
	case DecisionSkip:
		return "skip"
	case DecisionQuit:
		return "quit"
	default:
		return "invalid"
	}
}

// Decision is the interactive response returned by a [PromptFunc].
type Decision struct {
	// Kind selects whether to apply Choice, skip the finding, or abort review.
	Kind DecisionKind
	// Choice is the selected option when Kind is DecisionApply.
	Choice Choice
	// Remember instructs Engine to apply this decision's ChoiceKey (or ChoiceSkip)
	// to all remaining occurrences of the same rule across the session.
	Remember bool
}

// PromptFunc resolves one [SeverityPrompt] finding interactively.
type PromptFunc func(filename string, doc *syntax.Document, finding Finding) (Decision, error)

// TerminalPrompter renders plain-text interactive migration prompts to an output
// stream (typically stderr) and reads line-oriented choices from an input stream.
// It buffers reads internally so sequential Prompt calls do not drop piped lines.
type TerminalPrompter struct {
	reader     *bufio.Reader
	out        io.Writer
	inputEnded bool
}

// NewTerminalPrompter creates a [TerminalPrompter] reading answers from in and
// writing formatted prompts to out.
func NewTerminalPrompter(in io.Reader, out io.Writer) *TerminalPrompter {
	return &TerminalPrompter{
		reader: bufio.NewReader(in),
		out:    out,
	}
}

func (p *TerminalPrompter) writef(format string, args ...any) error {
	if _, err := fmt.Fprintf(p.out, format, args...); err != nil {
		return fmt.Errorf("write prompt: %w", err)
	}
	return nil
}

func (p *TerminalPrompter) writeln(args ...any) error {
	if _, err := fmt.Fprintln(p.out, args...); err != nil {
		return fmt.Errorf("write prompt: %w", err)
	}
	return nil
}

// InputEnded reports whether a prompt stayed unanswered because the input ended.
func (p *TerminalPrompter) InputEnded() bool {
	return p.inputEnded
}

// Prompt displays the location, source snippet with rune-accurate carets,
// explanation, diff-previewed choices, and menu for finding, then reads until
// the user selects a valid decision or EOF is reached (which yields [DecisionQuit]).
func (p *TerminalPrompter) Prompt(filename string, doc *syntax.Document, finding Finding) (Decision, error) {
	if err := p.renderPrompt(filename, doc, finding); err != nil {
		return Decision{}, err
	}

	numChoices := len(finding.Choices)
	choicePrompt := formatChoicePrompt(numChoices)

	for {
		if err := p.writef("\nChoice [%s]: ", choicePrompt); err != nil {
			return Decision{}, err
		}

		ans, eof, err := p.readAnswer()
		if err != nil {
			return Decision{}, err
		}
		if eof {
			return p.quitOnEOF()
		}

		dec, handled, err := p.handleAnswer(ans, finding)
		if err != nil {
			return Decision{}, err
		}
		if handled {
			return dec, nil
		}
	}
}

func (p *TerminalPrompter) handleAnswer(ans string, finding Finding) (Decision, bool, error) {
	switch ans {
	case "q", "quit":
		return Decision{Kind: DecisionQuit}, true, nil
	case "s", "skip":
		return Decision{Kind: DecisionSkip}, true, nil
	case "sa":
		return Decision{Kind: DecisionSkip, Remember: true}, true, nil
	case "?", "help":
		if err := p.renderHelp(finding); err != nil {
			return Decision{}, false, err
		}
		return Decision{}, false, nil
	case "a", "all":
		return p.promptApplyAll(finding)
	default:
	}

	if idx, remember, ok := parseIndexedChoice(ans, len(finding.Choices)); ok {
		return Decision{
			Kind:     DecisionApply,
			Choice:   finding.Choices[idx],
			Remember: remember,
		}, true, nil
	}

	if err := p.writeInvalidChoice(ans, len(finding.Choices)); err != nil {
		return Decision{}, false, err
	}
	return Decision{}, false, nil
}

func (p *TerminalPrompter) promptApplyAll(finding Finding) (Decision, bool, error) {
	numList := formatChoiceNumbers(len(finding.Choices))
	if err := p.writef("Apply which choice to all remaining [%s] occurrences? [%s/s]: ",
		finding.RuleID, numList); err != nil {
		return Decision{}, false, err
	}

	ans, eof, err := p.readAnswer()
	if err != nil {
		return Decision{}, false, err
	}
	if eof {
		dec, err := p.quitOnEOF()
		return dec, true, err
	}

	switch ans {
	case "q", "quit":
		return Decision{Kind: DecisionQuit}, true, nil
	case "s", "skip":
		return Decision{Kind: DecisionSkip, Remember: true}, true, nil
	default:
	}

	if idx, _, ok := parseIndexedChoice(ans, len(finding.Choices)); ok {
		return Decision{
			Kind:     DecisionApply,
			Choice:   finding.Choices[idx],
			Remember: true,
		}, true, nil
	}

	if err := p.writeInvalidChoice(ans, len(finding.Choices)); err != nil {
		return Decision{}, false, err
	}
	return Decision{}, false, nil
}

func (p *TerminalPrompter) readAnswer() (string, bool, error) {
	line, err := p.reader.ReadString('\n')
	if err != nil {
		if errors.Is(err, io.EOF) {
			if line == "" {
				return "", true, nil
			}
			return strings.ToLower(strings.TrimSpace(line)), false, nil
		}
		return "", false, fmt.Errorf("read prompt input: %w", err)
	}
	return strings.ToLower(strings.TrimSpace(line)), false, nil
}

// quitOnEOF stops the review because the input ended.
func (p *TerminalPrompter) quitOnEOF() (Decision, error) {
	p.inputEnded = true
	if err := p.writeln("\nEOF on input; stopping review."); err != nil {
		return Decision{}, err
	}
	return Decision{Kind: DecisionQuit}, nil
}

func (p *TerminalPrompter) renderPrompt(filename string, doc *syntax.Document, finding Finding) error {
	pos := doc.Lines.Pos(finding.Span.Start)
	if err := p.writef("%s:%d:%d [%s] (prompt)\n",
		filename, pos.Line, pos.Col, finding.RuleID); err != nil {
		return err
	}

	if err := p.renderSnippet(doc, finding.Span); err != nil {
		return err
	}

	if finding.Summary != "" {
		if err := p.writeln(); err != nil {
			return err
		}
		for line := range strings.SplitSeq(strings.TrimRight(finding.Summary, "\n"), "\n") {
			if err := p.writef("  %s\n", line); err != nil {
				return err
			}
		}
	}

	if err := p.writeln(); err != nil {
		return err
	}

	for i, ch := range finding.Choices {
		if err := p.renderChoice(doc, i+1, ch); err != nil {
			return err
		}
	}

	if err := p.writeln("  [s] Skip (leave unchanged)"); err != nil {
		return err
	}
	if err := p.writef("  [%s] Apply choice to all remaining [%s] occurrences\n",
		formatApplyAllHint(len(finding.Choices)), finding.RuleID); err != nil {
		return err
	}
	if err := p.writeln("  [q] Quit (keep saved files, abort current & remaining)"); err != nil {
		return err
	}
	return p.writeln("  [?] Detailed migration note")
}

func (p *TerminalPrompter) renderChoice(doc *syntax.Document, num int, ch Choice) error {
	if ch.Key != "" {
		if err := p.writef("  [%d] %s [%s]\n", num, ch.Label, ch.Key); err != nil {
			return err
		}
	} else {
		if err := p.writef("  [%d] %s\n", num, ch.Label); err != nil {
			return err
		}
	}

	if ch.Description != "" && ch.Description != ch.Label {
		if err := p.writef("      %s\n", ch.Description); err != nil {
			return err
		}
	}

	preview := PreviewChoice(doc.Source, ch.Edits)
	if preview == "" {
		return nil
	}
	for line := range strings.SplitSeq(preview, "\n") {
		if err := p.writef("      %s\n", line); err != nil {
			return err
		}
	}
	return nil
}

func (p *TerminalPrompter) renderSnippet(doc *syntax.Document, span syntax.Span) error {
	lineCount := doc.Lines.LineCount()
	if lineCount == 0 {
		return nil
	}

	startPos := doc.Lines.Pos(span.Start)
	endPos := doc.Lines.Pos(span.End)

	endLine := endPos.Line
	endsAtNewline := false
	if endLine > startPos.Line && endPos.Col == 1 && span.End > span.Start &&
		span.End <= len(doc.Source) && doc.Source[span.End-1] == '\n' {
		endLine--
		endsAtNewline = true
	}

	firstLine := max(1, startPos.Line-1)
	lastLine := min(lineCount, endLine+1)
	numWidth := max(4, len(strconv.Itoa(lastLine)))
	gutter := strings.Repeat(" ", numWidth)

	targetCount := endLine - startPos.Line + 1
	ellipsisAfter := 0
	resumeAt := 0
	if targetCount > maxSnippetTargetLines {
		ellipsisAfter = startPos.Line + 2
		resumeAt = endLine
	}

	for lineNo := firstLine; lineNo <= lastLine; lineNo++ {
		if ellipsisAfter > 0 && lineNo > ellipsisAfter && lineNo < resumeAt {
			if lineNo == ellipsisAfter+1 {
				if err := p.writef("%s | ...\n", gutter); err != nil {
					return err
				}
			}
			continue
		}

		lineBytes := doc.Lines.LineSlice(lineNo)
		if err := p.writef("%*d | %s\n", numWidth, lineNo, lineBytes); err != nil {
			return err
		}

		if lineNo >= startPos.Line && lineNo <= endLine {
			caret := caretUnderline(lineBytes, lineNo, startPos, endLine, endPos, endsAtNewline)
			if caret != "" {
				if err := p.writef("%s | %s\n", gutter, caret); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func caretUnderline(
	lineBytes []byte,
	lineNo int,
	startPos syntax.Pos,
	endLine int,
	endPos syntax.Pos,
	endsAtNewline bool,
) string {
	lineRunes := utf8.RuneCount(lineBytes)

	startCol := 1
	if lineNo == startPos.Line {
		startCol = max(1, startPos.Col)
	}

	var count int
	switch {
	case startPos.Line == endLine && !endsAtNewline:
		count = max(1, endPos.Col-startCol)
	case lineNo == startPos.Line:
		count = max(1, lineRunes-(startCol-1))
	case lineNo == endLine && !endsAtNewline:
		count = max(1, endPos.Col-1)
	default:
		count = max(1, lineRunes)
	}

	var b strings.Builder
	b.Grow(startCol - 1 + count)
	col := 1
	for _, r := range string(lineBytes) {
		if col >= startCol {
			break
		}
		if r == '\t' {
			b.WriteByte('\t')
		} else {
			b.WriteByte(' ')
		}
		col++
	}
	for col < startCol {
		b.WriteByte(' ')
		col++
	}
	for range count {
		b.WriteByte('^')
	}
	return b.String()
}

func (p *TerminalPrompter) renderHelp(finding Finding) error {
	text := strings.TrimSpace(finding.LongHelp)
	if text == "" {
		text = strings.TrimSpace(finding.Summary)
	}
	if text == "" {
		text = "No additional migration note available for this rule."
	}

	if err := p.writeln(); err != nil {
		return err
	}
	for line := range strings.SplitSeq(text, "\n") {
		if err := p.writef("  %s\n", line); err != nil {
			return err
		}
	}
	return nil
}

func (p *TerminalPrompter) writeInvalidChoice(ans string, numChoices int) error {
	if numChoices <= 0 {
		return p.writef("Invalid choice %q; enter s, sa, q, or ?.\n", ans)
	}
	if numChoices == 1 {
		return p.writef("Invalid choice %q; enter 1, 1a, s, sa, a, q, or ?.\n", ans)
	}
	return p.writef("Invalid choice %q; enter 1-%d, 1a-%da, s, sa, a, q, or ?.\n",
		ans, numChoices, numChoices)
}

func parseIndexedChoice(ans string, numChoices int) (int, bool, bool) {
	if ans == "" || numChoices <= 0 {
		return 0, false, false
	}

	remember := false
	numStr := ans
	if strings.HasSuffix(ans, "a") {
		remember = true
		numStr = ans[:len(ans)-1]
	}
	if numStr == "" {
		return 0, false, false
	}

	n, err := strconv.Atoi(numStr)
	if err != nil || n < 1 || n > numChoices {
		return 0, false, false
	}
	return n - 1, remember, true
}

func formatChoiceNumbers(n int) string {
	parts := make([]string, n)
	for i := range n {
		parts[i] = strconv.Itoa(i + 1)
	}
	return strings.Join(parts, "/")
}

func formatChoicePrompt(n int) string {
	if n <= 0 {
		return "s/q/?"
	}
	return formatChoiceNumbers(n) + "/s/a/q/?"
}

func formatApplyAllHint(n int) string {
	parts := make([]string, 0, n+1)
	for i := range n {
		parts = append(parts, strconv.Itoa(i+1)+"a")
	}
	parts = append(parts, "sa")
	return strings.Join(parts, "/")
}
