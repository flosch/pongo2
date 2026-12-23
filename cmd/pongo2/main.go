package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/flosch/pongo2/cmd/pongo2/internal/fix"

	"github.com/flosch/pongo2/v8"
)

// usage introduces the flag list printed for -h and invalid arguments.
const usage = `Usage: pongo2 [flags] <template|-> [data...]
       pongo2 fix [flags] <path|-> [path...]

Renders a pongo2 template to stdout. "-" reads the template or one data file
from stdin. Data files are JSON, YAML, TOML, XML or env files; they are merged
in order, and -D values are applied last.
Use "pongo2 -- fix" to render a template file literally named "fix".

Subcommands:
  fix   Upgrade pongo2 v6 templates to v8 (run "pongo2 fix -h" for flags)

Flags:
`

// sandboxTags are the tags -sandbox bans because they read files, unless -root confines them.
var sandboxTags = []string{"include", "import", "ssi", "extends"}

// sandboxLimits are the render limits -sandbox sets for the limit flags not given explicitly.
var sandboxLimits = pongo2.Limits{MaxSteps: 1_000_000, MaxOutputBytes: 16 << 20, MaxValueBytes: 1 << 20}

// errUsage reports invalid arguments after the flag set has printed the usage.
var errUsage = errors.New("invalid usage")

// errChangesNeeded reports that pongo2 fix -check found templates needing updates.
var errChangesNeeded = errors.New("changes needed")

// config holds the parsed command-line flags.
type config struct {
	format         string
	defines        stringList
	outfile        string
	autoescape     bool
	trimBlocks     bool
	lstripBlocks   bool
	banTags        stringList
	banFilters     stringList
	banMethodCalls bool
	limits         pongo2.Limits
	sandbox        bool
	root           string
}

// stringList collects the values of a repeatable flag.
type stringList []string

// String returns the collected values separated by commas.
func (l *stringList) String() string { return strings.Join(*l, ",") }

// Set appends one flag value.
func (l *stringList) Set(v string) error {
	*l = append(*l, v)
	return nil
}

// main runs the command and exits with the status exitCode picks.
func main() {
	os.Exit(exitCode(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr), os.Stderr))
}

// exitCode returns 0 on success and for -h/help, 2 for invalid usage, 3 when
// pongo2 fix -check finds templates needing changes, and 1 for other errors,
// which it prints to stderr with a "pongo2:" prefix.
func exitCode(err error, stderr io.Writer) int {
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return 0
	case errors.Is(err, errUsage):
		return 2
	case errors.Is(err, errChangesNeeded):
		return 3
	default:
		_, _ = fmt.Fprintln(fix.VisibleWriter(stderr), "pongo2:", err)
		return 1
	}
}

// run dispatches subcommands by literal args[0] before flag parsing and runs
// template render mode for all other invocations.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	stderr = fix.VisibleWriter(stderr)
	if len(args) > 0 {
		switch args[0] {
		case "fix":
			return runFix(args[1:], stdin, stdout, stderr)
		case "help":
			return runHelp(args[1:], stderr)
		}
	}
	return runRender(args, stdin, stdout, stderr)
}

// runHelp prints usage for the root command or a supported subcommand to stderr.
func runHelp(args []string, stderr io.Writer) error {
	switch {
	case len(args) == 0:
		printRenderUsage(stderr)
		return flag.ErrHelp
	case len(args) == 1 && args[0] == "fix":
		printFixUsage(stderr)
		return flag.ErrHelp
	default:
		_, _ = fmt.Fprintf(stderr, "unknown help topic %q\n\n", strings.Join(args, " "))
		printRenderUsage(stderr)
		return errUsage
	}
}

// newRenderFlagSet builds the FlagSet for template render mode.
func newRenderFlagSet(cfg *config, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("pongo2", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprint(fs.Output(), usage)
		fs.PrintDefaults()
	}
	formatHelp := "data `format`: auto, " + strings.Join(formatNames(), ", ")
	fs.StringVar(&cfg.format, "format", "auto", formatHelp)
	fs.StringVar(&cfg.format, "f", "auto", "shorthand for -format")
	fs.Var(&cfg.defines, "D", "set a variable as `key=value`; repeatable, dots in the key nest")
	fs.StringVar(&cfg.outfile, "o", "", "write the output to `file` instead of stdout")
	fs.BoolVar(&cfg.autoescape, "autoescape", false, "HTML-escape values; -autoescape=false turns it off again")
	fs.BoolVar(&cfg.trimBlocks, "trim-blocks", false, "remove the first newline after a tag")
	fs.BoolVar(&cfg.lstripBlocks, "lstrip-blocks", false, "strip spaces and tabs in front of a tag")
	fs.Var(&cfg.banTags, "ban-tag", "refuse templates that use the `tag`; repeatable or comma-separated")
	fs.Var(&cfg.banFilters, "ban-filter", "refuse templates that use the `filter`; repeatable or comma-separated")
	fs.BoolVar(&cfg.banMethodCalls, "ban-method-calls", false, "refuse calls to methods of values, such as times")
	fs.IntVar(&cfg.limits.MaxSteps, "max-steps", 0, "stop after `n` nodes and loop iterations; 0: no limit")
	fs.IntVar(&cfg.limits.MaxOutputBytes, "max-output-bytes", 0, "stop after `n` bytes of output; 0: no limit")
	fs.IntVar(&cfg.limits.MaxValueBytes, "max-value-bytes", 0, "stop when a template creates a string or list over `n` bytes; 0: no limit")
	fs.StringVar(&cfg.root, "root", "", "load templates only from `dir`: the template and the files it includes are names inside dir")
	fs.BoolVar(&cfg.sandbox, "sandbox", false, fmt.Sprintf("restrict untrusted templates: ban the %s tags unless -root confines them,\n"+
		"ban method calls, and limit renders to %d steps, %d MiB of output and %d MiB per value;\n"+
		"with -autoescape, also ban the autoescape tag and the safe and safeseq filters;\n"+
		"flags given explicitly win",
		strings.Join(sandboxTags, ", "), sandboxLimits.MaxSteps, sandboxLimits.MaxOutputBytes>>20, sandboxLimits.MaxValueBytes>>20))
	return fs
}

// printRenderUsage writes the root command usage and flags to stderr.
func printRenderUsage(stderr io.Writer) {
	var cfg config
	newRenderFlagSet(&cfg, stderr).Usage()
}

// runRender renders the template and data named in args and writes the result.
func runRender(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	var cfg config
	fs := newRenderFlagSet(&cfg, stderr)

	positional, err := parseArgs(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		return err
	}
	if err != nil {
		return errUsage
	}
	if len(positional) == 0 {
		fs.Usage()
		return errUsage
	}
	if cfg.root == "" && isFlagSet(fs, "root") {
		return errors.New("-root: the directory must not be empty")
	}
	if cfg.sandbox {
		applySandbox(fs, &cfg)
	}
	if err := checkArgs(cfg.format, positional); err != nil {
		return err
	}

	data, err := loadData(positional[1:], cfg.format, stdin)
	if err != nil {
		return err
	}
	if err := applyDefines(data, cfg.defines); err != nil {
		return err
	}
	var root *os.Root
	if cfg.root != "" {
		if root, err = os.OpenRoot(cfg.root); err != nil {
			return fmt.Errorf("-root: %w", err)
		}
		defer func() { _ = root.Close() }()
	}
	set, err := newTemplateSet(root, cfg)
	if err != nil {
		return err
	}
	tpl, err := loadTemplate(set, positional[0], stdin)
	if err != nil {
		return err
	}
	out, err := tpl.ExecuteBytes(pongo2.Context(data))
	if err != nil {
		return fmt.Errorf("render template: %w", err)
	}
	return writeOutput(cfg.outfile, out, stdout)
}

// parseArgs parses flags placed before, between or after the positional
// arguments and returns the positional ones; all arguments after "--" are positional.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, fmt.Errorf("parse arguments: %w", err)
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return positional, nil
		}
		if n := len(args) - len(rest); n > 0 && stoppedAtTerminator(fs, args[:n]) {
			return append(positional, rest...), nil
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
}

// stoppedAtTerminator reports whether fs.Parse stopped at a standalone "--"
// flag terminator rather than consuming "--" as the value of a preceding flag.
func stoppedAtTerminator(fs *flag.FlagSet, consumed []string) bool {
	type boolFlag interface {
		IsBoolFlag() bool
	}
	for i := 0; i < len(consumed); i++ {
		arg := consumed[i]
		if arg == "--" {
			return i == len(consumed)-1
		}
		if len(arg) < 2 || arg[0] != '-' {
			return false
		}
		name := arg[1:]
		if name[0] == '-' {
			name = name[1:]
		}
		if strings.Contains(name, "=") {
			continue
		}
		f := fs.Lookup(name)
		if f == nil {
			return false
		}
		if bf, ok := f.Value.(boolFlag); ok && bf.IsBoolFlag() {
			continue
		}
		// Non-boolean flag without '=' consumes the next argument as its value.
		i++
	}
	return false
}

// isFlagSet reports whether the flag name was given on the command line.
func isFlagSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}

// applySandbox turns on the -sandbox restrictions in cfg: its bans add to the
// banned tags and filters, and flags given explicitly keep their values.
func applySandbox(fs *flag.FlagSet, cfg *config) {
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if cfg.root == "" {
		cfg.banTags = append(cfg.banTags, sandboxTags...)
	} else {
		cfg.banTags = append(cfg.banTags, "ssi")
	}
	if cfg.autoescape {
		cfg.banTags = append(cfg.banTags, "autoescape")
		cfg.banFilters = append(cfg.banFilters, "safe", "safeseq")
	}
	if !given["ban-method-calls"] {
		cfg.banMethodCalls = true
	}
	if !given["max-steps"] {
		cfg.limits.MaxSteps = sandboxLimits.MaxSteps
	}
	if !given["max-output-bytes"] {
		cfg.limits.MaxOutputBytes = sandboxLimits.MaxOutputBytes
	}
	if !given["max-value-bytes"] {
		cfg.limits.MaxValueBytes = sandboxLimits.MaxValueBytes
	}
}

// checkArgs rejects an unknown data format and more than one use of stdin.
func checkArgs(format string, positional []string) error {
	if _, ok := decoders[format]; !ok && format != "auto" {
		return fmt.Errorf("unknown format %q, want auto, %s", format, strings.Join(formatNames(), ", "))
	}
	stdinUses := 0
	for _, name := range positional {
		if name == "-" {
			stdinUses++
		}
	}
	if stdinUses > 1 {
		return errors.New(`stdin ("-") can be read only once`)
	}
	return nil
}

// newTemplateSet returns a template set with the command's escaping, whitespace
// and sandbox options that loads templates from root, or from anywhere if root is nil.
func newTemplateSet(root *os.Root, cfg config) (*pongo2.TemplateSet, error) {
	var loader pongo2.TemplateLoader
	if root != nil {
		// Unlike os.DirFS, os.Root keeps symlinks from leading out of the directory.
		loader = pongo2.NewFSLoader(root.FS())
	} else {
		local, err := pongo2.NewLocalFileSystemLoader("")
		if err != nil {
			return nil, fmt.Errorf("create template loader: %w", err)
		}
		loader = local
	}
	set := pongo2.NewSet("pongo2", loader)
	set.SetAutoescape(cfg.autoescape)
	set.Options.TrimBlocks = cfg.trimBlocks
	set.Options.LStripBlocks = cfg.lstripBlocks
	if err := restrict(set, cfg); err != nil {
		return nil, err
	}
	return set, nil
}

// loadTemplate parses the named template from set, or from stdin for "-".
func loadTemplate(set *pongo2.TemplateSet, name string, stdin io.Reader) (*pongo2.Template, error) {
	var (
		tpl *pongo2.Template
		err error
	)
	if name == "-" {
		var src []byte
		if src, err = io.ReadAll(stdin); err != nil {
			return nil, fmt.Errorf("read template from stdin: %w", err)
		}
		tpl, err = set.FromBytes(src)
	} else {
		tpl, err = set.FromFile(name)
	}
	if err != nil {
		return nil, fmt.Errorf("parse template: %w", err)
	}
	return tpl, nil
}

// restrict applies the bans and render limits of cfg to set.
func restrict(set *pongo2.TemplateSet, cfg config) error {
	if err := ban("-ban-tag", cfg.banTags, nil, set.BanTag); err != nil {
		return err
	}
	if err := ban("-ban-filter", cfg.banFilters, canonicalFilterName, set.BanFilter); err != nil {
		return err
	}
	if cfg.banMethodCalls {
		if err := set.BanMethodCalls(); err != nil {
			return fmt.Errorf("-ban-method-calls: %w", err)
		}
	}
	if err := set.SetLimits(cfg.limits); err != nil {
		return fmt.Errorf("set limits: %w", err)
	}
	return nil
}

// canonicalFilterName maps built-in filter aliases that BanFilter bans together
// to one canonical name so listing both in -ban-filter does not fail as a duplicate.
func canonicalFilterName(name string) string {
	if name == "e" {
		return "escape"
	}
	return name
}

// ban calls banFn once for every distinct name in the comma-separated values of flagName.
func ban(flagName string, values []string, normalize func(string) string, banFn func(string) error) error {
	var names []string
	for _, v := range values {
		for name := range strings.SplitSeq(v, ",") {
			name = strings.TrimSpace(name)
			if normalize != nil {
				name = normalize(name)
			}
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		if err := banFn(name); err != nil {
			return fmt.Errorf("%s: %w", flagName, err)
		}
	}
	return nil
}

// writeOutput writes out to stdout, or to the named file if name is not empty.
func writeOutput(name string, out []byte, stdout io.Writer) error {
	if name == "" {
		if _, err := stdout.Write(out); err != nil {
			return fmt.Errorf("write output: %w", err)
		}
		return nil
	}
	f, err := os.Create(name) //nolint:gosec // The user names the output file with -o.
	if err != nil {
		return fmt.Errorf("create output: %w", err)
	}
	_, err = f.Write(out)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("write output: %w", err)
	}
	return nil
}
