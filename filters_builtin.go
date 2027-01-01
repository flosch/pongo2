package pongo2

/* Filters that won't be added:
   ----------------------------

   get_static_prefix (reason: web-framework specific)
   pprint (reason: python-specific)
   static (reason: web-framework specific)
*/

/*
   Notable Django behavior references for filter implementations:
   ---------------------------------------------------------------

   - title: Django uses a custom algorithm that capitalizes after any non-letter/digit
     character, then fixes apostrophe and digit cases with regex.
     Django ref: django/utils/text.py capfirst(), re.sub for apostrophe/digit.

   - center: Padding bias for odd margins follows Python's str.center():
     left = marg/2 + (marg & width & 1). Both odd → extra on left, else right.
     Django ref: django/template/defaultfilters.py center() → str.center().

   - slugify: Django preserves underscores in slugs. Underscores are NOT stripped.
     Django ref: django/utils/text.py slugify().

   - filesizeformat: Uses non-breaking space (U+00A0) between number and unit,
     singular "byte" (not "bytes") for exactly 1 byte, and "-" prefix for negatives.
     Django ref: django/template/defaultfilters.py filesizeformat().

   - timesince/timeuntil: Uses calendar-based month/year arithmetic (not fixed
     365/30 approximations). Shows only adjacent time units. Returns "0 minutes"
     for reversed dates.
     Django ref: django/utils/timesince.py.

   - linebreaks: Groups text into paragraphs split by double newlines. Within
     paragraphs, single newlines become <br />. The paragraph algorithm is:
     split by 2+ newlines → each paragraph gets <p>...</p>.
     Django ref: django/utils/html.py linebreaks().

   - unordered_list: Uses tab indentation with depth starting at 1. Items are
     separated by newlines. Nested sublists get <ul>/<li> on separate lines.
     Django ref: django/template/defaultfilters.py unordered_list() → list_formatter().

   - escapejs: Escapes characters 0x00-0x1F, \, ', ", `, <, >, &, =, -, ;,
     U+2028, U+2029 to \uXXXX format (uppercase hex in Django, lowercase in Go).
     Django ref: django/utils/html.py _js_escapes table.

   - wordwrap: Wraps at character column width (not word count). Uses word-boundary
     breaking (long words are not split). Preserves existing newlines.
     Normalizes \r\n and \r to \n before processing. Verified against Django 4.2.
     Django ref: django/utils/text.py wrap().

   - floatformat: Negative arg means "display N decimal places unless the result
     would be all zeros." Positive arg always shows exactly N places.
     Django ref: django/template/defaultfilters.py floatformat().

   - forloop: Django's forloop has counter, counter0, revcounter, revcounter0,
     first, last, parentloop — but NOT a .length attribute.
     Django ref: django/template/defaulttags.py ForNode.

   - urlencode: Encodes like Django's urllib.parse.quote, but escapes / unless
     the argument lists it as safe; Django keeps / by default.

   - iriencode: Encodes like Django's iri_to_uri, i.e. urllib.parse.quote with
     the IRI characters /#%[]=:;$&()+,!?*@'~ as safe.

   - truncatewords: Verified against Django 4.2 with script. Matches Django's
     Truncator(value).words(length, truncate=" …") — space before ellipsis is
     intentional.

   - truncatechars: Verified against Django 4.2 with script.

   - truncatechars_html / truncatewords_html: Like Django's is_safe=True, the
     output is only marked safe if the input was, so untrusted HTML is escaped
     under autoescape. Use |safe before the filter for trusted HTML.

   - escapejs: Verified against Django 4.2 with script. Uses lowercase hex
     (\u000d) instead of Django's uppercase (\u000D) — functionally equivalent.

   - phone2numeric: Verified against Django 4.2 with script.

   - divisibleby: Verified against Django 4.2 with script.

   - yesno: Verified against Django 4.2 with script.

   - templatetag: Verified against Django 4.2 with script.

   Intentional differences from Django:
   - stringformat: Uses Go fmt format verbs instead of Python % formatting.
   - date: Uses Go time formatting (reference time: Mon Jan 2 15:04:05 MST 2006)
     instead of Django's PHP-style format characters.
   - now tag: Uses Go time formatting instead of Django format characters.
   - lorem tag: Uses static pre-defined paragraphs; Django generates random text
     from a word list.
   - firstof tag: Does not support "as variable_name" syntax (feature gap).
*/

import (
	"bytes"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

func mustRegisterFilter(name string, fn FilterFunction) {
	if err := registerFilterBuiltin(name, fn); err != nil {
		panic(err)
	}
}

func mustRegisterValFilter(name string, fn valFilterFunction) {
	if _, existing := builtinValFilters[name]; existing {
		panic(fmt.Sprintf("val filter with name '%s' is already registered", name))
	}
	builtinValFilters[name] = fn
}

func mustRegisterStrFilter(name string, fn strFilterFunction) {
	if _, existing := builtinStrFilters[name]; existing {
		panic(fmt.Sprintf("str filter with name '%s' is already registered", name))
	}
	builtinStrFilters[name] = fn
}

// preserveSafety wraps fn so its result stays marked safe when its input was,
// like a Django filter registered with is_safe=True.
func preserveSafety(fn FilterFunction) FilterFunction {
	return func(in *Value, param *Value) (*Value, error) {
		out, err := fn(in, param)
		if err == nil && out != nil && !out.safe && in.isMarkedSafe() {
			out = &Value{val: out.val, safe: true}
		}
		return out, err
	}
}

// htmlEscapeReplacer is a pre-compiled replacer for HTML escaping.
// Using a single Replacer is more efficient than multiple strings.Replace calls
// because it processes the string in a single pass.
var htmlEscapeReplacer = strings.NewReplacer(
	"&", "&amp;",
	">", "&gt;",
	"<", "&lt;",
	`"`, "&quot;",
	"'", "&#39;",
)

// withInputSafety returns s as a value that is marked safe only if in is.
func withInputSafety(in *Value, s string) *Value {
	if in.isMarkedSafe() {
		return AsSafeValue(s)
	}
	return AsValue(s)
}

// stripQuotedTagsOnce strips all reStriptags matches in a single pass, dropping
// the comment branch once no "-->" remains so unclosed comments are not rescanned.
func stripQuotedTagsOnce(s string) string {
	var b strings.Builder
	re := reStriptags
	lastClose := strings.LastIndex(s, "-->")
	i := 0
	for {
		if i+len("<!--") > lastClose {
			re = reStriptagsNoComment
		}
		loc := re.FindStringIndex(s[i:])
		if loc == nil {
			break
		}
		b.WriteString(s[i : i+loc[0]])
		i += loc[1]
	}
	if i == 0 {
		return s
	}
	b.WriteString(s[i:])
	return b.String()
}

// stripTagsIteratively applies stripQuotedTagsOnce iteratively until convergence.
// This handles obfuscated tags like "<sc<script>ript>" which become "<script>" after first pass.
// Returns an error if stripping doesn't converge within maxIterations.
func stripTagsIteratively(s string, maxIterations int, filterName string) (string, error) {
	for i := range maxIterations {
		if strings.IndexByte(s, '<') < 0 {
			return strings.TrimSpace(s), nil
		}
		prev := s
		s = stripQuotedTagsOnce(s)
		if s == prev {
			return strings.TrimSpace(s), nil
		}
		if i == maxIterations-1 {
			return "", &Error{
				Sender:    filterName,
				OrigError: fmt.Errorf("tag stripping did not converge after max iterations (%d); input may be maliciously crafted", maxIterations),
			}
		}
	}
	return strings.TrimSpace(s), nil
}

func isTagStartByte(c byte) bool {
	return (c >= 'a' && c <= 'z') ||
		(c >= 'A' && c <= 'Z') ||
		c == '!' || c == '/' || c == '?' || c == '['
}

// stripSimpleTagsOnce strips <[a-zA-Z!/?\[][^>]*> in a single linear pass
// for quote-free strings where quoted '>' attributes cannot appear.
func stripSimpleTagsOnce(s string) string {
	var b strings.Builder
	last := 0
	i := 0
	commentsClose := true // false once no "-->" remains in the tail
	for i < len(s) {
		rel := strings.IndexByte(s[i:], '<')
		if rel < 0 {
			break
		}
		start := i + rel
		if commentsClose && strings.HasPrefix(s[start:], "<!--") {
			if end := findHTMLCommentEnd(s, start); end >= 0 {
				if last == 0 {
					b.Grow(len(s))
				}
				b.WriteString(s[last:start])
				last = end + 1
				i = last
				continue
			}
			commentsClose = false
		}
		if start+1 < len(s) && isTagStartByte(s[start+1]) {
			endRel := strings.IndexByte(s[start+2:], '>')
			if endRel < 0 {
				// No closing '>' exists in the tail, so no further tags can close.
				break
			}
			if last == 0 {
				b.Grow(len(s))
			}
			b.WriteString(s[last:start])
			last = start + 2 + endRel + 1
			i = last
			continue
		}
		i = start + 1
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func stripAllTagsSimpleIteratively(s string, maxIterations int, filterName string) (string, error) {
	for i := range maxIterations {
		if strings.IndexByte(s, '<') < 0 {
			return strings.TrimSpace(s), nil
		}
		next := stripSimpleTagsOnce(s)
		if next == s {
			return strings.TrimSpace(s), nil
		}
		s = next
		if i == maxIterations-1 {
			return "", &Error{
				Sender:    filterName,
				OrigError: fmt.Errorf("tag stripping did not converge after max iterations (%d); input may be maliciously crafted", maxIterations),
			}
		}
	}
	return strings.TrimSpace(s), nil
}

// addslashesReplacer is a pre-compiled replacer for adding slashes.
var addslashesReplacer = strings.NewReplacer(
	`\`, `\\`,
	`"`, `\"`,
	"'", `\'`,
)

func init() {
	mustRegisterFilter("escape", preserveSafety(filterEscape))
	mustRegisterFilter("e", preserveSafety(filterEscape)) // alias of `escape`
	mustRegisterFilter("safe", preserveSafety(filterSafe))
	mustRegisterFilter("escapejs", filterEscapejs)

	mustRegisterFilter("add", filterAdd)
	mustRegisterFilter("addslashes", preserveSafety(filterAddslashes))
	mustRegisterFilter("capfirst", preserveSafety(filterCapfirst))
	mustRegisterFilter("center", preserveSafety(filterCenter))
	mustRegisterFilter("cut", filterCut)
	mustRegisterFilter("date", filterDate)
	mustRegisterFilter("default", filterDefault)
	mustRegisterFilter("default_if_none", filterDefaultIfNone)
	mustRegisterFilter("divisibleby", filterDivisibleby)
	mustRegisterFilter("first", filterFirst)
	mustRegisterFilter("floatformat", preserveSafety(filterFloatformat))
	mustRegisterFilter("get_digit", filterGetdigit)
	mustRegisterFilter("iriencode", preserveSafety(filterIriencode))
	// Not preserveSafety: like Django, join escapes its separator and unsafe
	// items itself and marks its result safe (see unescapedFilters).
	mustRegisterFilter("join", filterJoin)
	mustRegisterFilter("last", filterLast)
	mustRegisterFilter("length", filterLength)
	mustRegisterFilter("length_is", filterLengthis)
	mustRegisterFilter("linebreaks", preserveSafety(filterLinebreaks))
	mustRegisterFilter("linebreaksbr", preserveSafety(filterLinebreaksbr))
	mustRegisterFilter("linenumbers", preserveSafety(filterLinenumbers))
	mustRegisterFilter("ljust", preserveSafety(filterLjust))
	mustRegisterFilter("lower", preserveSafety(filterLower))
	mustRegisterFilter("make_list", filterMakelist)
	mustRegisterFilter("phone2numeric", preserveSafety(filterPhone2numeric))
	mustRegisterFilter("pluralize", filterPluralize)
	mustRegisterFilter("random", filterRandom)
	mustRegisterFilter("removetags", preserveSafety(filterRemovetags))
	mustRegisterFilter("rjust", preserveSafety(filterRjust))
	mustRegisterFilter("slice", filterSlice)
	mustRegisterFilter("split", filterSplit)
	// Not preserveSafety (unlike Django): the format string, which may come from
	// a variable, ends up in the output and must not inherit the input's safety.
	mustRegisterFilter("stringformat", filterStringformat)
	mustRegisterFilter("striptags", preserveSafety(filterStriptags))
	mustRegisterFilter("time", filterDate) // time uses filterDate (same golang-format)
	mustRegisterFilter("title", preserveSafety(filterTitle))
	mustRegisterFilter("truncatechars", preserveSafety(filterTruncatechars))
	mustRegisterFilter("truncatechars_html", preserveSafety(filterTruncatecharsHTML))
	mustRegisterFilter("truncatewords", preserveSafety(filterTruncatewords))
	mustRegisterFilter("truncatewords_html", preserveSafety(filterTruncatewordsHTML))
	mustRegisterFilter("upper", filterUpper)
	mustRegisterFilter("urlencode", filterUrlencode)
	mustRegisterFilter("urlize", preserveSafety(filterUrlize))
	mustRegisterFilter("urlizetrunc", preserveSafety(filterUrlizetrunc))
	mustRegisterFilter("wordcount", filterWordcount)
	mustRegisterFilter("wordwrap", preserveSafety(filterWordwrap))
	mustRegisterFilter("yesno", filterYesno)
	mustRegisterFilter("timesince", filterTimesince)
	mustRegisterFilter("timeuntil", filterTimeuntil)
	mustRegisterFilter("dictsort", filterDictsort)
	mustRegisterFilter("dictsortreversed", filterDictsortReversed)
	mustRegisterFilter("unordered_list", filterUnorderedList)
	mustRegisterFilter("slugify", preserveSafety(filterSlugify))
	mustRegisterFilter("filesizeformat", preserveSafety(filterFilesizeformat))
	mustRegisterFilter("safeseq", filterSafeseq)
	mustRegisterFilter("escapeseq", filterEscapeseq)
	mustRegisterFilter("json_script", preserveSafety(filterJSONScript))

	mustRegisterFilter("float", filterFloat)     // pongo-specific
	mustRegisterFilter("integer", filterInteger) // pongo-specific

	mustRegisterStrFilter("striptags", filterStriptagsStr)
	mustRegisterStrFilter("yesno", filterYesnoStr)
	mustRegisterStrFilter("pluralize", filterPluralizeStr)
	mustRegisterStrFilter("upper", filterUpperStr)
	mustRegisterStrFilter("lower", filterLowerStr)
	mustRegisterStrFilter("capfirst", filterCapfirstStr)
	mustRegisterStrFilter("addslashes", filterAddslashesStr)
	mustRegisterStrFilter("cut", filterCutStr)
	mustRegisterStrFilter("date", filterDateStr)
	mustRegisterStrFilter("time", filterDateStr)

	mustRegisterValFilter("safe", filterSafeVal)
	mustRegisterValFilter("default", filterDefaultVal)
	mustRegisterValFilter("default_if_none", filterDefaultIfNoneVal)
	mustRegisterValFilter("length", filterLengthVal)
	mustRegisterValFilter("length_is", filterLengthisVal)
	mustRegisterValFilter("divisibleby", filterDivisiblebyVal)
	mustRegisterValFilter("first", filterFirstVal)
	mustRegisterValFilter("last", filterLastVal)
	mustRegisterValFilter("join", filterJoinVal)
	mustRegisterValFilter("yesno", filterYesnoVal)
}

const ellipsis = "…"

func filterTruncatecharsHelper(s string, newLen int) string {
	runes := []rune(s)
	if len(runes) == 0 {
		return ""
	}
	if newLen < len(runes) {
		if newLen >= 1 {
			// Use proper ellipsis character (…) like Django does
			return string(runes[:newLen-1]) + ellipsis
		}
		// Django returns just the ellipsis for length <= 0
		return ellipsis
	}
	return string(runes)
}

// countHTMLTextRunes counts the number of text runes (non-tag characters)
// in an HTML string, respecting quoted attributes and HTML comments.
func countHTMLTextRunes(value string) int {
	count := 0
	for idx := 0; idx < len(value); {
		c, size := utf8.DecodeRuneInString(value[idx:])
		if c == utf8.RuneError && size == 1 {
			idx += size
			continue
		}
		if c == '<' && idx+size+1 < len(value) {
			_, idx = readHTMLTag(value, idx+size)
			continue
		}
		if c == '<' {
			idx += size
			continue
		}
		count++
		idx += size
	}
	return count
}

// countHTMLWords counts whitespace-separated words outside HTML tags.
func countHTMLWords(value string) int {
	words := 0
	inWord := false
	for idx := 0; idx < len(value); {
		c, size := utf8.DecodeRuneInString(value[idx:])
		if c == utf8.RuneError && size == 1 {
			idx += size
			continue
		}
		if c == '<' && idx+size+1 < len(value) {
			_, idx = readHTMLTag(value, idx+size)
			inWord = false
			continue
		}
		if c == '<' {
			idx += size
			inWord = false
			continue
		}
		if unicode.IsSpace(c) {
			inWord = false
		} else if !inWord {
			words++
			inWord = true
		}
		idx += size
	}
	return words
}

// htmlVoidElements are the elements without end tag, like Django's VOID_ELEMENTS.
var htmlVoidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true,
	"img": true, "input": true, "link": true, "meta": true, "param": true,
	"source": true, "track": true, "wbr": true, "frame": true, "spacer": true,
}

// htmlTagStack holds the open tags of the HTML truncate filters, innermost last.
type htmlTagStack []string

// write writes a tag (its text after "<") to out and tracks open tags like
// Django's TruncateHTMLParser: an end tag only closes the innermost open tag
// with that name (a misnested one leaves every tag open), void elements are
// never open, and self-closing tags are closed right away.
func (s *htmlTagStack) write(out *bytes.Buffer, text string) {
	name, end, selfClosing := parseHTMLTag(text)
	switch {
	case !isValidHTMLTagName(name):
		// Not an element (e.g. a comment, declaration, or malformed tag): keep it as it is.
		out.WriteString("<" + text)
	case end:
		if !htmlVoidElements[name] {
			out.WriteString("</" + name + ">")
		}
		if n := len(*s); n > 0 && (*s)[n-1] == name {
			*s = (*s)[:n-1]
		}
	default:
		out.WriteString("<" + text)
		if htmlVoidElements[name] {
			return
		}
		if selfClosing {
			out.WriteString("</" + name + ">")
			return
		}
		*s = append(*s, name)
	}
}

// writeCloseTags writes end tags for all open tags, innermost first.
func (s htmlTagStack) writeCloseTags(out *bytes.Buffer) {
	for i := len(s) - 1; i >= 0; i-- {
		out.WriteString("</" + s[i] + ">")
	}
}

// parseHTMLTag returns the lower-case name of a tag given as its text after
// "<", and whether it is an end tag or a self-closing tag.
func parseHTMLTag(text string) (name string, end, selfClosing bool) {
	body := strings.TrimSuffix(text, ">")
	if rest, ok := strings.CutPrefix(body, "/"); ok {
		end, body = true, rest
	}
	trimmed := strings.TrimRightFunc(body, unicode.IsSpace)
	if beforeSlash, ok := strings.CutSuffix(trimmed, "/"); ok {
		// Only treat trailing '/' as self-closing when it is right after the tag
		// name or preceded by whitespace or a closing quote, not part of an
		// unquoted attribute value such as href=https://example.com/.
		if beforeSlash != "" {
			last := beforeSlash[len(beforeSlash)-1]
			if last == '"' || last == '\'' || isHTMLWhitespace(last) || !strings.ContainsAny(beforeSlash, " \t\n\r=") {
				selfClosing = true
			}
		}
	}
	if i := strings.IndexFunc(body, func(r rune) bool { return unicode.IsSpace(r) || r == '/' }); i >= 0 {
		body = body[:i]
	}
	return strings.ToLower(body), end, selfClosing
}

// isValidHTMLTagName reports whether name is a safe ASCII HTML element name
// (starts with a lowercase ASCII letter followed by ASCII letters, digits,
// hyphens, or colons), preventing malformed tags from injecting characters into
// synthesized closing tags.
func isValidHTMLTagName(name string) bool {
	if name == "" || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	for i := 1; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == ':' {
			continue
		}
		return false
	}
	return true
}

// readHTMLTag returns the text of the tag starting at idx (just after "<") up
// to and including ">", handling HTML comments and quoted attributes, without
// invalid UTF-8, and the index after it.
func readHTMLTag(value string, idx int) (string, int) {
	var text strings.Builder
	// HTML comment: scan up to "-->" (or HTML5 abrupt closings "<!-->" / "<!--->")
	// so '>' inside comments does not end early. An unclosed comment consumes
	// the remainder of the input, matching HTML5.
	if strings.HasPrefix(value[idx:], "!--") {
		raw := value[idx:]
		nextIdx := len(value)
		if end := findHTMLCommentEnd(value, idx-1); end >= 0 {
			nextIdx = end + 1
			raw = value[idx:nextIdx]
		}
		for i := 0; i < len(raw); {
			c, size := utf8.DecodeRuneInString(raw[i:])
			i += size
			if c == utf8.RuneError && size == 1 {
				continue
			}
			text.WriteRune(c)
		}
		return text.String(), nextIdx
	}

	var quote rune
	for idx < len(value) {
		c, size := utf8.DecodeRuneInString(value[idx:])
		idx += size
		if c == utf8.RuneError && size == 1 {
			continue
		}
		text.WriteRune(c)
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '>' {
			break
		}
	}
	return text.String(), idx
}

// filterTruncateHTMLHelper copies value to newOutput until cond reports the
// limit is reached, passing text runes to fn, and then closes all open tags.
func filterTruncateHTMLHelper(value string, newOutput *bytes.Buffer, cond func() bool, fn func(c rune, s int, idx int) int, finalize func()) {
	var tags htmlTagStack
	idx := 0

	for idx < len(value) && !cond() {
		c, s := utf8.DecodeRuneInString(value[idx:])
		switch {
		case c == utf8.RuneError && s == 1:
			idx += s
		case c == '<' && idx+s+1 < len(value):
			var text string
			text, idx = readHTMLTag(value, idx+s)
			tags.write(newOutput, text)
		case c == '<':
			// A "<" right before the end is kept but does not count as text.
			newOutput.WriteRune(c)
			idx += s
		default:
			idx = fn(c, s, idx)
		}
	}

	finalize()

	tags.writeCloseTags(newOutput)
}

// filterTruncatechars truncates a string if it is longer than the specified number
// of characters. Truncated strings will end with a translatable ellipsis character ("…").
// The ellipsis counts towards the character limit.
//
// Usage:
//
//	{{ "Joel is a slug"|truncatechars:7 }}
//
// Output: "Joel i…"
//
//	{{ "Hi"|truncatechars:5 }}
//
// Output: "Hi" (no truncation needed)
func filterTruncatechars(in *Value, param *Value) (*Value, error) {
	s := in.String()
	newLen := param.Integer()
	return AsValue(filterTruncatecharsHelper(s, newLen)), nil
}

// filterTruncatecharsHTML truncates a string if it is longer than the specified number
// of characters, similar to truncatechars but aware of HTML tags. Any tags that are
// opened in the string and not closed before the truncation point are closed immediately
// after the truncation. HTML tags are not counted towards the character limit.
// Truncated strings will end with an ellipsis character ("…") which counts towards the limit.
// Newlines in the HTML content will be preserved.
//
// Verified against Django 4.2 with script. Like Django (is_safe=True), the output
// is only marked safe if the input was; use |safe before it for trusted HTML.
//
// Usage:
//
//	{{ "<p>Joel is a slug</p>"|safe|truncatechars_html:7 }}
//
// Output: "<p>Joel i…</p>"
func filterTruncatecharsHTML(in *Value, param *Value) (*Value, error) {
	value := in.String()
	maxLen := param.Integer()

	// Count the total number of text runes (excluding HTML tags) to determine
	// whether truncation is actually needed. Without this, we would always
	// reserve space for the ellipsis and truncate even when the full text
	// fits within the limit.
	totalTextRunes := countHTMLTextRunes(value)
	if totalTextRunes == 0 || totalTextRunes <= maxLen {
		// No truncation needed - return original value with tags intact
		return withInputSafety(in, value), nil
	}

	// Reserve one character position for the ellipsis (guard maxLen <= 0 before
	// subtracting 1 so math.MinInt cannot underflow).
	newLen := 0
	if maxLen > 1 {
		newLen = maxLen - 1
	}

	var newOutput bytes.Buffer

	textcounter := 0

	filterTruncateHTMLHelper(value, &newOutput, func() bool {
		return textcounter >= newLen
	}, func(c rune, s int, idx int) int {
		textcounter++
		newOutput.WriteRune(c)

		return idx + s
	}, func() {
		if textcounter >= newLen {
			newOutput.WriteString(ellipsis)
		}
	})

	return withInputSafety(in, newOutput.String()), nil
}

// filterTruncatewords truncates a string after a certain number of words.
// If truncated, a space and Unicode ellipsis (" …") is appended.
//
// Django reference: django/utils/text.py Truncator.words(truncate=" …")
// Verified against Django 4.2 with script — space before ellipsis is intentional.
//
// Usage:
//
//	{{ "Hello beautiful world"|truncatewords:2 }}
//
// Output: "Hello beautiful …"
//
// {{ "Hi"|truncatewords:5 }}
//
// Output: "Hi"
func filterTruncatewords(in *Value, param *Value) (*Value, error) {
	words := strings.Fields(in.String())
	n := param.Integer()
	if n <= 0 {
		return AsValue(""), nil
	}
	nlen := min(len(words), n)
	out := make([]string, 0, nlen)
	for i := range nlen {
		out = append(out, words[i])
	}

	if n < len(words) {
		out = append(out, "\u2026")
	}

	return AsValue(strings.Join(out, " ")), nil
}

// filterTruncatewordsHTML truncates a string after a certain number of words,
// preserving HTML tags. HTML tags are not counted towards the word limit.
// If truncated, an ellipsis ("...") is appended. Open HTML tags are properly closed.
//
// Verified against Django 4.2 with script. Like Django (is_safe=True), the output
// is only marked safe if the input was; use |safe before it for trusted HTML.
//
// Usage:
//
//	{{ "<p>Hello beautiful world</p>"|safe|truncatewords_html:2 }}
//
// Output: "<p>Hello beautiful …</p>"
func filterTruncatewordsHTML(in *Value, param *Value) (*Value, error) {
	value := in.String()
	newLen := max(param.Integer(), 0)

	totalWords := countHTMLWords(value)
	if totalWords == 0 || totalWords <= newLen {
		return withInputSafety(in, value), nil
	}

	newOutput := bytes.NewBuffer(nil)

	wordcounter := 0

	filterTruncateHTMLHelper(value, newOutput, func() bool {
		return wordcounter >= newLen
	}, func(_ rune, _ int, idx int) int {
		// Get next word
		wordFound := false

		for idx < len(value) {
			c2, size2 := utf8.DecodeRuneInString(value[idx:])
			if c2 == utf8.RuneError && size2 == 1 {
				idx += size2
				continue
			}

			if c2 == '<' {
				// HTML tag start: end current word without consuming '<'.
				break
			}

			newOutput.WriteRune(c2)
			idx += size2

			if unicode.IsSpace(c2) {
				// Word ends here, stop capturing it now
				break
			}
			wordFound = true
		}

		if wordFound {
			wordcounter++
		}

		return idx
	}, func() {
		if wordcounter >= newLen {
			newOutput.WriteString("\u2026")
		}
	})

	return withInputSafety(in, newOutput.String()), nil
}

// filterEscape escapes a string's HTML characters. Specifically, it makes these replacements:
//   - < is converted to &lt;
//   - > is converted to &gt;
//   - ' (single quote) is converted to &#39;
//   - " (double quote) is converted to &quot;
//   - & is converted to &amp;
//
// The filter is also available under the alias "e".
//
// Usage:
//
//	{{ "<script>alert('XSS')</script>"|escape }}
//
// Output: "&lt;script&gt;alert(&#39;XSS&#39;)&lt;/script&gt;"
func filterEscape(in *Value, param *Value) (*Value, error) {
	return AsSafeValue(htmlEscapeReplacer.Replace(in.String())), nil
}

// filterSafe marks a string as safe, meaning it will not be HTML-escaped when
// rendered. Use this filter when you know the content is safe and should be
// rendered as-is (e.g., pre-sanitized HTML content).
//
// Usage:
//
//	{{ "<b>Bold text</b>"|safe }}
//
// Output: "<b>Bold text</b>"
//
// Without safe filter (when autoescape is on):
//
//	{{ "<b>Bold text</b>" }}
//
// Output: "&lt;b&gt;Bold text&lt;/b&gt;"
func filterSafe(in *Value, param *Value) (*Value, error) {
	// Only strings are marked (like Django's stringfilter): a marked map or
	// struct would pass its safe flag on to every field read through it.
	if in.IsString() {
		// Mark the value itself so it stays safe when stored via set/with/macro args.
		return &Value{val: in.val, safe: true}, nil
	}
	// A fmt.Stringer becomes its safe string, like Django's str() conversion.
	// Nil pointers are skipped: calling String() on them may panic.
	if !in.IsNil() && in.val.CanInterface() {
		if _, ok := in.val.Interface().(fmt.Stringer); ok {
			return AsSafeValue(in.String()), nil
		}
	}
	return in, nil
}

func filterSafeVal(in Value, _ Value) (Value, error) {
	if in.IsString() {
		in.safe = true
		return in, nil
	}
	if !in.IsNil() {
		ut := in.unpackedValue()
		if ut.IsValid() && ut.CanInterface() && ut.Type().NumMethod() > 0 && ut.Type().Implements(typeOfStringer) {
			return *AsSafeValue(in.String()), nil
		}
	}
	return in, nil
}

// filterEscapejs escapes characters for safe use in JavaScript string literals.
// It converts special characters to their Unicode escape sequences (\uXXXX format).
//
// Characters that are escaped (matching Django's behavior):
//   - Backslash, quotes: \ ' " `
//   - HTML special chars: < > & = -
//   - Semicolon: ;
//   - Control characters: 0x00-0x1F, 0x7F, 0x80-0x9F
//   - Line separators: U+2028, U+2029
//
// Additionally, pongo2 interprets \r and \n escape sequences in the input
// and converts them to their Unicode escapes (\u000D and \u000A).
//
// Note: This filter escapes backticks, making it safe for JavaScript template
// literals as well as single/double quoted strings.
//
// Django reference: django/utils/html.py _js_escapes table.
// Verified against Django 4.2 with script.
// Django difference: uses lowercase hex (\u000d) vs Django's uppercase (\u000D) —
// functionally equivalent per JavaScript spec.
//
// Usage:
//
//	<script>var name = "{{ name|escapejs }}";</script>
//
// With name = "John's \"Quote\"":
//
// Output: <script>var name = "John\u0027s \u0022Quote\u0022";</script>
func writeEscapedJSRune(b *valueLimitBuilder, c rune) error {
	var esc string
	switch c {
	// Characters that must be escaped for JavaScript string and template-literal safety
	case '\\':
		esc = `\u005C`
	case '\'':
		esc = `\u0027`
	case '"':
		esc = `\u0022`
	case '`':
		esc = `\u0060`
	case '$':
		esc = `\u0024`
	case '{':
		esc = `\u007B`
	case '<':
		esc = `\u003C`
	case '>':
		esc = `\u003E`
	case '&':
		esc = `\u0026`
	case '=':
		esc = `\u003D`
	case '-':
		esc = `\u002D`
	case ';':
		esc = `\u003B`
	case '\u2028': // Line separator
		esc = `\u2028`
	case '\u2029': // Paragraph separator
		esc = `\u2029`
	default:
		// Control characters (0x00-0x1F, 0x7F, 0x80-0x9F)
		if c <= 0x1F || c == 0x7F || (c >= 0x80 && c <= 0x9F) {
			const hex = "0123456789ABCDEF"
			buf := [6]byte{'\\', 'u', '0', '0', hex[(c>>4)&0xF], hex[c&0xF]}
			_, err := b.Write(buf[:])
			return err
		}
		_, err := b.WriteRune(c)
		return err
	}
	_, err := b.WriteString(esc)
	return err
}

func filterEscapejsCore(in *Value, limit int) (*Value, error) {
	sin := in.String()

	b := valueLimitBuilder{limit: limit}

	// Use index-based iteration to handle pongo2-specific \r and \n escape sequences
	idx := 0
	for idx < len(sin) {
		c, size := utf8.DecodeRuneInString(sin[idx:])
		if c == utf8.RuneError && size == 1 {
			// Invalid UTF-8, skip
			idx += size
			continue
		}

		// Handle pongo2-specific escape sequences: \r -> \u000D, \n -> \u000A,
		// and \\ -> \u005C\u005C so \\n does not turn into \u005C\u000A.
		if c == '\\' && idx+size < len(sin) {
			var seq string
			switch sin[idx+size] {
			case '\\':
				seq = `\u005C\u005C`
			case 'r':
				seq = `\u000D`
			case 'n':
				seq = `\u000A`
			}
			if seq != "" {
				if _, err := b.WriteString(seq); err != nil {
					return nil, err
				}
				idx += size + 1
				continue
			}
		}

		if err := writeEscapedJSRune(&b, c); err != nil {
			return nil, err
		}

		idx += size
	}

	return AsSafeValue(b.String()), nil
}

func filterEscapejs(in *Value, param *Value) (*Value, error) {
	return filterEscapejsCore(in, 0)
}

func filterEscapejsLimited(in, _ *Value, limit int, _ bool) (*Value, error) {
	return filterEscapejsCore(in, limit)
}

// filterAdd adds the argument to the value like Django: both are converted to
// integers like Python's int() first (strings holding integers are parsed),
// except that a float operand makes it a float sum instead of truncating.
// Otherwise they are added like Python's + operator: strings are
// concatenated, lists joined, and anything else yields "".
//
// Usage with numbers:
//
//	{{ 5|add:3 }}
//
// Output: 8
//
//	{{ "10"|add:5 }}
//
// Output: 15
//
//	{{ 3.5|add:2.1 }}
//
// Output: 5.600000
//
// Usage with strings:
//
//	{{ "Hello "|add:"World" }}
//
// Output: "Hello World"
func filterAdd(in *Value, param *Value) (*Value, error) {
	if in.IsFloat() || param.IsFloat() {
		if a, ok := addFloat(in); ok {
			if b, ok := addFloat(param); ok {
				return AsValue(a + b), nil
			}
		}
	} else if a, ok := pyInt(in); ok {
		if b, ok := pyInt(param); ok {
			return AsValue(a + b), nil
		}
	}
	return pyAdd(in, param), nil
}

// addFloat converts an operand of a float sum in add: floats keep their value
// and anything pyInt accepts converts.
func addFloat(v *Value) (float64, bool) {
	if v.IsFloat() {
		return v.Float(), true
	}
	i, ok := pyInt(v)
	return float64(i), ok
}

// pyInt converts v to an integer like Python's int() does for integers,
// booleans and strings holding an integer.
func pyInt(v *Value) (int, bool) {
	switch {
	case v.IsInteger():
		return v.Integer(), true
	case v.IsBool():
		if v.Bool() {
			return 1, true
		}
		return 0, true
	case v.IsString():
		return parsePyInt(v.String())
	default:
		return 0, false
	}
}

// parsePyInt parses s like Python's int(s): surrounding whitespace, a sign and
// single underscores between digits are allowed.
func parsePyInt(s string) (int, bool) {
	s = strings.TrimSpace(s)
	sign := ""
	if s != "" && (s[0] == '+' || s[0] == '-') {
		sign, s = s[:1], s[1:]
	}
	digits, ok := pyDigits(s)
	if !ok || digits == "" {
		return 0, false
	}
	i, err := strconv.Atoi(sign + digits)
	return i, err == nil
}

// pyAdd adds in and param like Python's + operator, the fallback of Django's
// add filter: strings concatenate (safe only if both are), lists join, and
// anything else yields "".
func pyAdd(in, param *Value) *Value {
	switch {
	case in.IsString() && param.IsString():
		s := in.String() + param.String()
		if in.isMarkedSafe() && param.isMarkedSafe() {
			return AsSafeValue(s)
		}
		return AsValue(s)
	case in.IsSliceOrArray() && param.IsSliceOrArray():
		items := make([]*Value, 0, in.Len()+param.Len())
		for _, list := range [...]*Value{in, param} {
			for i := range list.Len() {
				items = append(items, list.Index(i))
			}
		}
		return AsValue(items)
	default:
		return valueEmpty
	}
}

// filterAddslashes adds backslashes before quotes and backslashes.
// Useful for escaping strings in CSV or JavaScript contexts.
//
// Usage:
//
//	{{ "I'm using \"pongo2\""|addslashes }}
//
// Output: "I\'m using \"pongo2\""
func filterAddslashes(in *Value, param *Value) (*Value, error) {
	return AsValue(addslashesReplacer.Replace(in.String())), nil
}

func filterAddslashesStr(in Value, _ Value) (string, bool, error) {
	return addslashesReplacer.Replace(in.String()), in.isMarkedSafe(), nil
}

// filterCut removes all occurrences of the argument from the string. Like
// Django, a safe input stays safe unless ";" is cut (which can break entities).
//
// Usage:
//
//	{{ "Hello World"|cut:" " }}
//
// Output: "HelloWorld"
//
//	{{ "String with spaces"|cut:" " }}
//
// Output: "Stringwithspaces"
func filterCutCore(in Value, param Value) (string, bool) {
	arg := param.String()
	out := strings.ReplaceAll(in.String(), arg, "")
	return out, !strings.Contains(arg, ";") && in.isMarkedSafe()
}

func filterCut(in *Value, param *Value) (*Value, error) {
	out, safe := filterCutCore(*in, *param)
	if safe {
		return AsSafeValue(out), nil
	}
	return AsValue(out), nil
}

func filterCutStr(in Value, param Value) (string, bool, error) {
	out, safe := filterCutCore(in, param)
	return out, safe, nil
}

// filterLength returns the length of the value. Works with strings (character count),
// slices, arrays, and maps.
//
// Usage with strings:
//
//	{{ "Hello"|length }}
//
// Output: 5
//
// Usage with lists:
//
//	{% set items = ["a", "b", "c"] %}{{ items|length }}
//
// Output: 3
func filterLength(in *Value, param *Value) (*Value, error) {
	return asIntValue(in.Len()), nil
}

func filterLengthVal(in Value, _ Value) (Value, error) {
	return *asIntValue(in.Len()), nil
}

// filterLengthis returns true if the value's length equals the argument.
// Useful in conditional expressions.
//
// Usage:
//
//	{% if items|length_is:3 %}Exactly 3 items{% endif %}
//
//	{{ "Hello"|length_is:5 }}
//
// Output: True
func parseStrictInt(v Value) (int, bool) {
	rv := v.getResolvedValue()
	if !rv.IsValid() {
		return 0, false
	}
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return int(rv.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		u := rv.Uint()
		if u > math.MaxInt {
			return 0, false
		}
		return int(u), true
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f {
			return 0, false
		}
		if f < float64(math.MinInt) || f >= float64(math.MaxInt) {
			return 0, false
		}
		return int(f), true
	case reflect.String:
		s := strings.TrimSpace(rv.String())
		if s == "" {
			return 0, false
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return int(n), true
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f {
			if f >= float64(math.MinInt) && f < float64(math.MaxInt) {
				return int(f), true
			}
		}
		return 0, false
	default:
		return 0, false
	}
}

func valueHasLen(v Value) bool {
	rv := v.getResolvedValue()
	if !rv.IsValid() {
		return false
	}
	switch rv.Kind() {
	case reflect.String, reflect.Slice, reflect.Array, reflect.Map, reflect.Chan:
		return true
	default:
		return false
	}
}

func filterLengthisCore(in Value, param Value) bool {
	if !valueHasLen(in) {
		return false
	}
	n, ok := parseStrictInt(param)
	if !ok {
		return false
	}
	return in.Len() == n
}

func filterLengthis(in *Value, param *Value) (*Value, error) {
	return asBoolValue(filterLengthisCore(*in, *param)), nil
}

func filterLengthisVal(in Value, param Value) (Value, error) {
	return *asBoolValue(filterLengthisCore(in, param)), nil
}

// filterDefault returns the argument if the value is falsy (empty string, 0,
// nil, false, empty slice/map). Otherwise returns the original value.
//
// Usage:
//
//	{{ name|default:"Guest" }}
//
// If name is empty or not set, output: "Guest"
// If name is "John", output: "John"
//
//	{{ 0|default:42 }}
//
// Output: 42
func filterDefault(in *Value, param *Value) (*Value, error) {
	if !in.IsTrue() {
		return param, nil
	}
	return in, nil
}

func filterDefaultVal(in Value, param Value) (Value, error) {
	if !in.IsTrue() {
		return param, nil
	}
	return in, nil
}

// filterDefaultIfNone returns the argument only if the value is nil.
// Unlike "default", this only triggers on nil values, not on other falsy values
// like 0, false, or empty strings.
//
// Usage:
//
//	{{ value|default_if_none:"N/A" }}
//
// If value is nil, output: "N/A"
// If value is 0, output: 0 (unlike default filter)
// If value is "", output: "" (unlike default filter)
func filterDefaultIfNone(in *Value, param *Value) (*Value, error) {
	if in.IsNil() {
		return param, nil
	}
	return in, nil
}

func filterDefaultIfNoneVal(in Value, param Value) (Value, error) {
	if in.IsNil() {
		return param, nil
	}
	return in, nil
}

// filterDivisibleby returns true if the value is divisible by the argument.
// Returns false if the argument is 0 (to avoid division by zero).
//
// Usage:
//
//	{{ 21|divisibleby:7 }}
//
// Output: True
//
//	{% if forloop.Counter|divisibleby:2 %}even{% else %}odd{% endif %}
func filterDivisiblebyCore(in Value, param Value) bool {
	d, ok := parseStrictInt(param)
	if !ok || d == 0 {
		return false
	}
	n, ok := parseStrictInt(in)
	if !ok {
		return false
	}
	return n%d == 0
}

func filterDivisibleby(in *Value, param *Value) (*Value, error) {
	return asBoolValue(filterDivisiblebyCore(*in, *param)), nil
}

func filterDivisiblebyVal(in Value, param Value) (Value, error) {
	return *asBoolValue(filterDivisiblebyCore(in, param)), nil
}

// filterFirst returns the first element of a slice/array or the first character
// of a string. Returns an empty string if the input is empty.
//
// Usage with list:
//
//	{{ ["a", "b", "c"]|first }}
//
// Output: "a"
//
// Usage with string:
//
//	{{ "Hello"|first }}
//
// Output: "H"
func filterFirst(in *Value, param *Value) (*Value, error) {
	if in.CanSlice() && in.Len() > 0 {
		return in.Index(0), nil
	}
	return valueEmpty, nil
}

func filterFirstVal(in Value, _ Value) (Value, error) {
	if in.CanSlice() && in.Len() > 0 {
		return *in.Index(0), nil
	}
	return *valueEmpty, nil
}

// filterGetdigit returns the digit at position N from the right (1-indexed).
// Position 1 is the rightmost digit. Returns the original value if N is out of range.
//
// Usage:
//
//	{{ 123456789|get_digit:1 }}
//
// Output: 9 (rightmost digit)
//
//	{{ 123456789|get_digit:2 }}
//
// Output: 8
//
//	{{ 123456789|get_digit:9 }}
//
// Output: 1 (leftmost digit)
func filterGetdigit(in *Value, param *Value) (*Value, error) {
	i := param.Integer()
	if i <= 0 {
		return in, nil
	}

	// Convert to string and validate it contains only digits (and optional leading minus).
	// This matches Django's behavior: int(value) must succeed, then we work with
	// the absolute value's digit string.
	s := in.String()

	// Determine the start of digits (skip optional leading minus sign)
	start := 0
	if len(s) > 0 && s[0] == '-' {
		start = 1
	}
	digits := s[start:]

	// Verify all remaining characters are digits; if not, return original value
	for j := 0; j < len(digits); j++ {
		if digits[j] < '0' || digits[j] > '9' {
			return in, nil
		}
	}

	l := len(digits)
	if l == 0 || i > l {
		return in, nil
	}

	return AsValue(int(digits[l-i] - '0')), nil
}

// filterIRIChars are the characters iriencode keeps besides the unreserved
// ones, as in Django's iri_to_uri.
const filterIRIChars = "/#%[]=:;$&()+,!?*@'~"

// filterIriencode encodes an IRI (Internationalized Resource Identifier) for
// use in URLs like Django's iriencode: it keeps the characters that are valid
// in IRIs (such as /, #, %, etc.) and percent-encodes the others like urlencode.
//
// Usage:
//
//	{{ "https://example.com/path with spaces"|iriencode }}
//
// Output: "https://example.com/path%20with%20spaces"
//
//	{{ "/search?q=hello world"|iriencode }}
//
// Output: "/search?q=hello%20world"
func filterIriencode(in *Value, param *Value) (*Value, error) {
	return AsValue(urlQuote(in.String(), filterIRIChars)), nil
}

func filterJoinString(s, sep string, escape bool, limit int, esc FilterFunction) (string, error) {
	b := valueLimitBuilder{limit: limit, esc: esc}
	if sep == "" {
		// Joining the runes of a string without a separator yields the string.
		if escape {
			if limit == 0 && esc == nil {
				return htmlEscapeReplacer.Replace(s), nil
			}
			if err := writeHTMLSegment(&b, s, true); err != nil {
				return "", err
			}
			return b.String(), nil
		}
		if limit > 0 && len(s) > limit {
			return "", errValueLimitExceeded
		}
		return s, nil
	}
	gaps := max(utf8.RuneCountInString(s)-1, 0)
	if gaps <= (math.MaxInt-len(s))/len(sep) {
		grow := len(s) + gaps*len(sep)
		if limit > 0 && esc == nil && grow > limit {
			return "", errValueLimitExceeded
		}
		if grow <= 1<<20 {
			b.Grow(grow)
		}
	}
	for i, r := range s {
		if i > 0 {
			if _, err := b.WriteString(sep); err != nil {
				return "", err
			}
		}
		if escape && esc != nil {
			if err := writeHTMLSegment(&b, string(r), true); err != nil {
				return "", err
			}
		} else if escape && r < utf8.RuneSelf {
			if err := writeEscapedHTML(&b, s[i:i+1]); err != nil {
				return "", err
			}
		} else {
			if _, err := b.WriteRune(r); err != nil {
				return "", err
			}
		}
	}
	return b.String(), nil
}

// filterJoinCore joins the items of in, or the runes of a string, with param,
// HTML-escaping the separator and every item not marked safe if autoescape is
// set; it reports false if in cannot be joined. When limit > 0, it aborts with
// errValueLimitExceeded as soon as output bytes exceed limit.
func filterJoinCore(in Value, param Value, autoescape bool, limit int, esc FilterFunction) (string, bool, error) {
	if !in.CanSlice() {
		return "", false, nil
	}
	var sep string
	if in.Len() > 1 {
		sep = param.String()
		if autoescape && !param.isMarkedSafe() {
			if limit > 0 || esc != nil {
				sb := valueLimitBuilder{limit: limit, esc: esc}
				if err := writeHTMLSegment(&sb, sep, true); err != nil {
					return "", false, err
				}
				sep = sb.String()
			} else {
				sep = htmlEscapeReplacer.Replace(sep)
			}
		} else if limit > 0 && len(sep) > limit {
			return "", false, errValueLimitExceeded
		}
	}

	if in.IsString() {
		s, err := filterJoinString(in.String(), sep, autoescape && !in.isMarkedSafe(), limit, esc)
		if err != nil {
			return "", false, err
		}
		return s, true, nil
	}

	b := valueLimitBuilder{limit: limit, esc: esc}
	rv := in.getResolvedValue()
	for i := range rv.Len() {
		if i > 0 {
			if _, err := b.WriteString(sep); err != nil {
				return "", false, err
			}
		}
		item := valueFromReflect(rv.Index(i))
		if err := writeHTMLSegment(&b, item.String(), autoescape && !item.isMarkedSafe()); err != nil {
			return "", false, err
		}
	}
	return b.String(), true, nil
}

// filterJoin joins a list with the given separator string. For strings, each
// character is joined with the separator. Like Django under autoescape, it
// escapes the separator and every item not marked safe and marks the result
// safe; templates use filterJoinUnescaped while autoescape is off.
//
// Usage with list:
//
//	{{ ["apple", "banana", "cherry"]|join:", " }}
//
// Output: "apple, banana, cherry"
//
// Usage with string:
//
//	{{ "abc"|join:"-" }}
//
// Output: "a-b-c"
func filterJoin(in *Value, param *Value) (*Value, error) {
	s, ok, _ := filterJoinCore(*in, *param, true, 0, nil)
	if !ok {
		return in, nil
	}
	return AsSafeValue(s), nil
}

// filterJoinUnescaped joins like filterJoin without escaping anything, for use while autoescape is off.
func filterJoinUnescaped(in *Value, param *Value) (*Value, error) {
	s, ok, _ := filterJoinCore(*in, *param, false, 0, nil)
	if !ok {
		return in, nil
	}
	return AsValue(s), nil
}

func filterJoinCustom(in, param *Value, limit int, autoescape bool, esc FilterFunction) (*Value, error) {
	s, ok, err := filterJoinCore(*in, *param, autoescape, limit, esc)
	if err != nil {
		return nil, err
	}
	if !ok {
		return in, nil
	}
	if autoescape {
		return AsSafeValue(s), nil
	}
	return AsValue(s), nil
}

func filterJoinLimited(in, param *Value, limit int, autoescape bool) (*Value, error) {
	return filterJoinCustom(in, param, limit, autoescape, nil)
}

// filterJoinVal is the value-based fast path of filterJoin.
func filterJoinVal(in Value, param Value) (Value, error) {
	s, ok, _ := filterJoinCore(in, param, true, 0, nil)
	if !ok {
		return in, nil
	}
	if s == "" {
		return *valueSafeEmpty, nil
	}
	return Value{val: reflect.ValueOf(s), safe: true}, nil
}

// filterLast returns the last element of a slice/array or the last character
// of a string. Returns an empty string if the input is empty.
//
// Usage with list:
//
//	{{ ["a", "b", "c"]|last }}
//
// Output: "c"
//
// Usage with string:
//
//	{{ "Hello"|last }}
//
// Output: "o"
func filterLast(in *Value, param *Value) (*Value, error) {
	if in.CanSlice() && in.Len() > 0 {
		return in.Index(in.Len() - 1), nil
	}
	return valueEmpty, nil
}

func filterLastVal(in Value, _ Value) (Value, error) {
	if in.CanSlice() && in.Len() > 0 {
		return *in.Index(in.Len() - 1), nil
	}
	return *valueEmpty, nil
}

// filterUpper converts a string to uppercase.
//
// Usage:
//
//	{{ "Hello World"|upper }}
//
// Output: "HELLO WORLD"
func filterUpper(in *Value, param *Value) (*Value, error) {
	return AsValue(strings.ToUpper(in.String())), nil
}

func filterUpperStr(in Value, _ Value) (string, bool, error) {
	return strings.ToUpper(in.String()), false, nil
}

// filterLower converts a string to lowercase.
//
// Usage:
//
//	{{ "Hello World"|lower }}
//
// Output: "hello world"
func filterLower(in *Value, param *Value) (*Value, error) {
	return AsValue(strings.ToLower(in.String())), nil
}

func filterLowerStr(in Value, _ Value) (string, bool, error) {
	return strings.ToLower(in.String()), in.isMarkedSafe(), nil
}

// filterMakelist converts a string into a list of individual characters.
// Each character becomes a separate element in the resulting list.
//
// Usage:
//
//	{{ "abc"|make_list }}
//
// Output: ["a", "b", "c"]
//
//	{% for char in "Hello"|make_list %}{{ char }}-{% endfor %}
//
// Output: "H-e-l-l-o-"
func filterMakelistCore(in *Value, limit int) (*Value, error) {
	s := in.String()
	if limit > 0 {
		if len(s) > limit || saturatingAdd(len(s), utf8.RuneCountInString(s)) > limit {
			return nil, errValueLimitExceeded
		}
	}
	result := make([]string, 0, len(s))
	for _, c := range s {
		result = append(result, string(c))
	}
	return AsValue(result), nil
}

func filterMakelist(in *Value, param *Value) (*Value, error) {
	return filterMakelistCore(in, 0)
}

func filterMakelistLimited(in, _ *Value, limit int, _ bool) (*Value, error) {
	return filterMakelistCore(in, limit)
}

// filterCapfirst capitalizes the first character of a string.
// Only the first character is affected; the rest remains unchanged.
//
// Usage:
//
//	{{ "hello world"|capfirst }}
//
// Output: "Hello world"
//
//	{{ "hELLO"|capfirst }}
//
// Output: "HELLO"
func filterCapfirstCore(in Value) string {
	t := in.String()
	if t == "" {
		return ""
	}
	r, size := utf8.DecodeRuneInString(t)
	return strings.ToUpper(string(r)) + t[size:]
}

func filterCapfirst(in *Value, param *Value) (*Value, error) {
	return AsValue(filterCapfirstCore(*in)), nil
}

func filterCapfirstStr(in Value, _ Value) (string, bool, error) {
	return filterCapfirstCore(in), in.isMarkedSafe(), nil
}

const maxCharPadding = 10000

// filterCenter centers the value in a field of a given width by padding with spaces.
// If the original string is longer than the specified width, no padding is added.
//
// Usage:
//
//	"[{{ "hello"|center:11 }}]"
//
// Output: "[   hello   ]"
//
//	{{ "test"|center:10 }}
//
// Output: "   test   "
func filterCenter(in *Value, param *Value) (*Value, error) {
	s := in.String()
	width := param.Integer()
	slen := utf8.RuneCountInString(s)
	if width <= slen {
		return AsValue(s), nil
	}

	spaces := width - slen

	if spaces > maxCharPadding {
		return nil, &Error{
			Sender:    "filter:center",
			OrigError: fmt.Errorf("filter center doesn't support more than %v padding chars", maxCharPadding),
		}
	}

	// Match Python's str.center() padding bias:
	// When odd padding, extra space goes left if width is also odd, right otherwise.
	left := spaces/2 + (spaces & width & 1)
	right := spaces - left

	return AsValue(fmt.Sprintf("%s%s%s", strings.Repeat(" ", left),
		s, strings.Repeat(" ", right))), nil
}

// filterDateCore formats a time.Time value, or a string in one of the
// timeStringLayouts, according to the given Go time format string.
// This filter is also used for the "time" filter (same implementation).
// The format string uses Go's time formatting reference: Mon Jan 2 15:04:05 MST 2006.
//
// Django difference: Django uses PHP-style format characters (e.g., "Y-m-d" for
// "2024-03-15"); pongo2 uses Go's reference time format instead.
//
// Usage:
//
//	{{ myDate|date:"2006-01-02" }}
//
// Output: "2024-03-15" (example)
//
//	{{ myDate|date:"Monday, January 2, 2006" }}
//
// Output: "Friday, March 15, 2024" (example)
//
//	{{ myTime|time:"15:04:05" }}
//
// Output: "14:30:00" (example)
func filterDateCore(in Value, param Value) (string, error) {
	t, ok := timeValue(&in)
	if !ok {
		return "", &Error{
			Sender:    "filter:date",
			OrigError: errors.New("filter input argument must be a time.Time or an RFC 3339 or YYYY-MM-DD string"),
		}
	}
	return t.Format(param.String()), nil
}

// timeStringLayouts are the string formats the time filters parse: both are
// ISO 8601 and unambiguous, unlike formats such as 01/02/2006.
var timeStringLayouts = [...]string{time.RFC3339, time.DateOnly}

// timeValue returns the time of v, parsing strings in one of the timeStringLayouts.
func timeValue(v *Value) (time.Time, bool) {
	if v.IsTime() {
		return v.Time(), true
	}
	if !v.IsString() {
		return time.Time{}, false
	}
	for _, layout := range timeStringLayouts {
		if t, err := time.Parse(layout, v.String()); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// filterDate applies filterDateCore for the date and time filters.
func filterDate(in *Value, param *Value) (*Value, error) {
	s, err := filterDateCore(*in, *param)
	if err != nil {
		return nil, err
	}
	return AsValue(s), nil
}

// filterDateStr applies filterDateCore on the string fast path.
func filterDateStr(in Value, param Value) (string, bool, error) {
	s, err := filterDateCore(in, param)
	if err != nil {
		return "", false, err
	}
	return s, false, nil
}

// filterFloat converts a value to a floating-point number.
// This is a pongo2-specific filter (not in Django).
//
// Usage:
//
//	{{ "3.14"|float }}
//
// Output: 3.140000
//
//	{{ 42|float }}
//
// Output: 42.000000
func filterFloat(in *Value, param *Value) (*Value, error) {
	return AsValue(in.Float()), nil
}

// filterInteger converts a value to an integer.
// This is a pongo2-specific filter (not in Django).
// Floating-point values are truncated.
//
// Usage:
//
//	{{ "42"|integer }}
//
// Output: 42
//
//	{{ 3.7|integer }}
//
// Output: 3
func filterInteger(in *Value, param *Value) (*Value, error) {
	return AsValue(in.Integer()), nil
}

// filterLinebreaks converts newlines in plain text to appropriate HTML.
// Single newlines become <br /> tags, and double newlines (blank lines)
// start a new paragraph with <p>...</p> tags.
//
// Uses the same algorithm as Django: split text on two or more consecutive
// newlines to form paragraphs, then replace remaining single newlines
// with <br /> within each paragraph.
//
// Unless the input is marked safe (e.g. via |safe), it is HTML-escaped
// first while autoescape is on, like Django.
//
// Usage:
//
//	{{ "First line\nSecond line"|linebreaks }}
//
// Output: "<p>First line<br />Second line</p>"
//
//	{{ "Para 1\n\nPara 2"|linebreaks }}
//
// Output: "<p>Para 1</p>\n\n<p>Para 2</p>"
func writeHTMLSegment(w *valueLimitBuilder, s string, escape bool) error {
	if escape {
		if w.esc != nil {
			escaped, err := w.esc(AsValue(s), valueNil)
			if err != nil {
				return err
			}
			if escaped == nil {
				return nil
			}
			_, err = w.WriteString(escaped.String())
			return err
		}
		return writeEscapedHTML(w, s)
	}
	_, err := w.WriteString(s)
	return err
}

func filterLinebreaksCore(in *Value, limit int, esc FilterFunction) (*Value, error) {
	s := in.String()
	escape := !in.isMarkedSafe()
	b := valueLimitBuilder{limit: limit, esc: esc}
	if _, err := b.WriteString("<p>"); err != nil {
		return nil, err
	}
	segStart := 0
	for i := 0; i < len(s); {
		if s[i] != '\n' && s[i] != '\r' {
			i++
			continue
		}
		if i > segStart {
			if err := writeHTMLSegment(&b, s[segStart:i], escape); err != nil {
				return nil, err
			}
		}
		newlines := 0
		for i < len(s) && (s[i] == '\n' || s[i] == '\r') {
			if s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
				i += 2
			} else {
				i++
			}
			newlines++
		}
		if newlines >= 2 {
			if _, err := b.WriteString("</p>\n\n<p>"); err != nil {
				return nil, err
			}
		} else {
			if _, err := b.WriteString("<br />"); err != nil {
				return nil, err
			}
		}
		segStart = i
	}
	if segStart < len(s) {
		if err := writeHTMLSegment(&b, s[segStart:], escape); err != nil {
			return nil, err
		}
	}
	if _, err := b.WriteString("</p>"); err != nil {
		return nil, err
	}
	return AsSafeValue(b.String()), nil
}

func filterLinebreaks(in *Value, param *Value) (*Value, error) {
	return filterLinebreaksCore(in, 0, nil)
}

func filterLinebreaksCustom(in, _ *Value, limit int, _ bool, esc FilterFunction) (*Value, error) {
	return filterLinebreaksCore(in, limit, esc)
}

func filterLinebreaksLimited(in, _ *Value, limit int, _ bool) (*Value, error) {
	return filterLinebreaksCore(in, limit, nil)
}

// filterSplit splits a string by the given separator and returns a list.
//
// Usage:
//
//	{{ "a,b,c"|split:"," }}
//
// Output: ["a", "b", "c"]
//
//	{% for item in "one-two-three"|split:"-" %}{{ item }} {% endfor %}
//
// Output: "one two three "
func filterSplit(in *Value, param *Value) (*Value, error) {
	chunks := strings.Split(in.String(), param.String())

	return AsValue(chunks), nil
}

// filterLinebreaksbr converts all newlines in a string to HTML <br /> tags.
// Unlike linebreaks, this filter does not wrap text in <p> tags.
//
// Unless the input is marked safe (e.g. via |safe), it is HTML-escaped
// first while autoescape is on, like Django.
//
// Usage:
//
//	{{ "First line\nSecond line\nThird line"|linebreaksbr }}
//
// Output: "First line<br />Second line<br />Third line"
func filterLinebreaksbrCore(in *Value, limit int, esc FilterFunction) (*Value, error) {
	s := in.String()
	escape := !in.isMarkedSafe()
	b := valueLimitBuilder{limit: limit, esc: esc}
	segStart := 0
	for i := 0; i < len(s); {
		if s[i] != '\n' && s[i] != '\r' {
			i++
			continue
		}
		if i > segStart {
			if err := writeHTMLSegment(&b, s[segStart:i], escape); err != nil {
				return nil, err
			}
		}
		if _, err := b.WriteString("<br />"); err != nil {
			return nil, err
		}
		if s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
			i += 2
		} else {
			i++
		}
		segStart = i
	}
	if segStart < len(s) {
		if err := writeHTMLSegment(&b, s[segStart:], escape); err != nil {
			return nil, err
		}
	}
	return AsSafeValue(b.String()), nil
}

func filterLinebreaksbr(in *Value, param *Value) (*Value, error) {
	return filterLinebreaksbrCore(in, 0, nil)
}

func filterLinebreaksbrCustom(in, _ *Value, limit int, _ bool, esc FilterFunction) (*Value, error) {
	return filterLinebreaksbrCore(in, limit, esc)
}

func filterLinebreaksbrLimited(in, _ *Value, limit int, _ bool) (*Value, error) {
	return filterLinebreaksbrCore(in, limit, nil)
}

// filterLinenumbers prepends line numbers to each line in the text.
// Line numbering starts at 1.
//
// Usage:
//
//	{{ "first\nsecond\nthird"|linenumbers }}
//
// Output:
//
//  1. first
//  2. second
//  3. third
func filterLinenumbersCore(in *Value, limit int) (*Value, error) {
	s := in.String()
	lines, normalizedLen := countNormalizedLines(s)
	width := len(strconv.Itoa(lines))
	prefixLen := width + 2 // "<num>. "
	if limit > 0 {
		if lines > math.MaxInt/prefixLen || saturatingAdd(normalizedLen, lines*prefixLen) > limit {
			return nil, errValueLimitExceeded
		}
	}
	b := valueLimitBuilder{limit: limit}
	lineNum := 1
	lineStart := 0
	writeLine := func(line string, first bool) error {
		if !first {
			if err := b.WriteByte('\n'); err != nil {
				return err
			}
		}
		numStr := strconv.Itoa(lineNum)
		for range width - len(numStr) {
			if err := b.WriteByte('0'); err != nil {
				return err
			}
		}
		if _, err := b.WriteString(numStr); err != nil {
			return err
		}
		if _, err := b.WriteString(". "); err != nil {
			return err
		}
		if _, err := b.WriteString(line); err != nil {
			return err
		}
		lineNum++
		return nil
	}
	for i := 0; i < len(s); {
		if s[i] != '\n' && s[i] != '\r' {
			i++
			continue
		}
		if err := writeLine(s[lineStart:i], lineNum == 1); err != nil {
			return nil, err
		}
		if s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
			i += 2
		} else {
			i++
		}
		lineStart = i
	}
	if err := writeLine(s[lineStart:], lineNum == 1); err != nil {
		return nil, err
	}
	return AsValue(b.String()), nil
}

func filterLinenumbers(in *Value, param *Value) (*Value, error) {
	return filterLinenumbersCore(in, 0)
}

func filterLinenumbersLimited(in, _ *Value, limit int, _ bool) (*Value, error) {
	return filterLinenumbersCore(in, limit)
}

// filterLjust left-aligns the value in a field of a given width by padding
// spaces on the right. If the original string is longer than the specified width,
// no padding is added.
//
// Usage:
//
//	"[{{ "hello"|ljust:10 }}]"
//
// Output: "[hello     ]"
func filterLjust(in *Value, param *Value) (*Value, error) {
	s := in.String()
	width := param.Integer()
	slen := utf8.RuneCountInString(s)
	if width <= slen {
		return AsValue(s), nil
	}
	times := width - slen
	if times > maxCharPadding {
		return nil, &Error{
			Sender:    "filter:ljust",
			OrigError: fmt.Errorf("ljust doesn't support more padding than %d chars", maxCharPadding),
		}
	}
	return AsValue(s + strings.Repeat(" ", times)), nil
}

// filterUrlencode percent-encodes a value for use in a URL path or query
// like Django's urlencode, keeping the ASCII characters of the argument.
//
// Django difference: Django keeps / unless the argument is given; pongo2
// escapes it, so that a value such as "/evil.com" cannot turn a relative
// link into one to another host. Use urlencode:"/" for Django's output.
//
// Usage:
//
//	{{ "hello world"|urlencode }}
//
// Output: "hello%20world"
//
//	{{ "/path?a=b"|urlencode:"/" }}
//
// Output: "/path%3Fa%3Db"
func filterUrlencode(in *Value, param *Value) (*Value, error) {
	safe := ""
	if !param.IsNil() {
		safe = param.String()
	}
	return AsValue(urlQuote(in.String(), safe)), nil
}

// urlUnreserved marks the bytes urlQuote never escapes: letters, digits and -._~.
var urlUnreserved = func() (keep [256]bool) {
	for _, r := range "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~" {
		keep[r] = true
	}
	return keep
}()

// urlQuote percent-encodes the bytes of s like Python's urllib.parse.quote,
// keeping unreserved characters and the ASCII characters of safe.
func urlQuote(s, safe string) string {
	keep := &urlUnreserved
	if safe != "" {
		withSafe := urlUnreserved
		for i := 0; i < len(safe); i++ {
			if safe[i] < utf8.RuneSelf {
				withSafe[safe[i]] = true
			}
		}
		keep = &withSafe
	}
	escapes := 0
	for i := 0; i < len(s); i++ {
		if !keep[s[i]] {
			escapes++
		}
	}
	if escapes == 0 {
		return s
	}
	const hexDigits = "0123456789ABCDEF"
	var buf [64]byte
	t := buf[:0]
	if n := len(s) + 2*escapes; n > len(buf) {
		t = make([]byte, 0, n)
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; keep[c] {
			t = append(t, c)
		} else {
			t = append(t, '%', hexDigits[c>>4], hexDigits[c&0x0f])
		}
	}
	return string(t)
}

// normalizeNewlines converts \r\n and lone \r to \n.
func normalizeNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

var (
	// URL regex matches:
	// 1. URLs starting with http:// or https:// at start of text or after whitespace
	// 2. URLs starting with www. at start of text or after whitespace
	// 3. Bare domains with common TLDs at start of text or after whitespace
	filterUrlizeURLRegexp = regexp.MustCompile(`(?:^|\s)(?:https?://\S+|(?:www\.|[0-9A-Za-z_\-]+\.(?:com|net|org|info|biz|edu|gov|mil|int|co|io|ai|app|dev|me|tv|cc|us|uk|de|fr|es|it|nl|be|at|ch|ru|cn|jp|kr|au|nz|in|br|mx|ca|eu))\S*)`)
	// Email regex matches dotted/plus/hyphenated local parts and multi-label domains
	// at start of text or after whitespace.
	filterUrlizeEmailRegexp = regexp.MustCompile(`(?:^|\s)[0-9A-Za-z._%+\-]+@[0-9A-Za-z\-]+(?:\.[0-9A-Za-z\-]+)+`)
)

// filterUrlizeHelper turns URLs and email addresses in input into links. Link
// titles are HTML-escaped if escapeTitle is set, all other text if escapeText is set.
func filterUrlizeHelper(input string, escapeTitle, escapeText bool, trunc, limit int, esc FilterFunction) (string, error) {
	if limit > 0 && esc == nil && len(input) > limit {
		return "", errValueLimitExceeded
	}
	b := valueLimitBuilder{limit: limit, esc: esc}
	if escapeText {
		if err := urlizeTextWrite(&b, input, escapeTitle, true, trunc, limit); err != nil {
			return "", err
		}
		return b.String(), nil
	}
	if err := urlizeSafeHTMLWrite(&b, input, escapeTitle, trunc, limit); err != nil {
		return "", err
	}
	return b.String(), nil
}

func isHTMLTagStart(s string, lt int) bool {
	if lt+1 >= len(s) {
		return false
	}
	next := s[lt+1]
	if (next >= 'a' && next <= 'z') || (next >= 'A' && next <= 'Z') || next == '!' || next == '?' {
		return true
	}
	if next == '/' && lt+2 < len(s) {
		c := s[lt+2]
		return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '>'
	}
	return false
}

// scanHTMLTagEnd returns the index immediately after the HTML tag or comment
// starting at s[start] == '<', respecting comments and quoted attribute values.
func scanHTMLTagEnd(s string, start int) int {
	if strings.HasPrefix(s[start:], "<!--") {
		if end := findHTMLCommentEnd(s, start); end >= 0 {
			return end + 1
		}
		return len(s)
	}
	var quote byte
	for i := start + 1; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '>' {
			return i + 1
		}
	}
	return len(s)
}

// findRawElementEnd returns the exclusive end index of the matching closing tag
// for a raw-text HTML element ("script" or "style") starting at s[start:].
func findRawElementEnd(s string, start int, tagName string) int {
	n := len(tagName)
	for i := start; i < len(s); {
		rel := strings.IndexByte(s[i:], '<')
		if rel < 0 {
			return len(s)
		}
		pos := i + rel
		if pos+2+n <= len(s) && s[pos+1] == '/' && strings.EqualFold(s[pos+2:pos+2+n], tagName) {
			after := pos + 2 + n
			if after == len(s) || isHTMLWhitespace(s[after]) || s[after] == '/' || s[after] == '>' {
				return scanHTMLTagEnd(s, pos)
			}
		}
		i = pos + 1
	}
	return len(s)
}

// urlizeSafeHTMLWrite linkifies plain text nodes outside HTML tags, comments,
// anchors, scripts, and styles so URLs/emails in attributes are never rewritten.
func urlizeSafeHTMLWrite(b *valueLimitBuilder, input string, escapeTitle bool, trunc, limit int) error {
	aDepth := 0
	textStart := 0
	for i := 0; i < len(input); {
		rel := strings.IndexByte(input[i:], '<')
		if rel < 0 {
			break
		}
		lt := i + rel
		if !isHTMLTagStart(input, lt) {
			i = lt + 1
			continue
		}
		if lt > textStart {
			if err := writeUrlizeSafeSegment(b, input[textStart:lt], aDepth > 0, escapeTitle, trunc, limit); err != nil {
				return err
			}
		}
		tagEnd := scanHTMLTagEnd(input, lt)
		if _, err := b.WriteString(input[lt:tagEnd]); err != nil {
			return err
		}
		i = tagEnd
		textStart = tagEnd
		if input[lt+1] == '!' || input[lt+1] == '?' {
			continue
		}
		name, isEnd, selfClosing := parseHTMLTag(input[lt+1 : tagEnd])
		switch name {
		case "a":
			if isEnd {
				if aDepth > 0 {
					aDepth--
				}
			} else if !selfClosing {
				aDepth++
			}
		case "script", "style":
			if !isEnd && !selfClosing {
				rawEnd := findRawElementEnd(input, tagEnd, name)
				if _, err := b.WriteString(input[tagEnd:rawEnd]); err != nil {
					return err
				}
				i = rawEnd
				textStart = rawEnd
			}
		}
	}
	if textStart < len(input) {
		return writeUrlizeSafeSegment(b, input[textStart:], aDepth > 0, escapeTitle, trunc, limit)
	}
	return nil
}

func writeUrlizeSafeSegment(b *valueLimitBuilder, seg string, skipLinkify, escapeTitle bool, trunc, limit int) error {
	if skipLinkify {
		_, err := b.WriteString(seg)
		return err
	}
	return urlizeTextWrite(b, seg, escapeTitle, false, trunc, limit)
}

func urlizeTextWrite(b *valueLimitBuilder, input string, escapeTitle, escapeText bool, trunc, limit int) error {
	if len(input) == 0 {
		return nil
	}
	remLimit := limit
	if limit > 0 {
		remLimit = limit - b.Len()
		if remLimit <= 0 {
			return errValueLimitExceeded
		}
	}
	maxURLMatches := -1
	if remLimit > 0 {
		// Every URL link emits at least 37 bytes of anchor markup.
		maxURLMatches = remLimit/30 + 2
	}
	locs := filterUrlizeURLRegexp.FindAllStringIndex(input, maxURLMatches)
	if remLimit > 0 && len(locs) == maxURLMatches && len(locs)*30 > remLimit {
		return errValueLimitExceeded
	}

	last := 0
	for _, loc := range locs {
		if err := urlizeEmailsWrite(b, input[last:loc[0]], escapeText, trunc, remLimit); err != nil {
			return err
		}
		if err := urlizeURLWrite(b, input[loc[0]:loc[1]], escapeTitle, trunc); err != nil {
			return err
		}
		last = loc[1]
	}
	return urlizeEmailsWrite(b, input[last:], escapeText, trunc, remLimit)
}

// urlizeURLWrite renders a matched URL (preserving any leading whitespace) as a link into b.
func urlizeURLWrite(b *valueLimitBuilder, rawURL string, escapeTitle bool, trunc int) error {
	trimStart := 0
	for trimStart < len(rawURL) && isHTMLWhitespace(rawURL[trimStart]) {
		trimStart++
	}
	prefix := rawURL[:trimStart]
	rawURL = rawURL[trimStart:]

	href := urlQuote(rawURL, filterIRIChars)
	if _, err := b.WriteString(prefix); err != nil {
		return err
	}
	if _, err := b.WriteString(`<a href="`); err != nil {
		return err
	}
	if !strings.HasPrefix(href, "http://") && !strings.HasPrefix(href, "https://") {
		if _, err := b.WriteString("https://"); err != nil {
			return err
		}
	}
	if err := writeEscapedHTML(b, href); err != nil {
		return err
	}
	if _, err := b.WriteString(`" rel="nofollow">`); err != nil {
		return err
	}
	title := urlizeTruncate(rawURL, trunc)
	if err := writeHTMLSegment(b, title, escapeTitle); err != nil {
		return err
	}
	_, err := b.WriteString(`</a>`)
	return err
}

// urlizeEmailsWrite turns email addresses in text into mailto links and escapes the
// remaining text if escapeText is set, writing directly into b.
func urlizeEmailsWrite(b *valueLimitBuilder, text string, escapeText bool, trunc, limit int) error {
	maxEmailMatches := -1
	if limit > 0 {
		// Every email link emits at least 22 bytes of anchor markup.
		maxEmailMatches = limit/20 + 2
	}
	locs := filterUrlizeEmailRegexp.FindAllStringIndex(text, maxEmailMatches)
	if limit > 0 && len(locs) == maxEmailMatches && len(locs)*20 > limit {
		return errValueLimitExceeded
	}
	last := 0
	for _, loc := range locs {
		if err := writeHTMLSegment(b, text[last:loc[0]], escapeText); err != nil {
			return err
		}
		raw := text[loc[0]:loc[1]]
		trimStart := 0
		for trimStart < len(raw) && isHTMLWhitespace(raw[trimStart]) {
			trimStart++
		}
		if trimStart > 0 {
			if _, err := b.WriteString(raw[:trimStart]); err != nil {
				return err
			}
		}
		mail := raw[trimStart:]
		if _, err := b.WriteString(`<a href="mailto:`); err != nil {
			return err
		}
		if _, err := b.WriteString(mail); err != nil {
			return err
		}
		if _, err := b.WriteString(`">`); err != nil {
			return err
		}
		if _, err := b.WriteString(urlizeTruncate(mail, trunc)); err != nil {
			return err
		}
		if _, err := b.WriteString(`</a>`); err != nil {
			return err
		}
		last = loc[1]
	}
	return writeHTMLSegment(b, text[last:], escapeText)
}

// urlizeTruncate shortens a link title to trunc runes (including the ellipsis) if trunc > 0.
func urlizeTruncate(title string, trunc int) string {
	titleRunes := []rune(title)
	if trunc > 0 && len(titleRunes) > trunc {
		return string(titleRunes[:trunc-1]) + ellipsis
	}
	return title
}

// filterUrlize converts URLs and email addresses in plain text into clickable links.
// URLs are wrapped in <a> tags with rel="nofollow". Email addresses become mailto: links.
// While autoescape is on, link titles and, unless the input is marked safe,
// all other text are HTML-escaped (like Django). Pass false to disable all
// escaping; only do so for trusted input.
//
// Usage:
//
//	{{ "Visit www.example.com today!"|urlize }}
//
// Output: 'Visit <a href="https://www.example.com" rel="nofollow">www.example.com</a> today!'
//
//	{{ "Contact: user@example.com"|urlize }}
//
// Output: 'Contact: <a href="mailto:user@example.com">user@example.com</a>'
func filterUrlizeCore(in *Value, param *Value, autoescape bool, limit int, esc FilterFunction) (*Value, error) {
	if !autoescape && (param == nil || !param.IsBool() || !param.Bool()) {
		s, err := filterUrlizeHelper(in.String(), false, false, -1, limit, esc)
		if err != nil {
			if errors.Is(err, errValueLimitExceeded) {
				return nil, err
			}
			return nil, &Error{
				Sender:    "filter:urlize",
				OrigError: err,
			}
		}
		if in.isMarkedSafe() {
			return AsSafeValue(s), nil
		}
		return AsValue(s), nil
	}

	escape := true
	if param != nil && param.IsBool() {
		escape = param.Bool()
	}

	s, err := filterUrlizeHelper(in.String(), escape, escape && !in.isMarkedSafe(), -1, limit, esc)
	if err != nil {
		if errors.Is(err, errValueLimitExceeded) {
			return nil, err
		}
		return nil, &Error{
			Sender:    "filter:urlize",
			OrigError: err,
		}
	}

	return AsSafeValue(s), nil
}

func filterUrlize(in *Value, param *Value) (*Value, error) {
	return filterUrlizeCore(in, param, true, 0, nil)
}

func filterUrlizeUnescaped(in *Value, param *Value) (*Value, error) {
	return filterUrlizeCore(in, param, false, 0, nil)
}

func filterUrlizeCustom(in, param *Value, limit int, autoescape bool, esc FilterFunction) (*Value, error) {
	return filterUrlizeCore(in, param, autoescape, limit, esc)
}

func filterUrlizeLimited(in, param *Value, limit int, autoescape bool) (*Value, error) {
	return filterUrlizeCore(in, param, autoescape, limit, nil)
}

// filterUrlizetrunc works like urlize but truncates URLs longer than the given
// character limit. An ellipsis is appended to truncated URLs. Text is escaped
// like in urlize.
//
// Usage:
//
//	{{ "Check out www.reallylongdomainname.com/path"|urlizetrunc:20 }}
//
// Output: 'Check out <a href="https://www.reallylongdomainname.com/path" rel="nofollow">www.reallylongdomai…</a>'
func filterUrlizetruncCore(in *Value, param *Value, autoescape bool, limit int, esc FilterFunction) (*Value, error) {
	escapeTitle := autoescape
	escapeText := autoescape && !in.isMarkedSafe()
	s, err := filterUrlizeHelper(in.String(), escapeTitle, escapeText, param.Integer(), limit, esc)
	if err != nil {
		if errors.Is(err, errValueLimitExceeded) {
			return nil, err
		}
		return nil, &Error{
			Sender:    "filter:urlizetrunc",
			OrigError: err,
		}
	}
	if autoescape || in.isMarkedSafe() {
		return AsSafeValue(s), nil
	}
	return AsValue(s), nil
}

func filterUrlizetrunc(in *Value, param *Value) (*Value, error) {
	return filterUrlizetruncCore(in, param, true, 0, nil)
}

func filterUrlizetruncUnescaped(in *Value, param *Value) (*Value, error) {
	return filterUrlizetruncCore(in, param, false, 0, nil)
}

func filterUrlizetruncCustom(in, param *Value, limit int, autoescape bool, esc FilterFunction) (*Value, error) {
	return filterUrlizetruncCore(in, param, autoescape, limit, esc)
}

func filterUrlizetruncLimited(in, param *Value, limit int, autoescape bool) (*Value, error) {
	return filterUrlizetruncCore(in, param, autoescape, limit, nil)
}

// filterStringformat formats the value according to the argument, which is a
// Go fmt-style format specifier.
//
// Django difference: Django uses Python % formatting (e.g., "%.2f"); pongo2 uses
// Go fmt verbs (e.g., "%.2f" works the same, but "%s" vs "%s" differ in edge cases).
// Only booleans, numbers and strings are formatted directly; other values such
// as structs, maps and slices are formatted as their string representation.
// Widths and precisions above 10000, argument indexes and '*' are rejected.
//
// Usage:
//
//	{{ 3.14159|stringformat:"%.2f" }}
//
// Output: "3.14"
//
//	{{ 42|stringformat:"%05d" }}
//
// Output: "00042"
//
//	{{ "hello"|stringformat:"%q" }}
//
// Output: '"hello"'
func filterStringformat(in *Value, param *Value) (*Value, error) {
	format := param.String()
	if err := checkStringformatFormat(format); err != nil {
		return nil, &Error{
			Sender:    "filter:stringformat",
			OrigError: err,
		}
	}
	return AsValue(fmt.Sprintf(format, stringformatArg(in))), nil
}

// checkStringformatFormat rejects formats that could print the value more than
// once or pad it beyond maxCharPadding, keeping the output linear in size.
func checkStringformatFormat(format string) error {
	_, _, _, err := analyzeStringformat(format)
	return err
}

// analyzeStringformat validates format against Go's fmt verb grammar in order
// (flags -> width -> optional '.' and precision -> verb rune) and returns
// conservative size components (literal bytes, summed width/precision padding,
// and verb count) for pre-allocation limit checks.
func analyzeStringformat(format string) (literalBytes, totalPad, verbs int, err error) {
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			literalBytes++
			continue
		}
		i++
		if i >= len(format) {
			literalBytes += len("%!(NOVERB)")
			break
		}
		if format[i] == '%' {
			literalBytes++
			continue
		}
		// Flags are only valid immediately after '%', before width or '.'.
		hasSharp := false
		for i < len(format) && (format[i] == '+' || format[i] == '-' || format[i] == '#' || format[i] == ' ' || format[i] == '0') {
			if format[i] == '#' {
				hasSharp = true
			}
			i++
		}
		var width int
		i, width, err = parseStringformatNumber(format, i)
		if err != nil {
			return 0, 0, 0, err
		}
		var prec int
		if i < len(format) && format[i] == '.' {
			i++
			i, prec, err = parseStringformatNumber(format, i)
			if err != nil {
				return 0, 0, 0, err
			}
		}
		if i >= len(format) {
			literalBytes += len("%!(NOVERB)")
			break
		}
		if format[i] == '[' || format[i] == '*' {
			return 0, 0, 0, errors.New("stringformat doesn't support argument indexes or '*'")
		}
		if format[i] == '%' {
			return 0, 0, 0, errors.New("invalid verb in stringformat")
		}
		verbs++
		pad := width
		switch format[i] {
		case 'b', 'd', 'e', 'E', 'f', 'F', 'o', 'O', 'x', 'X':
			pad = max(width, prec)
		case 'g', 'G':
			if hasSharp {
				pad = max(width, prec)
			}
		}
		totalPad = saturatingAdd(totalPad, pad)
		_, size := utf8.DecodeRuneInString(format[i:])
		i += size - 1
	}
	return literalBytes, totalPad, verbs, nil
}

func parseStringformatNumber(format string, i int) (int, int, error) {
	num := 0
	for ; i < len(format) && format[i] >= '0' && format[i] <= '9'; i++ {
		num = num*10 + int(format[i]-'0')
		if num > maxCharPadding {
			return i, 0, fmt.Errorf("stringformat doesn't support a width or precision above %d", maxCharPadding)
		}
	}
	return i, num, nil
}

// stringformatArg returns scalars normalized to Go primitive types and anything
// else as its string, so fmt verbs such as %+v, %T, or %s cannot inspect
// unexported struct fields, leak Go package/type names, or invoke methods on
// defined scalar types.
func stringformatArg(in *Value) any {
	rv := in.getResolvedValue()
	switch rv.Kind() {
	case reflect.Bool:
		return rv.Bool()
	case reflect.String:
		return rv.String()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return rv.Uint()
	case reflect.Float32, reflect.Float64:
		return rv.Float()
	case reflect.Complex64, reflect.Complex128:
		return rv.Complex()
	default:
		// Structs, maps, slices and other kinds are formatted as their string below.
	}
	return in.String()
}

// reStriptags matches HTML/XML tags including those with quoted attributes containing >.
// Pattern breakdown:
// - < : opening angle bracket
// - [a-zA-Z!/?\[] : tag must start with letter, !, /, ?, or [ (for CDATA/comments)
// - (?: ... )* : non-capturing group for tag content, zero or more times
//   - "[^"]*" : double-quoted string (can contain >)
//   - '[^']*' : single-quoted string (can contain >)
//   - [^>] : any char except >
//
// - > : closing angle bracket
var reStriptags = regexp.MustCompile(`<!--(?:>|->|[\s\S]*?-->)|<[a-zA-Z!/?\[](?:"[^"]*"|'[^']*'|[^>])*>`)

// reStriptagsNoComment is reStriptags without the comment branch.
var reStriptagsNoComment = regexp.MustCompile(`<[a-zA-Z!/?\[](?:"[^"]*"|'[^']*'|[^>])*>`)

// filterStriptags strips all HTML/XML tags from the value, returning plain text.
// Null bytes are removed from the input, and the result is trimmed of leading/trailing whitespace.
//
// SECURITY WARNING: This filter does NOT guarantee HTML-safe output, particularly
// with malformed or malicious HTML input. Never apply the |safe filter to striptags
// output. For security-critical applications, use a proper HTML sanitization library.
//
// Usage:
//
//	{{ "<p>Hello <b>World</b>!</p>"|striptags }}
//
// Output: "Hello World!"
//
//	{{ "<a href='#'>Link</a>"|striptags }}
//
// Output: "Link"
func filterStriptagsCore(s string) (string, bool, error) {
	// Remove null bytes which could be used to bypass filters
	hasNull := strings.IndexByte(s, 0) >= 0
	if hasNull {
		s = strings.ReplaceAll(s, "\x00", "")
	}

	if strings.IndexByte(s, '<') < 0 || strings.IndexByte(s, '>') < 0 {
		trimmed := strings.TrimSpace(s)
		return trimmed, !hasNull && trimmed == s, nil
	}

	if !strings.ContainsAny(s, "\"'") {
		result, err := stripAllTagsSimpleIteratively(s, 50, "filter:striptags")
		return result, false, err
	}
	result, err := stripTagsIteratively(s, 50, "filter:striptags")
	return result, false, err
}

func filterStriptags(in *Value, param *Value) (*Value, error) {
	result, unchanged, err := filterStriptagsCore(in.String())
	if err != nil {
		return nil, err
	}
	if unchanged && in.IsString() {
		return in, nil
	}
	return AsValue(result), nil
}

func filterStriptagsStr(in Value, _ Value) (string, bool, error) {
	result, _, err := filterStriptagsCore(in.String())
	if err != nil {
		return "", false, err
	}
	return result, in.isMarkedSafe(), nil
}

// https://en.wikipedia.org/wiki/Phoneword
var filterPhone2numericMap = map[string]string{
	"a": "2", "b": "2", "c": "2", "d": "3", "e": "3", "f": "3", "g": "4", "h": "4", "i": "4", "j": "5", "k": "5",
	"l": "5", "m": "6", "n": "6", "o": "6", "p": "7", "q": "7", "r": "7", "s": "7", "t": "8", "u": "8", "v": "8",
	"w": "9", "x": "9", "y": "9", "z": "9",
}

// filterPhone2numeric converts a phone number with letters (phoneword) to its
// numeric equivalent using the standard phone keypad mapping.
// See: https://en.wikipedia.org/wiki/Phoneword
//
// Usage:
//
//	{{ "1-800-COLLECT"|phone2numeric }}
//
// Output: "1-800-2655328"
//
//	{{ "CALL-ME"|phone2numeric }}
//
// Output: "2255-63"
func filterPhone2numeric(in *Value, param *Value) (*Value, error) {
	sin := in.String()
	for k, v := range filterPhone2numericMap {
		sin = strings.ReplaceAll(sin, k, v)
		sin = strings.ReplaceAll(sin, strings.ToUpper(k), v)
	}
	return AsValue(sin), nil
}

// filterPluralize returns a plural suffix based on the numeric value.
// By default, returns "s" if the value is not 1, otherwise returns "".
// You can specify custom singular/plural suffixes as comma-separated arguments.
//
// Usage:
//
//	You have {{ count }} item{{ count|pluralize }}.
//
// With count=1: "You have 1 item."
// With count=5: "You have 5 items."
//
//	{{ count }} cherr{{ count|pluralize:"y,ies" }}.
//
// With count=1: "1 cherry."
// With count=5: "5 cherries."
//
//	{{ count }} walrus{{ count|pluralize:"es" }}.
//
// With count=1: "1 walrus."
// With count=5: "5 walruses."
func filterPluralizeCore(in Value, param Value) (string, error) {
	if !in.IsNumber() {
		return "", &Error{
			Sender:    "filter:pluralize",
			OrigError: errors.New("filter 'pluralize' does only work on numbers"),
		}
	}

	// Use Float() comparison instead of Integer() to avoid truncating
	// floats like 1.5 to 1, which would incorrectly treat them as singular.
	isPlural := in.Float() != 1

	paramStr := param.String()
	if paramStr == "" {
		if isPlural {
			return "s", nil
		}
		return "", nil
	}

	first, second, hasComma := strings.Cut(paramStr, ",")
	if !hasComma {
		if isPlural {
			return first, nil
		}
		return "", nil
	}
	if strings.IndexByte(second, ',') >= 0 {
		return "", &Error{
			Sender:    "filter:pluralize",
			OrigError: errors.New("you cannot pass more than 2 arguments to filter 'pluralize'"),
		}
	}
	if isPlural {
		return second, nil
	}
	return first, nil
}

func filterPluralize(in *Value, param *Value) (*Value, error) {
	s, err := filterPluralizeCore(*in, *param)
	if err != nil {
		return nil, err
	}
	switch s {
	case "":
		return valueEmpty, nil
	case "s":
		return valueStrS, nil
	default:
		return AsValue(s), nil
	}
}

func filterPluralizeStr(in Value, param Value) (string, bool, error) {
	s, err := filterPluralizeCore(in, param)
	if err != nil {
		return "", false, err
	}
	return s, false, nil
}

// filterRandom returns a random element from the given list or string.
// If the input is empty, returns the input unchanged.
//
// Usage:
//
//	{{ ["apple", "banana", "cherry"]|random }}
//
// Output: "banana" (random element)
//
//	{{ "abc"|random }}
//
// Output: "b" (random character)
func filterRandom(in *Value, param *Value) (*Value, error) {
	if !in.CanSlice() || in.Len() <= 0 {
		return in, nil
	}
	i := rand.Intn(in.Len()) //nolint:gosec // G404: picks a display item, cryptographic randomness not needed
	return in.Index(i), nil
}

var reTagName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9]*$`)

// filterRemovetags removes specified HTML tags from the string while keeping the content.
// Tag names are provided as a comma-separated list.
//
// SECURITY WARNING: While this implementation applies stripping recursively to handle
// obfuscated tags like "<sc<script>ript>", it is NOT guaranteed to be XSS-safe.
// For security-critical applications, use a proper HTML sanitization library instead.
//
// This filter was removed from Django 1.10. See:
// https://www.djangoproject.com/weblog/2014/aug/11/remove-tags-advisory/
//
// Usage:
//
//	{{ "<b>bold</b> and <i>italic</i>"|removetags:"b" }}
//
// Output: "bold and <i>italic</i>"
//
//	{{ "<script>alert('xss')</script>"|removetags:"script" }}
//
// Output: "alert('xss')"
//
// Note: For XSS prevention, use a proper HTML sanitization library.
// removeNamedTagsOnce strips matching HTML tags (case-insensitive) in a single
// quote-aware pass, handling HTML5 '/' attribute separators and '>' inside
// quoted attribute values without compiling regexes.
func quoteBit(quote byte) uint8 {
	switch quote {
	case '"':
		return 2
	case '\'':
		return 4
	default:
		return 1
	}
}

// findClosingTagGT scans s starting at j for the closing '>' of an HTML tag
// while respecting quoted attributes. When no unquoted '>' exists, it falls
// back to the first quoted '>' and records visited (index, quote) states in
// eofMask so repeated fallback scans across the string run in O(N) total time.
// Returns -1 only when no '>' exists anywhere in s[j:].
func findClosingTagGT(s string, j int, eofMask *[]uint8) int {
	firstGT := -1
	var quote byte
	k := j
	hitExhausted := false
	mask := *eofMask
	for ; k < len(s); k++ {
		if mask != nil && mask[k]&quoteBit(quote) != 0 {
			hitExhausted = true
			break
		}
		c := s[k]
		if c == '>' && firstGT < 0 {
			firstGT = k
		}
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '>' {
			return k
		}
	}
	if firstGT < 0 && hitExhausted {
		if relEnd := strings.IndexByte(s[k:], '>'); relEnd >= 0 {
			firstGT = k + relEnd
		}
	}
	if firstGT < 0 {
		// No '>' exists anywhere in s[j:], so no further tags can close.
		return -1
	}
	if mask == nil {
		mask = make([]uint8, len(s))
		*eofMask = mask
	}
	var mq byte
	for m := j; m < k; m++ {
		mask[m] |= quoteBit(mq)
		c := s[m]
		if mq != 0 {
			if c == mq {
				mq = 0
			}
		} else if c == '"' || c == '\'' {
			mq = c
		}
	}
	return firstGT
}

func removeNamedTagsOnce(s string, tagSet map[string]bool) string {
	var b strings.Builder
	var eofMask []uint8
	last := 0
	for i := 0; i < len(s); {
		rel := strings.IndexByte(s[i:], '<')
		if rel < 0 {
			break
		}
		start := i + rel
		j := start + 1
		if j < len(s) && s[j] == '/' {
			j++
		}
		nameStart := j
		for j < len(s) && ((s[j] >= 'a' && s[j] <= 'z') || (s[j] >= 'A' && s[j] <= 'Z') || (s[j] >= '0' && s[j] <= '9')) {
			j++
		}
		if j == nameStart || j >= len(s) {
			i = start + 1
			continue
		}
		boundary := s[j]
		if boundary != '>' && boundary != '/' && !isHTMLWhitespace(boundary) {
			i = start + 1
			continue
		}
		if !tagSet[strings.ToLower(s[nameStart:j])] {
			i = start + 1
			continue
		}
		end := findClosingTagGT(s, j, &eofMask)
		if end < 0 {
			// No '>' exists in s[j:], and s[start+1:j] contains no '<',
			// so no subsequent tag in s can close either.
			break
		}
		if last == 0 {
			b.Grow(len(s))
		}
		b.WriteString(s[last:start])
		last = end + 1
		i = last
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func filterRemovetags(in *Value, param *Value) (*Value, error) {
	s := strings.ReplaceAll(in.String(), "\x00", "")
	tags := strings.Split(param.String(), ",")

	tagSet := make(map[string]bool, len(tags))
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		if !reTagName.MatchString(tag) {
			return nil, &Error{
				Sender:    "filter:removetags",
				OrigError: errors.New("invalid tag name in 'removetags'-filter"),
			}
		}
		tagSet[strings.ToLower(tag)] = true
	}
	if len(tagSet) == 0 {
		return AsValue(s), nil
	}

	const maxIterations = 100
	for i := range maxIterations {
		if strings.IndexByte(s, '<') < 0 {
			return AsValue(s), nil
		}
		next := removeNamedTagsOnce(s, tagSet)
		if next == s {
			return AsValue(s), nil
		}
		s = next
		if i == maxIterations-1 {
			return nil, &Error{
				Sender:    "filter:removetags",
				OrigError: fmt.Errorf("tag stripping did not converge after max iterations (%d); input may be maliciously crafted", maxIterations),
			}
		}
	}

	return AsValue(s), nil
}

// filterRjust right-aligns the value in a field of a given width by padding
// spaces on the left. Useful for creating aligned columns of text.
//
// Usage:
//
//	"[{{ "hello"|rjust:10 }}]"
//
// Output: "[     hello]"
//
//	{{ 42|rjust:5 }}
//
// Output: "   42"
func filterRjust(in *Value, param *Value) (*Value, error) {
	s := in.String()
	width := param.Integer()
	slen := utf8.RuneCountInString(s)
	if width <= slen {
		return AsValue(s), nil
	}
	times := width - slen
	if times > maxCharPadding {
		return nil, &Error{
			Sender:    "filter:rjust",
			OrigError: fmt.Errorf("rjust doesn't support more padding than %d chars", maxCharPadding),
		}
	}
	return AsValue(strings.Repeat(" ", times) + s), nil
}

// filterSlice returns a slice of a list using the "from:to" syntax (Python-style).
// Both from and to are optional. Negative indices count from the end.
//
// Usage:
//
//	{{ [1, 2, 3, 4, 5]|slice:"1:3" }}
//
// Output: [2, 3]
//
//	{{ [1, 2, 3, 4, 5]|slice:":3" }}
//
// Output: [1, 2, 3]
//
//	{{ [1, 2, 3, 4, 5]|slice:"2:" }}
//
// Output: [3, 4, 5]
//
//	{{ [1, 2, 3, 4, 5]|slice:"-2:" }}
//
// Output: [4, 5]
//
//	{{ "Hello"|slice:"1:4" }}
//
// Output: "ell"
func filterSlice(in *Value, param *Value) (*Value, error) {
	comp := strings.Split(param.String(), ":")
	if len(comp) != 2 {
		return nil, &Error{
			Sender:    "filter:slice",
			OrigError: errors.New("Slice string must have the format 'from:to' [from/to can be omitted, but the ':' is required]"),
		}
	}

	if !in.CanSlice() {
		return in, nil
	}

	// start with [x:len]
	fromStr := strings.TrimSpace(comp[0])
	toStr := strings.TrimSpace(comp[1])
	from := AsValue(fromStr).Integer()
	to := in.Len()

	// handle negative x
	if from < 0 {
		from = max(in.Len()+from, 0)
	}

	// handle x over bounds
	if from > to {
		from = to
	}

	vto := AsValue(toStr).Integer()
	// handle missing y
	if toStr == "" {
		vto = in.Len()
	}

	// handle negative y
	if vto < 0 {
		vto = max(in.Len()+vto, 0)
	}

	// handle y < x
	if vto < from {
		vto = from
	}

	// y is within bounds, return the [x, y] slice
	if vto >= from && vto <= in.Len() {
		to = vto
	} // otherwise, the slice remains [x, len]

	sliced := in.Slice(from, to)
	if in.IsString() && in.isMarkedSafe() {
		return AsSafeValue(sliced.String()), nil
	}
	return sliced, nil
}

// reTitleApostrophe matches a lowercase letter followed by an apostrophe and an uppercase letter.
// Used to fix Python's str.title() behavior with apostrophes, e.g., "It'S" -> "It's", "Café'S" -> "Café's".
var reTitleApostrophe = regexp.MustCompile(`(\p{Ll})'(\p{Lu})`)

// reTitleDigit matches a digit followed by an uppercase letter.
// Used to fix titlecase after digits, e.g., "1St" -> "1st".
var reTitleDigit = regexp.MustCompile(`(\d)(\p{Lu})`)

// filterTitle converts a string to title case, where the first character of
// each word is capitalized and the rest are lowercase. Matches Django's behavior:
// capitalizes after any non-alphanumeric character (including underscores and hyphens),
// but not after apostrophes within words or after digits.
//
// Usage:
//
//	{{ "hello world"|title }}
//
// Output: "Hello World"
//
//	{{ "HELLO WORLD"|title }}
//
// Output: "Hello World"
//
//	{{ "hello_world"|title }}
//
// Output: "Hello_World"
//
//	{{ "it's a test"|title }}
//
// Output: "It's A Test"
func filterTitle(in *Value, param *Value) (*Value, error) {
	if !in.IsString() {
		return AsValue(""), nil
	}
	s := in.String()

	// Titlecase: capitalize the first letter after any non-alphanumeric character.
	// This matches Python's str.title() behavior.
	runes := []rune(s)
	capitalizeNext := true
	for i, r := range runes {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			capitalizeNext = true
		} else if capitalizeNext {
			runes[i] = unicode.ToUpper(r)
			capitalizeNext = false
		} else {
			runes[i] = unicode.ToLower(r)
		}
	}
	result := string(runes)

	// Fix apostrophe case: "It'S" -> "It's" (Django regex: ([a-z])'([A-Z]))
	result = reTitleApostrophe.ReplaceAllStringFunc(result, func(m string) string {
		return strings.ToLower(m)
	})

	// Fix digit case: "1St" -> "1st" (Django regex: \d([A-Z]))
	result = reTitleDigit.ReplaceAllStringFunc(result, func(m string) string {
		return strings.ToLower(m)
	})

	return AsValue(result), nil
}

// filterWordcount returns the number of words in the string.
// Words are separated by whitespace.
//
// Usage:
//
//	{{ "Hello beautiful world"|wordcount }}
//
// Output: 3
//
//	{{ "  Multiple   spaces  "|wordcount }}
//
// Output: 2
func filterWordcount(in *Value, param *Value) (*Value, error) {
	return AsValue(len(strings.Fields(in.String()))), nil
}

// filterWordwrap wraps text at the specified character column width.
// Lines are broken at word boundaries (words are not split). Existing
// newlines are preserved. Long words that exceed the width are not broken.
// \r\n and \r are normalized to \n before processing.
//
// Verified against Django 4.2 django.utils.text.wrap().
// Django ref: django/utils/text.py wrap()
//
// Usage:
//
//	{{ "a b c d e f g h"|wordwrap:5 }}
//
// Output:
//
//	a b c
//	d e f
//	g h
func filterWordwrap(in *Value, param *Value) (*Value, error) {
	s := normalizeNewlines(in.String())
	wrapAt := param.Integer()
	if wrapAt <= 0 {
		return in, nil
	}

	// Preserve existing line breaks, wrap each line independently.
	// Long words are not broken (matching Django's break_long_words=False).
	inputLines := strings.Split(s, "\n")
	var resultLines []string

	for _, line := range inputLines {
		if line == "" {
			resultLines = append(resultLines, line)
			continue
		}
		words := strings.Fields(line)
		if len(words) == 0 {
			// Line contains only whitespace; preserve it
			resultLines = append(resultLines, line)
			continue
		}

		var currentLine strings.Builder
		currentLine.WriteString(words[0])
		currentLen := utf8.RuneCountInString(words[0])

		for _, word := range words[1:] {
			wordLen := utf8.RuneCountInString(word)
			// +1 for the space between words
			if currentLen+1+wordLen > wrapAt {
				resultLines = append(resultLines, currentLine.String())
				currentLine.Reset()
				currentLine.WriteString(word)
				currentLen = wordLen
			} else {
				currentLine.WriteString(" ")
				currentLine.WriteString(word)
				currentLen += 1 + wordLen
			}
		}
		resultLines = append(resultLines, currentLine.String())
	}

	return AsValue(strings.Join(resultLines, "\n")), nil
}

// filterYesno maps true, false, and nil values to customizable strings.
// By default: true -> "yes", false -> "no", nil -> "maybe".
// You can provide custom values as comma-separated arguments: "yes_val,no_val,maybe_val".
//
// Usage:
//
//	{{ true|yesno }}
//
// Output: "yes"
//
//	{{ false|yesno }}
//
// Output: "no"
//
//	{{ nil|yesno }}
//
// Output: "maybe"
//
//	{{ true|yesno:"yeah,nope,dunno" }}
//
// Output: "yeah"
//
//	{{ false|yesno:"on,off" }}
//
// Output: "off"
var (
	valueYes   = AsValue("yes")
	valueNo    = AsValue("no")
	valueMaybe = AsValue("maybe")
)

func filterYesnoCore(in Value, param Value) (string, error) {
	paramString := param.String()
	if paramString == "" {
		if in.IsNil() {
			return "maybe", nil
		}
		if in.IsTrue() {
			return "yes", nil
		}
		return "no", nil
	}

	yesVal, rest, ok := strings.Cut(paramString, ",")
	if !ok {
		return "", &Error{
			Sender:    "filter:yesno",
			OrigError: errors.New("you must either pass no or at least 2 arguments to the 'yesno'-filter"),
		}
	}
	noVal, maybeVal, hasThird := strings.Cut(rest, ",")
	if hasThird {
		if strings.IndexByte(maybeVal, ',') >= 0 {
			return "", &Error{
				Sender:    "filter:yesno",
				OrigError: errors.New("you cannot pass more than 3 options to the 'yesno'-filter"),
			}
		}
	} else {
		// Django: with only 2 args, nil maps to the "no" value (same as false)
		maybeVal = noVal
	}

	if in.IsNil() {
		return maybeVal, nil
	}
	if in.IsTrue() {
		return yesVal, nil
	}
	return noVal, nil
}

func filterYesno(in *Value, param *Value) (*Value, error) {
	s, err := filterYesnoCore(*in, *param)
	if err != nil {
		return nil, err
	}
	if param.String() == "" {
		switch s {
		case "yes":
			return valueYes, nil
		case "no":
			return valueNo, nil
		case "maybe":
			return valueMaybe, nil
		}
	}
	return AsValue(s), nil
}

func filterYesnoStr(in Value, param Value) (string, bool, error) {
	s, err := filterYesnoCore(in, param)
	if err != nil {
		return "", false, err
	}
	return s, false, nil
}

func filterYesnoVal(in Value, param Value) (Value, error) {
	if param.String() == "" {
		if in.IsNil() {
			return *valueMaybe, nil
		}
		if in.IsTrue() {
			return *valueYes, nil
		}
		return *valueNo, nil
	}
	s, err := filterYesnoCore(in, param)
	if err != nil {
		return Value{}, err
	}
	if s == "" {
		return *valueEmpty, nil
	}
	return Value{val: reflect.ValueOf(s)}, nil
}

// timeFilterHelper extracts the common logic for timesince/timeuntil filters.
// When reverse is false, computes timesince (elapsed time from d to now).
// When reverse is true, computes timeuntil (remaining time from now to d).
func timeFilterHelper(in *Value, param *Value, reverse bool) (*Value, error) {
	t, ok := timeValue(in)
	if !ok {
		return AsValue(""), nil
	}

	comparisonTime, ok := timeValue(param)
	if !ok {
		comparisonTime = time.Now()
	}

	var from, to time.Time
	if reverse {
		from, to = comparisonTime, t
	} else {
		from, to = t, comparisonTime
	}

	// If 'from' is after 'to', the direction is wrong: return "0 minutes".
	// Django: timesince returns "0 minutes" for future dates,
	// timeuntil returns "0 minutes" for past dates.
	if to.Before(from) {
		return AsValue("0 minutes"), nil
	}

	return AsValue(timeDiff(from, to)), nil
}

// filterTimesince returns the time elapsed since the given datetime.
// The result is a human-readable string like "2 days, 3 hours".
//
// Usage:
//
//	{{ some_date|timesince }}
//	{{ some_date|timesince:comparison_date }}
func filterTimesince(in *Value, param *Value) (*Value, error) {
	return timeFilterHelper(in, param, false)
}

// filterTimeuntil returns the time remaining until the given datetime.
// The result is a human-readable string like "2 days, 3 hours".
//
// Usage:
//
//	{{ some_date|timeuntil }}
//	{{ some_date|timeuntil:comparison_date }}
func filterTimeuntil(in *Value, param *Value) (*Value, error) {
	return timeFilterHelper(in, param, true)
}

// monthsDays maps month index (0-based) to number of days in that month (non-leap year).
var monthsDays = [12]int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}

// timeDiff calculates the difference between two times and returns a human-readable string.
// Uses the same algorithm as Django: calendar-based year/month calculation with a pivot
// date, and only shows up to two adjacent time units.
func timeDiff(from, to time.Time) string {
	since := to.Sub(from)
	if since < time.Minute {
		return "0 minutes"
	}

	// Normalize both times to the same location so calendar fields are compared consistently.
	to = to.In(from.Location())

	// Calculate years and months using calendar arithmetic (like Django).
	totalMonths := (to.Year()-from.Year())*12 + int(to.Month()) - int(from.Month())
	if from.Day() > to.Day() || (from.Day() == to.Day() && timeOfDay(from) > timeOfDay(to)) {
		totalMonths--
	}
	if totalMonths < 0 {
		totalMonths = 0
	}
	years := totalMonths / 12
	months := totalMonths % 12

	// Create a pivot date shifted by years+months from 'from', then calculate
	// the remaining duration from pivot to 'to'.
	var remaining time.Duration
	if years > 0 || months > 0 {
		pivotYear := from.Year() + years
		pivotMonth := int(from.Month()) + months
		if pivotMonth > 12 {
			pivotMonth -= 12
			pivotYear++
		}
		maxDay := monthsDays[pivotMonth-1]
		if pivotMonth == 2 && isLeapYear(pivotYear) {
			maxDay = 29
		}
		pivotDay := from.Day()
		if pivotDay > maxDay {
			pivotDay = maxDay
		}
		pivot := time.Date(pivotYear, time.Month(pivotMonth), pivotDay,
			from.Hour(), from.Minute(), from.Second(), from.Nanosecond(), from.Location())
		remaining = to.Sub(pivot)
		if remaining < 0 {
			remaining = 0
		}
	} else {
		remaining = since
	}

	weeks := int(remaining / (7 * 24 * time.Hour))
	remaining -= time.Duration(weeks) * 7 * 24 * time.Hour

	days := int(remaining / (24 * time.Hour))
	remaining -= time.Duration(days) * 24 * time.Hour

	hours := int(remaining / time.Hour)
	remaining -= time.Duration(hours) * time.Hour

	minutes := int(remaining / time.Minute)

	// Collect units in order: years, months, weeks, days, hours, minutes.
	// Django only shows up to 2 adjacent units (e.g., "1 year, 2 months"
	// but not "1 year, 3 days" since months would be skipped).
	type unit struct {
		value int
		name  string
	}
	units := []unit{
		{years, "year"},
		{months, "month"},
		{weeks, "week"},
		{days, "day"},
		{hours, "hour"},
		{minutes, "minute"},
	}

	var parts []string
	lastIdx := -2 // track index of last added unit for adjacency check
	for i, u := range units {
		if u.value <= 0 {
			continue
		}
		// Enforce adjacency: only add if this unit is adjacent to the last one added
		if len(parts) > 0 && i != lastIdx+1 {
			break
		}
		if len(parts) >= 2 {
			break
		}
		name := u.name
		if u.value != 1 {
			name += "s"
		}
		parts = append(parts, fmt.Sprintf("%d %s", u.value, name))
		lastIdx = i
	}

	if len(parts) == 0 {
		return "0 minutes"
	}

	return strings.Join(parts, ", ")
}

// timeOfDay returns the time-of-day portion as a duration for comparison.
func timeOfDay(t time.Time) time.Duration {
	return time.Duration(t.Hour())*time.Hour +
		time.Duration(t.Minute())*time.Minute +
		time.Duration(t.Second())*time.Second +
		time.Duration(t.Nanosecond())
}

// isLeapYear returns true if the given year is a leap year.
func isLeapYear(year int) bool {
	return year%4 == 0 && (year%100 != 0 || year%400 == 0)
}

// filterDictsort sorts a list of maps or structs by the specified key.
//
// Usage:
//
//	{{ items|dictsort:"name" }}
//
// For a list of maps, this sorts by the value of the specified key.
// For a list of structs, this sorts by the specified field name.
// A dotted key such as "author.age" sorts by the nested value, and an
// integer key sorts a list of lists by that index, like Django.
func filterDictsort(in *Value, param *Value) (*Value, error) {
	return dictsortHelper(in, param, false)
}

// filterDictsortReversed sorts a list of maps or structs by the specified key in reverse order.
//
// Usage:
//
//	{{ items|dictsortreversed:"name" }}
func filterDictsortReversed(in *Value, param *Value) (*Value, error) {
	return dictsortHelper(in, param, true)
}

// dictsortItems implements sort.Interface for sorting by key.
// It uses compareValuesLess for a transitive, type-aware order where numeric
// keys compare numerically before non-numeric keys (which compare as strings).
type dictsortItems struct {
	entries []struct {
		item   *Value
		sortBy *Value
	}
}

func (d dictsortItems) Len() int      { return len(d.entries) }
func (d dictsortItems) Swap(i, j int) { d.entries[i], d.entries[j] = d.entries[j], d.entries[i] }
func (d dictsortItems) Less(i, j int) bool {
	return compareValuesLess(d.entries[i].sortBy, d.entries[j].sortBy)
}

// dictsortKey resolves the dictsort argument against an item the way
// Django resolves it as a template lookup: a dotted argument such as
// "author.age" walks nested maps and structs, and a numeric argument
// (or numeric segment) indexes into a list, so a list of lists can be
// sorted by element. An exact key match wins over the dotted walk, so
// maps that literally contain a dotted key keep sorting by it. It
// returns nil when any step of the lookup is missing.
func dictsortKey(item, param *Value) *Value {
	if item.IsMap() || item.IsStruct() {
		if sortVal := item.GetItem(param); !sortVal.IsNil() {
			return sortVal
		}
	}

	if !param.IsString() && !param.IsInteger() {
		return nil
	}

	cur := item
	for _, segment := range strings.Split(param.String(), ".") {
		switch {
		case cur.IsMap() || cur.IsStruct():
			cur = cur.GetItem(AsValue(segment))
		case cur.IsSliceOrArray():
			idx, err := strconv.Atoi(segment)
			if err != nil {
				return nil
			}
			cur = cur.Index(idx)
		default:
			return nil
		}
		if cur.IsNil() {
			return nil
		}
	}
	return cur
}

func dictsortHelper(in *Value, param *Value, reverse bool) (*Value, error) {
	if !in.IsSliceOrArray() {
		return in, nil
	}

	if param.IsNil() {
		return nil, errors.New("dictsort requires a key argument")
	}

	// Collect items with their sort keys
	var items dictsortItems

	in.Iterate(func(idx, count int, k, value *Value) bool {
		// Get the item (value for maps, key for slices/arrays)
		item := value
		if item == nil {
			item = k
		}

		// Get the sort key value using Value methods
		sortBy := AsValue("")
		if sortVal := dictsortKey(item, param); sortVal != nil && !sortVal.IsNil() {
			sortBy = sortVal
		}

		items.entries = append(items.entries, struct {
			item   *Value
			sortBy *Value
		}{item: item, sortBy: sortBy})
		return true
	}, func() {})

	// Sort stably by the key so equal keys preserve relative input order.
	if reverse {
		sort.Stable(sort.Reverse(items))
	} else {
		sort.Stable(items)
	}

	// Build result
	result := make([]any, 0, len(items.entries))
	for _, entry := range items.entries {
		result = append(result, entry.item.Interface())
	}

	return AsValue(result), nil
}

// filterUnorderedList recursively generates an unordered HTML list from nested lists.
//
// Usage:
//
//	{{ items|unordered_list }}
//
// For input: ["States", ["Kansas", ["Lawrence", "Topeka"], "Illinois"]]
// Output: <li>States<ul><li>Kansas<ul><li>Lawrence</li><li>Topeka</li></ul></li><li>Illinois</li></ul></li>
//
// filterUnorderedList outputs the inner list items only (without wrapping <ul></ul> tags),
// with tab indentation matching Django's format. Each nesting level adds one tab.
//
// Django reference: django/template/defaultfilters.py list_formatter()
func filterUnorderedListCore(in *Value, escapeItems bool, limit int, esc FilterFunction) (*Value, error) {
	if !in.IsSliceOrArray() {
		if escapeItems {
			return AsSafeValue(""), nil
		}
		return AsValue(""), nil
	}
	b := valueLimitBuilder{limit: limit, esc: esc}
	if err := unorderedListWrite(&b, in, 1, escapeItems); err != nil {
		return nil, err
	}
	if escapeItems {
		return AsSafeValue(b.String()), nil
	}
	return AsValue(b.String()), nil
}

func filterUnorderedList(in *Value, param *Value) (*Value, error) {
	return filterUnorderedListCore(in, true, 0, nil)
}

func filterUnorderedListUnescaped(in *Value, param *Value) (*Value, error) {
	return filterUnorderedListCore(in, false, 0, nil)
}

func filterUnorderedListCustom(in, _ *Value, limit int, autoescape bool, esc FilterFunction) (*Value, error) {
	return filterUnorderedListCore(in, autoescape, limit, esc)
}

func filterUnorderedListLimited(in, _ *Value, limit int, autoescape bool) (*Value, error) {
	return filterUnorderedListCore(in, autoescape, limit, nil)
}

const maxUnorderedListDepth = 100

func hasUnorderedListItems(in Value) bool {
	if !in.IsSliceOrArray() {
		return false
	}
	rv := in.getResolvedValue()
	for i := range rv.Len() {
		item := valueFromReflect(rv.Index(i))
		if !item.IsSliceOrArray() {
			return true
		}
	}
	return false
}

// unorderedListWrite writes a nested list with tab indentation directly into b,
// matching Django's list_formatter function and aborting once b exceeds limit.
func unorderedListWrite(b *valueLimitBuilder, in *Value, tabs int, escapeItems bool) error {
	if tabs > maxUnorderedListDepth || !in.IsSliceOrArray() {
		return nil
	}

	rv := in.getResolvedValue()
	n := rv.Len()
	indent := strings.Repeat("\t", tabs)
	first := true

	for i := 0; i < n; i++ {
		item := valueFromReflect(rv.Index(i))
		if item.IsSliceOrArray() {
			continue
		}

		if !first {
			if err := b.WriteByte('\n'); err != nil {
				return err
			}
		}
		first = false

		if _, err := b.WriteString(indent); err != nil {
			return err
		}
		if _, err := b.WriteString("<li>"); err != nil {
			return err
		}
		if err := writeHTMLSegment(b, item.String(), escapeItems && !item.isMarkedSafe()); err != nil {
			return err
		}

		if i+1 < n {
			next := valueFromReflect(rv.Index(i + 1))
			if next.IsSliceOrArray() {
				if tabs < maxUnorderedListDepth && hasUnorderedListItems(next) {
					if err := b.WriteByte('\n'); err != nil {
						return err
					}
					if _, err := b.WriteString(indent); err != nil {
						return err
					}
					if _, err := b.WriteString("<ul>\n"); err != nil {
						return err
					}
					if err := unorderedListWrite(b, &next, tabs+1, escapeItems); err != nil {
						return err
					}
					if err := b.WriteByte('\n'); err != nil {
						return err
					}
					if _, err := b.WriteString(indent); err != nil {
						return err
					}
					if _, err := b.WriteString("</ul>\n"); err != nil {
						return err
					}
					if _, err := b.WriteString(indent); err != nil {
						return err
					}
				}
				i++ // Skip the sublist item
			}
		}

		if _, err := b.WriteString("</li>"); err != nil {
			return err
		}
	}

	return nil
}

// filterSlugify converts a string to a URL-friendly slug.
// It lowercases the string, removes non-alphanumeric characters (except hyphens and spaces),
// converts spaces to hyphens, and removes consecutive hyphens.
//
// Usage:
//
//	{{ "Hello World!"|slugify }}
//
// Output: "hello-world"
func filterSlugifyCore(in *Value, limit int) (*Value, error) {
	s := in.String()

	// Stream NFKD normalization grapheme-by-grapheme to avoid materializing large
	// intermediate strings before non-ASCII runes and combining marks are stripped.
	var iter norm.Iter
	iter.InitString(norm.NFKD, s)

	result := valueLimitBuilder{limit: limit}
	var trail []byte
	trailOverflow := false
	hasAlnum := false
	prevHyphen := false

	appendTrail := func(c byte) {
		if !hasAlnum {
			return
		}
		if limit > 0 && len(trail) > limit {
			trailOverflow = true
			return
		}
		trail = append(trail, c)
	}

	for !iter.Done() {
		chunk := iter.Next()
		for len(chunk) > 0 {
			r, size := utf8.DecodeRune(chunk)
			chunk = chunk[size:]
			r = unicode.ToLower(r)
			switch {
			case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
				if trailOverflow {
					return nil, errValueLimitExceeded
				}
				if len(trail) > 0 {
					if _, err := result.Write(trail); err != nil {
						return nil, err
					}
					trail = trail[:0]
				}
				if _, err := result.WriteRune(r); err != nil {
					return nil, err
				}
				hasAlnum = true
				prevHyphen = false
			case r == '_':
				appendTrail('_')
				prevHyphen = false
			case r == '-' || unicode.IsSpace(r):
				if !prevHyphen {
					appendTrail('-')
					prevHyphen = true
				}
			}
		}
	}

	return AsValue(result.String()), nil
}

func filterSlugify(in *Value, param *Value) (*Value, error) {
	return filterSlugifyCore(in, 0)
}

func filterSlugifyLimited(in, _ *Value, limit int, _ bool) (*Value, error) {
	return filterSlugifyCore(in, limit)
}

// filterFilesizeformat formats a file size in bytes to a human-readable string.
// Matches Django's behavior: uses non-breaking space (\u00A0) between number and unit,
// singular "byte" for ±1, and supports negative values.
//
// Usage:
//
//	{{ 123456789|filesizeformat }}
//
// Output: "117.7\u00A0MB"
func filterFilesizeformat(in *Value, param *Value) (*Value, error) {
	var size float64
	if in.IsFloat() {
		size = in.Float()
		if math.IsNaN(size) || math.IsInf(size, 0) {
			return AsValue("0\u00a0bytes"), nil
		}
	} else if rv := in.getResolvedValue(); rv.IsValid() && rv.CanUint() {
		size = float64(rv.Uint())
	} else {
		size = float64(in.Integer())
	}

	negative := size < 0
	if negative {
		size = -size
	}

	units := []string{"bytes", "KB", "MB", "GB", "TB", "PB"}
	unitIdx := 0

	for size >= 1024 && unitIdx < len(units)-1 {
		size /= 1024
		unitIdx++
	}

	// Use non-breaking space (\u00A0) between number and unit (Django's avoid_wrapping)
	const nbsp = "\u00a0"
	var result string
	if unitIdx == 0 {
		// Use singular "byte" for ±1 (matching Django's ngettext behavior)
		n := int64(size)
		if n == 0 {
			negative = false
		}
		unit := "bytes"
		if n == 1 {
			unit = "byte"
		}
		result = fmt.Sprintf("%d%s%s", n, nbsp, unit)
	} else {
		result = fmt.Sprintf("%.1f%s%s", size, nbsp, units[unitIdx])
	}

	if negative {
		result = "-" + result
	}

	return AsValue(result), nil
}

// filterSafeseq applies the safe filter to each element in a sequence.
// This is useful when you have a list of strings that are known to be safe
// and want to mark each one individually.
//
// Usage:
//
//	{% for item in items|safeseq %}{{ item }}{% endfor %}
func filterSafeseq(in *Value, param *Value) (*Value, error) {
	if !in.CanSlice() {
		return in, nil
	}

	var result []*Value
	in.Iterate(func(idx, count int, key, value *Value) bool {
		var item *Value
		if value != nil {
			item = value
		} else {
			item = key
		}
		// Match filterSafe: only mark strings safe so maps/structs cannot leak safety.
		if item.IsString() {
			result = append(result, AsSafeValue(item.String()))
		} else {
			result = append(result, item)
		}
		return true
	}, func() {})

	return AsValue(result), nil
}

// filterEscapeseq applies HTML escaping to each element in a sequence.
//
// Usage:
//
//	{% for item in items|escapeseq %}{{ item }}{% endfor %}
func filterEscapeseqCore(in *Value, limit int, esc FilterFunction) (*Value, error) {
	if !in.CanSlice() {
		return in, nil
	}

	var result []*Value
	var limitErr error
	total := 0
	in.Iterate(func(idx, count int, key, value *Value) bool {
		var item *Value
		if value != nil {
			item = value
		} else {
			item = key
		}
		if esc != nil {
			escaped, err := esc(item, valueNil)
			if err != nil {
				limitErr = err
				return false
			}
			var s string
			if escaped != nil {
				s = escaped.String()
			}
			if limit > 0 {
				total++
				if total > limit || len(s) > limit-total {
					limitErr = errValueLimitExceeded
					return false
				}
				total += len(s)
			}
			result = append(result, AsSafeValue(s))
			return true
		}
		if limit > 0 {
			total++
			if total > limit {
				limitErr = errValueLimitExceeded
				return false
			}
			b := valueLimitBuilder{limit: limit - total}
			if err := writeEscapedHTML(&b, item.String()); err != nil {
				limitErr = err
				return false
			}
			total += b.Len()
			result = append(result, AsSafeValue(b.String()))
			return true
		}
		// filterEscape marks its result safe, so autoescape won't escape it again.
		escaped, _ := filterEscape(item, nil)
		result = append(result, escaped)
		return true
	}, func() {})

	if limitErr != nil {
		return nil, limitErr
	}
	return AsValue(result), nil
}

func filterEscapeseq(in *Value, param *Value) (*Value, error) {
	return filterEscapeseqCore(in, 0, nil)
}

func filterEscapeseqCustom(in, _ *Value, limit int, _ bool, esc FilterFunction) (*Value, error) {
	return filterEscapeseqCore(in, limit, esc)
}

func filterEscapeseqLimited(in, _ *Value, limit int, _ bool) (*Value, error) {
	return filterEscapeseqCore(in, limit, nil)
}

var (
	typeOfValue = reflect.TypeFor[Value]()
	typeOfAny   = reflect.TypeFor[any]()
)

// canContainValue reports whether a Go type could contain a Value or *Value
// (directly or nested inside interfaces, pointers, maps, slices, or arrays).
func canContainValue(t reflect.Type, depth int) bool {
	if depth > maxDerefDepth {
		return false
	}
	switch t.Kind() {
	case reflect.Interface:
		return true
	case reflect.Pointer:
		return t == typeOfValuePtr || canContainValue(t.Elem(), depth+1)
	case reflect.Struct:
		return t == typeOfValue
	case reflect.Slice, reflect.Array, reflect.Map:
		return canContainValue(t.Elem(), depth+1)
	default:
		return false
	}
}

// consumeJSONBudget subtracts n from *budget (when budget != nil) and returns
// errValueLimitExceeded once the strict lower-bound serialized JSON size exceeds limit.
func consumeJSONBudget(budget *int, n int) error {
	if budget == nil {
		return nil
	}
	if n < 0 || n > *budget {
		*budget = -1
		return errValueLimitExceeded
	}
	*budget -= n
	return nil
}

func checkJSONSliceMin(budget *int, n int) error {
	if budget == nil {
		return nil
	}
	if n == 0 {
		return consumeJSONBudget(budget, 2)
	}
	// Minimum JSON array with n elements is [0,0,...] = 2*n + 1 bytes.
	if n > (*budget-1)/2 {
		*budget = -1
		return errValueLimitExceeded
	}
	return consumeJSONBudget(budget, 2+(n-1))
}

func checkJSONMapMin(budget *int, n int) error {
	if budget == nil {
		return nil
	}
	if n == 0 {
		return consumeJSONBudget(budget, 2)
	}
	// Minimum JSON object with n entries is {"":0,...} >= 5*n + 1 bytes.
	if n > (*budget-1)/5 {
		*budget = -1
		return errValueLimitExceeded
	}
	return consumeJSONBudget(budget, 2+(n-1))
}

func unwrapReflectMapForJSON(v any, rv reflect.Value, depth int, budget *int) (any, error) {
	if rv.IsNil() {
		return v, consumeJSONBudget(budget, 4)
	}
	if err := checkJSONMapMin(budget, rv.Len()); err != nil {
		return nil, err
	}
	needsCopy := canContainValue(rv.Type().Elem(), 0)
	if !needsCopy && budget == nil {
		return v, nil
	}
	var out reflect.Value
	if needsCopy {
		out = reflect.MakeMapWithSize(reflect.MapOf(rv.Type().Key(), typeOfAny), rv.Len())
	}
	iter := rv.MapRange()
	for iter.Next() {
		if budget != nil {
			keyLen := 0
			if iter.Key().Kind() == reflect.String {
				keyLen = iter.Key().Len()
			}
			if err := consumeJSONBudget(budget, keyLen+3); err != nil {
				return nil, err
			}
		}
		u, err := unwrapForJSON(iter.Value().Interface(), depth+1, budget)
		if err != nil {
			return nil, err
		}
		if needsCopy {
			if u == nil {
				out.SetMapIndex(iter.Key(), reflect.Zero(typeOfAny))
			} else {
				out.SetMapIndex(iter.Key(), reflect.ValueOf(u))
			}
		}
	}
	if needsCopy {
		return out.Interface(), nil
	}
	return v, nil
}

func unwrapReflectSliceForJSON(v any, rv reflect.Value, depth int, budget *int) (any, error) {
	if rv.Kind() == reflect.Slice && rv.IsNil() {
		return v, consumeJSONBudget(budget, 4)
	}
	if rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() == reflect.Uint8 {
		// encoding/json encodes []byte as a base64-encoded JSON string.
		encodedLen := 2 + 4*((rv.Len()+2)/3)
		return v, consumeJSONBudget(budget, encodedLen)
	}
	if err := checkJSONSliceMin(budget, rv.Len()); err != nil {
		return nil, err
	}
	needsCopy := canContainValue(rv.Type().Elem(), 0)
	if !needsCopy && budget == nil {
		return v, nil
	}
	var out []any
	if needsCopy {
		out = make([]any, rv.Len())
	}
	for i := range rv.Len() {
		u, err := unwrapForJSON(rv.Index(i).Interface(), depth+1, budget)
		if err != nil {
			return nil, err
		}
		if needsCopy {
			out[i] = u
		}
	}
	if needsCopy {
		return out, nil
	}
	return v, nil
}

// unwrapContainerForJSON unwraps custom or typed maps, slices, and arrays that
// may hold Value/*Value elements without disturbing custom JSON/text marshalers.
func unwrapContainerForJSON(v any, depth int, budget *int) (any, error) {
	if _, ok := v.(json.Marshaler); ok {
		return v, consumeJSONBudget(budget, 1)
	}
	if _, ok := v.(encoding.TextMarshaler); ok {
		return v, consumeJSONBudget(budget, 1)
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.String:
		return v, consumeJSONBudget(budget, rv.Len()+2)
	case reflect.Bool:
		if rv.Bool() {
			return v, consumeJSONBudget(budget, 4)
		}
		return v, consumeJSONBudget(budget, 5)
	case reflect.Pointer:
		if rv.IsNil() {
			return v, consumeJSONBudget(budget, 4)
		}
		return v, consumeJSONBudget(budget, 1)
	case reflect.Struct:
		return v, consumeJSONBudget(budget, 2)
	case reflect.Map:
		return unwrapReflectMapForJSON(v, rv, depth, budget)
	case reflect.Slice, reflect.Array:
		return unwrapReflectSliceForJSON(v, rv, depth, budget)
	default:
		return v, consumeJSONBudget(budget, 1)
	}
}

func unwrapStringMapForJSON[V any](m map[string]V, depth int, budget *int) (any, error) {
	if m == nil {
		return nil, consumeJSONBudget(budget, 4)
	}
	if err := checkJSONMapMin(budget, len(m)); err != nil {
		return nil, err
	}
	out := make(map[string]any, len(m))
	for k, elem := range m {
		if err := consumeJSONBudget(budget, len(k)+3); err != nil {
			return nil, err
		}
		u, err := unwrapForJSON(elem, depth+1, budget)
		if err != nil {
			return nil, err
		}
		out[k] = u
	}
	return out, nil
}

func unwrapTypedSliceForJSON[T any](s []T, depth int, budget *int) (any, error) {
	if err := checkJSONSliceMin(budget, len(s)); err != nil {
		return nil, err
	}
	out := make([]any, len(s))
	for i, elem := range s {
		u, err := unwrapForJSON(elem, depth+1, budget)
		if err != nil {
			return nil, err
		}
		out[i] = u
	}
	return out, nil
}

// unwrapForJSON recursively converts *Value / []*Value containers into plain Go
// values so json.Marshal serializes in-template list literals, safeseq slices,
// Context maps, and typed Value containers properly instead of emitting {}.
func unwrapForJSON(v any, depth int, budget *int) (any, error) {
	if v == nil {
		return nil, consumeJSONBudget(budget, 4)
	}
	if depth > maxRenderDepth {
		return nil, fmt.Errorf("json: the value contains itself or nests more than %d levels", maxRenderDepth)
	}
	switch x := v.(type) {
	case *Value:
		if x == nil {
			return nil, consumeJSONBudget(budget, 4)
		}
		return unwrapForJSON(x.Interface(), depth+1, budget)
	case Value:
		return unwrapForJSON(x.Interface(), depth+1, budget)
	case string:
		return x, consumeJSONBudget(budget, len(x)+2)
	case bool:
		if x {
			return x, consumeJSONBudget(budget, 4)
		}
		return x, consumeJSONBudget(budget, 5)
	case []*Value:
		return unwrapTypedSliceForJSON(x, depth, budget)
	case []any:
		if x == nil {
			return nil, consumeJSONBudget(budget, 4)
		}
		return unwrapTypedSliceForJSON(x, depth, budget)
	case map[string]any:
		return unwrapStringMapForJSON(x, depth, budget)
	case Context:
		return unwrapStringMapForJSON(x, depth, budget)
	case map[string]*Value:
		return unwrapStringMapForJSON(x, depth, budget)
	default:
		return unwrapContainerForJSON(v, depth, budget)
	}
}

// filterJSONScript safely outputs a value as JSON inside a script tag.
// The element_id argument is optional and will be used as the script tag's id.
//
// Usage:
//
//	{{ value|json_script:"my-data" }}
//	{{ value|json_script }}
//
// Output:
//
//	<script id="my-data" type="application/json">{"key":"value"}</script>
//	<script type="application/json">{"key":"value"}</script>
func safeJSONMarshal(v any) (b []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			b = nil
			err = fmt.Errorf("json marshalling panic: %v", r)
		}
	}()
	b, err = json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("json marshalling error: %w", err)
	}
	return b, nil
}

func filterJSONScriptCore(in *Value, param *Value, limit int) (*Value, error) {
	result := valueLimitBuilder{limit: limit}

	// element_id is optional (Django 4.1+)
	if param == nil || param.IsNil() || param.String() == "" {
		if _, err := result.WriteString(`<script type="application/json">`); err != nil {
			return nil, err
		}
	} else {
		if _, err := result.WriteString(`<script id="`); err != nil {
			return nil, err
		}
		if err := writeEscapedHTML(&result, param.String()); err != nil {
			return nil, err
		}
		if _, err := result.WriteString(`" type="application/json">`); err != nil {
			return nil, err
		}
	}

	var budget *int
	if limit > 0 {
		rem := limit - result.Len() - len("</script>")
		if rem <= 0 {
			return nil, errValueLimitExceeded
		}
		budget = &rem
	}

	unwrapped, err := unwrapForJSON(in.Interface(), 0, budget)
	if err != nil {
		return nil, err
	}

	// Convert the value to JSON (json.Marshal doesn't add trailing newline)
	jsonBytes, err := safeJSONMarshal(unwrapped)
	if err != nil {
		return nil, err
	}
	if _, err := result.Write(jsonBytes); err != nil {
		return nil, err
	}
	if _, err := result.WriteString("</script>"); err != nil {
		return nil, err
	}
	return AsSafeValue(result.String()), nil
}

func filterJSONScript(in *Value, param *Value) (*Value, error) {
	return filterJSONScriptCore(in, param, 0)
}

func filterJSONScriptLimited(in, param *Value, limit int, _ bool) (*Value, error) {
	return filterJSONScriptCore(in, param, limit)
}
