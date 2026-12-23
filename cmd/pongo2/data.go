package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
	"go.yaml.in/yaml/v3"
)

// maxXMLDepth bounds the nesting of XML elements, like encoding/json and the
// YAML parser bound theirs, so that hostile data cannot exhaust the stack.
const maxXMLDepth = 10000

const (
	// maxYAMLDirectives caps the directives in front of the first YAML document.
	maxYAMLDirectives = 100
	// maxYAMLDepth caps YAML nesting depth when walking parsed yaml.Node trees.
	maxYAMLDepth = 10000
	// maxYAMLNodeFloor and maxYAMLNodeMultiplier cap total expanded nodes
	// across YAML alias dereferences.
	maxYAMLNodeFloor      = 4096
	maxYAMLNodeMultiplier = 4
	// maxYAMLByteFloor and maxYAMLByteMultiplier cap cumulative expanded scalar
	// bytes across YAML alias dereferences, preventing O(N^2) !!binary memory
	// amplification.
	maxYAMLByteFloor      = 64 * 1024
	maxYAMLByteMultiplier = 16
)

const (
	// maxTOMLArrayDepth bounds TOML array nesting before toml.Unmarshal runs,
	// matching BurntSushi/toml's table nesting cap so deeply nested arrays
	// cannot exhaust the Go call stack in parser.valueArray.
	maxTOMLArrayDepth = 128
	// maxTOMLKeyPathFloor is the minimum cumulative formatted key-path byte
	// budget allowed by decodeTOML for small documents.
	maxTOMLKeyPathFloor = 64 * 1024
	// maxTOMLKeyPathMultiplier caps cumulative formatted key-path bytes
	// relative to input size so long table names cannot cause O(N^2) memory
	// and CPU amplification in BurntSushi/toml's parser.keyInfo.
	maxTOMLKeyPathMultiplier = 16
)

// decoders parses a data file of each supported format into a map.
var decoders = map[string]func([]byte) (map[string]any, error){
	"env":  decodeEnv,
	"json": decodeJSON,
	"toml": decodeTOML,
	"xml":  decodeXML,
	"yaml": decodeYAML,
}

// formatByExt maps lower-case file extensions to data formats.
var formatByExt = map[string]string{
	".env":  "env",
	".json": "json",
	".toml": "toml",
	".xml":  "xml",
	".yaml": "yaml",
	".yml":  "yaml",
}

// formatNames returns the supported data formats in sorted order.
func formatNames() []string {
	return slices.Sorted(maps.Keys(decoders))
}

// loadData reads the named data files, "-" being stdin, and merges them in order.
func loadData(names []string, format string, stdin io.Reader) (map[string]any, error) {
	data := map[string]any{}
	for _, name := range names {
		label := name
		if name == "-" {
			label = "stdin"
		}
		src, err := readData(name, stdin)
		if err != nil {
			return nil, err
		}
		if len(bytes.TrimSpace(src)) == 0 {
			continue
		}
		f := format
		if f == "auto" {
			if f, err = detectFormat(name); err != nil {
				return nil, err
			}
		}
		m, err := decoders[f](src)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", label, err)
		}
		merge(data, m)
	}
	return data, nil
}

// readData reads the named file, or stdin for "-".
func readData(name string, stdin io.Reader) ([]byte, error) {
	if name == "-" {
		src, err := io.ReadAll(stdin)
		if err != nil {
			return nil, fmt.Errorf("read data from stdin: %w", err)
		}
		return src, nil
	}
	src, err := os.ReadFile(name) //nolint:gosec // The user names the data files to read.
	if err != nil {
		return nil, fmt.Errorf("read data: %w", err)
	}
	return src, nil
}

// detectFormat picks the data format by file extension; stdin defaults to YAML,
// which also reads JSON.
func detectFormat(name string) (string, error) {
	if name == "-" {
		return "yaml", nil
	}
	if f, ok := formatByExt[strings.ToLower(filepath.Ext(name))]; ok {
		return f, nil
	}
	return "", fmt.Errorf("%s: unknown data format, set it with -format", name)
}

// merge copies src into dst; maps present in both are merged key by key.
func merge(dst, src map[string]any) {
	for k, v := range src {
		dst[k] = mergeValue(dst[k], v)
	}
}

// mergeValue returns src, merged into dst if both are maps.
func mergeValue(dst, src any) any {
	switch dm := dst.(type) {
	case map[string]any:
		switch sm := src.(type) {
		case map[string]any:
			merge(dm, sm)
			return dm
		case map[any]any:
			m := make(map[any]any, len(dm)+len(sm))
			for k, v := range dm {
				m[k] = v
			}
			return mergeValue(m, sm)
		}
	case map[any]any: // YAML mappings with keys such as numbers
		switch sm := src.(type) {
		case map[string]any:
			for k, v := range sm {
				dm[k] = mergeValue(dm[k], v)
			}
			return dm
		case map[any]any:
			for k, v := range sm {
				dm[k] = mergeValue(dm[k], v)
			}
			return dm
		}
	}
	return src
}

// isValidTopLevelKey reports whether s uses only pongo2 context identifier
// bytes ([A-Za-z0-9_]). Checking top-level keys from -D and .env before
// storing them prevents mistyped delimiters (whose secret values contain '=')
// from leaking into Context.checkForValidIdentifiers error messages.
func isValidTopLevelKey(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		c := s[i]
		isIdent := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
		if !isIdent {
			return false
		}
	}
	return true
}

// applyDefines sets each key=value pair as a string in data; dots in a key
// address nested maps, replacing values that are not maps.
func applyDefines(data map[string]any, defines []string) error {
	for _, def := range defines {
		key, value, ok := strings.Cut(def, "=")
		path := strings.Split(key, ".")
		if !ok || slices.Contains(path, "") {
			// Do not echo key or def: when '=' is missing, key is the entire
			// argument and may hold a secret that ends up in logs.
			return errors.New("-D: want key=value")
		}
		if !isValidTopLevelKey(path[0]) {
			return errors.New("-D: invalid key name")
		}
		data[path[0]] = define(data[path[0]], path[1:], value)
	}
	return nil
}

// define returns v with value stored at the given path of nested map keys.
func define(v any, path []string, value string) any {
	if len(path) == 0 {
		return value
	}
	switch m := v.(type) {
	case map[string]any:
		m[path[0]] = define(m[path[0]], path[1:], value)
		return m
	case map[any]any:
		key := any(path[0])
		if _, ok := m[key]; !ok {
			for k := range m {
				if fmt.Sprint(k) == path[0] {
					key = k
					break
				}
			}
		}
		m[key] = define(m[key], path[1:], value)
		return m
	default:
		return map[string]any{path[0]: define(nil, path[1:], value)}
	}
}

// toMap returns v as a map; nil, the value of empty documents, becomes an empty map.
func toMap(v any) (map[string]any, error) {
	switch m := v.(type) {
	case nil:
		return map[string]any{}, nil
	case map[string]any:
		return m, nil
	default:
		return nil, errors.New("the data must be a mapping at the top level")
	}
}

// decodeJSON parses a JSON object.
func decodeJSON(src []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(src))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("json: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("json: unexpected data after the top-level value")
	}
	return toMap(normalizeJSON(v))
}

// normalizeJSON converts JSON numbers to int64, or to float64 if they are not
// integers, so that integers render without decimals.
func normalizeJSON(v any) any {
	switch t := v.(type) {
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return i
		}
		if f, err := t.Float64(); err == nil {
			return f
		}
		return t.String()
	case map[string]any:
		for k, e := range t {
			t[k] = normalizeJSON(e)
		}
	case []any:
		for i, e := range t {
			t[i] = normalizeJSON(e)
		}
	}
	return v
}

// decodeYAML parses the first document of a YAML stream via yaml.Node,
// enforcing alias-expansion budgets and O(K) hash-map duplicate-key checks
// instead of yaml/v3's O(K^2) mapping unique-key loop.
func decodeYAML(src []byte) (map[string]any, error) {
	if err := checkYAMLDirectives(src); err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, err //nolint:wrapcheck // The message already starts with "yaml: ".
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return map[string]any{}, nil
	}
	v, err := convertYAMLNode(doc.Content[0], newYAMLBudget(len(src)), 0)
	if err != nil {
		return nil, err
	}
	return toMap(v)
}

// checkYAMLDirectives limits the %TAG directives in front of the first
// document, each of which yaml/v3 compares with all previous ones.
func checkYAMLDirectives(src []byte) error {
	if bytes.HasPrefix(src, []byte{0xFE, 0xFF}) || bytes.HasPrefix(src, []byte{0xFF, 0xFE}) {
		src = bytes.ReplaceAll(src[2:], []byte{0}, nil) // UTF-16
	}
	src = bytes.TrimPrefix(src, []byte("\uFEFF"))
	directives := 0
	for line := range bytes.FieldsFuncSeq(src, isYAMLBreak) {
		switch {
		case line[0] == '%':
			if directives++; directives > maxYAMLDirectives {
				return fmt.Errorf("yaml: more than %d directives", maxYAMLDirectives)
			}
		case line[0] != '#' && len(bytes.TrimSpace(line)) > 0 && bytes.TrimSpace(line)[0] != '#':
			return nil
		}
	}
	return nil
}

// isYAMLBreak reports whether r ends a line in YAML.
func isYAMLBreak(r rune) bool {
	return r == '\n' || r == '\r' || r == '\u0085' || r == '\u2028' || r == '\u2029'
}

type yamlBudget struct {
	nodes    int
	maxNodes int
	bytes    int
	maxBytes int
	active   map[*yaml.Node]bool
	scalars  map[*yaml.Node]any
}

func newYAMLBudget(srcLen int) *yamlBudget {
	maxNodes := maxYAMLNodeFloor
	if srcLen <= math.MaxInt/maxYAMLNodeMultiplier && srcLen*maxYAMLNodeMultiplier > maxNodes {
		maxNodes = srcLen * maxYAMLNodeMultiplier
	}
	maxBytes := maxYAMLByteFloor
	if srcLen <= math.MaxInt/maxYAMLByteMultiplier && srcLen*maxYAMLByteMultiplier > maxBytes {
		maxBytes = srcLen * maxYAMLByteMultiplier
	}
	return &yamlBudget{
		maxNodes: maxNodes,
		maxBytes: maxBytes,
		active:   make(map[*yaml.Node]bool),
		scalars:  make(map[*yaml.Node]any),
	}
}

func (b *yamlBudget) chargeNode() error {
	if b.nodes >= b.maxNodes {
		return errors.New("yaml: document contains excessive aliasing")
	}
	b.nodes++
	return nil
}

func (b *yamlBudget) chargeBytes(n int) error {
	if n <= 0 {
		return nil
	}
	if n > b.maxBytes-b.bytes {
		return errors.New("yaml: document contains excessive aliasing")
	}
	b.bytes += n
	return nil
}

func convertYAMLNode(node *yaml.Node, b *yamlBudget, depth int) (any, error) {
	if node == nil {
		return nil, nil
	}
	if depth > maxYAMLDepth {
		return nil, fmt.Errorf("yaml: nested deeper than %d levels", maxYAMLDepth)
	}
	if err := b.chargeNode(); err != nil {
		return nil, err
	}
	switch node.Kind {
	case yaml.DocumentNode:
		if len(node.Content) == 0 {
			return nil, nil
		}
		return convertYAMLNode(node.Content[0], b, depth+1)
	case yaml.AliasNode:
		return convertYAMLAlias(node.Alias, b, depth+1)
	case yaml.ScalarNode:
		return convertYAMLScalar(node, b)
	case yaml.SequenceNode:
		out := make([]any, 0, len(node.Content))
		for _, child := range node.Content {
			v, err := convertYAMLNode(child, b, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case yaml.MappingNode:
		return convertYAMLMapping(node, b, depth+1)
	default:
		return nil, nil
	}
}

func convertYAMLAlias(target *yaml.Node, b *yamlBudget, depth int) (any, error) {
	if target == nil {
		return nil, nil
	}
	if b.active[target] {
		return nil, errors.New("yaml: document contains cyclic alias")
	}
	b.active[target] = true
	val, err := convertYAMLNode(target, b, depth)
	delete(b.active, target)
	return val, err
}

func convertYAMLScalar(node *yaml.Node, b *yamlBudget) (any, error) {
	if err := b.chargeBytes(len(node.Value)); err != nil {
		return nil, err
	}
	if cached, ok := b.scalars[node]; ok {
		return cached, nil
	}
	tag := node.ShortTag()
	switch tag {
	case "!!str":
		return node.Value, nil
	case "!!null":
		return nil, nil
	case "!!bool":
		if node.Value == "true" {
			return true, nil
		}
		if node.Value == "false" {
			return false, nil
		}
	case "!!int":
		if len(node.Value) == 1 && node.Value[0] == '0' {
			return 0, nil
		}
		if len(node.Value) > 0 && node.Value[0] >= '1' && node.Value[0] <= '9' {
			if i, err := strconv.Atoi(node.Value); err == nil {
				return i, nil
			}
		}
	}
	var v any
	if err := node.Decode(&v); err != nil {
		return nil, err //nolint:wrapcheck // The message already starts with "yaml: ".
	}
	b.scalars[node] = v
	return v, nil
}

type yamlMapBuilder struct {
	strMap map[string]any
	anyMap map[any]any
}

func newYAMLMapBuilder(capHint int) yamlMapBuilder {
	return yamlMapBuilder{strMap: make(map[string]any, capHint)}
}

func (m *yamlMapBuilder) promote() {
	if m.anyMap != nil {
		return
	}
	m.anyMap = make(map[any]any, len(m.strMap)+1)
	for k, v := range m.strMap {
		m.anyMap[k] = v
	}
	m.strMap = nil
}

func (m *yamlMapBuilder) has(k any) bool {
	if m.anyMap != nil {
		_, ok := m.anyMap[k]
		return ok
	}
	if ks, ok := k.(string); ok {
		_, exists := m.strMap[ks]
		return exists
	}
	return false
}

func (m *yamlMapBuilder) set(k, v any) {
	if m.anyMap == nil {
		if ks, ok := k.(string); ok {
			m.strMap[ks] = v
			return
		}
		m.promote()
	}
	m.anyMap[k] = v
}

func (m *yamlMapBuilder) mergeFrom(src any) error {
	switch sm := src.(type) {
	case map[string]any:
		for k, v := range sm {
			if !m.has(k) {
				m.set(k, v)
			}
		}
	case map[any]any:
		for k, v := range sm {
			if !m.has(k) {
				m.set(k, v)
			}
		}
	default:
		return errors.New("yaml: map merge requires map or sequence of maps as the value")
	}
	return nil
}

func (m *yamlMapBuilder) result() any {
	if m.anyMap != nil {
		return m.anyMap
	}
	return m.strMap
}

func convertYAMLMapping(node *yaml.Node, b *yamlBudget, depth int) (any, error) {
	if len(node.Content)%2 != 0 {
		return nil, fmt.Errorf("yaml: line %d: malformed mapping", node.Line)
	}
	out := newYAMLMapBuilder(len(node.Content) / 2)
	var merges []*yaml.Node

	for i := 0; i+1 < len(node.Content); i += 2 {
		kNode, vNode := node.Content[i], node.Content[i+1]
		if kNode.Kind == yaml.ScalarNode && kNode.ShortTag() == "!!merge" {
			merges = append(merges, vNode)
			continue
		}
		k, err := convertYAMLNode(kNode, b, depth)
		if err != nil {
			return nil, err
		}
		if k != nil && !reflect.TypeOf(k).Comparable() {
			return nil, fmt.Errorf("yaml: line %d: invalid map key", kNode.Line)
		}
		if out.has(k) {
			return nil, fmt.Errorf("yaml: line %d: mapping key %q already defined", kNode.Line, fmt.Sprint(k))
		}
		v, err := convertYAMLNode(vNode, b, depth)
		if err != nil {
			return nil, err
		}
		out.set(k, v)
	}
	for _, mNode := range merges {
		if err := applyYAMLMerge(mNode, b, depth, &out); err != nil {
			return nil, err
		}
	}
	return out.result(), nil
}

func applyYAMLMerge(mNode *yaml.Node, b *yamlBudget, depth int, out *yamlMapBuilder) error {
	val, err := convertYAMLNode(mNode, b, depth)
	if err != nil {
		return err
	}
	switch v := val.(type) {
	case map[string]any, map[any]any:
		return out.mergeFrom(v)
	case []any:
		for _, item := range v {
			if err := out.mergeFrom(item); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("yaml: line %d: map merge requires map or sequence of maps as the value", mNode.Line)
	}
}

// decodeTOML parses a TOML document.
func decodeTOML(src []byte) (map[string]any, error) {
	if err := checkTOMLLimits(src); err != nil {
		return nil, err
	}
	var m map[string]any
	if err := toml.Unmarshal(src, &m); err != nil {
		return nil, err //nolint:wrapcheck // The message already starts with "toml: ".
	}
	return toMap(m)
}

type tomlContainer struct {
	kind         byte
	basePathLen  int
	curPathLen   int
	expectingKey bool
}

type tomlScanner struct {
	src            []byte
	pos            int
	tablePathLen   int
	totalPathBytes int
	maxPathBytes   int
}

// checkTOMLLimits validates TOML key-path expansion before toml.Unmarshal runs
// so a single long table name followed by many short keys or empty containers
// cannot amplify allocations quadratically inside BurntSushi/toml.
func checkTOMLLimits(src []byte) error {
	budget := maxTOMLKeyPathFloor
	if len(src) <= math.MaxInt/maxTOMLKeyPathMultiplier && len(src)*maxTOMLKeyPathMultiplier > budget {
		budget = len(src) * maxTOMLKeyPathMultiplier
	}
	s := tomlScanner{src: src, maxPathBytes: budget}
	for s.pos < len(s.src) {
		for s.pos < len(s.src) && (s.src[s.pos] == ' ' || s.src[s.pos] == '\t' || s.src[s.pos] == '\r' || s.src[s.pos] == '\n') {
			s.pos++
		}
		if s.pos >= len(s.src) {
			break
		}
		switch s.src[s.pos] {
		case '#':
			s.pos = skipTOMLComment(s.src, s.pos)
		case '[':
			if err := s.scanTableHeader(); err != nil {
				return err
			}
		default:
			klen, ok := s.scanKeyUntilEq()
			if !ok {
				s.pos = skipTOMLComment(s.src, s.pos)
				continue
			}
			pathLen := klen
			if s.tablePathLen > 0 {
				pathLen += s.tablePathLen + 1
			}
			if err := s.chargePath(pathLen); err != nil {
				return err
			}
			if err := s.scanValue(pathLen); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *tomlScanner) chargePath(n int) error {
	if n <= 0 {
		return nil
	}
	if n > s.maxPathBytes-s.totalPathBytes {
		return errors.New("toml: key path size exceeds limit")
	}
	s.totalPathBytes += n
	return nil
}

func (s *tomlScanner) scanTableHeader() error {
	start := s.pos
	isArrayTable := s.pos+1 < len(s.src) && s.src[s.pos+1] == '['
	s.pos++
	if isArrayTable {
		s.pos++
	}
	for s.pos < len(s.src) {
		c := s.src[s.pos]
		if c == '"' || c == '\'' {
			s.pos = skipTOMLString(s.src, s.pos)
			continue
		}
		if c == ']' {
			s.pos++
			if isArrayTable && s.pos < len(s.src) && s.src[s.pos] == ']' {
				s.pos++
			}
			break
		}
		if c == '\n' || c == '#' {
			break
		}
		s.pos++
	}
	s.tablePathLen = s.pos - start
	return s.chargePath(s.tablePathLen)
}

func (s *tomlScanner) scanKeyUntilEq() (int, bool) {
	start := s.pos
	for s.pos < len(s.src) {
		c := s.src[s.pos]
		if c == '"' || c == '\'' {
			s.pos = skipTOMLString(s.src, s.pos)
			continue
		}
		if c == '=' {
			klen := s.pos - start
			s.pos++
			return klen, true
		}
		if c == '\n' || c == '#' || c == '}' || c == ']' {
			return 0, false
		}
		s.pos++
	}
	return 0, false
}

func currentTOMLPathLen(stack []tomlContainer, rootPathLen int) int {
	if len(stack) == 0 {
		return rootPathLen
	}
	return stack[len(stack)-1].curPathLen
}

func (s *tomlScanner) scanInlineTableKey(stack *[]tomlContainer, rootPathLen int) (activePathLen int, stop bool, err error) {
	st := *stack
	top := &st[len(st)-1]
	if s.src[s.pos] == '}' {
		s.pos++
		*stack = st[:len(st)-1]
		return currentTOMLPathLen(*stack, rootPathLen), false, nil
	}
	klen, ok := s.scanKeyUntilEq()
	if !ok {
		return 0, true, nil
	}
	pathLen := top.basePathLen + 1 + klen
	if err := s.chargePath(pathLen); err != nil {
		return 0, true, err
	}
	top.curPathLen = pathLen
	top.expectingKey = false
	return pathLen, false, nil
}

func (s *tomlScanner) skipInlineSpace() {
	for s.pos < len(s.src) && (s.src[s.pos] == ' ' || s.src[s.pos] == '\t' || s.src[s.pos] == '\r') {
		s.pos++
	}
}

func popTOMLContainer(stack *[]tomlContainer, kind byte, rootPathLen int) (int, bool) {
	st := *stack
	popped := false
	if len(st) > 0 && st[len(st)-1].kind == kind {
		*stack = st[:len(st)-1]
		popped = true
	}
	return currentTOMLPathLen(*stack, rootPathLen), popped
}

func (s *tomlScanner) scanValue(rootPathLen int) error {
	var stack []tomlContainer
	activePathLen := rootPathLen
	arrayDepth := 0

	for s.pos < len(s.src) {
		s.skipInlineSpace()
		if s.pos >= len(s.src) {
			break
		}
		c := s.src[s.pos]
		if c == '#' {
			s.pos = skipTOMLComment(s.src, s.pos)
			continue
		}
		if c == '\n' {
			s.pos++
			if len(stack) == 0 {
				return nil
			}
			continue
		}
		if len(stack) > 0 && stack[len(stack)-1].kind == '{' && stack[len(stack)-1].expectingKey {
			var stop bool
			var err error
			activePathLen, stop, err = s.scanInlineTableKey(&stack, rootPathLen)
			if err != nil || stop {
				return err
			}
			continue
		}
		switch c {
		case '"', '\'':
			s.pos = skipTOMLString(s.src, s.pos)
		case '[':
			s.pos++
			arrayDepth++
			if arrayDepth > maxTOMLArrayDepth {
				return fmt.Errorf("toml: arrays nested deeper than %d levels", maxTOMLArrayDepth)
			}
			if err := s.chargePath(activePathLen); err != nil {
				return err
			}
			stack = append(stack, tomlContainer{kind: '[', basePathLen: activePathLen, curPathLen: activePathLen})
		case '{':
			s.pos++
			if len(stack) > 0 && stack[len(stack)-1].kind == '[' {
				if err := s.chargePath(activePathLen); err != nil {
					return err
				}
			}
			stack = append(stack, tomlContainer{kind: '{', basePathLen: activePathLen, curPathLen: activePathLen, expectingKey: true})
		case ']':
			s.pos++
			var popped bool
			activePathLen, popped = popTOMLContainer(&stack, '[', rootPathLen)
			if popped {
				arrayDepth--
			}
		case '}':
			s.pos++
			activePathLen, _ = popTOMLContainer(&stack, '{', rootPathLen)
		case ',':
			s.pos++
			if len(stack) > 0 && stack[len(stack)-1].kind == '{' {
				stack[len(stack)-1].expectingKey = true
				activePathLen = stack[len(stack)-1].basePathLen
			}
		default:
			s.pos++
		}
	}
	return nil
}

func skipTOMLComment(src []byte, i int) int {
	for i < len(src) && src[i] != '\n' {
		i++
	}
	return i
}

func skipTOMLString(src []byte, i int) int {
	q := src[i]
	if i+2 < len(src) && src[i+1] == q && src[i+2] == q {
		return skipTOMLMultilineString(src, i+3, q)
	}
	i++
	for i < len(src) {
		if q == '"' && src[i] == '\\' {
			i += 2
			continue
		}
		if src[i] == q {
			return i + 1
		}
		if src[i] == '\n' {
			return i
		}
		i++
	}
	return len(src)
}

func skipTOMLMultilineString(src []byte, i int, q byte) int {
	for i < len(src) {
		if q == '"' && src[i] == '\\' {
			i += 2
			continue
		}
		if i+2 < len(src) && src[i] == q && src[i+1] == q && src[i+2] == q {
			i += 3
			for extra := 0; extra < 2 && i < len(src) && src[i] == q; extra++ {
				i++
			}
			return i
		}
		i++
	}
	return len(src)
}

// decodeEnv parses KEY=VALUE lines of a .env file. It skips blank lines and
// lines starting with "#" and allows an "export " prefix; single-quoted values
// are literal, double-quoted values unescape Go escape sequences such as \n.
func decodeEnv(src []byte) (map[string]any, error) {
	m := map[string]any{}
	for i, line := range strings.Split(string(src), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(strings.TrimPrefix(line, "export "), "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			return nil, fmt.Errorf("env: line %d: want KEY=VALUE", i+1)
		}
		if !isValidTopLevelKey(key) {
			return nil, fmt.Errorf("env: line %d: invalid key name", i+1)
		}
		value, err := unquoteEnv(strings.TrimSpace(value))
		if err != nil {
			return nil, fmt.Errorf("env: line %d: %w", i+1, err)
		}
		m[key] = value
	}
	return m, nil
}

// unquoteEnv removes the quotes around a .env value.
func unquoteEnv(v string) (string, error) {
	if len(v) < 2 || v[0] != v[len(v)-1] {
		return v, nil
	}
	switch v[0] {
	case '\'':
		return v[1 : len(v)-1], nil
	case '"':
		s, err := strconv.Unquote(v)
		if err != nil {
			// The value is left out: it may be a secret that ends up in logs.
			return "", fmt.Errorf("invalid quoted value: %w", err)
		}
		return s, nil
	default:
		return v, nil
	}
}

// decodeXML maps an XML document like Python's xmltodict: the root element is
// the only key, attributes become "@name" keys, text next to attributes or
// child elements becomes "#text", and repeated elements become lists.
func decodeXML(src []byte) (map[string]any, error) {
	dec := xml.NewDecoder(bytes.NewReader(src))
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil, errors.New("xml: no root element")
		}
		if err != nil {
			return nil, fmt.Errorf("xml: %w", err)
		}
		if start, ok := tok.(xml.StartElement); ok {
			v, err := decodeXMLElement(dec, start, 1)
			if err != nil {
				return nil, fmt.Errorf("xml: %w", err)
			}
			if err := checkXMLTrailing(dec); err != nil {
				return nil, err
			}
			return map[string]any{start.Name.Local: v}, nil
		}
	}
}

// checkXMLTrailing verifies that only comments, processing instructions, or
// whitespace appear after the root element.
func checkXMLTrailing(dec *xml.Decoder) error {
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("xml: %w", err)
		}
		switch t := tok.(type) {
		case xml.Comment, xml.ProcInst:
		case xml.CharData:
			if len(bytes.TrimSpace(t)) != 0 {
				return errors.New("xml: unexpected data after the root element")
			}
		default:
			return errors.New("xml: unexpected data after the root element")
		}
	}
}

// decodeXMLElement reads up to the end of start, which is nested depth levels
// deep, and returns nil for an empty element, a string for text only, and a map otherwise.
func decodeXMLElement(dec *xml.Decoder, start xml.StartElement, depth int) (any, error) {
	if depth > maxXMLDepth {
		return nil, fmt.Errorf("elements nested deeper than %d levels", maxXMLDepth)
	}
	m := map[string]any{}
	for _, a := range start.Attr {
		m["@"+a.Name.Local] = a.Value
	}
	var text strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, err //nolint:wrapcheck // decodeXML adds the context.
		}
		switch t := tok.(type) {
		case xml.StartElement:
			child, err := decodeXMLElement(dec, t, depth+1)
			if err != nil {
				return nil, err
			}
			addXMLChild(m, t.Name.Local, child)
		case xml.CharData:
			text.Write(t)
		case xml.EndElement:
			s := strings.TrimSpace(text.String())
			if len(m) == 0 {
				if s == "" {
					return nil, nil
				}
				return s, nil
			}
			if s != "" {
				m["#text"] = s
			}
			return m, nil
		}
	}
}

// addXMLChild stores child under name, collecting repeated names in a list.
func addXMLChild(m map[string]any, name string, child any) {
	prev, ok := m[name]
	if !ok {
		m[name] = child
		return
	}
	if list, ok := prev.([]any); ok {
		m[name] = append(list, child)
		return
	}
	m[name] = []any{prev, child}
}
