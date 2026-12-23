// Command pongo2 renders a pongo2 template with data from JSON, YAML, TOML,
// XML or env files and from command-line arguments, and upgrades pongo2 v6
// templates to v8 via the "fix" subcommand.
//
// Usage:
//
//	pongo2 [flags] <template|-> [data...]
//	pongo2 fix [flags] <path|-> [path...]
//	pongo2 help [fix]
//
// # Rendering templates
//
// The template is read from a file, or from stdin when it is "-". Use
// "pongo2 -- fix" to render a template file literally named "fix". Includes,
// extends and imports resolve relative to the template that contains them, or
// to the working directory for a template read from stdin.
//
// Each data file must hold a mapping at the top level; "-" reads one from
// stdin, which can be read only once. The format follows the file extension
// (.json, .yaml, .yml, .toml, .xml, .env); stdin defaults to YAML, which also
// reads JSON, and -format sets one format for all data files. Data files are
// merged in order, nested maps key by key. Each -D key=value then sets a string
// value; dots in the key address nested maps.
//
// XML is mapped like Python's xmltodict does it: the root element is the
// top-level key, attributes are stored under "@name", text next to attributes
// or child elements under "#text", and repeated elements become lists.
//
// Unlike the pongo2 library, render mode does not HTML-escape values unless
// -autoescape is given, because its output is usually not HTML.
//
// Templates are trusted input: they can include any file the user can read,
// unless -root confines the template and the files it loads to a directory.
// For templates that are not, -sandbox bans method calls, limits each render
// and, without -root, bans the tags that read files. -ban-tag, -ban-filter,
// -ban-method-calls, -max-steps, -max-output-bytes and -max-value-bytes set
// these restrictions one by one and override those of -sandbox; all are off
// by default.
//
// Data may be untrusted: it is never evaluated as template code, XML entities
// are not resolved, nesting is limited, and error messages do not repeat
// values from .env files or -D arguments.
//
// # Upgrading templates (pongo2 fix)
//
// "pongo2 fix" upgrades pongo2 v6 templates to v8 while preserving untouched
// bytes, line endings, comments, and verbatim blocks. By default, file and
// directory arguments run in safe dry-run mode and print unified diffs to
// stdout; pass -w to rewrite files atomically in place (preserving permissions
// and refusing symlinks and read-only files), -check to exit with status 3 when
// changes, pending prompts, or skipped prompts remain, or -o to write a single
// rewritten template to a file (or "-" for stdout). Passing "-" reads one
// template from stdin.
//
// Unlike render mode, "pongo2 fix" defaults -autoescape to true to match the
// pongo2 library default; pass -autoescape=false if autoescaping is disabled.
//
// Ambiguous migration findings are resolved according to -mode: "ask" (default,
// interactive terminal prompts supporting 1..N, 1a..Na, a, s, sa, q, and ?),
// "compat" (preserve v6 behavior), "v8" (adopt idiomatic v8 defaults), or
// "safe" (apply only unambiguous automatic rewrites). On non-terminal stdin
// without an explicit -mode (or whenever reading template input from "-"),
// ambiguous findings fail with exit status 1 (or exit status 3 under -check)
// instead of blocking; passing -mode=ask explicitly reads piped answers for
// file and directory targets.
//
// # Exit status
//
// The command exits with status 0 on success (including -h, help, -list-rules,
// and clean interactive quit), 1 on operational errors (including input that
// ends before every prompt is answered), 2 on invalid CLI usage,
// and 3 when "pongo2 fix -check" finds templates that need changes.
package main
