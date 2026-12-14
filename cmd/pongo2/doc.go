// Command pongo2 renders a pongo2 template with data from JSON, YAML, TOML,
// XML or env files and from command-line arguments.
//
// Usage:
//
//	pongo2 [flags] <template|-> [data...]
//
// The template is read from a file, or from stdin when it is "-". Includes,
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
// Unlike the pongo2 library, the command does not HTML-escape values unless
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
package main
