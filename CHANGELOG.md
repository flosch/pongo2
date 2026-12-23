# Changelog

## Unreleased

### Features

- **[Whitespace control](docs/template-syntax.md#whitespace-control)** now supports `{#- comment -#}` to trim whitespace on either or both sides of a comment. Use `{%+` or `{#+` to keep indentation and `+%}` or `+#}` to keep the following newline.
- **[Backwards-Incompatible]** `LStripBlocks` and `TrimBlocks` now also apply to single-line comments and the outside of `verbatim` blocks. Both options remain off by default. If a comment starts or ends with a literal `-` or `+`, separate it from the delimiter with a space.

### Security

- **[Backwards-Incompatible]** **`urlize` / `urlizetrunc` HTML-tag safety**: Skip existing HTML tags, comments, anchors, `<script>`, and `<style>` elements when linkifying safe HTML or `{% filter urlize %}` / `{% filter urlizetrunc %}` blocks, and require start-of-text or whitespace before `https?://` and email matches, preventing double-quoted HTML attribute breakout XSS.
- **[Backwards-Incompatible]** **`unordered_list` container safety**: Stop propagating a safe marking on an outer slice or array to its elements in `unordered_list` (route `{% autoescape off %}` through `unescapedFilters` instead), so `AsSafeValue([]string{...})|unordered_list` still HTML-escapes individual untrusted items while preserving explicitly safe elements.
- **[Backwards-Incompatible]** **Parse-time `{% ssi %}` and file-loading bounds**: Deduplicate plaintext `{% ssi %}` reads per compilation, reject self-referencing plaintext `{% ssi %}` cycles, enforce cumulative parse-time byte caps across plaintext `{% ssi %}` and `parseTemplateFile` under `Limits.MaxOutputBytes`, stream `LocalFilesystemLoader.Get` via `os.Open`, and keep deprecated `ssi` banned in `pongo2 -sandbox -root`.
- **[Backwards-Incompatible]** **Context isolation**: Store engine-provided `pongo2` metadata in an unexported methodless map type and block template method resolution on `Context` and `*Context`, preventing `{{ pongo2.Update(...) }}` or nested `Context.Update(...)` calls from causing fatal concurrent map read/write crashes or cross-`TemplateSet` metadata poisoning.
- **[Backwards-Incompatible]** **Autoescape**: Stop marking output of built-in autoescaping filters (`linebreaks`, `linebreaksbr`, `urlize`, `urlizetrunc`, `unordered_list`) safe when evaluated on untrusted input under `{% autoescape off %}`, preventing unescaped values saved via `{% set %}` from bypassing autoescaping later.

### Bug Fixes

- **[Backwards-Incompatible]** **`{% include %}` / `{% ssi %}` and `block.Super` isolation**: Exclude internal `block` and `pongo2` entries when copying `Private` context into included/parsed-SSI templates, and record the owning inheritance root template on `tagBlockInformation` so `block.Super` always resolves nested blocks against its own inheritance chain.
- **[Backwards-Incompatible]** **`{% import %}`**: Reject trailing commas after the last imported macro name (e.g. `{% import "lib.html" m, %}`) with a parse error instead of silently accepting them.
- **[Backwards-Incompatible]** **`urlize` / `urlizetrunc` filters**: Keep link titles unescaped under `{% autoescape off %}` (matching Django and non-URL text) unless `urlize:true` is passed explicitly, without marking untrusted output safe.
- **Whitespace control (`{% verbatim %}`)**: Allow `{%- verbatim %}` and `{% endverbatim -%}` to trim adjacent whitespace across discarded `{# ... #}` comments, matching regular block tags.

## v8.2.0

pongo2 v8.2.0 closes further denial-of-service vectors in the parser, filters and render limits, makes `pongo2 fix` keep output escaped that v6 escaped, and fixes many bugs. No exported function changes its signature, but some fixes change results that templates may rely on; these entries are marked **[Backwards-Incompatible]**.

**Before you upgrade:**

- If you set `Limits.MaxSteps`, check that your templates still render: filters, operators, list items and call arguments now count as steps, so that `{{ name|lower|title }}` takes three steps instead of one.
- Compare errors with `errors.Is` instead of `==` if your filters, tags or functions return a shared `*pongo2.Error`, and use field names in `pongo2.Error{...}` literals.

### Security

- **`striptags` filter DoS**: Stop searching for `-->` once none remains in the value, eliminating the quadratic CPU usage on many unclosed `<!-- >` comments introduced in v8.1.0.
- **Lexer DoS**: Merge text split by `{# #}` comments and empty `{% verbatim %}` blocks in linear time, eliminating quadratic CPU and memory usage on templates that repeat them.
- **Recursive include DoS**: Parse templates that include one of their ancestors once instead of once per path, eliminating the exponential parse time introduced in v8.1.0.
- **[Backwards-Incompatible]** **Render limits**: Count work that `SetLimits` missed against `MaxSteps`: applied filters and operators, list items, call arguments and macro defaults, string indexes, `include … with` pairs, and the template-defined variables copied for each `include`, parsed `ssi` and imported macro call. Templates loaded by a dynamically included template now count against the parse budget as well. Renders close to their `MaxSteps` may need a higher limit.
- **Named arguments and string indexes**: Look up named macro arguments in constant time and index strings without copying them, eliminating quadratic CPU and memory usage.
- **`pongo2 fix` escaping**: Stop `-mode=compat` from turning escaped output into raw HTML. In v6, `|safe` on a value stored with `{% set %}` or `{% with %}` or passed to an include or macro had no effect; the new rule `safe-binding` and the rules for `join`, `linebreaks`, `urlize`, `truncate*_html` and `escape` now keep such values escaped instead of adding `|safe` where they are rendered.
- **`pongo2 fix` (custom filters)**: Expect custom filters, `|get_digit` and `|random` to return safe values unchanged, so that `-mode=compat` keeps values escaped that v6 escaped, such as `{% set x = y|safe|custom %}{{ x }}`.
- **`pongo2 -root ""`**: Reject an empty `-root`, for example from an unset shell variable, instead of silently turning the confinement off.
- **`pongo2` command (YAML directive DoS)**: Reject YAML data with more than 100 directives, whose handling takes quadratic time.
- **`pongo2` command (terminal escapes)**: Show control and text-direction characters from templates and file names as visible symbols in prompts, messages and diffs on a terminal, so that a template can't hide or fake what a prompt is about.
- **`pongo2 fix` (performance)**: Process templates with many findings, set variables, macros or long lines in about linear instead of quadratic time.
- **[Backwards-Incompatible]** **`json_script` filter DoS**: Reject data that contains itself several times at once instead of following every path through it. Data nested more than 1000 levels deep is an error as well.
- **Methods of nil pointers**: Render nothing instead of panicking when a template calls a method promoted from an embedded struct through a nil pointer.
- **Shared `*Error` values**: Add the location to a copy of an `*Error` returned by a filter, tag or function instead of changing it, which was a data race and reported the location of the first failure for all later ones. `errors.Is` still finds the original.
- **Nested `ifchanged` tags**: Remember a checksum of the rendered content instead of a copy per tag, so that a small template with many nested tags no longer holds a multiple of its output in memory.

### Bug Fixes

- **[Backwards-Incompatible]** **`in` operator**: Evaluate `undefined in "text"` to false; a missing variable was treated as the empty string, which every string contains. `Value.Contains` behaves the same in Go.
- **`pongo2 fix -w` lost edits**: Refuse to overwrite a template that was saved while its prompt was open instead of discarding that change.
- **[Backwards-Incompatible]** **`pongo2 fix` exit status**: Exit with status 1 instead of 0 if the input ends before every prompt is answered, and don't treat `/dev/null` as a terminal, so that cron and CI jobs notice incomplete runs.
- **`pongo2 fix` (argument lists)**: Keep every variable in front of a parenthesized `{% firstof %}`, `{% cycle %}` or similar argument from being parsed as a call, and rewrite `|add` on signed values without moving the sign.
- **`pongo2 fix` (`autoescape-propagation`)**: Report macro calls and `block.Super` only where v6 really ignored the enclosing `{% autoescape %}` tag, i.e. with a loop, `{% with %}` or macro in between, instead of changing output that is the same in both versions.
- **`pongo2` command (YAML merging)**: Merge mappings that have keys other than strings, such as port numbers, key by key with later files and `-D` instead of replacing them.
- **`pongo2 fix` (diffs)**: Keep the carriage returns of CRLF files and quote special characters in file names so that `git apply` and `patch` accept the diffs.
- **`pongo2 fix` (nested findings)**: Resolve findings nested more than five levels deep, and report a file whose findings can't all be resolved instead of stopping silently.
- **`pongo2 fix` (several files)**: Continue with the other files if one can't be read, parsed or written, and exit with status 1 at the end.
- **`pongo2 fix` (empty tags)**: Remove the whitespace that empty `{% filter %}` and `{% firstof %}` tags and unreachable branches trimmed together with them, so that the output stays the same, and do so for tags with `-` markers without a prompt.
- **`pongo2 fix -w` (read-only files, hard links)**: Refuse to replace read-only files, and report if other hard links to a rewritten file keep the old content.
- **`pongo2 fix` (`join`)**: Report `|join` where v6 used its raw text, i.e. in `{% cycle %}`, comparisons and in front of filters like `|upper`, `|slice` or `|length`, and offer edits that keep the v6 output, also for `{% firstof %}`.
- **`pongo2 fix` (expressions)**: Keep the v6 result of ordered comparisons with a boolean, which chained comparisons such as `a < b < c` turn into, and of `%` with computed floats, and warn about floats that now equal integers (`1.0 == 1`) and about `-a * b` with values that may not be numbers.
- **`pongo2 fix` (warnings)**: Warn about `{% ifchanged %}` in nested loops, which now starts anew with every inner loop, and about stored `|escape` values that later filters keep safe.
- **`escapeseq` filter**: Stop overestimating the size of escaped apostrophes against `MaxValueBytes`.
- **`linenumbers` filter**: Keep safe input safe with `MaxValueBytes` set; it was escaped again.
- **[Backwards-Incompatible]** **Subscripts**: Evaluate `list[x]` and `string[x]` to nothing if `x` is undefined, a boolean or not a number; it returned the first item.
- **Large unsigned integers**: Calculate with `uint64` values beyond the range of `int` exactly instead of clamping them, so that `n % 10` or `n - 1` are correct. Results beyond the range of `int` are a `uint64` or a float.
- **[Backwards-Incompatible]** **Sorting times**: Sort times by the moment instead of their text in `sorted` loops, `dictsort` and map keys, which was wrong across time zones.
- **`cycle ... as name`**: Use the variable like its current value in comparisons, calculations, conditions, function calls, `ifchanged`, `json_script` and attribute access; `{% if name == "odd" %}` was never true.
- **Macros across includes**: Stop reporting a clash if a template and another one it includes indirectly export a macro of the same name.
- **[Backwards-Incompatible]** **`block` in imported macros**: Render the block of the template that defines the macro; the tag failed or rendered a block of the importing template with the same name.
- **`ExecutionContext.Shared`**: Share it with included templates as documented; custom tags saw an empty context in each include.

## v8.1.0

pongo2 v8.1.0 adds the interactive `pongo2 fix` subcommand to upgrade v6 templates to v8, hardens security and resource limits for untrusted templates and CLI data loaders, and fixes many bugs while keeping the library API and template behavior backwards-compatible with v8.0.1.

### Features

- **[`pongo2 fix`](cmd/pongo2/README.md#upgrading-templates-pongo2-fix) command**: Add a lossless, interactive `pongo2 fix` subcommand (and `pongo2 help [fix]`) to upgrade pongo2 v6 and v6.1 templates to v8 while preserving untouched bytes, `LF`/`CRLF` line endings, UTF-8 BOMs, comments, and `{% verbatim %}` blocks:
  - **51 migration rules** across six categories (`syntax`, `expr`, `escape`, `filter`, `tag`, `whitespace`) covering operator precedence and return values, string comparisons, autoescaping and `|safe` semantics, filter changes (`add`, `floatformat`, `join`, `urlize`, `urlencode`, `wordwrap`, `rjust`, `yesno`, etc.), deprecated tags (`ifequal`/`ifnotequal`, `ssi`), and `TrimBlocks`/`LStripBlocks` options. Inspect or filter rules with `-list-rules`, `-rules`, `-exclude`, `-from v6|v6.1`, `-autoescape`, `-trim-blocks`, and `-lstrip-blocks`.
  - **Interactive & non-interactive resolution (`-mode`)**: Findings are classified into automatic rewrites (`auto`), behavior/security choices (`prompt`), and advisory warnings (`warn`). Run interactively with `-mode=ask` (default on terminals, with per-rule bulk actions and clean rollback on `q`), or non-interactively with `-mode=compat` (preserve v6 behavior), `-mode=v8` (adopt idiomatic hardened v8 behavior), or `-mode=safe` (apply only unambiguous automatic rewrites).
  - **Safe dry-runs, atomic writes & CI integration**: Prints unified diffs by default without modifying disk (`-d` / `-n`), rewrites changed files atomically in place preserving permissions with `-w` after strict v8 syntax verification (`-verify`), writes single-file or stdin (`-`) output via `-o`, supports safe recursive directory walks (skipping VCS/`node_modules`/`vendor`, symlinks, binary files, invalid UTF-8, and files over 32 MiB; filterable with `-ext`), and exits with status `3` under `-check` when updates or unresolved prompts remain.
  - Because `fix` and `help` are now CLI subcommands, rendering a template file literally named `fix` or `help` requires `pongo2 -- fix` or `pongo2 ./fix`.

### Security

- **Multi-loader error preservation**: Preserve the first non-missing loader error (such as `fs.ErrPermission` or an `os.Root` symlink escape) in `resolveTemplate` and `fromResolvedPaths` instead of letting a later fallback loader's `fs.ErrNotExist` overwrite it and bypass `{% include ... if_exists %}` fail-closed handling.
- **`FSLoader` directory handling**: Stat opened handles in `FSLoader.Get` and reject directories with a virtual-path `&fs.PathError` so `os.Root.FS()` never leaks host absolute paths via `io.ReadAll`, and reject empty static `{% include "" %}` filenames consistently with dynamic includes.
- **`Error.RawLine`**: Guard `updateFromTokenIfNeeded` so a target template's `Filename` is never combined with a calling template's `Line`/`Token`, and record the originating `TemplateLoader` on `Template` so `RawLine()` reads directly from that loader instead of re-resolving fallback templates via Loader 0 / working directory.
- **`pongo2` command (`parseArgs`)**: Walk consumed flags using `IsBoolFlag()` to detect a real `--` flag terminator instead of checking `args[n-1] == "--"`, so passing `--` as a flag value (e.g. `-o -- t -sandbox`) no longer disables subsequent flags.
- **`pongo2` command (YAML duplicate-key DoS)**: Convert `yaml.Node` trees directly in `decodeYAML` with `O(K)` hash-map duplicate-key detection and scalar caching instead of delegating mappings to `yaml/v3`'s `O(K^2)` `uniqueKeys` loop, eliminating quadratic CPU exhaustion on large YAML and stdin JSON objects.
- **`pongo2` command (YAML alias expansion DoS)**: Decode YAML via `yaml.Node` first and enforce cumulative expanded node and scalar byte budgets across alias dereferences before materializing Go values, preventing quadratic `O(N^2)` live-heap exhaustion via repeated `!!binary` scalar aliases.
- **`pongo2` command (TOML array nesting)**: Enforce a 128-level array nesting depth limit in `decodeTOML` before `toml.Unmarshal` runs (matching `BurntSushi/toml`'s table nesting cap), preventing unbounded Go call-stack recursion on deeply nested TOML arrays.
- **`pongo2` command (TOML key-path DoS)**: Pre-scan TOML documents in `decodeTOML` to cap cumulative formatted key-path byte expansion across table headers, keys, arrays, and inline tables before `toml.Unmarshal`, preventing quadratic `O(N^2)` memory and CPU amplification on long single-level table names.
- **`pongo2` command (`-D` / `.env` secret redaction)**: Never echo malformed `-D` arguments when `=` is missing, and validate top-level key identifiers in `-D` and `.env` before storing them into template context so mistyped delimiters whose secret values contain `=` cannot leak to stderr or logs.
- **Custom `escape` / `e` filter enforcement**: Keep `ReplaceFilter("e", ...)` in sync with `ReplaceFilter("escape", ...)` and autoescaping, and route escaping inside `join`, `escapeseq`, `linebreaks`, `linebreaksbr`, `urlize`, `urlizetrunc`, and `unordered_list` (including under `MaxValueBytes` and fast paths) through the `TemplateSet`'s custom escape filter when installed.
- **Runtime error redaction**: Omit raw runtime context values from validation error messages in `range()`, `yesno`, and `removetags` (consistent with `Context` key validation), preventing secret disclosure and newline log injection when execution errors are logged.
- **Definition registration step accounting**: Charge `Limits.MaxSteps` in `registerDefinitions`, `markOverriddenDefs`, `tagImportNode.Execute`, and `newMacroScope`, and register definitions once per `ExecuteBlocks` render instead of repeating per parent template.
- **Multi-expression tag step accounting**: Charge `Limits.MaxSteps` for each additional expression evaluated in `{% elif %}`, `{% firstof %}`, `{% with %}`, and `{% ifchanged %}` tags so wide expression lists cannot multiply execution work per step.
- **Child scope copy accounting**: Charge template-defined `Private` map entries against `Limits.MaxSteps` in `acquireChildExecutionContext`, preventing quadratic `O(K*M)` CPU and heap amplification across `{% with %}`, `{% for %}`, `{% macro %}`, and `block.Super` scopes.
- **Unified parse and render stack depth**: Propagate parser nesting depth across static `{% include %}`, `{% import %}`, and `{% ssi %}` sub-templates under `maxParseDepth`, and account for `NodeWrapper`, expression, subscript, array, and call-argument nesting inside the shared `maxRenderDepth` budget to prevent multiplicative Go stack-frame exhaustion.
- **Macro and `block.Super` `MaxValueBytes` enforcement**: Wrap macro and `block.Super` buffers with an incremental `MaxValueBytes` writer so neither can produce string values exceeding `Limits.MaxValueBytes` (including exponential macro doubling when `MaxOutputBytes` is unset).
- **Dynamic `{% include %}` caching and parse budget**: Key per-render dynamic include caching by canonical resolved loader paths instead of raw expression strings so unnormalized aliases (such as `/./part.html`) reuse one compiled AST, and charge dynamically parsed tokens and source bytes against `SetLimits`.
- **`dictsort` / `dictsortreversed` step accounting**: Charge `O(N log N)` sorting steps against `Limits.MaxSteps` before sorting slices or arrays in `dictsort` and `dictsortreversed` (even when `MaxValueBytes` is unset), matching `{% for ... sorted %}`.
- **`removetags` filter DoS**: Make `removeNamedTagsOnce` terminate immediately when no closing `>` remains and memoize exhausted quote states on fallback scans, eliminating quadratic `O(N^2) * 100` CPU DoS on unclosed or quoted-`>` tag tails.
- **`{% import %}` diamond DAG DoS**: Memoize per-template macro scopes and charge `Limits.MaxSteps` in `newMacroScope`, reducing diamond `{% import %}` resolution from exponential `O(K^D)` CPU and heap growth to linear `O(V+E)`.
- **`Limits.MaxValueBytes` incremental filter bounds**: Enforce `MaxValueBytes` incrementally inside amplifying built-in filters (`join`, `escapeseq`, `unordered_list`, `make_list`, `json_script`, `linenumbers`, `urlize`, `urlizetrunc`, `linebreaks`, `linebreaksbr`, `escapejs`, `slugify`), stream `slugify` NFKD normalization, and count `\r`/`\r\n` newlines in `linenumbers` estimation so oversized outputs abort before large intermediate allocations.
- **`{% ifchanged %}` memory retention**: Scope loop-level `{% ifchanged %}` state to the active `forloop` metadata and release it on loop exit instead of retaining completed inner-loop entries for the entire render, preventing unbounded live heap growth under `SetLimits`.
- **`block.Super` recursion guard**: Enforce `maxRenderDepth` and charge `Limits.MaxSteps` in `block.Super`, preventing aliased `{% set b = block %}` recursion across nested blocks from overflowing the Go stack even when `MaxSteps` is unset or `BanMethodCalls()` is active.
- **`stringformat` filter**: Validate format specifications with a state-ordered Go `fmt` verb parser so misplaced flags or extra dots cannot desynchronize verb boundaries to bypass width caps or argument-index/`*` bans, and pre-check format widths against `Limits.MaxValueBytes` before `fmt.Sprintf` allocates.
- **`Limits.MaxValueBytes`**: Enforce `MaxValueBytes` when `escape` or `e` is the final filter in a `{{ ... }}` expression instead of bypassing the limit via the streaming fast path.

### Bug Fixes

- **Custom `escape` nil return guard**: Guard `escaped == nil` in `writeValue` and `writeStringValue` when a custom `ReplaceFilter("escape", ...)` filter returns `(nil, nil)`, matching normal filter nil guards instead of panicking.
- **Macro context pooling**: Mark `ExecutionContext`s captured by `tagMacroNode.boundFunc` as retained so `releaseRootExecutionContext` and `releaseChildExecutionContext` do not clear or re-pool them, and bind `tagMacroNode.call` to the caller's active render state while preserving the macro's defining `template`, `Public`, and `Private` scopes, preventing nil-pointer panics and cross-render pool aliasing when custom tags retain macros past scope exit.
- **Static `{% include %}` / `{% extends %}` isolation**: Prevent static `{% include %}` from binding to an in-flight `{% extends %}` parent template whose `.child` link is mutated, avoid memoizing sub-templates bound to outer in-flight ancestors in `compile.parsed`, and apply `whitespaceOnce` along `.child` chains in `newContextForExecution`, preventing cross-branch block leakage and concurrent `TrimBlocks`/`LStripBlocks` data races.
- **`TemplateSet.FromCache` path consistency**: Resolve loader paths once before cache lookup and open those exact pre-resolved paths on a cache miss, preventing concurrent `LocalFilesystemLoader.SetBaseDir` changes from poisoning another directory's cache key.
- **`json_script` filter panic guard**: Recover panics inside `json.Marshal` (such as nil embedded `json.Marshaler` / `encoding.TextMarshaler` structs like `struct{ *time.Time }{}`) and return a structured marshalling error instead of crashing template execution.
- **Promoted method resolution**: Detect typed nil pointers inside non-nil anonymous embedded interfaces in `hasNilEmbeddedMethod`, preventing unrecovered runtime panics when invoking promoted value-receiver methods through embedded interfaces.
- **`Value.String` panic guard**: Detect typed nil pointers inside non-nil anonymous embedded `fmt.Stringer` interfaces and unwrap multi-level pointers/interfaces in `safeStringer`, preventing unrecovered runtime panics under `BanMethodCalls()`.
- **`dictsort` / `dictsortreversed` filters**: Always compare sort keys with `compareValuesLess` so numeric keys stay numerically ordered even when some entries omit the key or hold non-numeric values.
- **`truncatechars_html` / `truncatewords_html` filters**: Recognize HTML5 abrupt-closing comments (`<!-->` and `<!--->`) instead of treating them as unclosed comments that swallow the rest of the input.
- **`Error.RawLine`**: Read lines with `bufio.Reader` instead of `bufio.Scanner` so template lines longer than 64 KiB (such as minified HTML) are returned instead of failing with `token too long`.
- **`pongo2` command (`-ban-filter`)**: Deduplicate the `e` / `escape` filter alias pair so passing `-ban-filter e,escape` (or both across repeated flags) succeeds instead of failing with `filter 'escape' is already banned`.
- **`pongo2` command (XML)**: Validate the remainder of XML data files after the root element so multiple root elements, trailing text, and malformed trailing markup return an error instead of being silently dropped.
- **`pongo2` command (JSON)**: Reject trailing closing delimiters (such as `{"a": 1}}}` or `{"a": 1}]`) after the top-level JSON object instead of silently ignoring them.
- **Map key lookup (`GetItem`, `[]`, `in`)**: Guard unsigned integer map key conversion in `Value.GetItem` against negative values and overflow wraparound, and safely convert integer keys across integer widths and signedness in map subscript (`m[1]`) and `in` lookups.
- **`rjust` filter**: Cap the number of added padding spaces (`width - runeCount`) rather than the total target width, matching `ljust` and `center`.
- **`json_script` filter**: Unwrap `Value` and `*Value` entries nested inside `pongo2.Context`, typed maps (e.g. `map[string]*Value`), and custom map/slice containers instead of serializing them as `{}`.
- **Parser**: Fold unary `+` on numeric literals symmetrically with unary `-` in expressions (e.g. `+1.5|floatformat:1`, `+0|default:"x"`) and accept `+` numeric literals as filter arguments (e.g. `5|add:+3`).
- **`add` filter**: Preserve per-element safe markings (e.g. from `safeseq`) when concatenating slices or arrays instead of unwrapping elements to plain `any`.
- **`striptags` filter**: Match HTML comments (`<!--...-->`, `<!-->`, `<!--->`) before general tag quote scanning so quotes or `>` inside comments do not swallow surrounding text or stop comment stripping early.
- **`{% spaceless %}`**: Scan HTML comments to `-->` (including abrupt HTML5 comments `<!-->` and `<!--->`) without entering attribute quote mode so apostrophes or `>` inside comments do not break whitespace stripping.
- **Errors**: Preserve underlying errors for `errors.Is`/`errors.As` (and avoid double-wrapping `*Error`) during variable evaluation and `{% filter %}` execution instead of stringifying them via `err.Error()`.
- **`{% macro %}` / `{% import %}`**: Keep top-level macros and imports of an imported macro library in scope when an exported macro renders sub-templates via `{% include %}` or `{% ssi ... parsed %}`.
- **`{% ssi %}`**: Skip parent macros that share a name with an exported macro in a `parsed` `{% ssi %}` template, matching `{% include %}` and avoiding spurious macro clash errors.
- **`Template.ExecuteBlocks`**: Check child templates' exported macros for context-key clashes even when rendering a block inherited from a parent template.
- **`{% include %}`**: Allow `with` variable assignments named `only` (e.g. `{% include "part.html" with only=true %}`) instead of misinterpreting `only=` as the `only` isolation modifier.
- **`{% cycle %}`**: Unwrap `*tagCycleValue` when advancing a self-referencing named cycle with single-argument `{% cycle name %}` instead of creating a self-cycle that renders empty.
- **`{% ifchanged %}`**: Share `{% ifchanged %}` state across `{% include %}` boundaries within the same loop instead of resetting on each include.
- **`{% for %}`**: Preserve `forloop.Parentloop` when an inner loop runs inside an `{% include %}`d template.
- **`Value.Contains` (`in`)**: Support interface map keys (e.g. `map[any]T`) and named string map keys (e.g. `map[MyString]T`), matching map subscript and attribute lookup.
- **`Value.EqualValueTo`**: Compare defined `string` and `bool` types (such as Go enum types) by their underlying values so `==` and `!=` match string literals, boolean literals, and ordered comparisons.
- **`TemplateSet.FromCache`**: Track a cache invalidation generation so an in-flight compilation cannot repopulate stale or miskeyed entries after a concurrent `CleanCache` or `AddLoader`.
- **`Template.Options`**: Avoid panicking during template execution when `Template.Options` is set to `nil`.
- **Method calls**: Guard against panics when calling promoted value-receiver or interface methods through nil embedded pointers or interfaces on structs and pointers to structs.
- **`Value.String`**: Guard against panics when formatting pointers to structs with nil embedded `fmt.Stringer` pointers and structs or pointers with nil embedded `fmt.Stringer` interfaces.
- **`LStripBlocks`** now preserves mid-line spaces and tabs before a block tag, including the space in `{{ name }} {% if show %}Smith{% endif %}`.

## v8.0.1

pongo2 v8.0.1 is a security release: `urlize` and `urlizetrunc` link URLs without a scheme to `https://`. This changes their output, so the entry is marked **[Backwards-Incompatible]**, but it ships as a patch release so that v8 users get it without changing their import path.

### Security

- **[Backwards-Incompatible]** **`urlize`/`urlizetrunc`**: Link URLs without a scheme, such as `www.example.com`, to `https://` instead of `http://`, so that following them does not send a first request in plaintext. Django makes the same change in 7.0.

### Documentation

- Point to pongo2-addons v1, which supports pongo2 v8, show how to install and register it, and drop the built-in `filesizeformat` and `slugify` from its filter list.

## v8.0.0

pongo2 v8 adds a `pongo2` command-line tool and Jinja2-style conveniences (the `range` function, named macro arguments and filters on parenthesized expressions), further hardens autoescaping and resource limits for untrusted templates, and fixes many bugs. It is a new major version because some fixes are backwards-incompatible: string comparisons and the `add`, `floatformat` and `join` filters now behave like Django; see the entries marked **[Backwards-Incompatible]**.

### Upgrading from v7

- Import the module as `github.com/flosch/pongo2/v8`. Go 1.27 remains the minimum required Go version.
- Read the entries marked **[Backwards-Incompatible]** below. To compare numeric strings as numbers, convert them with `|integer` first.
- In-template list literals `[...]` are no longer marked safe; mark trusted items safe instead: `[html|safe]`.

### Features

- **`pongo2` command**: Render a template from a file or stdin with data from JSON, YAML, TOML, XML or `.env` files, stdin, or `-D key=value` arguments; data files are merged in order, and values are not HTML-escaped unless `-autoescape` is given, and flags switch on the sandbox features (banned tags, filters and method calls, and render limits) one by one, or with safe defaults for untrusted templates through `-sandbox`; `-root` confines template files to a directory, so that sandboxed templates can still use `extends` and `include` (#369). The command is a separate module, so the library keeps no third-party dependencies: `go install github.com/flosch/pongo2/cmd/pongo2@latest`.
- **`range` function**: `range([start,] stop[, step])` returns a list of integers like in Jinja2, e.g. `{% for i in range(5) %}`. A range may have at most 100,000 numbers, and its numbers count towards `MaxValueBytes`. Context variables named `range` take precedence.
- **Named macro arguments**: Call macros with `name=value` arguments after the positional ones, like in Jinja2, e.g. `{{ input("pw", type="password") }}`. Before, this was a parse error (#260).
- **Time strings**: `date`, `time`, `timesince` and `timeuntil` accept RFC 3339 strings such as `2021-06-15T09:05:36Z` and `YYYY-MM-DD` strings, e.g. times decoded from JSON. Before, `date` and `time` reported an error and `timesince` and `timeuntil` rendered an empty string for them (#265).
- **Filters on grouped expressions**: Apply filters to a parenthesized expression, e.g. `{{ ("http://" + host)|urlencode }}`. Before, this was a parse error (#256).

### Security

- **Autoescape & XSS**:
  - Stop marking in-template list literals `[...]` safe and stop propagating container safety in `last` (including its fast path), `random`, `safeseq`, `escapeseq`, and non-string `slice`, preventing raw XSS such as `{{ [user_input]|random }}` or `{{ safe_slice|last }}`. Mark trusted items safe instead: `[html|safe]`.
  - Escape output of `{% filter %}` and `IEvaluator.Execute` through the standard autoescaping writer (`writeValue`), guard nil filter returns, keep the rendered body of `{% filter upper %}` from being escaped again (`{{ x|safe|upper }}` stays escaped like in Django, now also with `Limits.MaxValueBytes`), and skip autoescaping built-in filters (but not replaced custom filters) when `{% autoescape off %}` is active.
  - Restrict `safeseq` to string values and reset `isSafe` on field, map-key, and index traversal so marking a container safe never bypasses escaping of its fields or elements.
  - Pass the call-site `ExecutionContext` into macros and `block.Super`, propagate active `{% autoescape %}` state into `{% include %}` and `{% ssi ... parsed %}`, and only mark macro / `block.Super` results safe when autoescaping was enabled.
  - Apply `BanFilter("escape")` and `ReplaceFilter("escape", ...)` consistently to the `|e` alias (and vice versa), look up replaced filters dynamically after compilation, and clear built-in autoescaping status on replaced filters.
  - Escape `$` (`\u0024`), `{` (`\u007B`), and literal `\\` in `escapejs` so outputs are safe inside JavaScript template literals even after a literal `$`.
  - Block `|urlize:false` (including dynamic false arguments and `{% filter urlize:false %}`) when `safe` or `autoescape` is banned on the `TemplateSet`, preventing autoescape-ban bypasses.
  - Rewrite `removetags` as a single-pass quote-aware HTML scanner that handles HTML5 `/` attribute separators, quoted `>`, and null bytes without per-call regex compilation.
- **Resource limits & DoS**:
  - Enforce `Limits.MaxValueBytes` on slice-returning filters (e.g., `|add:` on slices, `make_list`, `split`, `dictsort`, `safeseq`, `escapeseq`), pre-check `make_list`, `split`, `safeseq`, `escapeseq`, `dictsort`, `linenumbers`, `unordered_list`, and `join` (including element string sizes and `*tagCycleValue`/pointer unwrapping in `addValueBytes`) before allocating, guard signed integer overflow in limit counters, bound `Template.estimatedSize()` by `MaxOutputBytes` and cap nested include buffer pre-allocation at 64 KiB / remaining output budget, chunk unsorted `IterateOrder` allocations and charge `sorted` loop overhead against `MaxSteps` before sorting, cache dynamic includes per render and bind static recursive includes directly to their ancestor template, and bound `Value.getResolvedValue` pointer/interface dereferencing depth to prevent infinite loops on cyclic pointers.
  - Count execution steps in macro calls (`MaxSteps`), `range()` materialization, slice/array `in`/`not in` membership scans, and `{% lorem %}` iterations, reject overflowing `{% lorem %}` counts, fix O(n²) scanning in `striptags`, cap static template load depth (`maxLoadDepth`) and deduplicate diamond-shaped `include`/`import`/`ssi` parse graphs so compilation stays linear, inherit parser nesting depth in tag argument sub-parsers, preserve underlying non-missing filesystem errors under `{% include ... if_exists %}`, and validate `{% ssi %}` arguments before I/O while bounding plaintext reads by `MaxOutputBytes` and enforcing render-depth limits in `parsed` mode.

### Bug Fixes

- **[Backwards-Incompatible]** **Comparisons**: `<`, `<=`, `>` and `>=` compare two strings lexically and are false between a string and a non-string, like Django. Before, strings were converted to integers, so `{{ "abc" < "abd" }}` was false and numeric strings compared as numbers (`"10" > "9"`, `"5" < 9`); use `|integer` for that (#262).
- **`{% import %}`**: Imported macros can call the other macros and imports of their template, also those that are not exported, and recursively call themselves under an alias, like in Jinja2. Before, such calls rendered nothing, or a macro of the importing template with the same name (#330).
- **Child templates**: Make `{% macro %}` and `{% import %}` tags outside of the blocks of a template that extends another one available in its blocks, also with `ExecuteBlocks`. Before, calls to them rendered nothing (#143).
- **[Backwards-Incompatible]** **`add`**: Behave like Django: convert both values to integers like Python's `int()` first, so `{{ "10"|add:5 }}` renders `15` instead of `105`, `{{ "1"|add:"2" }}` renders `3`. Unlike Django, a float operand still makes a float sum instead of truncating (`{{ 3.5|add:2.1 }}` renders `5.600000`). Otherwise strings are concatenated and lists joined, and other combinations such as `{{ 5|add:"text" }}` render an empty string. The `+` operator still concatenates when an operand is a string (#342).
- **[Backwards-Incompatible]** **`floatformat`**: Behave like Django: round half up on the decimal representation of the number (`{{ 4.25|floatformat:1 }}` renders `4.3` instead of `4.2`, `{{ 34.5|floatformat:0 }}` renders `35` instead of `34`) and drop the sign of a zero result (`0.00` instead of `-0.00`). Strings are read exactly, beyond float64 precision. Support the `g` (thousands separators) and `u` argument suffixes. Values that are not numbers render an empty string instead of `0`; an argument that is not an integer, infinities, NaN and numbers with more than 200 digits (including extreme exponents on 32-bit platforms) render the value unchanged.
- **[Backwards-Incompatible]** **`join`**: Under autoescape, escape only the separator and the items not marked safe, like Django, and mark the result safe; with autoescape off, escape nothing. Items of `safeseq` are no longer escaped, items of `escapeseq` no longer escaped twice, and a list of safe and unsafe items keeps the safe ones. `|safe` after `join` no longer unescapes the separator; pass a separator marked safe instead.
- **[Backwards-Incompatible]** **`urlencode`**: Encode like Django's `urlencode`: spaces as `%20` instead of `+`, which is wrong in URL paths, and keep the ASCII characters of an optional argument unescaped, e.g. `urlencode:"/"` for a whole path. Before, the argument was ignored. Unlike Django, `/` stays escaped by default, so that a value such as `/evil.com` cannot turn a relative link into one to another host (#286).
- **[Backwards-Incompatible]** **`iriencode`**: Encode spaces as `%20` instead of `+`, like Django's `iriencode`; in URL paths, `+` is a literal plus. Invalid UTF-8 bytes are percent-encoded as they are instead of as the replacement character `U+FFFD`.
- **`Value.Iterate`/`IterateOrder`**: Accept a nil `empty` callback instead of panicking for empty or non-iterable values (#146).
- **Concurrency & caching**: Synchronize `TemplateSet` configuration methods (`BanTag`, `BanFilter`, `BanMethodCalls`, `SetLimits`, `Register*`, `Replace*`, `AddLoader`, `SetAutoescape`) and `LocalFilesystemLoader.SetBaseDir`; compile templates outside `templateCacheMutex` in `FromCache` to avoid re-entrant deadlocks; run `whitespaceOnce` across the full inheritance chain in `ExecuteBlocks` to fix a data race on `Token.Val` and order-dependent output; allocate `forloop` metadata independently of pooled child `ExecutionContext` structs so retained pointers cannot alias across renders.
- **Crash & panic safety**:
  - Guard overwritten `forloop` variables in `{% for %}` instead of panicking on unchecked type assertions.
  - Guard uncomparable dynamic values (`reflect.Value.Comparable()`), typed-nil pointers, unhashable map keys, named string map keys, nil-pointer value-receiver methods, and structs with nil embedded value-receiver `fmt.Stringer` fields in `Value` and variable resolution.
  - Return errors instead of panicking in `RenderTemplateString`/`RenderTemplateBytes`/`RenderTemplateFile`; guard nil arguments in `ApplyFilter`, `Register*`/`Replace*`, `AddLoader`, `Options.Update`, `Context.Update`, `Error.Error`, and `Error.updateFromTokenIfNeeded`; truncate oversized `Token.Val` snippets in `Error.Error()`.
- **Nested `*Value` unwrapping & `Value` comparisons**: Unwrap nested `*Value` containers consistently (fixing `in`, `first`, `random`, `dictsort`, `unordered_list`, and `json_script` on in-template list literals and `safeseq`/`escapeseq` slices); fix exact `uint64`/signed integer comparisons, `*string`/`*time.Time` pointer dereferencing, `Value.Integer()` precision/NaN/Inf handling, strict weak ordering in sorted iteration, and `GetItem` integer overflow checks.
- **Lexer & expression parser**:
  - Fix lexer fallthrough after consecutive `{# ... #}` comments and `{% verbatim %}` tags, preserve whitespace inside `{% verbatim %}` under trim markers, accept flexible verbatim spacing, report unrecognized characters in `stateCode`, handle trailing `\` at EOF, and make `Token.String()` rune-safe.
  - Fix unary minus precedence (`{{ -5|add:10 }}`, `{{ -5|escape }}`, `{{ 0 + -2 ^ 2 }}`, `{{ 2 * -x }}`, `{{ --x }}`), support Python/Django chained relational comparisons (`1 < 2 < 3`) and `not in`, return `false` for non-orderable types in `<`/`<=`/`>`/`>=`, compute float `%` with `math.Mod`, parse empty list literals `[]`, chained calls `f(a)(b)`, typed-nil call arguments, and `math.MinInt64` literals.
- **Template inheritance, loaders & error reporting**:
  - Preserve `ctx.Private["block"]` across nested blocks, fix `block.Super` in 3+ level inheritance, loops, and `ExecuteBlocks`, keep child macro/import overrides from being clobbered by base templates, and fix `LStripBlocks` mid-line stripping and `TrimBlocks` `\r\n` handling.
  - Clean absolute paths in `LocalFilesystemLoader.Abs`, fix fallback from `LocalFilesystemLoader` to `FSLoader` (stripping repeated leading slashes), harden the `SecureLoader` documentation example (reject in-root symlinks, avoid typed-nil `io.Reader`, add `Close()`), clear cache on `AddLoader`, validate `Globals` and inherited macro clashes when `context == nil`, populate `Error.Filename` in `updateFromTokenIfNeeded`, and check `scanner.Err()` in `Error.RawLine()`.
- **Control & utility tags**:
  - **`{% for %}`**: Evaluate the iterable and `{% empty %}` in the outer scope so outer `forloop` remains visible, stop leaking the second loop variable on slices, and allow `sorted reversed` in either order.
  - **`{% if %}`**: Reject `{% elif %}` and duplicate `{% else %}` after `{% else %}`.
  - **`{% include %}`**: Parse dynamic expressions starting with a string literal (e.g., `"partials/"|add:name`), avoid swallowing nested missing-file errors under `if_exists`, validate `with`/`only` syntax, and avoid false macro-name clashes from `ctx.Private`.
  - **`{% macro %}`**: Evaluate default arguments lazily in the macro scope, reject duplicate parameter names, and avoid format-string interpretation when logging macro errors.
  - **`{% ifchanged %}` / `{% cycle %}`**: Distinguish an empty first iteration from unchanged content and reset per-loop state in `{% ifchanged %}`; share `{% cycle %}` state across includes and restrict variable-reference advancing to single-arg cycles.
  - **`{% widthratio %}` / `{% lorem %}` / `{% spaceless %}` / `{% autoescape %}`**: Guard `NaN`/`Inf` in `widthratio`, support `{% lorem random %}` and `{% lorem N random %}`, handle multiline tags and quoted `>` in `spaceless`, and reject unexpected arguments on `endfilter`/`endspaceless`/`endautoescape`.
- **Built-in filters**:
  - **`truncatechars_html` / `truncatewords_html`**: Handle quoted attributes, closed and unclosed HTML comments containing `>`, unquoted `href` ending in `/`, strict ASCII tag-name validation for synthesized closing tags, `math.MinInt` length, valid `U+FFFD` runes, words immediately followed by `<`, and exact word counts without spurious ellipses; return `""` for `""|truncatechars:-1`.
  - **`urlize` / `urlizetrunc`**: Fix bare domains starting with `http` (e.g., `httpbin.org`), whitespace boundaries (`\n`/`\r`/`\t`), subdomain/dotted emails, `&` escaping in `href`, preserved multiple spaces, `urlizetrunc:1`, and `isMarkedSafe()` checks (also in `linebreaks`/`linebreaksbr`).
  - **`unordered_list` / `join` / `cut`**: Honor `{% autoescape off %}` and safe items and omit empty sublists in `unordered_list`; guard `strings.Builder.Grow` overflow in `join`; check `strings.Contains(arg, ";")` in `cut`.
  - **`stringformat`**: Normalize defined scalar types to Go primitive values so `fmt` verbs cannot disclose internal package/type names (`%T`) or invoke methods on defined scalars.
  - **`capfirst` / `center` / `ljust`**: Measure `in.String()` runes instead of `in.Len()` so non-strings format properly, and guard `math.MinInt` underflow in `ljust`.
  - **`date` / `time` / `timesince` / `timeuntil`**: Dereference `*time.Time` values, normalize `to` into `from.Location()` for cross-timezone accuracy, and preserve nanoseconds in calendar pivots.
  - **`filesizeformat` / `dictsort` / `slice` / `slugify` / `divisibleby` / `length_is` / `title`**: Avoid `math.MinInt` negation overflow in `filesizeformat`; reject strings, use `sort.Stable`, and compare `int64`/`uint64`/`NaN` safely in `dictsort`/`dictsortreversed`; trim whitespace around slice bounds; turn all whitespace into hyphens in `slugify`; reject non-numeric / non-length inputs in `divisibleby` and `length_is`; support Unicode letters around apostrophes and digits in `title`.

## v7.0.0

pongo2 v7 is the first stable release since v6.1.0. It brings pongo2 significantly closer to Django template behavior, closes XSS and denial-of-service holes for untrusted templates, and renders considerably faster. This section lists the changes since v7.0.0-alpha.1; the changes of v7.0.0-alpha.1 further below are part of this release as well.

### Upgrading from v6

- Import the module as `github.com/flosch/pongo2/v7`. Go 1.27 is the minimum required Go version.
- Register custom filters and tags on every `TemplateSet` that uses them (package-level registration only affects `DefaultSet`), and return `error` instead of `*pongo2.Error` from them; see Breaking Changes in v7.0.0-alpha.1.
- Read the backwards-incompatible changes in this section and in v7.0.0-alpha.1. Most of them make the output match Django or escape values that were rendered unescaped before: trusted HTML may now need `|safe` as the last filter of a chain, or `AsSafeValue`.
- All fixes of v6.1.0 are included, with two differences: `widthratio` renders `0` when the maximum is 0 (like Django; v6.1.0 renders an empty string), and errors for banned tags and filters end with "(sandbox restriction active)" instead of v6.1.0's "(tag is banned for this template set)".
- Templates from untrusted sources need more than banned tags and filters; see the new `SetLimits` and `BanMethodCalls` below and [Security and Sandboxing](docs/security-sandboxing.md).

### Features

- **`TemplateSet.SetLimits`**: Bound every render of a template set, including its includes, parsed `ssi` files and macro calls, with `Limits{MaxSteps, MaxOutputBytes, MaxValueBytes}`: executed nodes and loop iterations, written bytes, and the size of strings and lists created while rendering. Limits are off by default and must be set before the first template is added.
- **`TemplateSet.BanMethodCalls`**: Make templates fail with a sandbox restriction error when they call a method of a context value, which they could do even without parentheses (`{{ user.Delete }}`). Fields, functions put into the context, and `block.Super` keep working.

### Security

- **[Backwards-Incompatible]** **Autoescape**: Escape values implementing `fmt.Stringer`. Before, only string-kinded values were escaped, so custom types, `*bytes.Buffer` or `*strings.Builder` rendered unescaped (XSS).
- **[Backwards-Incompatible]** **Autoescape**: Decide escaping by whether the final value is marked safe, like Django. Filters applied after `|safe` that Django does not mark safe (e.g. `upper`, `add`, `date`, custom filters) now produce escaped output; put `|safe` last or return `AsSafeValue` from custom filters.
- **[Backwards-Incompatible]** **`linebreaks`/`linebreaksbr`**: Escape untrusted input under autoescape instead of rendering it verbatim (XSS).
- **[Backwards-Incompatible]** **`urlize`/`urlizetrunc`**: Escape all text outside of URLs under autoescape (XSS). Email addresses are no longer linked inside generated links.
- **[Backwards-Incompatible]** **`truncatechars_html`/`truncatewords_html`**: Mark the output safe only if the input was (XSS).
- **`join`/`stringformat`**: Do not keep a safe marking, so an untrusted separator or format string is escaped (XSS).
- **`safe`**: Mark only strings safe and turn `fmt.Stringer` values into a safe string. Before, `{% set u = user|safe %}` disabled escaping for every field of `u`.
- **[Backwards-Incompatible]** **Struct fields**: Unexported struct fields can no longer be read from templates and render empty. `stringformat` formats structs, maps and slices via their string representation instead of fmt's `%v` output.
- **[Backwards-Incompatible]** **`Error.RawLine`**: Read source lines only through the template set's loaders, never directly from disk; errors without a template return no line.
- **Context errors**: Name only the offending key in errors for invalid context keys instead of printing its value, which could leak credentials into logs.
- **`{% filter %}`**: Enforce `BanFilter` for the filters of the tag (also fixed in v6.1.0).
- **`{% ssi %}`**: Resolve the filename of a plain `ssi` in templates created from strings through the loader's `Abs`, so loaders that restrict names there cannot be bypassed.
- **Denial of service**: Return an error instead of crashing the process with a stack overflow for templates that nest more than 1000 levels deep while parsing, that include themselves or call imported macros recursively (one shared nesting limit of 1000), or that extend, import or `ssi … parsed` themselves.
- **Denial of service**: Stop an endless loop on self-referencing `cycle` values, and make `truncatechars_html`/`truncatewords_html` run in linear time (about 160 KB of HTML took 7 seconds before).
- **[Backwards-Incompatible]** **`rjust`/`stringformat`**: Bound the output size. `rjust` with a negative width leaves the value unchanged; `stringformat` rejects formats with argument indexes, `*`, or a width or precision above 10000.
- **Function calls**: Return an error instead of panicking when a template passes an argument that does not fit an interface parameter, or when a function returns a nil `*Value`.
- **Dependencies**: Update `golang.org/x/text` to v0.41.0 (GO-2026-5970, reachable through `slugify`).

### Backwards-Incompatible Fixes

- **`timesince`/`timeuntil`**: Rewritten to use calendar-based month/year arithmetic and Django's adjacency rule (only adjacent time units shown). Future dates return "0&nbsp;minutes" for `timesince`, past dates for `timeuntil`.
- **`linebreaks`**: Rewritten paragraph algorithm to match Django (normalize newlines, strip trailing whitespace, correct `<p>`/`<br />` wrapping).
- **`title`**: Rewritten to match Django titlecase behavior (apostrophes don't break words, non-letter characters act as word boundaries).
- **`filesizeformat`**: Uses singular "byte", non-breaking spaces, and supports negative values.
- **`unordered_list`**: Tab indentation and newlines to match Django format.
- **`linenumbers`**: Zero-padded line numbers and normalized newlines.
- **`center`**: Corrected padding direction to match Django/Python `str.center()`.
- **`wordwrap`**: Wraps at character width instead of word count; normalize `\r\n` and `\r` to `\n` before wrapping.
- **`truncatewords`/`truncatewords_html`**: Use unicode ellipsis (\u2026) instead of three dots.
- **`TrimBlocks`/`LStripBlocks`**: Also applied to parent templates of an `{% extends %}` chain and to macros imported with `{% import %}`, not only to the executed template (#386).
- **Operators**: `and` binds tighter than `or`, like Python and Django (`false and true or true` is now true).
- **`truncatechars_html`/`truncatewords_html`**: Close tags like Django: misnested HTML keeps its tags open (`<a><p>Hi </a>there` ends with `</p></a>`), void elements such as `<br>` are never closed, self-closing tags are closed immediately, and end tags are written in lower case.
- **`{% include %}` with a variable**: Resolve relative names against the template that contains the tag, like static includes. Before, blocks rendered by a base template and imported macros resolved them against the rendering or importing template.

### Bug Fixes

- **`widthratio`**: Render `0` when the maximum is 0 and round like Django (banker's rounding).
- **`truncatechars_html`**: Use rune count instead of byte length for multi-byte character support.
- **`slugify`**: Apply NFKD normalization for accented characters; preserve underscores.
- **`dictsort`**: Use numeric comparison for numeric fields instead of string comparison.
- **`get_digit`**: Handle non-digit characters correctly (return original value for non-integer strings).
- **`pluralize`**: Use float comparison to avoid truncating decimals (e.g., 1.5 is now plural).
- **`urlizetrunc`**: Use rune-based truncation for multi-byte URLs.
- **`yesno`**: Map `nil` to "no" value when only 2 custom args provided.
- **`linebreaksbr`**: Normalize `\r\n` and `\r` before processing.
- **`linebreaks`**: Normalize `\r\n` and `\r` before processing.
- **`json_script`**: Apply full HTML escaping to element ID (not just double quotes).
- **`urlencode`**: Document Django difference (spaces as `+` via `url.QueryEscape` vs Django's `%20`; `/` encoded vs Django preserving it).
- **`iriencode`**: Document Django difference (spaces as `+` via `url.QueryEscape` vs Django's `%20`). Switch from `bytes.Buffer` to `strings.Builder`.
- **`spaceless`**: Strip leading/trailing whitespace to match Django.
- **`lorem`**: Use double newline between paragraphs to match Django.
- **`cycle`**: Apply autoescape to output values like Django.
- **`filters`**: Mark HTML-producing filters (`escape`, `escapejs`, `linebreaks`, `linebreaksbr`, `urlize`, `urlizetrunc`) as safe to prevent double-escaping with autoescape.
- **`include`**: Use start token for lazy parse errors (fixes panic); support `{% include "file" only %}` without `with` keyword.
- **`macro`**: Store default values consistently with positional arguments.
- **`template`**: Use `sync.Once` for TrimBlocks/LStripBlocks token trimming (fixes race condition and newlines eroding when a template is rendered more than once, #386).
- **`template_sets`**: Close `io.ReadCloser` in `FromFile` (fixes resource leak with file-based loaders).
- **`template_sets`**: Detect recursive includes at parse time (falls back to lazy evaluation instead of infinite recursion).
- **`value`**: Add bounds checking to `Index()` and `Slice()` public API; return nil for unsupported types.
- **`value`**: Dereference pointers in `Contains()` and `GetItem()` type checks.
- **`value`**: Use numeric comparison for mixed int/float sorting.
- Fix operator precedence for `not X in Y` expressions.
- Fix float and int comparison by numeric value.
- Fix `ifchanged` to render else block for content-based comparison.
- Fix rune indexing for multi-byte UTF-8 strings in variable resolution.
- Fix format verb in `ljust`/`rjust` error messages.
- Fix autoescape state restoration on error.
- Fix lexer column tracking by character count instead of byte width.
- Fix `Negate()` return value and `Index()` log message.
- Fix `ifnotequal` error message to say "ifnotequal" instead of "ifequal".
- Fix `cycle` and `ifchanged` tags to use per-execution state instead of shared AST node state (fixes race conditions).
- Fix `FSLoader` resolving templates with OS-specific separators, which broke `embed.FS` and other `fs.FS` loaders on Windows (#373).
- **Multiple loaders**: `FromCache`, `include`, `extends`, `import` and `ssi … parsed` try every loader with the requested name, so templates that only a fallback loader (e.g. an `embed.FS`) provides can be loaded and can include each other (#313).
- **`ExecuteBlocks`**: Render blocks that are only defined in parent templates.
- **`ExecutionContext.Shared`**: Initialize the map, so custom tags can write to it without panicking.
- **Subscripts**: Allow access after a subscript, e.g. `{{ a[0].b }}`, `{{ a[0][1] }}` or `{{ fns[0](1) }}`, and dereference pointer keys in map subscripts.
- **`slice`**: Slice arrays passed by value without panicking (#389).
- **`safe`**: Keep the safe marking when the value is stored with `{% set %}` or `{% with %}` or passed to a macro.
- **`firstof`**: Do not escape values that are already marked safe.
- **`escapeseq`**: Return safe items, so they are not escaped twice.
- **`Error.RawLine`**: Find the line for templates in subdirectories of an `fs.FS` and for errors in base templates or imported macros.
- **`join`**: Concatenate the items of a list when the separator is empty or missing. Since v7.0.0-alpha.1, `{{ list|join:"" }}` rendered `<[]string Value>`.

### Performance

- Pool execution contexts and render buffers, stream HTML-escaped strings and formatted numbers directly to `TemplateWriter`, and cache common `Value` singletons and small integers (`~2x` faster complex template execution with `-94%` allocations).
- Evaluate AST expressions and variables by value, cache literal values and monomorphic struct field/method lookups, lazily allocate expression operator nodes, and invoke macro functions without reflection.
- Add by-value and direct-to-writer fast paths for built-in filters (`safe`, `escape`/`e`, `striptags`, `yesno`, `pluralize`, `upper`, `lower`, `capfirst`, `addslashes`, `cut`, `date`/`time`, `default`, `default_if_none`, `length`, `length_is`, `divisibleby`, `first`, `last`, `join`) and a linear single-pass HTML tag stripper in `striptags` for quote-free inputs.
- Pre-trim `{{-`/`-}}`/`{%-`/`-%}` whitespace tokens at parse time, cache block inheritance chains, and use `sync.RWMutex` with a single-loader key fast path in `FromCache`.

### Refactoring

- Extract `normalizeNewlines` helper to reduce duplication across newline-normalizing filters.

### Testing

- Add comprehensive wordwrap tests covering word boundaries, mid-word lengths, newline handling, and Unicode.

### Documentation

- Fix inaccurate filter examples in code comments and docs (ellipsis characters, float rendering format, boolean capitalization, `floatformat` default, `json_script` spacing, `urlizetrunc` output).
- Fix API signatures in extension guides: `*Error` → `error` return types, `TagExists` → `BuiltinTagExists`, `INodeTag.Execute` return type, TokenType enum ordering.
- Move built-in filters out of the add-ons list and point godoc links to `/v7`.
- Clarify that banning tags and filters is not a real sandbox, document that template loaders do not confine names to their base directory, show loaders confined with `os.Root`, and complete the sandbox recipes (also ban `autoescape` and `safeseq`).
- Document all exported identifiers.
- Remove `LLM.txt`.

### Other

- Go 1.27 is now the minimum required Go version.
- Errors from the writer, the template loaders, the base directory checks, `Error.RawLine` and closing templates name the failed step and wrap the original error, so `errors.Is` and `errors.As` work.

## v7.0.0-alpha.1

### Features

- New filters: `json_script`, `safeseq`, `escapeseq`, `dictsort`, `dictsortreversed`, `unordered_list`, `slugify`, `filesizeformat`, `timesince`, `timeuntil`.
- **`TemplateSet`**: Filters, tags and autoescape can be configured per template set with `RegisterFilter`, `ReplaceFilter`, `RegisterTag`, `ReplaceTag`, `SetAutoescape`, `FilterExists`, `TagExists`, `ApplyFilter` and `MustApplyFilter` (see Breaking Changes).
- New `Value` methods: `IsSliceOrArray`, `IsMap`, `IsStruct` and `GetItem`.
- **[Backwards-Incompatible]** Improved `escapejs` filter to match Django behavior.
- **[Backwards-Incompatible]** Improved `striptags` and `removetags` filters with better security (recursive stripping, iteration limits).
- **[Backwards-Incompatible]** Use proper ellipsis character (…) in `truncatechars`, `truncatechars_html`, and `urlizetrunc` filters.
- **[Backwards-Incompatible]** Empty `{% filter %}` tag now returns a parse error (Django compatibility).
- **[Backwards-Incompatible]** Empty `{% firstof %}` tag now returns a parse error (Django compatibility).
- Support for negative number literals in arguments.
- Support for escape sequences in string literals (`\n`, `\t`, etc.).
- Support for sorted and reversed iteration over strings.
- List literals in expressions, e.g. `{% set items = [1, "two", var] %}` (#311).
- Expand `urlize` filter to support more TLDs.

### Bug Fixes

- **[Backwards-Incompatible]** Fix `and`/`or` operators to return actual values instead of booleans (#362).
- Fix panic in `cycle` tag with no arguments.
- Fix integer overflow when converting `uint64` to `int`.
- Fix panic on uncomparable types in comparisons.
- Fix nil subscript panic.
- Fix `ifchanged` tag to only evaluate else block if it exists.
- Fix `in` operator type compatibility for maps.
- Fix `Contains` method to support all map key types (float64, bool, etc.).
- Support virtual filesystems in `ssi` tag plaintext mode and `Error.RawLine()`.
- Prevent memory exhaustion by limiting `lorem` tag generation.
- Prevent infinite loop in unclosed parameterized tag situations.
- Prevent stack overflow by limiting macro call depth.
- Prevent DoS via huge parameters: `floatformat` returns an error for more than 1000 decimals, `center`, `ljust` and `rjust` for more than 10000 padding characters.
- **[Backwards-Incompatible]** Division and modulo by zero return an execution error. Integer division panicked before, and float division by zero rendered `+Inf`.
- **[Backwards-Incompatible]** Fix string indexing to return the character instead of the byte value, e.g. `{{ word.0 }}` renders `h` instead of `104` for `word = "hello"` (Django compatibility).
- Fix `NewSet` to validate that loaders are not nil.
- Return errors from the template writer from `Execute*` instead of ignoring them.
- Fix a data race when creating templates concurrently from one template set (#322).
- Fix `{% include %}` inside `{% for key in map %}` failing with an invalid empty context key (#338).
- Fix `wordwrap` producing extra empty lines (#297).
- Fix panic in `truncatechars` with a negative length.

### Performance

- Optimize lexer with keyword map and pre-compiled string replacer.
- Use pre-compiled `strings.Replacer` for HTML escaping filters.
- Cache `getResolvedValue()` result in Value methods.
- Optimize context valid identifier check (#340).
- Speed optimizations for `join` filter on long strings.

### Deprecations

- `ifequal` and `ifnotequal` tags are deprecated (use `{% if %}` instead).
- `ssi` tag is deprecated.

### Breaking Changes

- **[Backwards-Incompatible]** The module path is now `github.com/flosch/pongo2/v7`.
- **[Backwards-Incompatible]** Filters, tags and autoescape belong to each template set. The package-level `RegisterFilter`, `ReplaceFilter`, `RegisterTag`, `ReplaceTag` and `SetAutoescape` only affect `DefaultSet`; sets created with `NewSet` need their own registrations via the new `TemplateSet` methods. `FilterExists` is replaced by `BuiltinFilterExists` and `TemplateSet.FilterExists`, and the package-level `ApplyFilter`/`MustApplyFilter` only apply built-in filters.
- **[Backwards-Incompatible]** Filters, tags and parser/execution helpers return the `error` interface instead of `*pongo2.Error` (`FilterFunction`, `TagParser`, `INode.Execute`, `IEvaluator.Evaluate`, `ExecutionContext.Error`/`OrigError`, `ApplyFilter`, `Parser.ParseExpression`, `Parser.WrapUntilTag`/`SkipUntilTag`, `NodeWrapper.Execute`). `*Error` implements `Unwrap()` for `errors.Is`/`errors.As`.
- **[Backwards-Incompatible]** Remove `HttpFilesystemLoader`. Use `FSLoader` with `NewFSLoader()` instead, which supports Go's `fs.FS` interface including `os.DirFS()` and `embed.FS`.
- **[Backwards-Incompatible]** Remove incomplete `SandboxedFilesystemLoader`. For sandboxing, use `BanTag()` to restrict `include`/`import`/`ssi`/`extends` tags.

### Other

- Go 1.25 is now the minimum required Go version.
- New dependency `golang.org/x/text`; the `gopkg.in/check.v1` test dependency was removed.
- Added comprehensive fuzz testing infrastructure.
- Comprehensive documentation overhaul with new guides for getting started, template syntax, security, and custom extensions.

Thanks to all contributors.

## v6.1.0

Released from the `release/v6` branch. This release is primarily a security and bug-fix update; all v6 users are encouraged to update. Its fixes are part of v7.0.0 as well.

### Bug Fixes

- **`removetags`**: Tag names containing regex metacharacters no longer panic the renderer.
- **`cycle`**: Track the cycle index per template execution instead of on the parsed template, so concurrent renders of a cached template no longer race and sequential renders no longer leak state.
- **`ifchanged`**: Track the last values and content per template execution instead of on the parsed template, fixing a data race and state leaking between renders of a cached template.
- **`ifchanged`**: Rendering an `{% ifchanged %}` block without `{% else %}` no longer crashes when the watched value is unchanged; it produces no output, like Django.
- **`{% filter %}`**: Enforce `BanFilter` inside `{% filter %}` blocks.
- **`BanTag`/`BanFilter`**: No longer race with templates created concurrently, which could drop a ban silently.
- **`widthratio`**: Render an empty string when the maximum is zero.

### Changes

- **`ssi`**: Plaintext mode reads the included file through the configured template loaders instead of directly from disk, so non-filesystem loaders can serve SSI content.
- **`Error.RawLine`**: Read source lines through the template's loaders instead of opening files directly.
- **[Backwards-Incompatible]** Remove the unused, never enforced `SandboxedFilesystemLoader` and `NewSandboxedFilesystemLoader`. Use `LocalFilesystemLoader` directly, or a custom `TemplateLoader` for restrictions.

### Documentation

- Clarify that pongo2 does not provide a real sandbox: `BanTag` and `BanFilter` only refuse to compile templates that use banned names. Error messages for banned tags and filters now say "(tag is banned for this template set)" and "(filter is banned for this template set)".
- Document that template loaders do not confine paths to a base directory and that template filenames must be treated as trusted input.

## v6.0.0

- Go 1.18 is now the minimum required Go version.
- Improved block performance (#293).
- Support for variable subscript syntax (for maps/arrays/slices), such as `mymap["foo"]` or
  `myarray[0]` (#281).
- Backwards-incompatible change: `block.Super` won't be escaped anymore by default (#301).
- `nil` is now supported in function calls (#277).

Thanks to all contributors.
