// Package fix implements the migration engine that upgrades pongo2 v6
// templates to pongo2 v8.
//
// The package operates purely on lossless [syntax.Document] trees and raw
// UTF-8 byte slices without reading or writing files on disk. Untouched bytes,
// line endings, UTF-8 BOMs, comments, and verbatim blocks are preserved
// verbatim through surgical half-open byte-span edits.
//
// Use [NewEngine] with [DefaultRegistry] (or a custom [Registry]) to analyze
// and rewrite templates across one or more files, [ApplyEdits] to compose
// nested span edits deterministically, [UnifiedDiff] to format review diffs,
// [NewTerminalPrompter] for interactive resolution of ambiguous findings, and
// [VerifyV8] to validate rewritten templates against strict v8 grammar and the
// pongo2/v8 parser.
package fix
