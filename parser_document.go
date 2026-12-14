package pongo2

import "strings"

// Doc = { ( Filter | Tag | HTML ) }
func (p *Parser) parseDocElement() (INode, error) {
	t := p.Current()

	switch t.Typ {
	case TokenHTML:
		if left := p.PeekTypeN(-1, TokenSymbol); left != nil && left.TrimWhitespaces {
			t.Val = strings.TrimLeft(t.Val, tokenSpaceChars)
		}
		if right := p.PeekTypeN(1, TokenSymbol); right != nil && right.TrimWhitespaces {
			t.Val = strings.TrimRight(t.Val, tokenSpaceChars)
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
	for _, node := range doc.Nodes {
		switch node.(type) {
		case *tagMacroNode, *tagImportNode:
			tpl.definitions = append(tpl.definitions, node)
		}
	}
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
