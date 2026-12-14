# pongo2 command

`pongo2` renders a [pongo2](../../README.md) template, which uses Django's
template syntax, from the command line. The data comes from JSON, YAML, TOML,
XML or `.env` files, from stdin, or from `-D key=value` arguments. Use it to
generate configuration files, manifests and reports, or simply to play with the
template language.

## Install

```sh
go install github.com/flosch/pongo2/cmd/pongo2@latest
```

The command is a module of its own, so the pongo2 library keeps no third-party
dependencies.

## Usage

```text
pongo2 [flags] <template|-> [data...]
```

The first argument is the template file, or `-` to read the template from
stdin. All further arguments are data files; `-` reads one of them from stdin.
stdin can be read only once. The result goes to stdout unless `-o` is given.

| Flag | Description |
| --- | --- |
| `-f`, `-format` *format* | Format of all data files: `auto` (default), `json`, `yaml`, `toml`, `xml` or `env` |
| `-D` *key=value* | Set a variable; repeatable. Dots in the key create nested maps: `-D db.host=localhost` |
| `-o` *file* | Write the output to *file* instead of stdout |
| `-autoescape` | HTML-escape values; off by default |
| `-trim-blocks` | Remove the first newline after a tag |
| `-lstrip-blocks` | Strip spaces and tabs in front of a tag at the start of a line |
| `-h` | Show the help |

Flags may also follow the file arguments, as in
`pongo2 page.tpl data.yaml -D title=Home`. After `--`, all arguments are
files, even those starting with `-`.

## Examples

Play with the template language:

```console
$ echo '{{ "hello world"|title }}, {{ 40|add:2 }}' | pongo2 -
Hello World, 42
```

Fill in variables from arguments:

```console
$ echo 'Hello {{ user.name }}!' | pongo2 - -D user.name=Gopher
Hello Gopher!
```

Render a configuration file from two data files, override one value and write
the result to a file:

```sh
pongo2 nginx.conf.tpl defaults.yaml prod.toml -D server.port=8080 -o nginx.conf
```

Render JSON from another program:

```sh
curl -s https://api.example.com/release.json | pongo2 notes.md.tpl -
```

## Data

Data files are read in order and merged: a later file overrides the values of
an earlier one, and maps that appear in both are merged key by key. `-D` values
are applied last. Each data file must hold a mapping at the top level; empty
files are ignored.

The format follows the file extension. `-format` sets one format for all data
files, which other extensions need. Data from stdin is read as YAML, which
also covers JSON.

| Format | Extensions | Notes |
| --- | --- | --- |
| JSON | `.json` | Integers stay integers: `{{ port }}` renders `8080`, not `8080.000000`. |
| YAML | `.yaml`, `.yml` | Only the first document of a stream is read. |
| TOML | `.toml` | |
| XML | `.xml` | Mapped like Python's xmltodict; see below. |
| env | `.env` | `KEY=VALUE` lines; see below. |

### XML

The root element becomes the top-level variable. Attributes are stored under
`@name`, text next to attributes or child elements under `#text`, and repeated
elements become lists. Elements with only text become strings, empty elements
empty values. Namespace prefixes are dropped.

```xml
<site lang="en">
  <title>Home</title>
  <page path="/">Start</page>
  <page path="/about">About</page>
</site>
```

```django
{{ site.title }} ({{ site["@lang"] }})
{% for p in site.page %}{{ p["@path"] }}: {{ p["#text"] }}
{% endfor %}
```

```text
Home (en)
/: Start
/about: About
```

### env files

- One `KEY=VALUE` per line; blank lines and lines starting with `#` are
  ignored, and a leading `export ` is allowed.
- Spaces around keys and values are removed, and everything after the first
  `=` is the value. Comments after a value are part of the value.
- `'single quotes'` keep a value as it is; `"double quotes"` turn escape
  sequences such as `\n` and `\t` into the characters they stand for.

### -D arguments

`-D` sets string values; convert them where needed, as in
`{{ port|integer + 1 }}`. Dots in the key address nested maps, and a value
that is not a map is replaced by one.

## Templates

Templates use pongo2's Django syntax; see [Template Syntax](../../docs/template-syntax.md),
[Filters](../../docs/filters.md) and [Tags](../../docs/tags.md). It is not
Jinja2: filter arguments follow a colon, as in `{{ name|default:"anonymous" }}`,
and loops count with `forloop.Counter`.

`{% include %}`, `{% extends %}` and `{% import %}` resolve file names relative
to the template that contains them, or to the working directory for a template
read from stdin.

Values are not HTML-escaped unless `-autoescape` is given, because the output
is usually not HTML; see [Security](#security) for rendering untrusted data.

## Good to know

- Top-level keys must consist of letters, digits and `_`; a top-level key
  such as `my-key` is an error. Nested keys may contain anything; reach them
  with a subscript: `{{ config["my-key"] }}`.
- Floats render with six decimals (`0.500000`); format them with
  `floatformat`, as in `{{ ratio|floatformat:2 }}`.

## Security

Templates are trusted input, like shell scripts: `{% include %}`,
`{% extends %}`, `{% import %}` and `{% ssi %}` can read any file you can
read. Never build their file names from untrusted data.

Data may come from untrusted sources, such as an API response piped from
`curl`:

- Values are never evaluated as template code.
- XML entities and DTDs are not resolved, so external entities (XXE) and
  entity expansion fail.
- Nesting is limited: JSON, YAML and XML to 10,000 levels, TOML to 128
  nested tables. YAML aliases that expand excessively are rejected.
- Values are inserted as they are. Pass `-autoescape` when you render HTML
  from untrusted data; for other output, such as shell scripts or YAML, quote
  or validate the values yourself.
- Data is read into memory completely, so limit the size of untrusted input,
  for example with `curl --max-filesize`.
- Error messages do not repeat values from `.env` files or `-D` arguments,
  so secrets with a typo do not end up in logs.

`-o` creates a new file with the permissions your umask allows, like shell
redirection does, and an existing file keeps its permissions. Create the file
with restrictive permissions first, or run with `umask 077`, when the output
contains secrets.

## Exit status

| Status | Meaning |
| --- | --- |
| 0 | The template was rendered, or `-h` showed the help. |
| 1 | An error occurred; it is printed to stderr as `pongo2: …`. |
| 2 | The arguments are invalid; the help is printed to stderr. |
