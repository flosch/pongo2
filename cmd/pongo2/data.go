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
		if sm, ok := v.(map[string]any); ok {
			if dm, ok := dst[k].(map[string]any); ok {
				merge(dm, sm)
				continue
			}
		}
		dst[k] = v
	}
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
		m := data
		for _, p := range path[:len(path)-1] {
			next, ok := m[p].(map[string]any)
			if !ok {
				next = map[string]any{}
				m[p] = next
			}
			m = next
		}
		m[path[len(path)-1]] = value
	}
	return nil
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

// decodeYAML parses the first document of a YAML stream.
func decodeYAML(src []byte) (map[string]any, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, err //nolint:wrapcheck // The message already starts with "yaml: ".
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return map[string]any{}, nil
	}
	if err := checkYAMLExpansion(doc.Content[0], newYAMLBudget(len(src)), 0); err != nil {
		return nil, err
	}
	var v any
	if err := doc.Decode(&v); err != nil {
		return nil, err //nolint:wrapcheck // The message already starts with "yaml: ".
	}
	return toMap(v)
}

type yamlBudget struct {
	nodes    int
	maxNodes int
	bytes    int
	maxBytes int
	active   map[*yaml.Node]bool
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

func checkYAMLExpansion(node *yaml.Node, b *yamlBudget, depth int) error {
	if node == nil {
		return nil
	}
	if depth > maxYAMLDepth {
		return fmt.Errorf("yaml: nested deeper than %d levels", maxYAMLDepth)
	}
	if err := b.chargeNode(); err != nil {
		return err
	}
	switch node.Kind {
	case yaml.AliasNode:
		target := node.Alias
		if target == nil {
			return nil
		}
		if b.active[target] {
			return errors.New("yaml: document contains cyclic alias")
		}
		b.active[target] = true
		err := checkYAMLExpansion(target, b, depth+1)
		delete(b.active, target)
		return err
	case yaml.ScalarNode:
		return b.chargeBytes(len(node.Value))
	case yaml.DocumentNode, yaml.SequenceNode, yaml.MappingNode:
		for _, child := range node.Content {
			if err := checkYAMLExpansion(child, b, depth+1); err != nil {
				return err
			}
		}
	default:
	}
	return nil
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
