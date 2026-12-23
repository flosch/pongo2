# Security and Sandboxing

pongo2 provides several security features to protect against template injection attacks, restrict template capabilities, and isolate template sets from each other.

## DefaultSet Security Warning

> **Important:** The package-level convenience functions (`pongo2.FromFile()`, `pongo2.FromString()`, etc.) use a `DefaultSet` that is configured with a `LocalFilesystemLoader`. This loader has **unrestricted access to the local filesystem**.
>
> For production applications, especially those that:
> - Handle user-generated template content
> - Need to restrict template capabilities
> - Require sandboxing
>
> **Create a custom template set** with appropriate loaders and restrictions instead of using the DefaultSet.

```go
// Instead of using pongo2.FromFile() (which uses DefaultSet), do this:

// Option 1: Use embedded templates (most secure)
//go:embed templates/*
var templateFS embed.FS
loader := pongo2.NewFSLoader(templateFS)
set := pongo2.NewSet("secure", loader)

// Option 2: Use LocalFilesystemLoader with sandbox restrictions
loader := pongo2.MustNewLocalFileSystemLoader("/var/templates")
set := pongo2.NewSet("restricted", loader)
set.BanTag("include")   // Prevent file inclusion
set.BanTag("import")    // Prevent macro imports
set.BanTag("ssi")       // Prevent server-side includes
set.BanTag("extends")   // Prevent template inheritance
set.BanTag("autoescape")  // Prevent turning autoescape off
set.BanFilter("safe")     // Prevent autoescape bypass
set.BanFilter("safeseq")  // Prevent autoescape bypass for list items

// Now use the custom set
tpl, err := set.FromFile("page.html")
```

See [Template Sets](template-sets.md) for more information on creating and configuring template sets.

## Automatic HTML Escaping

By default, pongo2 automatically escapes HTML special characters in variable output to prevent XSS (Cross-Site Scripting) attacks.

### How Autoescape Works

```django
{{ user_input }}
```

If `user_input` contains `<script>alert('xss')</script>`, the output will be:

```html
&lt;script&gt;alert(&#39;xss&#39;)&lt;/script&gt;
```

### Configuring Autoescape

**Global setting (DefaultSet):**

```go
// Disable autoescape globally
pongo2.SetAutoescape(false)

// Enable autoescape globally (default)
pongo2.SetAutoescape(true)
```

**Per-set setting:**

```go
set := pongo2.NewSet("my-set", loader)
set.SetAutoescape(false)  // Disable for this set only
```

**Per-template block:**

```django
{% autoescape off %}
  {{ trusted_html }}  {# Will NOT be escaped #}
{% endautoescape %}

{% autoescape on %}
  {{ user_input }}  {# Will be escaped #}
{% endautoescape %}
```

**Per-variable:**

```django
{{ trusted_html|safe }}  {# Mark as safe, skip escaping #}
```

### Best Practices for Escaping

1. **Keep autoescape enabled** (default) for user-facing templates
2. **Use `|safe` sparingly** and only for content you fully control
3. **Use `|escapejs`** for JavaScript contexts:
   ```django
   <script>
   var data = "{{ user_input|escapejs }}";
   </script>
   ```
4. **Validate and sanitize** user input before it reaches templates (note: `striptags` and `removetags` are convenience HTML-stripping filters, not XSS sanitizers)

## Sandbox Features

Template sets can ban specific tags and filters to restrict what templates can do.

> **Note:** This is **not** a real sandbox. Banning only makes pongo2 refuse to compile templates that use the banned tag or filter names; it does not isolate Go execution, restrict filesystem access, or contain malicious templates. `BanMethodCalls` and `SetLimits` (see below) add runtime checks against method calls and resource exhaustion, which narrow what a template can do but do not isolate it either.

### Banning Tags

Prevent templates from using specific tags:

```go
set := pongo2.NewSet("sandboxed", loader)

// Ban potentially dangerous tags
set.BanTag("include")   // Prevent file inclusion
set.BanTag("import")    // Prevent macro imports from other files
set.BanTag("ssi")       // Prevent server-side includes
set.BanTag("extends")   // Prevent template inheritance
set.BanTag("autoescape") // Prevent {% autoescape off %}

// Now load templates - they can't use banned tags
tpl, err := set.FromFile("user-template.html")
```

### Banning Filters

Prevent templates from using specific filters:

```go
set := pongo2.NewSet("restricted", loader)

// Ban filters that bypass security
set.BanFilter("safe")      // Prevent bypassing autoescape (also blocks |urlize:false)
set.BanFilter("safeseq")   // Prevent bypassing autoescape for list items

// Ban filters based on your security requirements
set.BanFilter("escapejs")  // If you don't want JS output
```

### Banning Method Calls

Templates can call every exported method of the values in their context, with or without parentheses: `{{ user.Delete() }}` and `{{ user.Delete }}` both call `Delete`. That is convenient for trusted templates, but lets untrusted templates trigger side effects. Ban method calls for such a set:

```go
set := pongo2.NewSet("user-content", loader)
set.BanMethodCalls()

// {{ user.Name }}          works: a field
// {{ format(user) }}       works: a function you put into the context
// {{ user.FullName }}      fails: calling method 'FullName' is not allowed
```

Fields, functions you put into the context (also as map values or struct fields) and `block.Super` keep working, so expose what templates may call as such functions. Converting a value for output still calls the methods Go uses for that: `String()` when printing, `String()` or `Error()` in `stringformat` and `MarshalJSON()` or `MarshalText()` in `json_script`. Keep those methods free of side effects.

### Important Timing Restriction

**Tags and filters must be banned BEFORE the first template is loaded** (the same applies to `BanMethodCalls` and `SetLimits`):

```go
set := pongo2.NewSet("test", loader)

// This works - no templates loaded yet
set.BanTag("ssi")

// Load a template
tpl, _ := set.FromFile("page.html")

// This FAILS - too late!
err := set.BanTag("include")
// err: "you cannot ban any tags after you've added your first template..."
```

This restriction exists because:
1. Bans are checked at parse time for efficiency
2. Once a template is parsed, it's cached
3. Allowing late bans would be confusing (some templates might have used the tag already)

### Sandbox Example: User-Generated Templates

For user-submitted templates (e.g., email templates, CMS content):

```go
func createSandboxedSet(loader pongo2.TemplateLoader) *pongo2.TemplateSet {
    set := pongo2.NewSet("user-content", loader)

    // Prevent file system access
    set.BanTag("include")
    set.BanTag("import")
    set.BanTag("ssi")
    set.BanTag("extends")

    // Prevent autoescape bypass
    set.BanTag("autoescape")
    set.BanFilter("safe")
    set.BanFilter("safeseq")

    // Prevent calling methods of context values, which may have side effects
    set.BanMethodCalls()

    // Bound the memory and CPU time of each render
    set.SetLimits(pongo2.Limits{
        MaxSteps:       100_000,
        MaxOutputBytes: 1 << 20,
        MaxValueBytes:  64 << 10,
    })

    // Limit to basic control flow only
    // (all other tags remain available: if, for, with, set, etc.)

    return set
}
```

These bans keep autoescaping intact for the data you pass in the context. They cannot stop template authors from writing HTML or JavaScript into the template text themselves, so render user-written templates only where that HTML is acceptable or is sanitized afterwards.

## Template Set Isolation

Each `TemplateSet` is fully isolated with its own:

- **Tag registry** - Custom tags are per-set
- **Filter registry** - Custom filters are per-set
- **Globals** - Global variables are per-set
- **Cache** - Template cache is per-set
- **Banned tags/filters** - Sandbox restrictions are per-set
- **Options** - TrimBlocks, LStripBlocks are per-set
- **Autoescape setting** - Can be configured per-set

### Per-Set Custom Extensions

Register tags and filters specific to a template set:

```go
// Create isolated sets
webSet := pongo2.NewSet("web", webLoader)
emailSet := pongo2.NewSet("email", emailLoader)

// Register filters only for web templates
webSet.RegisterFilter("asset_url", assetUrlFilter)

// Register tags only for email templates
emailSet.RegisterTag("unsubscribe_link", unsubscribeLinkParser)

// These filters/tags are NOT available in the other set
```

### Per-Set Globals

```go
webSet.Globals["site_url"] = "https://example.com"
webSet.Globals["current_year"] = time.Now().Year()

emailSet.Globals["company_name"] = "ACME Corp"
emailSet.Globals["support_email"] = "support@example.com"
```

## Template Loader Security

### Understanding LocalFileSystemLoader

**Important:** The `LocalFileSystemLoader`'s base directory is **NOT a security feature**. It only serves as the root path for resolving relative template paths to absolute paths. Templates can still access files outside the base directory using absolute paths or `..` segments.

```go
// The base directory is for path resolution, NOT security
loader := pongo2.MustNewLocalFileSystemLoader("/var/templates")
set := pongo2.NewSet("app", loader)

// Relative paths are resolved from the base directory
tpl, _ := set.FromFile("pages/home.html")  // Loads /var/templates/pages/home.html

// WARNING: Absolute paths bypass the base directory entirely
tpl, _ := set.FromFile("/etc/passwd")  // This would work if not restricted!

// WARNING: ".." segments are resolved but not confined to the base directory
tpl, _ := set.FromFile("../../etc/passwd")  // Loads /etc/passwd
```

This affects every code path that resolves a filename: `FromFile`, `{% include %}`, `{% extends %}`, `{% import %}` and `{% ssi %}`. `{% include %}` also accepts a runtime expression (e.g. `{% include user_chosen_template %}`), so a context value can choose the file.

`FSLoader` passes the resolved name straight to its `fs.FS`. Whether a name that climbs above the root with `..` is rejected depends on that implementation: `os.DirFS`, `embed.FS` and `fstest.MapFS` reject it, custom implementations may not.

To keep templates from loading other files at all, ban the file inclusion tags:

```go
set := pongo2.NewSet("sandboxed", loader)
set.BanTag("include")   // Prevent {% include %}
set.BanTag("import")    // Prevent {% import %}
set.BanTag("ssi")       // Prevent {% ssi %}
set.BanTag("extends")   // Prevent {% extends %}
```

### Custom Loaders for Real Security

Enforce restrictions in `Get`, where the file is actually opened, not in `Abs`, which only computes a name: a name that looks harmless can still lead outside the directory through a symlink.

[`os.Root`](https://pkg.go.dev/os#Root) confines file access to a directory: it rejects absolute paths, `..` escapes and symlinks that point outside of it. The simplest confined loader wraps its `fs.FS`:

```go
root, err := os.OpenRoot("/var/templates")
if err != nil {
    return err
}
set := pongo2.NewSet("app", pongo2.NewFSLoader(root.FS()))
```

For additional restrictions, implement a custom loader on top of `os.Root`:

```go
// SecureLoader serves only regular files inside its root directory that have
// an allowed extension.
type SecureLoader struct {
    root       *os.Root
    allowedExt []string
}

// NewSecureLoader confines all template lookups to baseDir. Call Close when done.
func NewSecureLoader(baseDir string, allowedExt ...string) (*SecureLoader, error) {
    root, err := os.OpenRoot(baseDir)
    if err != nil {
        return nil, err
    }
    return &SecureLoader{root: root, allowedExt: allowedExt}, nil
}

// Close releases the underlying os.Root directory handle.
func (l *SecureLoader) Close() error {
    return l.root.Close()
}

// Abs resolves name relative to the including template; it is not a security check.
func (l *SecureLoader) Abs(base, name string) string {
    return filepath.Join(filepath.Dir(base), name)
}

// Get opens path inside the root after checking its extension and rejecting symlinks.
func (l *SecureLoader) Get(path string) (io.Reader, error) {
    if ext := filepath.Ext(path); !slices.Contains(l.allowedExt, ext) {
        return nil, fmt.Errorf("file extension not allowed: %s", ext)
    }
    // Reject symlinks so an in-root link like "ok.html -> secrets.json" cannot
    // bypass the extension check.
    info, err := l.root.Lstat(path)
    if err != nil {
        return nil, err
    }
    if !info.Mode().IsRegular() {
        return nil, fmt.Errorf("not a regular file: %s", path)
    }
    // os.Root rejects paths that leave the root; pongo2 closes the returned file.
    f, err := l.root.Open(path)
    if err != nil {
        return nil, err
    }
    return f, nil
}
```

## Recursion Protection

pongo2 limits recursive macro calls and includes to prevent stack overflow:

```django
{% macro infinite() %}
  {{ infinite() }}  {# This will eventually fail #}
{% endmacro %}
```

Macro calls (local or imported) and `{% include %}` tags may nest at most **1000 levels** deep, counted together. When exceeded:

```
maximum recursive macro call depth reached (max is 1000)
maximum include depth reached (max is 1000)
```

Cyclic `{% extends %}`, `{% import %}` and `{% ssi ... parsed %}` references are rejected when the template is parsed, and so are templates whose tags or expressions nest more than 1000 levels deep (long chains of operators such as `1+1+1+...` count as nesting, too).

This protects against:
- Accidental infinite recursion in user templates
- Denial of service via deeply nested macro calls or recursive includes

## Resource Limits

A few bytes of template can ask for gigabytes of memory or hours of CPU time, for example by doubling a string in a loop (`{% set s = s + s %}`), chaining `join` filters or nesting loops. For untrusted templates, bound each render with `SetLimits`. Like bans, limits must be set before the first template is added to the set:

```go
set := pongo2.NewSet("user-content", loader)
err := set.SetLimits(pongo2.Limits{
    MaxSteps:       100_000,  // nodes, loop iterations, filters etc. executed
    MaxOutputBytes: 1 << 20,  // bytes written
    MaxValueBytes:  64 << 10, // size of each string or list a template creates
})
```

A zero field means no limit; by default nothing is limited. A render that exceeds a limit stops with an error like `render limit exceeded: more than 100000 steps`. The limits apply to the whole render, including included templates, parsed `ssi` files and macro calls:

- **MaxSteps** counts every node executed (text, variables, tags), every loop iteration, every filter and operator applied, every list item and call argument, and every template-defined variable copied into a new scope (such as by `with`, `for`, `include` or a macro call). Templates included by a dynamic name also count every token when they are parsed, including the templates they load in turn.
- **MaxOutputBytes** counts every byte written once, including what `include`, `spaceless` or `ifchanged` render into a buffer before passing it on. What a macro, `block.Super` or the `{% filter %}` tag renders counts again when its result is printed.
- **MaxValueBytes** caps every string a filter or the `+` operator creates (`join` is checked before it builds its result) and every list a list literal (`[a, b]`) or `range` creates, counting one byte per item plus the bytes of its strings, nested lists included.

Values your application passes in the context are not limited; keep them reasonably small. Custom filters and functions you put into the context should bound their own output, as only strings returned by filters are checked.

## Context Security

### Public vs Private Context

```go
type ExecutionContext struct {
    Public  Context  // User-provided data (read-only by convention)
    Private Context  // Internal engine data (forloop, macro args, etc.)
    Shared  Context  // Shared across included templates
}
```

- **Public**: Data you provide via `tpl.Execute(ctx)`. Templates can read but shouldn't modify.
- **Private**: Internal variables like `forloop`. Templates can access but not override user data.
- **Shared**: Persists across `{% include %}` calls.

### Context Identifier Validation

Context keys must be valid identifiers:

```go
// Valid
ctx := pongo2.Context{
    "user":     user,
    "item_1":   item,
}

// Invalid - will panic
ctx := pongo2.Context{
    "'invalid": value,  // Can't start with quote
    "foo-bar":  value,  // Can't contain hyphen
    "foo.bar":  value,  // Can't contain dot
}
```

## Error Handling and Information Leakage

### Production Error Handling

Avoid exposing template internals to users:

```go
func handler(w http.ResponseWriter, r *http.Request) {
    tpl, err := templates.FromCache("page.html")
    if err != nil {
        // Log detailed error internally
        log.Printf("Template error: %v", err)

        // Return generic error to user
        http.Error(w, "Internal Server Error", 500)
        return
    }

    err = tpl.ExecuteWriter(ctx, w)
    if err != nil {
        // Log detailed error internally
        log.Printf("Execution error: %v", err)

        // Don't expose template paths or variable names
        http.Error(w, "Error rendering page", 500)
    }
}
```

### Debug Mode

Set `Debug = false` in production:

```go
set := pongo2.NewSet("production", loader)
set.Debug = false  // Disable debug logging, enable caching

// In development
devSet := pongo2.NewSet("development", loader)
devSet.Debug = true  // Enable debug logging, disable caching
```

## Security Checklist

### For User-Facing Templates

- [ ] Keep autoescape enabled (default)
- [ ] Use `|escapejs` for JavaScript contexts
- [ ] Validate user input before passing to templates
- [ ] Use parameterized queries, not template string concatenation for SQL
- [ ] Review all uses of `|safe` filter

### For User-Generated Templates

- [ ] Create a dedicated sandboxed `TemplateSet`
- [ ] Ban `include`, `import`, `ssi`, `extends` tags
- [ ] Ban the `safe` and `safeseq` filters and the `autoescape` tag
- [ ] Ban method calls with `BanMethodCalls` unless every method of your context values is safe to call
- [ ] Use a loader confined to a directory (`os.Root`), or ban `include`, `import`, `extends` and `ssi`
- [ ] Set render limits with `SetLimits` and limit the template size at the application level
- [ ] Consider banning complex expressions if not needed

### For Production Deployment

- [ ] Set `Debug = false`
- [ ] Don't expose detailed template errors to users
- [ ] Use `FromCache` for performance and to prevent repeated parsing
- [ ] Monitor template execution times
- [ ] Use separate template sets for different trust levels

## Common Vulnerabilities and Mitigations

### Server-Side Template Injection (SSTI)

**Risk**: If user input is directly concatenated into template strings:

```go
// DANGEROUS - NEVER DO THIS
template := "Hello " + userInput + "!"
tpl, _ := pongo2.FromString(template)
```

**Mitigation**: Always pass user input via context:

```go
// SAFE
tpl, _ := pongo2.FromString("Hello {{ name }}!")
tpl.Execute(pongo2.Context{"name": userInput})
```

### Cross-Site Scripting (XSS)

**Risk**: Rendering unsanitized user input.

**Mitigation**:
1. Keep autoescape enabled
2. Use `|escapejs` for JavaScript
3. Validate/sanitize input before it reaches templates

### Path Traversal

**Risk**: User-controlled template names could access unintended files. This includes dynamic includes such as `{% include page %}`, which load whatever name the variable holds.

**Mitigation**:
1. **Never pass user input directly to `FromFile` or to dynamic includes** - the `LocalFileSystemLoader` base directory does NOT prevent path traversal (absolute paths and `..` bypass it entirely)
2. **Ban file inclusion tags** if templates come from untrusted sources:
   ```go
   set.BanTag("include")
   set.BanTag("import")
   set.BanTag("extends")
   set.BanTag("ssi")
   ```
3. **Use an allowlist** of permitted template names in your application code:
   ```go
   allowedTemplates := map[string]bool{
       "home.html": true,
       "about.html": true,
   }
   if !allowedTemplates[templateName] {
       return errors.New("template not allowed")
   }
   ```
4. **Use a loader confined to a directory**, such as `pongo2.NewFSLoader(root.FS())` with an `os.Root` (see "Custom Loaders for Real Security" above)

### Denial of Service

**Risk**: Complex templates, deep recursion, or large contexts could exhaust resources.

**Mitigation**:
1. Nested macro calls and includes are automatically limited to 1000 levels
2. Bound steps, output and value sizes of each render with `SetLimits` (see "Resource Limits" above)
3. Limit context data size
4. Use template caching (`FromCache`)
