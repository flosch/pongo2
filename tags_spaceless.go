package pongo2

import (
	"bytes"
	"strings"
)

// tagSpacelessNode represents the {% spaceless %} tag.
//
// Verified against Django 4.2 with script.
//
// The spaceless tag removes whitespace between HTML tags. It only removes
// whitespace that appears between closing and opening tags, not whitespace
// within tags or within text content.
//
// Basic usage:
//
//	{% spaceless %}
//	    <ul>
//	        <li>Item 1</li>
//	        <li>Item 2</li>
//	    </ul>
//	{% endspaceless %}
//
// Output: "<ul><li>Item 1</li><li>Item 2</li></ul>"
//
// Note that whitespace inside text content is preserved:
//
//	{% spaceless %}
//	    <p>
//	        Hello    World
//	    </p>
//	{% endspaceless %}
//
// Output: "<p>Hello    World</p>"
//
// Use cases:
//   - Minimizing HTML output size
//   - Removing unwanted whitespace in inline elements
//   - Cleaning up template-generated HTML
//
// Note: Only whitespace between tags is removed. Whitespace within tag
// content or attributes is preserved.
type tagSpacelessNode struct {
	wrapper *NodeWrapper
}

// isHTMLWhitespace reports whether b is ASCII whitespace stripped between HTML tags.
func isHTMLWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f'
}

// findHTMLCommentEnd returns the index of the closing '>' for the HTML comment
// starting at s[start:] (which must start with "<!--"), or -1 if unclosed.
// Handles HTML5 abrupt-closing comments ("<!-->" and "<!--->").
func findHTMLCommentEnd(s string, start int) int {
	rest := s[start+4:]
	if strings.HasPrefix(rest, ">") {
		return start + 4
	}
	if strings.HasPrefix(rest, "->") {
		return start + 5
	}
	if idx := strings.Index(rest, "-->"); idx >= 0 {
		return start + 4 + idx + 2
	}
	return -1
}

// stripSpacesBetweenTags removes whitespace between HTML tags in a single pass,
// handling multiline tags, HTML comments, and '>' inside quoted attribute values.
func stripSpacesBetweenTags(s string) string {
	s = strings.TrimSpace(s)
	var out strings.Builder
	out.Grow(len(s))

	for i := 0; i < len(s); {
		if s[i] != '<' {
			out.WriteByte(s[i])
			i++
			continue
		}
		var end int
		if strings.HasPrefix(s[i:], "<!--") {
			end = findHTMLCommentEnd(s, i)
		} else {
			// Scan HTML tag respecting quoted attribute values.
			end = -1
			var quote byte
			for j := i + 1; j < len(s); j++ {
				c := s[j]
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
					end = j
					break
				}
			}
		}
		if end < 0 {
			out.WriteString(s[i:])
			break
		}
		out.WriteString(s[i : end+1])
		i = end + 1

		// Skip whitespace between this closing '>' and the next '<'.
		ws := i
		for ws < len(s) && isHTMLWhitespace(s[ws]) {
			ws++
		}
		if ws > i && ws < len(s) && s[ws] == '<' {
			i = ws
		}
	}
	return out.String()
}

// Execute renders the block content and removes whitespace between HTML tags.
func (node *tagSpacelessNode) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	b := bytes.NewBuffer(make([]byte, 0, 1024)) // 1 KiB

	err := node.wrapper.Execute(ctx, b)
	if err != nil {
		return err
	}

	s := stripSpacesBetweenTags(b.String())

	// Its bytes were counted when the body was rendered into b.
	_, err = uncountedWriter(writer).WriteString(s)
	return err
}

// tagSpacelessParser parses the {% spaceless %} tag. It takes no arguments
// and wraps content until {% endspaceless %}.
func tagSpacelessParser(doc *Parser, start *Token, arguments *Parser) (INodeTag, error) {
	spacelessNode := &tagSpacelessNode{}

	wrapper, endargs, err := doc.WrapUntilTag("endspaceless")
	if err != nil {
		return nil, err
	}
	if endargs.Count() > 0 {
		return nil, endargs.Error("Arguments not allowed here.", nil)
	}
	spacelessNode.wrapper = wrapper

	if arguments.Remaining() > 0 {
		return nil, arguments.Error("Malformed spaceless-tag arguments.", nil)
	}

	return spacelessNode, nil
}

func init() {
	mustRegisterTag("spaceless", tagSpacelessParser)
}
