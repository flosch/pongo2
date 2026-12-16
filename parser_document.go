package pongo2

import "strings"

// trimAdjacentHTML lets explicit variable and tag markers trim across discarded comments.
func (p *Parser) trimAdjacentHTML(step int, trim func(string, string) string) {
	for offset := 0; ; offset += step {
		text := p.PeekTypeN(offset, TokenHTML)
		if text == nil || text.verbatim {
			return
		}
		text.Val = trim(text.Val, tokenSpaceChars)
		if text.Val != "" {
			return
		}
	}
}

// parseDocElement parses a single text span, variable or tag.
func (p *Parser) parseDocElement() (INode, error) {
	t := p.Current()

	switch t.Typ {
	case TokenHTML:
		if left := p.PeekTypeN(-1, TokenSymbol); left != nil && left.TrimWhitespaces {
			p.trimAdjacentHTML(1, strings.TrimLeft)
		}
		if right := p.PeekTypeN(1, TokenSymbol); right != nil && right.TrimWhitespaces {
			p.trimAdjacentHTML(-1, strings.TrimRight)
		}
		n := &nodeHTML{token: t}
		p.Consume() // consume HTML element
		return n, nil
	case TokenSymbol:
		switch t.Val {
		case "{{":
			// parse variable
			variable, err := p.parseVariableElement()
			if err != nil {
				return nil, err
			}
			return variable, nil
		case "{%":
			// parse tag
			tag, err := p.parseTagElement()
			if err != nil {
				return nil, err
			}
			return tag, nil
		}
	default:
		// Any other token is invalid at document level and reported below.
	}
	return nil, p.Error("Unexpected token (only HTML/tags/filters in templates allowed)", t)
}

func (tpl *Template) parse() error {
	parser := newParser(tpl.name, tpl.tokens, tpl)
	doc, err := parser.parseDocument()
	if err != nil {
		return err
	}
	tpl.root = doc
	tpl.collectDefinitions()
	return nil
}

func (p *Parser) parseDocument() (*nodeDocument, error) {
	doc := &nodeDocument{}

	for p.Remaining() > 0 {
		node, err := p.parseDocElement()
		if err != nil {
			return nil, err
		}
		doc.Nodes = append(doc.Nodes, node)
	}

	return doc, nil
}
