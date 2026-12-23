package pongo2

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math"
	"os"
	"strings"
	"sync"
	"sync/atomic"
)

// TemplateLoader allows to implement a virtual file system.
type TemplateLoader interface {
	// Abs calculates the path to a given template. Whenever a path must be resolved
	// due to an import from another template, the base equals the parent template's path.
	Abs(base, name string) string

	// Get returns an io.Reader where the template's content can be read from.
	Get(path string) (io.Reader, error)
}

// TemplateSet allows you to create your own group of templates with their own
// global context (which is shared among all members of the set) and their own
// configuration.
// It's useful for a separation of different kind of templates
// (e. g. web templates vs. mail templates).
type TemplateSet struct {
	name    string
	loaders []TemplateLoader

	// Globals will be provided to all templates created within this template set
	Globals Context

	// If debug is true (default false), ExecutionContext.Logf() will work and output
	// to STDOUT. Furthermore, FromCache() won't cache the templates.
	// Make sure to synchronize the access to it in case you're changing this
	// variable during program execution (and template compilation/execution).
	Debug bool

	// autoescape controls whether template output is automatically HTML-escaped.
	// When true (default), string output will be escaped for safety.
	autoescape atomic.Bool

	// Options allow you to change the behavior of template-engine.
	// You can change the options before calling the Execute method.
	Options *Options

	// configMu synchronizes registries, loaders, sandbox bans, and limits.
	configMu sync.RWMutex

	// Per-set tag and filter registries (lazily initialized under configMu)
	tags               map[string]*tag
	filters            map[string]FilterFunction
	customEscape       atomic.Pointer[FilterFunction]
	replacedFilters    map[string]bool
	hasReplacedFilters atomic.Bool
	initOnce           sync.Once

	// Sandbox features
	// - Disallow access to specific tags and/or filters (using BanTag() and BanFilter())
	//
	// For efficiency reasons you can ban tags/filters only *before* you have
	// added your first template to the set (restrictions are statically checked).
	// After you added one, it's not possible anymore (for your personal security).
	firstTemplateCreated atomic.Bool
	bannedTags           map[string]bool
	bannedFilters        map[string]bool
	methodCallsBanned    atomic.Bool
	limits               Limits

	// Template cache (for FromCache()), keyed by cacheKey()
	templateCache      map[string]*Template
	templateCacheGen   uint64
	templateCacheMutex sync.RWMutex
}

// NewSet can be used to create sets with different kind of templates
// (e. g. web from mail templates), with different globals or
// other configurations.
func NewSet(name string, loaders ...TemplateLoader) *TemplateSet {
	if len(loaders) == 0 {
		panic(fmt.Errorf("at least one template loader must be specified"))
	}
	for i, loader := range loaders {
		if loader == nil {
			panic(fmt.Errorf("loader at index %d is nil", i))
		}
	}

	set := &TemplateSet{
		name:    name,
		loaders: loaders,
		Globals: make(Context),
		// tags and filters are lazily initialized via initOnce
		bannedTags:    make(map[string]bool),
		bannedFilters: make(map[string]bool),
		templateCache: make(map[string]*Template),
		Options:       newOptions(),
	}
	set.autoescape.Store(true)
	return set
}

// AddLoader appends loaders that are tried after the set's existing loaders.
func (set *TemplateSet) AddLoader(loaders ...TemplateLoader) {
	for i, loader := range loaders {
		if loader == nil {
			panic(fmt.Errorf("loader at index %d is nil", i))
		}
	}
	set.configMu.Lock()
	next := make([]TemplateLoader, len(set.loaders)+len(loaders))
	copy(next, set.loaders)
	copy(next[len(set.loaders):], loaders)
	set.loaders = next
	set.configMu.Unlock()

	// Loader list changes alter cache keys (1 vs N loaders) and resolution order.
	set.CleanCache()
}

func (set *TemplateSet) getLoaders() []TemplateLoader {
	set.configMu.RLock()
	loaders := set.loaders
	set.configMu.RUnlock()
	return loaders
}

func (set *TemplateSet) getAutoescape() bool {
	return set.autoescape.Load()
}

func (set *TemplateSet) getCustomEscape() FilterFunction {
	if fn := set.customEscape.Load(); fn != nil {
		return *fn
	}
	return nil
}

func (set *TemplateSet) getLimits() Limits {
	set.configMu.RLock()
	l := set.limits
	set.configMu.RUnlock()
	return l
}

func (set *TemplateSet) isTagBanned(name string) bool {
	set.configMu.RLock()
	banned := set.bannedTags[name]
	set.configMu.RUnlock()
	return banned
}

func (set *TemplateSet) getTag(name string) (*tag, bool) {
	set.initOnce.Do(set.initBuiltins)
	set.configMu.RLock()
	t, ok := set.tags[name]
	set.configMu.RUnlock()
	return t, ok
}

func (set *TemplateSet) isFilterBanned(name string) bool {
	set.configMu.RLock()
	banned := set.bannedFilters[name]
	set.configMu.RUnlock()
	return banned
}

func (set *TemplateSet) getFilter(name string) (FilterFunction, bool) {
	set.initOnce.Do(set.initBuiltins)
	set.configMu.RLock()
	fn, ok := set.filters[name]
	set.configMu.RUnlock()
	return fn, ok
}

// initBuiltins copies the builtin tags and filters into this template set.
// This is called lazily via initOnce to ensure builtinTags and builtinFilters
// have been populated by init() functions before copying.
func (set *TemplateSet) initBuiltins() {
	set.tags = copyTags(builtinTags)
	set.filters = copyFilters(builtinFilters)
}

func (set *TemplateSet) resolveFilename(tpl *Template, path string) string {
	loaders := set.getLoaders()
	return set.resolveFilenameForLoader(loaders[0], tpl, path)
}

func (set *TemplateSet) resolveFilenameForLoader(loader TemplateLoader, tpl *Template, path string) string {
	name := ""
	if tpl != nil && tpl.isTplString {
		return path
	}
	if tpl != nil {
		name = tpl.name
	}

	return loader.Abs(name, path)
}

// BanTag bans a specific tag for this template set. See more in the documentation for TemplateSet.
func (set *TemplateSet) BanTag(name string) error {
	set.initOnce.Do(set.initBuiltins)
	set.configMu.Lock()
	defer set.configMu.Unlock()

	if _, has := set.tags[name]; !has {
		return fmt.Errorf("tag '%s' not found", name)
	}
	if set.firstTemplateCreated.Load() {
		return errors.New("you cannot ban any tags after you've added your first template to your template set")
	}
	if _, has := set.bannedTags[name]; has {
		return fmt.Errorf("tag '%s' is already banned", name)
	}
	set.bannedTags[name] = true

	return nil
}

// BanFilter bans a specific filter for this template set. See more in the documentation for TemplateSet.
func (set *TemplateSet) BanFilter(name string) error {
	set.initOnce.Do(set.initBuiltins)
	set.configMu.Lock()
	defer set.configMu.Unlock()

	if _, has := set.filters[name]; !has {
		return fmt.Errorf("filter '%s' not found", name)
	}
	if set.firstTemplateCreated.Load() {
		return errors.New("you cannot ban any filters after you've added your first template to your template set")
	}
	if _, has := set.bannedFilters[name]; has {
		return fmt.Errorf("filter '%s' is already banned", name)
	}
	set.bannedFilters[name] = true
	// "e" is an alias of "escape"; banning either bans both.
	switch name {
	case "escape":
		set.bannedFilters["e"] = true
	case "e":
		set.bannedFilters["escape"] = true
	}

	return nil
}

// BanMethodCalls bans calling methods of context values, with or without
// parentheses, in this template set; fields, functions put into the context
// and conversions such as String() for output stay usable. Like BanTag, it
// must be called before the first template.
func (set *TemplateSet) BanMethodCalls() error {
	set.configMu.Lock()
	defer set.configMu.Unlock()

	if set.firstTemplateCreated.Load() {
		return errors.New("you cannot ban method calls after you've added your first template to your template set")
	}
	set.methodCallsBanned.Store(true)
	return nil
}

// RegisterFilter registers a new filter for this template set.
func (set *TemplateSet) RegisterFilter(name string, fn FilterFunction) error {
	set.initOnce.Do(set.initBuiltins)
	set.configMu.Lock()
	defer set.configMu.Unlock()

	if _, existing := set.filters[name]; existing {
		return fmt.Errorf("filter with name '%s' is already registered", name)
	}
	if fn == nil {
		return errors.New("filter function must not be nil")
	}
	set.filters[name] = fn
	return nil
}

// SetAutoescape sets whether templates of this set escape output by default.
func (set *TemplateSet) SetAutoescape(v bool) {
	set.autoescape.Store(v)
}

// ReplaceFilter replaces an already registered filter in this template set.
// Use this function with caution since it allows you to change existing filter behaviour.
func (set *TemplateSet) ReplaceFilter(name string, fn FilterFunction) error {
	set.initOnce.Do(set.initBuiltins)
	set.configMu.Lock()
	defer set.configMu.Unlock()

	if _, existing := set.filters[name]; !existing {
		return fmt.Errorf("filter with name '%s' does not exist (therefore cannot be overridden)", name)
	}
	if fn == nil {
		return errors.New("filter function must not be nil")
	}
	set.filters[name] = fn
	if set.replacedFilters == nil {
		set.replacedFilters = make(map[string]bool)
	}
	set.replacedFilters[name] = true
	if name == "escape" || name == "e" {
		fnCopy := fn
		set.customEscape.Store(&fnCopy)
		// Keep the "escape" and "e" aliases in sync.
		set.filters["escape"] = fn
		set.filters["e"] = fn
		set.replacedFilters["escape"] = true
		set.replacedFilters["e"] = true
	}
	set.hasReplacedFilters.Store(true)
	return nil
}

func (set *TemplateSet) isFilterReplaced(name string) bool {
	if !set.hasReplacedFilters.Load() {
		return false
	}
	set.configMu.RLock()
	replaced := set.replacedFilters[name]
	set.configMu.RUnlock()
	return replaced
}

// RegisterTag registers a new tag for this template set.
func (set *TemplateSet) RegisterTag(name string, parserFn TagParser) error {
	set.initOnce.Do(set.initBuiltins)
	set.configMu.Lock()
	defer set.configMu.Unlock()

	if _, existing := set.tags[name]; existing {
		return fmt.Errorf("tag with name '%s' is already registered", name)
	}
	if parserFn == nil {
		return errors.New("tag parser must not be nil")
	}
	set.tags[name] = &tag{
		name:   name,
		parser: parserFn,
	}
	return nil
}

// ReplaceTag replaces an already registered tag in this template set.
// Use this function with caution since it allows you to change existing tag behaviour.
func (set *TemplateSet) ReplaceTag(name string, parserFn TagParser) error {
	set.initOnce.Do(set.initBuiltins)
	set.configMu.Lock()
	defer set.configMu.Unlock()

	if _, existing := set.tags[name]; !existing {
		return fmt.Errorf("tag with name '%s' does not exist (therefore cannot be overridden)", name)
	}
	if parserFn == nil {
		return errors.New("tag parser must not be nil")
	}
	set.tags[name] = &tag{
		name:   name,
		parser: parserFn,
	}
	return nil
}

// FilterExists returns true if the given filter is registered in this template set.
// This checks the set's filter registry, which initially contains copies of all builtin filters
// plus any filters registered via RegisterFilter.
func (set *TemplateSet) FilterExists(name string) bool {
	_, existing := set.getFilter(name)
	return existing
}

// TagExists returns true if the given tag is registered in this template set.
// This checks the set's tag registry, which initially contains copies of all builtin tags
// plus any tags registered via RegisterTag.
func (set *TemplateSet) TagExists(name string) bool {
	_, existing := set.getTag(name)
	return existing
}

// ApplyFilter applies a filter registered in this template set to a given value
// using the given parameters. Returns a *pongo2.Value or an error.
// This is useful for applying set-specific filters, including any custom filters
// registered with RegisterFilter or replaced with ReplaceFilter.
func (set *TemplateSet) ApplyFilter(name string, value *Value, param *Value) (*Value, error) {
	fn, existing := set.getFilter(name)
	if !existing {
		return nil, &Error{
			Sender:    "applyfilter",
			OrigError: fmt.Errorf("filter with name '%s' not found", name),
		}
	}

	if value == nil {
		value = valueNil
	}
	if param == nil {
		param = valueNil
	}

	return fn(value, param)
}

// MustApplyFilter behaves like ApplyFilter, but panics on an error.
// This uses the template set's filter registry.
func (set *TemplateSet) MustApplyFilter(name string, value *Value, param *Value) *Value {
	val, err := set.ApplyFilter(name, value, param)
	if err != nil {
		panic(err)
	}
	return val
}

// resolveTemplate opens path through the first loader that resolves it relative to tpl.
func (set *TemplateSet) resolveTemplate(tpl *Template, path string) (name string, loader TemplateLoader, fd io.Reader, err error) {
	if tpl != nil && tpl.isTplString {
		// A template from a string has no path to resolve against, but path
		// must still pass through each loader's Abs before reaching its Get.
		tpl = nil
	}

	// iterate over loaders until we appear to have a valid template
	var lastErr, nonMissingErr error
	for _, loader = range set.getLoaders() {
		name = set.resolveFilenameForLoader(loader, tpl, path)
		fd, err = loader.Get(name)
		if err == nil {
			return
		}
		if nonMissingErr == nil && isNonMissingOpenError(err) {
			nonMissingErr = err
		}
		lastErr = err
	}

	if nonMissingErr != nil {
		return path, nil, nil, fmt.Errorf("unable to resolve template: %w", nonMissingErr)
	}
	if lastErr != nil {
		return path, nil, nil, fmt.Errorf("unable to resolve template: %w", lastErr)
	}
	return path, nil, nil, fmt.Errorf("unable to resolve template")
}

// isNonMissingOpenError reports whether err is a concrete filesystem error other
// than a missing or invalid path (such as permission denied or a symlink loop),
// which if_exists must not silently suppress.
func isNonMissingOpenError(err error) bool {
	if errors.Is(err, fs.ErrPermission) {
		return true
	}
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, fs.ErrInvalid)
	}
	return false
}

// cacheKey returns the template cache key of filename: the paths all loaders
// resolve it to, so names share a key exactly if they load the same template.
func (set *TemplateSet) cacheKey(filename string) string {
	key, _ := set.cacheKeyAndPaths(set.getLoaders(), filename)
	return key
}

// cacheKeyForBase returns the canonical cache key of filename resolved relative
// to base across all loaders (clearing base when it is a string template,
// matching resolveTemplate).
func (set *TemplateSet) cacheKeyForBase(base *Template, filename string) string {
	if base != nil && base.isTplString {
		base = nil
	}
	loaders := set.getLoaders()
	if len(loaders) == 1 {
		return set.resolveFilenameForLoader(loaders[0], base, filename)
	}
	paths := make([]string, len(loaders))
	for i, loader := range loaders {
		paths[i] = set.resolveFilenameForLoader(loader, base, filename)
	}
	return strings.Join(paths, "\x00")
}

// cacheKeyAndPaths resolves filename once across loaders and returns both the
// composite cache key and the exact per-loader paths so FromCache compiles the
// same paths it keys the cache by.
func (set *TemplateSet) cacheKeyAndPaths(loaders []TemplateLoader, filename string) (string, []string) {
	paths := make([]string, len(loaders))
	for i, loader := range loaders {
		paths[i] = set.resolveFilenameForLoader(loader, nil, filename)
	}
	if len(paths) == 1 {
		return paths[0], paths
	}
	return strings.Join(paths, "\x00"), paths
}

// fromResolvedPaths opens and compiles filename using the pre-resolved loader
// slice and paths computed by cacheKeyAndPaths.
func (set *TemplateSet) fromResolvedPaths(loaders []TemplateLoader, paths []string, filename string) (*Template, error) {
	var lastErr, nonMissingErr error
	for i, loader := range loaders {
		fd, err := loader.Get(paths[i])
		if err == nil {
			return set.parseTemplateFile(set.errorFilename(nil, filename), paths[i], loader, fd, nil)
		}
		if nonMissingErr == nil && isNonMissingOpenError(err) {
			nonMissingErr = err
		}
		lastErr = err
	}
	resolveErr := fmt.Errorf("unable to resolve template")
	if nonMissingErr != nil {
		resolveErr = fmt.Errorf("unable to resolve template: %w", nonMissingErr)
	} else if lastErr != nil {
		resolveErr = fmt.Errorf("unable to resolve template: %w", lastErr)
	}
	return nil, &Error{
		Filename:  set.errorFilename(nil, filename),
		Sender:    "fromfile",
		OrigError: resolveErr,
	}
}

// CleanCache cleans the template cache. If filenames is not empty,
// it will remove the template caches of those filenames.
// Or it will empty the whole template cache. It is thread-safe.
func (set *TemplateSet) CleanCache(filenames ...string) {
	set.templateCacheMutex.Lock()
	defer set.templateCacheMutex.Unlock()

	set.templateCacheGen++
	if len(filenames) == 0 {
		set.templateCache = make(map[string]*Template, len(set.templateCache))
	}

	for _, filename := range filenames {
		delete(set.templateCache, set.cacheKey(filename))
	}
}

// FromCache is a convenient method to cache templates. It is thread-safe
// and will only compile the template associated with a filename once.
// If TemplateSet.Debug is true (for example during development phase),
// FromCache() will not cache the template and instead recompile it on any
// call (to make changes to a template live instantaneously).
func (set *TemplateSet) FromCache(filename string) (*Template, error) {
	if set.Debug {
		// Recompile on any request
		return set.FromFile(filename)
	}
	// Capture the cache generation before resolving keys or reading templates so
	// concurrent CleanCache/AddLoader invalidations prevent stale inserts.
	set.templateCacheMutex.RLock()
	gen := set.templateCacheGen
	set.templateCacheMutex.RUnlock()

	loaders := set.getLoaders()
	key, paths := set.cacheKeyAndPaths(loaders, filename)

	set.templateCacheMutex.RLock()
	var tpl *Template
	var has bool
	if set.templateCacheGen == gen {
		tpl, has = set.templateCache[key]
	}
	set.templateCacheMutex.RUnlock()
	if has {
		return tpl, nil
	}

	// Compile outside templateCacheMutex using the exact pre-resolved paths so
	// re-entrant FromCache/CleanCache cannot deadlock and concurrent SetBaseDir
	// calls cannot cache another directory's template under key.
	tpl, err := set.fromResolvedPaths(loaders, paths, filename)
	if err != nil {
		return nil, err
	}

	set.templateCacheMutex.Lock()
	defer set.templateCacheMutex.Unlock()
	if set.templateCacheGen != gen {
		return tpl, nil
	}
	if existing, ok := set.templateCache[key]; ok {
		return existing, nil
	}
	set.templateCache[key] = tpl
	return tpl, nil
}

// FromString loads a template from string and returns a Template instance.
func (set *TemplateSet) FromString(tpl string) (*Template, error) {
	return newTemplateString(set, []byte(tpl))
}

// FromBytes loads a template from bytes and returns a Template instance.
func (set *TemplateSet) FromBytes(tpl []byte) (*Template, error) {
	return newTemplateString(set, tpl)
}

// FromFile loads a template from a filename and returns a Template instance.
func (set *TemplateSet) FromFile(filename string) (*Template, error) {
	return set.fromFileRelative(nil, filename)
}

// fromFileRelative loads the template filename, which every loader resolves
// relative to the template base (nil for none).
func (set *TemplateSet) fromFileRelative(base *Template, filename string) (*Template, error) {
	resolvedName, loader, fd, err := set.openTemplateFile(base, filename)
	if err != nil {
		return nil, err
	}
	return set.parseTemplateFile(set.errorFilename(base, filename), resolvedName, loader, fd, nil)
}

// fromFileLoadedBy loads the template filename for a tag of tpl while tpl is
// parsed: relative to tpl, rejecting files already being parsed in its chain
// of loading templates (cyclic extends, import or ssi) and chains deeper than
// maxLoadDepth. When shareable is true (for immutable import/ssi sub-templates),
// already-parsed templates from the same compilation are reused to avoid
// exponential diamond-DAG re-parsing.
func (set *TemplateSet) fromFileLoadedBy(tpl *Template, filename string, shareable bool) (*Template, error) {
	errorFilename := set.errorFilename(tpl, filename)
	if tpl.loadDepth() >= maxLoadDepth {
		return nil, &Error{
			Template:  tpl,
			Filename:  tpl.name,
			Sender:    "parser",
			OrigError: fmt.Errorf("maximum template load depth reached (max is %d)", maxLoadDepth),
		}
	}
	resolvedName, loader, fd, err := set.openTemplateFile(tpl, filename)
	if err != nil {
		return nil, err
	}
	if tpl.isLoading(resolvedName) {
		_ = closeTemplateFile(fd) // the cycle is the error to report
		return nil, &Error{
			Template:  tpl,
			Filename:  tpl.name,
			Sender:    "parser",
			OrigError: fmt.Errorf("template cycle detected: '%s' is already being parsed", resolvedName),
		}
	}
	if shareable && tpl.compile != nil {
		if cached, ok := tpl.compile.parsed[resolvedName]; ok {
			_ = closeTemplateFile(fd)
			return cached, nil
		}
	}
	sub, err := set.parseTemplateFileFor(errorFilename, resolvedName, loader, fd, tpl, !shareable)
	if err != nil {
		return nil, err
	}
	if shareable && tpl.compile != nil {
		tpl.compile.parsed[resolvedName] = sub
	}
	return sub, nil
}

// openTemplateFile opens the template filename through the first loader that
// resolves it relative to the template base (nil for none).
func (set *TemplateSet) openTemplateFile(base *Template, filename string) (string, TemplateLoader, io.Reader, error) {
	resolvedName, loader, fd, err := set.resolveTemplate(base, filename)
	if err != nil {
		return "", nil, nil, &Error{
			Filename:  set.errorFilename(base, filename),
			Sender:    "fromfile",
			OrigError: err,
		}
	}
	return resolvedName, loader, fd, nil
}

// errorFilename returns the name errors report for filename: its path as the
// first loader resolves it relative to base, or filename itself without base.
func (set *TemplateSet) errorFilename(base *Template, filename string) string {
	if base == nil {
		return filename
	}
	return set.resolveFilename(base, filename)
}

// parseSourceMultiplier caps cumulative parsed template source bytes relative
// to Limits.MaxOutputBytes so templates with normal tag markup fit while huge
// unrendered files cannot bypass parse-time memory bounds.
const parseSourceMultiplier = 8

// parseSourceByteBudget returns how many bytes of template sources one
// compilation may read (0 for no limit).
func (set *TemplateSet) parseSourceByteBudget() int {
	maxOut := set.getLimits().MaxOutputBytes
	if maxOut <= 0 {
		return 0
	}
	if maxOut > math.MaxInt/parseSourceMultiplier {
		return math.MaxInt
	}
	return maxOut * parseSourceMultiplier
}

// parseTemplateFile reads and closes fd and parses it as the template
// resolvedName loaded by the template loadedBy (nil for none), reporting
// errors for filename.
func (set *TemplateSet) parseTemplateFile(filename, resolvedName string, loader TemplateLoader, fd io.Reader, loadedBy *Template) (*Template, error) {
	return set.parseTemplateFileFor(filename, resolvedName, loader, fd, loadedBy, false)
}

// parseTemplateFileFor behaves like parseTemplateFile; extendsParent marks the
// parent of an {% extends %} tag.
func (set *TemplateSet) parseTemplateFileFor(filename, resolvedName string, loader TemplateLoader, fd io.Reader, loadedBy *Template, extendsParent bool) (*Template, error) {
	return set.compileTemplateFile(filename, fd, loadedBy.loadingRender(), templateSource{name: resolvedName, loadedBy: loadedBy, extendsParent: extendsParent, loader: loader})
}

// parseTemplateFileInRender behaves like parseTemplateFile but counts the
// template and all templates it loads against the limits of the render ctx.
func (set *TemplateSet) parseTemplateFileInRender(filename, resolvedName string, loader TemplateLoader, fd io.Reader, ctx *ExecutionContext) (*Template, error) {
	return set.compileTemplateFile(filename, fd, ctx, templateSource{name: resolvedName, loader: loader})
}

// compileTemplateFile reads and closes fd and compiles it as the source ts,
// within the source budget of the compilation and the parse budget of the
// render ctx if it is not nil.
func (set *TemplateSet) compileTemplateFile(filename string, fd io.Reader, ctx *ExecutionContext, ts templateSource) (*Template, error) {
	// limit is the limit that maxBytes, the most bytes left to read, results from.
	limit, maxBytes := set.parseSourceByteBudget(), -1
	if limit > 0 && (ctx == nil || ts.loadedBy != nil) {
		maxBytes = limit
		if ts.loadedBy != nil && ts.loadedBy.compile != nil {
			maxBytes = max(0, limit-ts.loadedBy.compile.srcBytes)
		}
	}
	if ctx != nil {
		budget, err := ctx.parseBudget()
		if err != nil {
			_ = closeTemplateFile(fd) // the exceeded limit is the error to report
			return nil, err
		}
		if budget > 0 && (maxBytes < 0 || budget < maxBytes) {
			limit, maxBytes = budget, budget
		}
	}
	buf, err := readTemplateFile(fd, maxBytes)
	if err == nil && maxBytes >= 0 && len(buf) > maxBytes {
		err = fmt.Errorf("render limit exceeded: template source larger than %d bytes", limit)
	}
	if err != nil {
		return nil, &Error{
			Filename:  filename,
			Sender:    "fromfile",
			OrigError: err,
		}
	}
	if ctx != nil {
		ctx.render.lazyParsedBytes += len(buf)
	}
	if ts.loadedBy != nil && ts.loadedBy.compile != nil {
		ts.loadedBy.compile.srcBytes += len(buf)
	}
	ts.src = buf
	ts.render = ctx
	return newTemplate(set, ts)
}

// readTemplateFile reads and closes fd, stopping one byte after maxBytes (-1
// for no limit).
func readTemplateFile(fd io.Reader, maxBytes int) ([]byte, error) {
	reader := fd
	if maxBytes >= 0 && maxBytes < math.MaxInt {
		reader = io.LimitReader(fd, int64(maxBytes)+1)
	}
	buf, err := io.ReadAll(reader)
	if closeErr := closeTemplateFile(fd); closeErr != nil && err == nil {
		err = closeErr
	}
	return buf, err
}

// closeTemplateFile closes fd if the loader returned an io.Closer.
func closeTemplateFile(fd io.Reader) error {
	if closer, ok := fd.(io.Closer); ok {
		if err := closer.Close(); err != nil {
			return fmt.Errorf("close template: %w", err)
		}
	}
	return nil
}

// RenderTemplateString is a shortcut and renders a template string directly.
func (set *TemplateSet) RenderTemplateString(s string, ctx Context) (string, error) {
	tpl, err := set.FromString(s)
	if err != nil {
		return "", err
	}
	return tpl.Execute(ctx)
}

// RenderTemplateBytes is a shortcut and renders template bytes directly.
func (set *TemplateSet) RenderTemplateBytes(b []byte, ctx Context) (string, error) {
	tpl, err := set.FromBytes(b)
	if err != nil {
		return "", err
	}
	return tpl.Execute(ctx)
}

// RenderTemplateFile is a shortcut and renders a template file directly.
func (set *TemplateSet) RenderTemplateFile(fn string, ctx Context) (string, error) {
	tpl, err := set.FromFile(fn)
	if err != nil {
		return "", err
	}
	return tpl.Execute(ctx)
}

func (set *TemplateSet) logf(format string, args ...any) {
	if set.Debug {
		logger.Printf("[template set: %s] "+format, append([]any{set.name}, args...)...)
	}
}

// Logging function (internally used)
func logf(format string, items ...any) {
	if debug {
		logger.Printf(format, items...)
	}
}

var (
	debug  bool // internal debugging
	logger = log.New(os.Stdout, "[pongo2] ", log.LstdFlags|log.Lshortfile)

	// DefaultLoader allows the default un-sandboxed access to the local file
	// system and is being used by the DefaultSet.
	DefaultLoader = MustNewLocalFileSystemLoader("")

	// DefaultSet is a set created for you for convenience reasons.
	DefaultSet = NewSet("default", DefaultLoader)

	// FromString loads a template from string and returns a Template instance.
	// This is a convenience function that delegates to DefaultSet.FromString.
	FromString = DefaultSet.FromString

	// FromBytes loads a template from bytes and returns a Template instance.
	// This is a convenience function that delegates to DefaultSet.FromBytes.
	FromBytes = DefaultSet.FromBytes

	// FromFile loads a template from a filename and returns a Template instance.
	// This is a convenience function that delegates to DefaultSet.FromFile.
	FromFile = DefaultSet.FromFile

	// FromCache is a convenient method to cache templates. It is thread-safe
	// and will only compile the template associated with a filename once.
	// This is a convenience function that delegates to DefaultSet.FromCache.
	FromCache = DefaultSet.FromCache

	// RenderTemplateString is a shortcut and renders a template string directly.
	// This is a convenience function that delegates to DefaultSet.RenderTemplateString.
	RenderTemplateString = DefaultSet.RenderTemplateString

	// RenderTemplateFile is a shortcut and renders a template file directly.
	// This is a convenience function that delegates to DefaultSet.RenderTemplateFile.
	RenderTemplateFile = DefaultSet.RenderTemplateFile

	// RegisterFilter registers a new filter for the DefaultSet.
	// Returns an error if a filter with the same name already exists.
	RegisterFilter = DefaultSet.RegisterFilter

	// ReplaceFilter replaces an existing filter in the DefaultSet.
	// Use with caution since it changes existing filter behaviour.
	ReplaceFilter = DefaultSet.ReplaceFilter

	// RegisterTag registers a new tag for the DefaultSet.
	// Returns an error if a tag with the same name already exists.
	RegisterTag = DefaultSet.RegisterTag

	// ReplaceTag replaces an existing tag in the DefaultSet.
	// Use with caution since it changes existing tag behaviour.
	ReplaceTag = DefaultSet.ReplaceTag

	// Globals is the global context for the DefaultSet.
	// Variables added here will be available to all templates in the DefaultSet.
	Globals = DefaultSet.Globals

	// SetAutoescape configures the default autoescaping behavior for the DefaultSet.
	// When enabled (true), template output will be automatically HTML-escaped for safety.
	SetAutoescape = DefaultSet.SetAutoescape
)
