package pongo2

// Options controls automatic whitespace trimming before the first template execution.
type Options struct {
	// TrimBlocks removes one LF or CRLF immediately after a block or comment unless it ends in +%} or +#}.
	TrimBlocks bool

	// LStripBlocks removes indentation before a block or comment unless it starts with {%+ or {#+.
	LStripBlocks bool
}

// newOptions returns independent defaults that preserve whitespace.
func newOptions() *Options {
	return &Options{
		TrimBlocks:   false,
		LStripBlocks: false,
	}
}

// Update copies the settings from other if both option pointers are non-nil.
func (opt *Options) Update(other *Options) *Options {
	if opt == nil || other == nil {
		return opt
	}
	opt.TrimBlocks = other.TrimBlocks
	opt.LStripBlocks = other.LStripBlocks

	return opt
}
