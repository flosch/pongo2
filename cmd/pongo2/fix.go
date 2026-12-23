package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"unicode/utf8"

	"github.com/flosch/pongo2/cmd/pongo2/internal/fix"
	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

const (
	defaultFixExts       = ".html,.htm,.tpl,.tmpl,.pongo2,.django,.j2,.jinja,.jinja2"
	maxTemplateFileBytes = 32 << 20 // 32 MiB soft cap per template file
	binarySniffBytes     = 8 << 10  // first 8 KiB checked for NUL bytes
)

// fixUsage introduces the flag list printed for "pongo2 fix -h" and "pongo2 help fix".
const fixUsage = `Usage: pongo2 fix [flags] <path|-> [path...]

Upgrades pongo2 v6 templates to v8. Passing a file or directory runs in safe
dry-run mode and prints unified diffs to stdout; pass -w to write changes
atomically in place. "-" reads one template from stdin and writes the result
to stdout.

Unlike "pongo2" render mode, -autoescape defaults to true to match the pongo2
library default. Pass -autoescape=false if your TemplateSet disables it.

Flags:
`

// skippedFixDirs are skipped during recursive directory walks unless explicitly
// named on the command line.
var skippedFixDirs = map[string]bool{
	".git":         true,
	".hg":          true,
	".svn":         true,
	"node_modules": true,
	"vendor":       true,
}

type fixConfig struct {
	write        bool
	diff         bool
	dryRun       bool
	check        bool
	outfile      string
	mode         string
	autoescape   bool
	trimBlocks   bool
	lstripBlocks bool
	from         string
	ext          stringList
	rules        stringList
	exclude      stringList
	listRules    bool
	warnings     bool
	verify       bool
}

type extFilter struct {
	matchAll bool
	exts     map[string]bool
}

func (f extFilter) matches(path string) bool {
	if f.matchAll {
		return true
	}
	ext := strings.ToLower(filepath.Ext(path))
	return ext != "" && f.exts[ext]
}

type fixPlan struct {
	paths        []string
	isStdin      bool
	writeInPlace bool
	writeOutfile bool
	outfile      string
	showDiff     bool
	checkOnly    bool
	ext          extFilter
	inputEnded   func() bool // reports whether a prompt stayed unanswered at the end of stdin
}

type fixTarget struct {
	path      string
	explicit  bool
	isSymlink bool
}

// newFixFlagSet builds the FlagSet for the "pongo2 fix" subcommand.
func newFixFlagSet(cfg *fixConfig, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("pongo2 fix", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprint(fs.Output(), fixUsage)
		fs.PrintDefaults()
	}
	fs.BoolVar(&cfg.write, "w", false, "write rewritten templates back to their source files atomically")
	fs.BoolVar(&cfg.diff, "d", false, "print unified diffs of changes to stdout (enabled by default for file/dir dry-runs)")
	fs.BoolVar(&cfg.dryRun, "n", false, "dry-run: never modify files even if -w is given")
	fs.BoolVar(&cfg.check, "check", false, "report files needing changes without writing and exit 3 if any are found")
	fs.StringVar(&cfg.outfile, "o", "", `write rewritten single template to `+"`file`"+` ("-" for stdout)`)
	fs.StringVar(&cfg.mode, "mode", "ask", "ambiguity resolution `mode`: ask, compat, v8, or safe")
	fs.BoolVar(&cfg.autoescape, "autoescape", true, "assume HTML autoescaping is enabled (library default); -autoescape=false disables")
	fs.BoolVar(&cfg.trimBlocks, "trim-blocks", false, "enable rules for Options.TrimBlocks behavior changes")
	fs.BoolVar(&cfg.lstripBlocks, "lstrip-blocks", false, "enable rules for Options.LStripBlocks behavior changes")
	fs.StringVar(&cfg.from, "from", "v6", "source pongo2 `version`: v6 or v6.1")
	fs.Var(&cfg.ext, "ext", `directory-walk file `+"`extensions`"+` (comma-separated or repeatable; "*" matches all; default `+defaultFixExts+")")
	fs.Var(&cfg.rules, "rules", "enable only these rule IDs or categories; repeatable or comma-separated")
	fs.Var(&cfg.exclude, "exclude", "disable these rule IDs or categories; repeatable or comma-separated")
	fs.BoolVar(&cfg.listRules, "list-rules", false, "print all available migration rules to stdout and exit")
	fs.BoolVar(&cfg.warnings, "warnings", true, "emit advisory WARN diagnostics on stderr")
	fs.BoolVar(&cfg.verify, "verify", true, "verify rewritten templates parse cleanly in v8 before writing")
	return fs
}

// printFixUsage writes the "pongo2 fix" usage and flags to stderr.
func printFixUsage(stderr io.Writer) {
	var cfg fixConfig
	newFixFlagSet(&cfg, stderr).Usage()
}

// runFix parses flags for "pongo2 fix" and upgrades the requested templates.
func runFix(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	var cfg fixConfig
	fs := newFixFlagSet(&cfg, stderr)

	positional, err := parseArgs(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		return err
	}
	if err != nil {
		return errUsage
	}

	given := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })

	mode, err := fix.ParseMode(cfg.mode)
	if err != nil {
		return usageError(fs, err.Error())
	}
	fromVer, err := fix.ParseVersion(cfg.from)
	if err != nil {
		return usageError(fs, err.Error())
	}

	opts := fix.Options{
		From:            fromVer,
		Autoescape:      cfg.autoescape,
		TrimBlocks:      cfg.trimBlocks,
		LStripBlocks:    cfg.lstripBlocks,
		OnlyRules:       splitCSV(cfg.rules),
		ExcludeRules:    splitCSV(cfg.exclude),
		IncludeWarnings: cfg.warnings,
		Verify:          cfg.verify,
		CheckOnly:       cfg.check,
	}

	reg := fix.DefaultRegistry()
	if cfg.listRules {
		filtered := given["rules"] || given["exclude"] || given["from"] || given["warnings"]
		return writeRuleList(reg, opts, filtered, stdout)
	}

	plan, err := validateFixPlan(fs, cfg, given, positional)
	if err != nil {
		return err
	}

	var prompt fix.PromptFunc
	plan.inputEnded = func() bool { return false }
	if mode == fix.ModeAsk && !plan.isStdin && (given["mode"] || isTerminal(stdin)) {
		prompter := fix.NewTerminalPrompter(stdin, stderr)
		prompt = prompter.Prompt
		plan.inputEnded = prompter.InputEnded
	}

	eng, err := fix.NewEngine(reg, opts, mode, prompt)
	if err != nil {
		return fmt.Errorf("configure fix engine: %w", err)
	}

	if plan.isStdin {
		return runFixStdin(eng, plan, stdin, stdout, stderr)
	}
	return runFixFiles(eng, plan, stdout, stderr)
}

func validateFixPlan(
	fs *flag.FlagSet,
	cfg fixConfig,
	given map[string]bool,
	positional []string,
) (fixPlan, error) {
	isStdin, err := checkFixPaths(fs, positional)
	if err != nil {
		return fixPlan{}, err
	}
	if err := checkFixActionFlags(fs, cfg, positional, isStdin); err != nil {
		return fixPlan{}, err
	}

	filter, err := parseExtFilter(cfg.ext, given["ext"])
	if err != nil {
		return fixPlan{}, usageError(fs, err.Error())
	}

	writeInPlace := cfg.write && !cfg.dryRun
	writeOutfile := cfg.outfile != "" && (!cfg.dryRun || cfg.outfile == "-")
	showDiff := cfg.diff
	if !isStdin && !writeInPlace && !writeOutfile && !cfg.check && !given["d"] {
		showDiff = true
	}

	return fixPlan{
		paths:        positional,
		isStdin:      isStdin,
		writeInPlace: writeInPlace,
		writeOutfile: writeOutfile,
		outfile:      cfg.outfile,
		showDiff:     showDiff,
		checkOnly:    cfg.check,
		ext:          filter,
	}, nil
}

func checkFixPaths(fs *flag.FlagSet, positional []string) (bool, error) {
	if len(positional) == 0 {
		fs.Usage()
		return false, errUsage
	}

	stdinCount := 0
	for _, p := range positional {
		if p == "-" {
			stdinCount++
		}
	}
	if stdinCount > 1 {
		return false, usageError(fs, `stdin ("-") can be passed only once`)
	}
	if stdinCount == 1 && len(positional) > 1 {
		return false, usageError(fs, `cannot mix stdin ("-") with file paths`)
	}
	return stdinCount == 1, nil
}

func checkFixActionFlags(fs *flag.FlagSet, cfg fixConfig, positional []string, isStdin bool) error {
	if cfg.write && cfg.check {
		return usageError(fs, "cannot combine -w with -check")
	}
	if cfg.write && cfg.outfile != "" {
		return usageError(fs, "cannot combine -w with -o")
	}
	if cfg.write && isStdin {
		return usageError(fs, `cannot combine -w with stdin ("-")`)
	}
	if cfg.outfile != "" && cfg.check {
		return usageError(fs, "cannot combine -o with -check")
	}
	if cfg.outfile == "-" && cfg.diff {
		return usageError(fs, `cannot combine -d with -o "-"`)
	}
	if cfg.outfile != "" {
		if len(positional) > 1 {
			return usageError(fs, `-o requires a single input file or "-"`)
		}
		if !isStdin {
			if fi, err := os.Stat(positional[0]); err == nil && fi.IsDir() {
				return usageError(fs, "-o cannot be used with a directory")
			}
		}
	}
	return nil
}

func writeRuleList(reg *fix.Registry, opts fix.Options, filtered bool, stdout io.Writer) error {
	var (
		rules []fix.Rule
		err   error
	)
	if filtered {
		rules, err = reg.Select(opts)
		if err != nil {
			return fmt.Errorf("select rules: %w", err)
		}
	} else {
		rules = reg.Rules()
	}

	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "ID\tSEVERITY\tCATEGORY\tSUMMARY"); err != nil {
		return fmt.Errorf("write rule list: %w", err)
	}
	for _, r := range rules {
		if filtered && !opts.IncludeWarnings && r.Severity == fix.SeverityWarn {
			continue
		}
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.ID, r.Severity, r.Category, r.Summary); err != nil {
			return fmt.Errorf("write rule list: %w", err)
		}
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("flush rule list: %w", err)
	}
	return nil
}

func runFixStdin(eng *fix.Engine, plan fixPlan, stdin io.Reader, stdout, stderr io.Writer) error {
	src, err := io.ReadAll(io.LimitReader(stdin, maxTemplateFileBytes+1))
	if err != nil {
		return fmt.Errorf("read template from stdin: %w", err)
	}
	if len(src) > maxTemplateFileBytes {
		return fmt.Errorf("stdin exceeds maximum template size (%d MiB)", maxTemplateFileBytes>>20)
	}
	if err := validateTemplateBytes(src); err != nil {
		return fmt.Errorf("stdin: %w", err)
	}

	res, err := eng.Process("stdin", src)
	if err != nil {
		if errors.Is(err, fix.ErrPromptRequired) {
			return fmt.Errorf(`cannot prompt interactively when reading template from stdin ("-"); re-run with -mode=compat, -mode=v8, or -mode=safe: %w`, fix.ErrPromptRequired)
		}
		return fmt.Errorf("fix stdin: %w", err)
	}

	writeDiagnostics(stderr, "stdin", res)

	if plan.showDiff && res.Changed {
		if err := writeDiff("stdin", res, stdout); err != nil {
			return err
		}
	}

	if plan.checkOnly {
		if res.Changed || len(res.PendingPrompts) > 0 || len(res.SkippedPrompts) > 0 {
			if res.Changed {
				_, _ = fmt.Fprintf(stderr, "stdin: needs changes (%d fix(es))\n", len(res.Applied))
			}
			_, _ = fmt.Fprintln(stderr, "check: stdin needs changes")
			return errChangesNeeded
		}
		return nil
	}

	if plan.writeOutfile {
		dest := plan.outfile
		if dest == "-" {
			dest = ""
		}
		return writeOutput(dest, res.Rewritten, stdout)
	}
	if !plan.showDiff {
		return writeOutput("", res.Rewritten, stdout)
	}
	return nil
}

func runFixFiles(eng *fix.Engine, plan fixPlan, stdout, stderr io.Writer) error {
	targets, err := collectFixTargets(plan.paths, plan.ext)
	if err != nil {
		return err
	}

	var (
		processedFiles int
		changedFiles   int
		needsChanges   int
		aborted        bool
		failed         []error // files that could not be fixed
	)

	for _, target := range targets {
		if plan.writeInPlace && target.isSymlink {
			failed = append(failed, fmt.Errorf("refusing to overwrite symlink %s; pass the target path instead", target.path))
			continue
		}

		src, skipReason, err := readTemplateFile(target)
		if err != nil {
			failed = append(failed, err)
			continue
		}
		if skipReason != "" {
			_, _ = fmt.Fprintf(stderr, "skipping %s: %s\n", target.path, skipReason)
			continue
		}

		processedFiles++
		res, err := eng.Process(target.path, src)
		if err != nil {
			err = fmt.Errorf("fix %s: %w", target.path, err)
			failed = append(failed, err)
			if errors.Is(err, fix.ErrPromptRequired) {
				break // The other files would need one as well.
			}
			continue
		}
		if res.Aborted {
			aborted = true
			break
		}

		writeDiagnostics(stderr, target.path, res)

		if plan.showDiff && res.Changed {
			if err := writeDiff(target.path, res, stdout); err != nil {
				return err
			}
		}

		switch {
		case plan.checkOnly:
			if res.Changed || len(res.PendingPrompts) > 0 || len(res.SkippedPrompts) > 0 {
				needsChanges++
				if res.Changed {
					_, _ = fmt.Fprintf(stderr, "%s: needs changes (%d fix(es))\n", target.path, len(res.Applied))
				}
			}
		case plan.writeInPlace:
			if res.Changed {
				linked, err := writeFileAtomic(target.path, src, res.Rewritten)
				if err != nil {
					failed = append(failed, err)
					continue
				}
				if linked {
					_, _ = fmt.Fprintf(stderr, "%s: other hard links to this file keep the old content\n", target.path)
				}
				changedFiles++
			}
		case plan.writeOutfile:
			dest := plan.outfile
			if dest == "-" {
				dest = ""
			}
			if err := writeOutput(dest, res.Rewritten, stdout); err != nil {
				return err
			}
			if res.Changed {
				changedFiles++
			}
		default:
			if res.Changed {
				changedFiles++
			}
		}
	}

	err = finishFixFiles(plan, processedFiles, changedFiles, needsChanges, aborted, stderr)
	if len(failed) > 0 {
		if err != nil && !errors.Is(err, errChangesNeeded) {
			failed = append(failed, err)
		}
		return errors.Join(failed...)
	}
	return err
}

// writeDiff writes the changes to the file at path as a diff to stdout, without
// control characters if it is a terminal.
func writeDiff(path string, res fix.Result, stdout io.Writer) error {
	if isTerminal(stdout) {
		stdout = fix.VisibleWriter(stdout)
	}
	if _, err := io.WriteString(stdout, fix.UnifiedDiff(path, res.Original, res.Rewritten)); err != nil {
		return fmt.Errorf("write diff for %s: %w", path, err)
	}
	return nil
}

func finishFixFiles(
	plan fixPlan,
	processedFiles int,
	changedFiles int,
	needsChanges int,
	aborted bool,
	stderr io.Writer,
) error {
	if aborted {
		if plan.writeInPlace && changedFiles > 0 {
			_, _ = fmt.Fprintf(stderr, "aborted: %d file(s) modified, remaining files skipped\n", changedFiles)
		} else {
			_, _ = fmt.Fprintln(stderr, "aborted: no files modified")
		}
		if plan.inputEnded() {
			return errors.New("input ended before all findings were resolved; pass -mode=compat, -mode=v8, or -mode=safe to run without prompts")
		}
		return nil
	}
	if plan.checkOnly {
		if needsChanges > 0 {
			_, _ = fmt.Fprintf(stderr, "check: %d file(s) need changes\n", needsChanges)
			return errChangesNeeded
		}
		return nil
	}
	if plan.writeInPlace && changedFiles > 0 {
		_, _ = fmt.Fprintf(stderr, "fixed %d of %d file(s)\n", changedFiles, processedFiles)
	} else if !plan.writeInPlace && !plan.writeOutfile && changedFiles > 0 {
		_, _ = fmt.Fprintf(stderr, "dry-run: %d file(s) would change (pass -w to write in place)\n", changedFiles)
	}
	return nil
}

func collectFixTargets(paths []string, filter extFilter) ([]fixTarget, error) {
	byKey := make(map[string]fixTarget)
	addTarget := func(t fixTarget) {
		key := filepath.Clean(t.path)
		if prev, ok := byKey[key]; ok {
			if t.explicit && !prev.explicit {
				byKey[key] = t
			}
			return
		}
		byKey[key] = t
	}

	for _, arg := range paths {
		lfi, err := os.Lstat(arg)
		if err != nil {
			return nil, fmt.Errorf("stat %s: %w", arg, err)
		}
		isSymlink := lfi.Mode()&os.ModeSymlink != 0
		fi := lfi
		if isSymlink {
			if fi, err = os.Stat(arg); err != nil {
				return nil, fmt.Errorf("stat %s: %w", arg, err)
			}
		}
		if fi.IsDir() {
			if isSymlink {
				return nil, fmt.Errorf("refusing to walk symlinked directory %s; pass the target directory instead", arg)
			}
			if err := walkFixDir(arg, filter, addTarget); err != nil {
				return nil, err
			}
			continue
		}
		if !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("%s: not a regular file", arg)
		}
		addTarget(fixTarget{path: arg, explicit: true, isSymlink: isSymlink})
	}

	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	targets := make([]fixTarget, len(keys))
	for i, k := range keys {
		targets[i] = byKey[k]
	}
	return targets, nil
}

func walkFixDir(root string, filter extFilter, add func(fixTarget)) error {
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path != root && skippedFixDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if !filter.matches(path) {
			return nil
		}
		add(fixTarget{path: path, explicit: false, isSymlink: false})
		return nil
	})
	if err != nil {
		return fmt.Errorf("walk %s: %w", root, err)
	}
	return nil
}

func readTemplateFile(target fixTarget) ([]byte, string, error) {
	f, err := os.Open(target.path)
	if err != nil {
		return nil, "", fmt.Errorf("open %s: %w", target.path, err)
	}
	defer func() { _ = f.Close() }()

	fi, err := f.Stat()
	if err != nil {
		return nil, "", fmt.Errorf("stat %s: %w", target.path, err)
	}
	if fi.Size() > maxTemplateFileBytes {
		msg := fmt.Sprintf("exceeds maximum template size (%d MiB)", maxTemplateFileBytes>>20)
		if target.explicit {
			return nil, "", fmt.Errorf("%s: %s", target.path, msg)
		}
		return nil, msg, nil
	}

	src, err := io.ReadAll(io.LimitReader(f, maxTemplateFileBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("read %s: %w", target.path, err)
	}
	if len(src) > maxTemplateFileBytes {
		msg := fmt.Sprintf("exceeds maximum template size (%d MiB)", maxTemplateFileBytes>>20)
		if target.explicit {
			return nil, "", fmt.Errorf("%s: %s", target.path, msg)
		}
		return nil, msg, nil
	}

	if err := validateTemplateBytes(src); err != nil {
		if target.explicit {
			return nil, "", fmt.Errorf("%s: %w", target.path, err)
		}
		return nil, err.Error(), nil
	}
	return src, "", nil
}

func validateTemplateBytes(src []byte) error {
	sniff := src
	if len(sniff) > binarySniffBytes {
		sniff = sniff[:binarySniffBytes]
	}
	if bytes.IndexByte(sniff, 0) >= 0 {
		return errors.New("binary file (contains NUL byte)")
	}
	if !utf8.Valid(src) {
		return errors.New("not valid UTF-8")
	}
	return nil
}

func writeDiagnostics(stderr io.Writer, label string, res fix.Result) {
	if len(res.Warnings) == 0 && len(res.SkippedPrompts) == 0 && len(res.PendingPrompts) == 0 {
		return
	}
	lines := syntax.NewLineIndex(res.Rewritten)
	writeFindingList(stderr, label, lines, "warn", res.Warnings)
	writeFindingList(stderr, label, lines, "skipped", res.SkippedPrompts)
	writeFindingList(stderr, label, lines, "prompt", res.PendingPrompts)
}

func writeFindingList(stderr io.Writer, label string, lines *syntax.LineIndex, kind string, findings []fix.Finding) {
	for _, f := range findings {
		pos := f.Pos
		if pos.Line == 0 {
			pos = lines.Pos(f.Span.Start)
		}
		summary := strings.ReplaceAll(strings.TrimSpace(f.Summary), "\n", "\n  ")
		_, _ = fmt.Fprintf(stderr, "%s:%d:%d: %s [%s]: %s\n", label, pos.Line, pos.Col, kind, f.RuleID, summary)
	}
}

// writeFileAtomic replaces the content of path with data unless the file no
// longer contains orig or is read-only, and reports whether other hard links to
// the old file remain.
func writeFileAtomic(path string, orig, data []byte) (linked bool, err error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return false, fmt.Errorf("stat %s: %w", path, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return false, fmt.Errorf("refusing to overwrite symlink %s; pass the target path instead", path)
	}

	// Replacing the file only needs a writable directory.
	f, err := os.OpenFile(path, os.O_WRONLY, 0) //nolint:gosec // the user asked to rewrite this file
	if err != nil {
		return false, fmt.Errorf("refusing to overwrite read-only file: %w", err)
	}
	_ = f.Close()

	tmp, err := os.CreateTemp(filepath.Dir(path), ".pongo2-fix-*")
	if err != nil {
		return false, fmt.Errorf("create temp file for %s: %w", path, err)
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return false, fmt.Errorf("write temp file for %s: %w", path, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return false, fmt.Errorf("sync temp file for %s: %w", path, err)
	}
	if err := tmp.Chmod(fi.Mode().Perm()); err != nil {
		_ = tmp.Close()
		return false, fmt.Errorf("chmod temp file for %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return false, fmt.Errorf("close temp file for %s: %w", path, err)
	}
	current, err := os.ReadFile(path) //nolint:gosec // the user asked to rewrite this file
	if err != nil {
		return false, fmt.Errorf("read %s: %w", path, err)
	}
	if !bytes.Equal(current, orig) {
		return false, fmt.Errorf("%s was changed while it was being fixed; run the command again", path)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return false, fmt.Errorf("replace %s: %w", path, err)
	}
	committed = true
	return hasHardLinks(fi), nil
}

func parseExtFilter(raw []string, explicit bool) (extFilter, error) {
	if !explicit {
		raw = []string{defaultFixExts}
	}
	exts := make(map[string]bool)
	for _, v := range raw {
		for part := range strings.SplitSeq(v, ",") {
			ext := strings.ToLower(strings.TrimSpace(part))
			if ext == "" {
				continue
			}
			if ext == "*" {
				return extFilter{matchAll: true}, nil
			}
			if !strings.HasPrefix(ext, ".") {
				ext = "." + ext
			}
			exts[ext] = true
		}
	}
	if len(exts) == 0 {
		return extFilter{}, errors.New(`-ext must specify at least one extension or "*"`)
	}
	return extFilter{exts: exts}, nil
}

func splitCSV(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	var out []string
	for _, v := range values {
		for part := range strings.SplitSeq(v, ",") {
			out = append(out, strings.TrimSpace(part))
		}
	}
	return out
}

// isTerminal reports whether stream is an interactive terminal; the null device
// is a character device as well but never answers a prompt.
func isTerminal(stream any) bool {
	f, ok := stream.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err != nil || !os.SameFile(fi, null)
}

func usageError(fs *flag.FlagSet, msg string) error {
	_, _ = fmt.Fprintln(fs.Output(), msg)
	fs.Usage()
	return errUsage
}
