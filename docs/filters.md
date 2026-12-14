# Filters Reference

Filters transform the value of a variable. Apply them using the pipe symbol (`|`):

```django
{{ value|filtername }}
{{ value|filtername:argument }}
{{ value|filter1|filter2|filter3 }}
```

## String Filters

### upper

Converts a string to uppercase.

```django
{{ "hello"|upper }}  {# HELLO #}
```

### lower

Converts a string to lowercase.

```django
{{ "HELLO"|lower }}  {# hello #}
```

### capfirst

Capitalizes the first character of the string.

```django
{{ "hello world"|capfirst }}  {# Hello world #}
```

### title

Converts a string to title case.

```django
{{ "hello world"|title }}  {# Hello World #}
```

### center

Centers the value in a field of a given width.

```django
{{ "hi"|center:10 }}  {# "    hi    " #}
```

### ljust

Left-aligns the value in a field of a given width.

```django
{{ "hi"|ljust:10 }}  {# "hi        " #}
```

### rjust

Right-aligns the value in a field of a given width (at most 10000). A width smaller than the value, or negative, leaves it unchanged.

```django
{{ "hi"|rjust:10 }}  {# "        hi" #}
```

### cut

Removes all occurrences of a substring.

```django
{{ "hello world"|cut:" " }}  {# helloworld #}
```

### truncatechars

Truncates a string to the specified number of characters, appending a Unicode
ellipsis (`…`) if truncated.

```django
{{ "Hello World"|truncatechars:8 }}  {# Hello W… #}
```

### truncatechars_html

Like `truncatechars`, but preserves HTML tags. The output is only marked safe if the input is (like Django), so mark trusted HTML with `|safe` first; untrusted input is escaped under autoescape.

```django
{{ html|safe|truncatechars_html:8 }}  {# html = "<p>Hello World</p>" → <p>Hello W…</p> #}
```

Tags that are still open at the cut are closed like in Django (5.2.11+/6.0.2+): an end tag only closes the innermost open tag if the names match, so misnested HTML keeps its tags open (`<a><p>Hi </a>there` → `…</p></a>`). Void elements such as `<br>` are never closed, self-closing tags such as `<div/>` are closed right away, and tag names are compared case-insensitively. `truncatewords_html` handles tags the same way.

### truncatewords

Truncates a string after a specified number of words.

```django
{{ "One two three four five"|truncatewords:3 }}  {# One two three … #}
```

### truncatewords_html

Like `truncatewords`, but preserves HTML tags. The output is only marked safe if the input is (like Django), so mark trusted HTML with `|safe` first; untrusted input is escaped under autoescape.

```django
{{ html|safe|truncatewords_html:3 }}
{# html = "<p>One two three four five</p>" → <p>One two three …</p> #}
```

### wordcount

Returns the number of words.

```django
{{ "Hello World"|wordcount }}  {# 2 #}
```

### wordwrap

Wraps text at the specified character column width. Lines are broken at word
boundaries; long words that exceed the width are not split. Existing newlines
are preserved. `\r\n` and `\r` are normalized to `\n` before processing.

Verified against Django 4.2 `django.utils.text.wrap()`.

```django
{{ "a b c d e f g h"|wordwrap:5 }}
{# a b c
d e f
g h #}
```

### addslashes

Adds backslashes before quotes.

```django
{{ "I'm here"|addslashes }}  {# I\'m here #}
```

### split

Splits a string into a list.

```django
{% for part in "a,b,c"|split:"," %}{{ part }}{% endfor %}
{# abc #}
```

### make_list

Converts a string into a list of characters.

```django
{% for char in "hello"|make_list %}{{ char }}-{% endfor %}
{# h-e-l-l-o- #}
```

### phone2numeric

Converts phone letters to numbers.

```django
{{ "1-800-COLLECT"|phone2numeric }}  {# 1-800-2655328 #}
```

## HTML Filters

### escape (alias: e)

Escapes HTML special characters. Applied automatically unless `safe` is used.

```django
{{ "<script>"|escape }}  {# &lt;script&gt; #}
```

### escapejs

Escapes characters for use in JavaScript strings.

```django
{{ "line1\nline2"|escapejs }}
```

### safe

Marks a value as safe (not requiring HTML escaping).

```django
{{ trusted_html|safe }}
```

Like Django, autoescaping depends on the final value of a filter chain. Filters applied after `safe` keep the marking only if Django declares them `is_safe` (e.g. `lower`, `truncatechars`, `striptags`); others such as `upper`, `add` or your own filters return an unsafe value, which is escaped. Unlike Django, `stringformat` never keeps the marking, because its format string ends up in the output unescaped. `join` escapes its separator and unsafe items itself (see [join](#join)), so `safe` after `join` cannot unescape them. Put `safe` last, or return `pongo2.AsSafeValue(...)` from a custom filter.

```django
{{ trusted_html|safe|lower }}  {# not escaped #}
{{ trusted_html|safe|upper }}  {# escaped #}
{{ trusted_html|upper|safe }}  {# not escaped #}
```

### linebreaks

Converts newlines into `<p>` and `<br />` tags. While autoescape is on, the input is HTML-escaped first unless it is marked safe (e.g. `{{ html|safe|linebreaks }}`).

```django
{{ "Line 1\n\nLine 2"|linebreaks }}
{# <p>Line 1</p>

<p>Line 2</p> #}
```

### linebreaksbr

Converts newlines into `<br />` tags. While autoescape is on, the input is HTML-escaped first unless it is marked safe.

```django
{{ "Line 1\nLine 2"|linebreaksbr }}
{# Line 1<br />Line 2 #}
```

### striptags

Removes all HTML tags.

```django
{{ "<p>Hello</p>"|striptags }}  {# Hello #}
```

### removetags

Removes specified HTML tags.

```django
{% autoescape off %}{{ "<p><b>Hello</b></p>"|removetags:"b" }}{% endautoescape %}  {# <p>Hello</p> #}
```

### linenumbers

Adds line numbers to each line.

```django
{{ "Line 1\nLine 2"|linenumbers }}
{# 1. Line 1
2. Line 2 #}
```

### urlize

Converts URLs and email addresses in text into clickable links. URLs without a scheme, such as `www.example.com`, link to `https://`. While autoescape is on, all other text is HTML-escaped unless the input is marked safe.

```django
{{ "Visit https://example.com"|urlize }}
{# Visit <a href="https://example.com" rel="nofollow">https://example.com</a> #}
{{ "Visit www.example.com"|urlize }}
{# Visit <a href="https://www.example.com" rel="nofollow">www.example.com</a> #}
```

### urlizetrunc

Like `urlize`, but truncates URLs longer than the given limit.

```django
{{ "Visit https://example.com/very/long/path"|urlizetrunc:20 }}
```

### iriencode

Encodes an IRI (Internationalized Resource Identifier) for use in a URL, like Django: the characters that are valid in IRIs (`/#%[]=:;$&()+,!?*@'~`), letters, digits and `-._` are kept, everything else is percent-encoded as UTF-8 bytes, spaces as `%20`.

```django
{{ "path/to file"|iriencode }}       {# path/to%20file #}
{{ "/search?q=Köln"|iriencode }}     {# /search?q=K%C3%B6ln #}
```

### urlencode

Percent-encodes a value for use in a URL path or query, like Django: everything except letters, digits and `-._~` is escaped as UTF-8 bytes, spaces as `%20`. The optional argument lists further characters to keep unescaped (only ASCII characters count).

```django
{{ "hello world"|urlencode }}            {# hello%20world #}
{{ "a&b=c"|urlencode }}                  {# a%26b%3Dc #}
{{ "/path?a=b"|urlencode:"/" }}          {# /path%3Fa%3Db #}
<a href="/search?q={{ query|urlencode }}">
```

> **Django difference:** Django keeps `/` unless an argument is given, pongo2 escapes it. Otherwise a value such as `/evil.com` in `<a href="/{{ slug|urlencode }}">` would make the link `//evil.com`, which points to another host. Use `urlencode:"/"` for Django's output, e.g. to encode a whole path.

## Number Filters

### add

Adds the argument to the value, like Django: both are first converted to integers like Python's `int()` (strings holding integers are parsed). Unlike Django, a float operand makes it a float sum instead of truncating. If that fails, strings are concatenated and lists joined; anything else renders an empty string.

```django
{{ 4|add:2 }}        {# 6 #}
{{ "10"|add:5 }}     {# 15 #}
{{ 3.5|add:2.1 }}    {# 5.600000 (Django truncates to 5) #}
{{ "hello"|add:" world" }}  {# hello world #}
{{ 5|add:"text" }}   {# (empty) #}
```

### divisibleby

Returns true if the value is divisible by the argument.

```django
{% if 21|divisibleby:3 %}Yes{% endif %}  {# Yes #}
```

### floatformat

Formats a number with the given number of decimal places, like Django. It rounds half up on the number as written in decimal, so `{{ 2.675|floatformat:2 }}` is `2.68` (rounding the binary float would give `2.67`). Without an argument or with a negative one, integral numbers have no decimal places.

```django
{{ 34.23234|floatformat:2 }}      {# 34.23 #}
{{ 34.00|floatformat:"-2" }}      {# 34 (integral, so no decimal places) #}
{{ 34.26|floatformat }}           {# 34.3 (default: -1) #}
{{ 4.25|floatformat:1 }}          {# 4.3 (rounded half up) #}
{{ 6666.6666|floatformat:"2g" }}  {# 6,666.67 (g separates thousands) #}
{{ "abc"|floatformat }}           {# (empty, not a number) #}
```

The `u` suffix is accepted and has no effect, as pongo2 does not localize numbers. Like in Django, the value is rendered unchanged for an argument that is not an integer, for infinities and NaN, and for numbers with more than 200 digits. More than 1000 decimal places are an error.

### get_digit

Returns the digit at the specified position (from right, 1-indexed).

```django
{{ 123456|get_digit:2 }}  {# 5 #}
```

### float

Converts value to float.

```django
{{ "3.14"|float }}  {# 3.140000 #}
```

### integer

Converts value to integer.

```django
{{ "42"|integer }}  {# 42 #}
{{ 3.7|integer }}   {# 3 #}
```

### stringformat

Formats the value using Go's fmt.Sprintf. Booleans, numbers and strings are formatted directly. Other values (structs, maps, slices, ...) are formatted as their string representation (e.g. their `String()` method), so verbs such as `%+v` cannot reveal unexported struct fields. The value is formatted at most once: argument indexes (`%[1]s`) and `*` are rejected, as are widths and precisions above 10000.

```django
{{ 3.14159|stringformat:"%.2f" }}  {# 3.14 #}
{{ 42|stringformat:"%05d" }}       {# 00042 #}
{{ 255|stringformat:"%x" }}        {# ff #}
```

## List/Collection Filters

### first

Returns the first element.

```django
{{ items|first }}
{{ "hello"|first }}  {# h #}
```

### last

Returns the last element.

```django
{{ items|last }}
{{ "hello"|last }}  {# o #}
```

### length

Returns the length.

```django
{{ items|length }}
{{ "hello"|length }}  {# 5 #}
```

### length_is

Returns true if the length equals the argument.

```django
{% if items|length_is:3 %}Exactly 3 items{% endif %}
```

### join

Joins list elements with a string.

```django
{{ items|join:", " }}  {# apple, banana, cherry #}
```

Like Django, `join` escapes the separator and every item not marked safe under autoescape, and keeps safe items, such as those of `safeseq` or `escapeseq`, as they are. Unlike Django, pongo2 does not mark string literals safe, so a literal separator such as `"<br>"` is escaped; pass a separator marked safe (`pongo2.AsSafeValue("<br>")`) or use `{% autoescape off %}`.

```django
{{ items|safeseq|join:", " }}    {# items not escaped #}
{{ items|escapeseq|join:", " }}  {# items escaped once #}
```

### slice

Returns a slice of the list.

```django
{{ items|slice:":2" }}   {# First two items #}
{{ items|slice:"1:" }}   {# All but first #}
{{ items|slice:"1:3" }}  {# Items 1 and 2 #}
{{ items|slice:"-2:" }}  {# Last two items #}
```

### random

Returns a random element.

```django
{{ items|random }}
```

## Date/Time Filters

### date

Formats a date using Go's time format.

```django
{{ now|date:"2006-01-02" }}           {# 2024-01-15 #}
{{ now|date:"Monday, January 2" }}    {# Monday, January 15 #}
{{ now|date:"Jan 2, 2006 3:04 PM" }}  {# Jan 15, 2024 2:30 PM #}
```

Go time format reference:
- `2006` - Year
- `01` - Month (01-12)
- `02` - Day (01-31)
- `15` - Hour (00-23)
- `03` - Hour (01-12)
- `04` - Minute (00-59)
- `05` - Second (00-59)
- `PM` - AM/PM
- `Monday` - Day name
- `January` - Month name

Besides `time.Time` values, the date and time filters accept strings in two ISO 8601 formats, such as times decoded from JSON:

- RFC 3339, e.g. `2021-06-15T09:05:36Z` or `2021-06-15T09:05:36.123+02:00`, the format `encoding/json` uses for `time.Time`. The time keeps its offset.
- `YYYY-MM-DD`, e.g. `2021-06-15`, which is midnight UTC.

```django
{{ "2021-06-15T09:05:36Z"|date:"Jan 2, 2006 15:04" }}  {# Jun 15, 2021 09:05 #}
```

Other strings, such as `15.06.2021`, are ambiguous and not parsed: `date` and `time` report an error for them, `timesince` and `timeuntil` render an empty string. Parse them in Go, or register a filter that does.

### time

Alias for `date`. Formats time values.

```django
{{ now|time:"15:04:05" }}  {# 14:30:45 #}
```

### timesince

Formats the time since a date, like Django, in at most two adjacent units. The argument is the date to compare with instead of now. Dates in the future render `0 minutes`.

```django
{{ post.created|timesince }}                {# 2 days, 3 hours #}
{{ post.created|timesince:post.updated }}  {# 4 hours, 20 minutes #}
```

### timeuntil

Formats the time until a date, like `timesince` but in the other direction. Dates in the past render `0 minutes`.

```django
{{ event.start|timeuntil }}  {# 1 week, 2 days #}
```

## Default Value Filters

### default

Returns the argument if value is empty/false.

```django
{{ value|default:"nothing" }}
{{ ""|default:"empty" }}     {# empty #}
{{ 0|default:"zero" }}       {# zero #}
{{ false|default:"nope" }}   {# nope #}
```

### default_if_none

Returns the argument only if value is nil.

```django
{{ value|default_if_none:"nothing" }}
{{ 0|default_if_none:"zero" }}  {# 0 (not replaced) #}
```

## Boolean Filters

### yesno

Maps true/false/nil to custom strings.

```django
{{ true|yesno:"yeah,nope,maybe" }}   {# yeah #}
{{ false|yesno:"yeah,nope,maybe" }}  {# nope #}
{{ nil|yesno:"yeah,nope,maybe" }}    {# maybe #}
{{ value|yesno }}                     {# yes/no/maybe (defaults) #}
```

### pluralize

Returns plural suffix based on value.

```django
{{ count }} item{{ count|pluralize }}           {# items if count != 1 #}
{{ count }} cherr{{ count|pluralize:"y,ies" }}  {# cherry/cherries #}
{{ count }} lun{{ count|pluralize:"ch,ches" }}  {# lunch/lunches #}
```

## Additional Filters (pongo2-addons)

[pongo2-addons](https://github.com/flosch/pongo2-addons) provides more filters in a separate module, because they rely on third-party libraries. Version 1 supports pongo2 v8:

```bash
go get github.com/flosch/pongo2-addons@v1
```

Importing the package registers its filters with `pongo2.DefaultSet`:

```go
import (
    "github.com/flosch/pongo2/v8"

    _ "github.com/flosch/pongo2-addons"
)
```

Template sets created with `pongo2.NewSet` only have the built-in filters; add the add-ons to them with `pongo2addons.Register(set)`.

- **markdown** - Renders Markdown to HTML; raw HTML and unsafe URLs are dropped
- **truncatesentences** - Truncates to N sentences
- **truncatesentences_html** - Same, but preserves HTML
- **naturaltime** - Human-readable time difference (e.g., "3 hours ago")
- **naturalday** - "yesterday", "today", "tomorrow"
- **intcomma** - Adds commas to numbers
- **ordinal** - Adds ordinal suffix (1st, 2nd, 3rd)

`filesizeformat`, `slugify`, `timesince` and `timeuntil` were part of earlier versions of pongo2-addons and are built into pongo2 since v7.
