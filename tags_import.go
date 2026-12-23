package pongo2

import (
	"fmt"
)

// tagImportNode represents the {% import %} tag.
//
// The import tag imports macros from another template file, making them
// available as callable functions in the current template.
//
// Basic usage (importing a single macro):
//
//	{% import "macros.html" input_field %}
//	{{ input_field("username", "Enter your name") }}
//
// Importing multiple macros:
//
//	{% import "forms/macros.html" input_field, textarea, select_box %}
//	{{ input_field("email", "Email address") }}
//	{{ textarea("bio", "Tell us about yourself", 5) }}
//
// Using aliases with "as":
//
//	{% import "macros.html" input_field as field, textarea as ta %}
//	{{ field("name", "Your name") }}
//	{{ ta("description", "Description", 3) }}
//
// The imported macros must be defined with "export" in the source template:
//
//	{# In macros.html #}
//	{% macro input_field(name, label) export %}
//	    <label>{{ label }}</label>
//	    <input type="text" name="{{ name }}">
//	{% endmacro %}
//
// Note: Only macros marked with "export" can be imported.
type tagImportNode struct {
	position *Token
	filename string
	source   *Template                // the imported template
	macros   map[string]*tagMacroNode // alias/name -> macro instance
}

// Execute registers imported macros as callable functions in the private context.
// Each macro becomes available under its name (or alias) as a function.
func (node *tagImportNode) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	if len(node.macros) > 0 {
		if err := ctx.countSteps(len(node.macros)); err != nil {
			return err
		}
	}
	scope, err := newMacroScope(ctx, node.source, make(map[*Template]macroScope))
	if err != nil {
		return err
	}
	for name, macro := range node.macros {
		if ctx == ctx.root && ctx.overriddenDefs[name] {
			continue
		}
		ctx.Private[name] = macro.boundFunc(ctx, node.source, scope)
	}
	return nil
}

// tagImportParser parses the {% import %} tag. It requires a filename string
// followed by one or more macro names to import, with optional "as" aliases.
func tagImportParser(doc *Parser, start *Token, arguments *Parser) (INodeTag, error) {
	importNode := &tagImportNode{
		position: start,
		macros:   make(map[string]*tagMacroNode),
	}

	filenameToken := arguments.MatchType(TokenString)
	if filenameToken == nil {
		return nil, arguments.Error("Import-tag needs a filename as string.", nil)
	}

	if arguments.Remaining() == 0 {
		return nil, arguments.Error("You must at least specify one macro to import.", nil)
	}

	// Compile the given template, resolved by the first loader that finds it
	tpl, err := doc.template.set.fromFileLoadedBy(doc.template, filenameToken.Val, true)
	if err != nil {
		return nil, updateErrorToken(err, doc.template, start)
	}
	importNode.filename = tpl.name
	importNode.source = tpl

	// The imported template is never executed itself, so apply its
	// TrimBlocks/LStripBlocks options to the imported macro bodies now. Its
	// options are fixed already, as this private instance is not exposed.
	tpl.whitespaceOnce.Do(tpl.applyWhitespaceOptions)

	for arguments.Remaining() > 0 {
		macroNameToken := arguments.MatchType(TokenIdentifier)
		if macroNameToken == nil {
			return nil, arguments.Error("Expected macro name (identifier).", nil)
		}

		asName := macroNameToken.Val
		if arguments.Match(TokenKeyword, "as") != nil {
			aliasToken := arguments.MatchType(TokenIdentifier)
			if aliasToken == nil {
				return nil, arguments.Error("Expected macro alias name (identifier).", nil)
			}
			asName = aliasToken.Val
		}

		macroInstance, has := tpl.exportedMacros[macroNameToken.Val]
		if !has {
			return nil, arguments.Error(fmt.Sprintf("Macro '%s' not found (or not exported) in '%s'.", macroNameToken.Val,
				importNode.filename), macroNameToken)
		}

		importNode.macros[asName] = macroInstance

		if arguments.Remaining() == 0 {
			break
		}

		comma := arguments.Match(TokenSymbol, ",")
		if comma == nil {
			return nil, arguments.Error("Expected ','.", nil)
		}
		if arguments.Remaining() == 0 {
			return nil, arguments.Error("Expected macro name (identifier).", comma)
		}
	}

	return importNode, nil
}

func init() {
	mustRegisterTag("import", tagImportParser)
}
