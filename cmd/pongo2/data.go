package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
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
	var v any
	if err := yaml.Unmarshal(src, &v); err != nil {
		return nil, err //nolint:wrapcheck // The message already starts with "yaml: ".
	}
	return toMap(v)
}

// decodeTOML parses a TOML document.
func decodeTOML(src []byte) (map[string]any, error) {
	var m map[string]any
	if err := toml.Unmarshal(src, &m); err != nil {
		return nil, err //nolint:wrapcheck // The message already starts with "toml: ".
	}
	return toMap(m)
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
