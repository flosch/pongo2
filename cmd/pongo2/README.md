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
| `-ban-tag` *tag* | Refuse templates that use *tag*; repeatable or comma-separated: `-ban-tag include,ssi` |
| `-ban-filter` *filter* | Refuse templates that use *filter*; repeatable or comma-separated |
| `-ban-method-calls` | Refuse calls to methods of values, such as `{{ date.Year }}` on a TOML date |
| `-max-steps` *n* | Stop rendering after *n* nodes and loop iterations |
| `-max-output-bytes` *n* | Stop rendering after *n* bytes of output |
| `-max-value-bytes` *n* | Stop rendering when the template creates a string or list larger than *n* bytes |
| `-sandbox` | Turn on safe defaults for untrusted templates; see [Sandbox](#sandbox) |
| `-root` *dir* | Load templates only from *dir*; see [Template root](#template-root) |
| `-h` | Show the help |

Flags may also follow the file arguments, as in
`pongo2 page.tpl data.yaml -D title=Home`. After `--`, all arguments are
files, even those starting with `-`.

The bans and limits are off by default; a limit of 0 means no limit, and
`-sandbox` turns them all on. Switch a boolean flag off again with `=false`,
as in `-autoescape=false`, for example to override a flag that a shell alias
sets.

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
read from stdin; with `-root`, to the root.

Values are not HTML-escaped unless `-autoescape` is given, because the output
is usually not HTML; see [Security](#security) for rendering untrusted data.

## Good to know

- Top-level keys must consist of letters, digits and `_`; a top-level key
  such as `my-key` is an error. Nested keys may contain anything; reach them
  with a subscript: `{{ config["my-key"] }}`.
- Floats render with six decimals (`0.500000`); format them with
  `floatformat`, as in `{{ ratio|floatformat:2 }}`.

## Security

Like shell scripts, templates are trusted input unless you restrict them:
`{% include %}`, `{% extends %}`, `{% import %}` and `{% ssi %}` can read any
file you can read. Never build their file names from untrusted data unless
[`-root`](#template-root) confines them, and render templates from others with
[`-sandbox`](#sandbox).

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

### Template root

`-root` confines templates to a directory: the template argument and all
files that `{% include %}`, `{% extends %}`, `{% import %}` and `{% ssi %}`
load are names inside it, also when the names come from data.

```sh
pongo2 -root templates page.html data.yaml    # renders templates/page.html
```

- `..` cannot climb above the root, absolute names such as `/etc/hosts` are
  looked up inside it (`templates/etc/hosts`), and symlinks cannot lead out of
  it. Such names fail with `unable to resolve template`.
- A template from stdin loads its files from the root, too.
- Data files and `-o` are not affected; they are paths as usual.
- Every file in the root can be read, and a hard link to a file elsewhere
  counts as a file inside, so keep only templates in it.

`-root` and `-sandbox` combine like this:

| | without `-sandbox` | with `-sandbox` |
| --- | --- | --- |
| without `-root` | Templates read any file you can read | File tags are banned |
| with `-root` *dir* | Templates read files only inside *dir* | File tags work, but only inside *dir* |

Use `-root` alone for your own templates when data names the files, as in
`{% include page %}`. Use `-sandbox -root` for templates from others that are
split into several files with `extends` or `include`.

### Sandbox

`-sandbox` turns on safe defaults for templates you do not trust:

```sh
pongo2 -sandbox user.tpl data.json
```

| `-sandbox` sets | Effect |
| --- | --- |
| `-ban-tag include,import,ssi,extends` (`ssi` stays banned even with `-root`) | The template cannot read other files (or use deprecated `ssi`) |
| `-ban-method-calls` | The template cannot call methods of values, such as those of TOML dates |
| `-max-steps 1000000` | Stops endless or nested loops |
| `-max-output-bytes 16777216` | Stops after 16 MiB of output |
| `-max-value-bytes 1048576` | Stops when the template builds a string or list over 1 MiB |
| with `-autoescape`: `-ban-tag autoescape -ban-filter safe,safeseq` | The template cannot switch escaping off |

Flags you give explicitly win, wherever they stand: `-sandbox -max-steps 0`
lifts the step limit, and `-sandbox -ban-method-calls=false` allows method
calls. `-ban-tag` and `-ban-filter` add to the bans of `-sandbox`; to allow
one of its tags, leave out `-sandbox` and set the flags one by one.

`-sandbox` does not turn on `-autoescape`: most output is not HTML, and a
template author can write any HTML into the template anyway. Add `-autoescape`
when the output is HTML and the data comes from others.

A template that uses a banned tag or filter, calls a method or exceeds a limit
fails with exit status 1, and nothing is written. Macro calls and includes may
nest at most 1,000 levels deep, and so may tags and expressions; these limits
are always on.

This is not a real sandbox: the template runs in the `pongo2` process with
your permissions, and the bans only refuse tag, filter and method names. Run
the command in a container or under an unprivileged user as well when
templates come from people you do not trust.

## Exit status

| Status | Meaning |
| --- | --- |
| 0 | The template was rendered, or `-h` showed the help. |
| 1 | An error occurred; it is printed to stderr as `pongo2: …`. |
| 2 | The arguments are invalid; the help is printed to stderr. |
