package fix

// allBuiltinRules returns the complete set of built-in v6-to-v8 migration rules
// ordered from syntax and expression fixes through escaping, filters, tags, and
// whitespace advisories.
func allBuiltinRules() []Rule {
	var rules []Rule
	rules = append(rules, syntaxRules()...)
	rules = append(rules, exprRules()...)
	rules = append(rules, escapeRules()...)
	rules = append(rules, filterRules()...)
	rules = append(rules, tagRules()...)
	rules = append(rules, whitespaceRules()...)
	return rules
}
