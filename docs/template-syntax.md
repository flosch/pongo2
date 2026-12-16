# Template Syntax

pongo2 uses Django-compatible template syntax. This document covers all syntax elements.

## Variables

Variables output values from the context:

```django
{{ variable }}
```

### Accessing Attributes

Access struct fields, map keys, and slice/array indices:

```django
{{ user.name }}          {# Struct field or map key #}
{{ user.Name }}          {# Go struct fields are case-sensitive #}
{{ items.0 }}            {# First element of slice/array #}
{{ dict.key }}           {# Map key access #}
{{ user["name"] }}       {# Subscript notation #}
{{ items[index] }}       {# Dynamic index #}
```

### Calling Methods

Call methods on objects:

```django
{{ user.GetFullName() }}
{{ items.Len() }}
{{ now.Format("2006-01-02") }}
```

Methods can receive arguments:

```django
{{ math.Add(1, 2) }}
{{ string.Replace("hello", "h", "j") }}
```

**Method requirements:**
- Must be exported (capitalized)
- Must return 1 or 2 values
- If 2 values, second must be `error`
- Can accept `*pongo2.Value` or concrete types
- Can optionally accept `*pongo2.ExecutionContext` as first parameter

### Filters

Filters modify variable output:

```django
{{ name|upper }}                    {# JOHN #}
{{ name|lower }}                    {# john #}
{{ text|truncatewords:5 }}          {# First five words... #}
{{ price|floatformat:2 }}           {# 19.99 #}
{{ list|join:", " }}                {# apple, banana, cherry #}
```

Chain multiple filters:

```django
{{ name|lower|capfirst }}           {# John #}
{{ html|striptags|truncatechars:100 }}
```

## Expressions

pongo2 supports C-like expressions in templates.

### Arithmetic Operators

```django
{{ 1 + 2 }}                         {# 3 #}
{{ 10 - 3 }}                        {# 7 #}
{{ 4 * 5 }}                         {# 20 #}
{{ 20 / 4 }}                        {# 5 #}
{{ 17 % 5 }}                        {# 2 (modulo) #}
{{ 2 ^ 10 }}                        {# 1024 (power) #}
```

### Comparison Operators

```django
{{ x == y }}
{{ x != y }}
{{ x < y }}
{{ x > y }}
{{ x <= y }}
{{ x >= y }}
```

Also supports `<>` as alternative to `!=`.

Two strings are compared lexically (by Unicode code point), like in Django: `{{ "abc" < "abd" }}` is `True`, and so is `{{ "10" < "9" }}`. As in Django, `<`, `<=`, `>` and `>=` are `False` between a string and a non-string (`{{ "5" < 9 }}`). Convert numeric strings with the `integer` or `float` filter to compare them as numbers.

### Logical Operators

```django
{{ x and y }}
{{ x or y }}
{{ not x }}
{{ x && y }}                        {# Alternative syntax #}
{{ x || y }}                        {# Alternative syntax #}
{{ !x }}                            {# Alternative syntax #}
```

### The `in` Operator

Check if a value is contained in another:

```django
{% if "a" in "abc" %}yes{% endif %}             {# String contains #}
{% if key in dict %}yes{% endif %}              {# Map contains key #}
{% if item in list %}yes{% endif %}             {# Slice contains #}
{% if !(key in dict) %}not found{% endif %}     {# Negation #}
```

### Grouping with Parentheses

```django
{{ (1 + 2) * 3 }}                   {# 9 #}
{% if (a or b) and c %}...{% endif %}
{{ (first + " " + last)|upper }}    {# filters apply to the grouped result #}
```

### Array Literals

Define inline arrays:

```django
{% for item in [1, 2, 3] %}{{ item }}{% endfor %}
{% for name in ["Alice", "Bob", "Charlie"] %}...{% endfor %}
```

### The `range` Function

`range([start,] stop[, step])` returns the integers from `start` (default 0) up to, but not including, `stop`, like Python's and Jinja2's `range`:

```django
{% for i in range(3) %}{{ i }}{% endfor %}   {# 012 #}
{{ range(2, 5)|join:"," }}                    {# 2,3,4 #}
{{ range(10, 0, -3)|join:"," }}               {# 10,7,4,1 #}
```

A context variable named `range` takes precedence. A range may have at most 100,000 numbers.

## Tags

Tags control template logic and are enclosed in `{% %}`:

```django
{% if condition %}
  Content shown if true
{% endif %}
```

### Block Tags

Many tags have opening and closing parts:

```django
{% if condition %}
  ...
{% elif other_condition %}
  ...
{% else %}
  ...
{% endif %}

{% for item in items %}
  ...
{% empty %}
  No items found.
{% endfor %}
```

## Comments

### Single-line Comments

```django
{# This is a comment and won't appear in output #}
```

### Multi-line Comments

```django
{% comment %}
  This entire block is a comment.
  It can span multiple lines.
  Useful for temporarily disabling template code.
{% endcomment %}
```

## Whitespace Control

### TrimBlocks and LStripBlocks

By default, pongo2 preserves whitespace, including a final newline. Both options
start disabled. Enable them on the template set before compiling templates.

```go
set := pongo2.NewSet("name", pongo2.DefaultLoader)
set.Options.TrimBlocks = true
set.Options.LStripBlocks = true
```

These options apply to block tags (`{% … %}`) and single-line comments (`{# … #}`).
Variables (`{{ … }}`) keep their surrounding whitespace.

- `LStripBlocks` removes spaces and tabs from the start of a line up to the
  delimiter. In `{{ name }} {% if show %}Smith{% endif %}` the space after
  `{{ name }}` stays because the tag is mid-line.
- `TrimBlocks` removes one LF or CRLF immediately after the delimiter.
  Spaces or tabs between the delimiter and the newline prevent this.

See [template set options](template-sets.md#trimblocks-and-lstripblocks) for
the output of each combination.

### Manual Whitespace Control

Attach `-` directly to a delimiter to remove all adjacent spaces, tabs, CRs
and LFs on that side. Each side works independently, even with both options
disabled. The value of a variable and the contents of a `verbatim` block
stay intact.

| Template | Output |
|---|---|
| `A  {{- "X" }}  B` | `AX  B` |
| `A  {% if true -%}  B{% endif %}` | `A  B` |
| `A  {#- note -#}  B` | `AB` |
| `A  {# note -#}  B` | `A  B` |

For a negative number, write `{{ -1 }}`. In `{{-1 }}`, the minus sign belongs
to the opening delimiter and the value is positive.

### Keeping whitespace with `+`

Attach `+` to a block or comment delimiter to disable automatic trimming
on that side only. With both options enabled, these examples render as follows
(`\n` represents a newline).

| Template | Output |
|---|---|
| `A\n  {% if true %}\nB{% endif %}` | `A\nB` |
| `A\n  {%+ if true %}\nB{% endif %}` | `A\n  B` |
| `A\n  {% if true +%}\nB{% endif %}` | `A\n\nB` |
| `A\n  {#+ note +#}\nB` | `A\n  \nB` |

The same rules apply to closing tags such as `{%+ endif +%}`. You can mix
markers, for example `{%+ if show -%}` keeps indentation and strips the
following whitespace.

Two differences matter when porting [Jinja2 templates](https://jinja.palletsprojects.com/en/stable/templates/#whitespace-control).

- An explicit `-` on a variable or block can trim across a discarded comment.
  For example, `A  {# note #}  {{- "B" }}` renders as `AB` in pongo2 and
  `A  B` in Jinja2.
- Jinja2 strips a final newline by default. Pongo2 keeps it unless a whitespace
  control removes it.

### Spaceless Tag

Remove whitespace between HTML tags:

```django
{% spaceless %}
  <ul>
    <li>Item 1</li>
    <li>Item 2</li>
  </ul>
{% endspaceless %}
```

Output: `<ul><li>Item 1</li><li>Item 2</li></ul>`

## Escaping

### Automatic HTML Escaping

By default, pongo2 escapes HTML special characters:

```django
{{ "<script>alert('xss')</script>" }}
{# Output: &lt;script&gt;alert(&#39;xss&#39;)&lt;/script&gt; #}
```

### Disabling Escaping

```django
{# For a single variable #}
{{ trusted_html|safe }}

{# For a block #}
{% autoescape off %}
  {{ raw_html }}
{% endautoescape %}
```

### JavaScript Escaping

For JavaScript contexts:

```django
<script>
var data = "{{ user_input|escapejs }}";
</script>
```

## Literals

### Strings

```django
{{ "hello world" }}
{{ 'single quotes work too' }}
```

### Numbers

```django
{{ 42 }}
{{ 3.14 }}
{{ -17 }}
{{ -2.5 }}
```

### Booleans

```django
{{ true }}
{{ false }}
```

## Differences from Django

### forloop Variables

In pongo2, forloop variables are capitalized:

```django
{% for item in items %}
  {{ forloop.Counter }}      {# 1-indexed counter #}
  {{ forloop.Counter0 }}     {# 0-indexed counter #}
  {{ forloop.Revcounter }}   {# Reverse counter #}
  {{ forloop.Revcounter0 }}  {# Reverse 0-indexed #}
  {{ forloop.First }}        {# True on first iteration #}
  {{ forloop.Last }}         {# True on last iteration #}
  {{ forloop.Parentloop }}   {# Access parent loop #}
{% endfor %}
```

### Date/Time Format

pongo2 uses Go's time format, not Python's:

```django
{{ now|date:"2006-01-02" }}
{{ now|time:"15:04:05" }}
{{ now|date:"Monday, January 2, 2006" }}
```

Reference: https://golang.org/pkg/time/#Time.Format

### stringformat Filter

Uses Go's `fmt.Sprintf` format:

```django
{{ 3.14159|stringformat:"%.2f" }}   {# 3.14 #}
{{ 42|stringformat:"%05d" }}         {# 00042 #}
```

## Reserved Keywords

The following are reserved keywords:

- `in`
- `and`
- `or`
- `not`
- `true`
- `false`
- `as`
- `export`
