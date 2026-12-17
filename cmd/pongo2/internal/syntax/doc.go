// Package syntax implements a lossless, span-tracking lexer, v6+v8 superset
// parser, and scope-aware AST walker for pongo2 templates.
//
// The package operates directly on raw UTF-8 template bytes without mutating
// the source or depending on github.com/flosch/pongo2/v8. Every token, node,
// expression, operator, filter call, and string escape carries a half-open
// byte [Span] into [Document.Source] so callers can emit exact surgical edits.
//
// Use [Parse] for permissive v6+v8 superset parsing (retaining legacy v6
// constructs and unknown custom tags), [ParseStrictV8] to validate strict v8
// syntax, [Lex] for direct tokenization, and [Walk] to traverse a [Document]
// with autoescape and lexical variable scope tracking.
package syntax
