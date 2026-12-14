package pongo2

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
)

// maxFloatFormatDecimals caps the decimal places of floatformat, so that a
// template cannot request unbounded output.
const maxFloatFormatDecimals = 1000

// maxFloatFormatDigits is Django's cut-off: floatformat returns numbers whose
// digits and exponent add up to more than this unchanged.
const maxFloatFormatDigits = 200

// filterFloatformat formats a number with a given number of decimal places
// like Django: it reads the value as a decimal (floats as their shortest
// representation, like Python's str()) and rounds half up. Without an argument
// or with a negative one, integral numbers have no decimal places. A "g"
// suffix of the argument separates thousands with commas; "u" is accepted and
// has no effect, as pongo2 does not localize numbers.
//
// Usage:
//
//	{{ 3.14159|floatformat:2 }}
//
// Output: "3.14"
//
//	{{ 3.0|floatformat:2 }}
//
// Output: "3.00"
//
//	{{ 3.0|floatformat:-2 }}
//
// Output: "3" (integral, so no decimal places)
//
//	{{ 4.25|floatformat }}
//
// Output: "4.3" (default: -1, rounded half up)
//
//	{{ 6666.6666|floatformat:"2g" }}
//
// Output: "6,666.67"
func filterFloatformat(in *Value, param *Value) (*Value, error) {
	arg, argOK, err := parseFloatformatArg(param)
	if err != nil {
		return nil, &Error{Sender: "filter:floatformat", OrigError: err}
	}
	text, number, ok := floatformatInput(in)
	if !ok {
		return AsValue(""), nil
	}
	dec, ok := parsePyDecimal(number)
	if !ok {
		return AsValue(""), nil
	}
	if !argOK || dec.special || len(dec.digits) > maxFloatFormatDigits ||
		dec.exp > maxFloatFormatDigits || dec.exp < -maxFloatFormatDigits ||
		len(dec.digits)+absInt(dec.exp) > maxFloatFormatDigits {
		return AsValue(text), nil
	}

	// Check the signed value: the absolute value of math.MinInt overflows.
	if arg.places > maxFloatFormatDecimals || arg.places < -maxFloatFormatDecimals {
		return nil, &Error{
			Sender:    "filter:floatformat",
			OrigError: fmt.Errorf("filter floatformat doesn't support more than %v decimals", maxFloatFormatDecimals),
		}
	}
	places := absInt(arg.places)
	if arg.places <= 0 && dec.isIntegral() {
		places = 0
	}
	s := dec.round(places)
	if arg.grouping {
		s = groupThousands(s)
	}
	return AsSafeValue(s), nil
}

// floatformatArg is the parsed argument of floatformat.
type floatformatArg struct {
	places   int  // decimal places; if not positive, integral numbers have none
	grouping bool // whether to separate thousands (the "g" suffix)
}

// parseFloatformatArg parses the argument of floatformat like Django: an
// integer, -1 if missing, optionally followed by the suffixes "g" and "u". ok
// is false if the argument is no integer; an empty string is an error.
func parseFloatformatArg(param *Value) (arg floatformatArg, ok bool, err error) {
	arg.places = -1
	switch {
	case param.IsNil():
		return arg, true, nil
	case param.IsFloat():
		f := param.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return arg, false, nil
		}
		// Truncate like Python's int(); clamping keeps huge values too large.
		arg.places = int(max(min(f, math.MaxInt32), math.MinInt32))
		return arg, true, nil
	case !param.IsString():
		arg.places, ok = pyInt(param)
		return arg, ok, nil
	}

	s := param.String()
	switch {
	case s == "":
		return arg, false, errors.New("floatformat argument must not be empty")
	case strings.HasSuffix(s, "gu") || strings.HasSuffix(s, "ug"):
		// Django groups unlocalized numbers by NUMBER_GROUPING, which
		// defaults to no grouping.
		s = s[:len(s)-2]
	case strings.HasSuffix(s, "g"):
		arg.grouping = true
		s = s[:len(s)-1]
	case strings.HasSuffix(s, "u"):
		s = s[:len(s)-1]
	}
	if s == "" {
		return arg, true, nil
	}
	arg.places, ok = parsePyInt(s)
	return arg, ok, nil
}

// floatformatInput returns in as text like Python's str() and the number
// Django's floatformat reads from it; ok is false for non-numeric types.
func floatformatInput(in *Value) (text, number string, ok bool) {
	rv := in.getResolvedValue()
	switch rv.Kind() {
	case reflect.String:
		text = rv.String()
	case reflect.Float32:
		text = pyFloatStr(rv.Float(), 32)
	case reflect.Float64:
		text = pyFloatStr(rv.Float(), 64)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		text = strconv.FormatInt(rv.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		text = strconv.FormatUint(rv.Uint(), 10)
	case reflect.Bool:
		if rv.Bool() {
			return "True", "1.0", true
		}
		return "False", "0.0", true
	default:
		return "", "", false
	}
	return text, text, true
}

// pyFloatStr formats f like Python's str(): the shortest decimal that reads
// back as f (for floats of bitSize bits), in exponent notation below 1e-4 and
// from 1e16 on.
func pyFloatStr(f float64, bitSize int) string {
	switch {
	case math.IsNaN(f):
		return "nan"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	}
	var buf [32]byte
	if a := math.Abs(f); a != 0 && (a < 1e-4 || a >= 1e16) {
		return string(strconv.AppendFloat(buf[:0], f, 'e', -1, bitSize))
	}
	b := strconv.AppendFloat(buf[:0], f, 'f', -1, bitSize)
	if !bytes.Contains(b, []byte(".")) {
		b = append(b, '.', '0')
	}
	return string(b)
}

// pyDecimal is a number like Python's Decimal: digits times ten to the power
// of exp, or an infinity or NaN if special.
type pyDecimal struct {
	neg     bool
	digits  string // without leading zeros, but at least one digit
	exp     int
	special bool
}

// parsePyDecimal parses s like Python's Decimal(s): surrounding whitespace, a
// sign and an exponent are allowed, and so are infinities and NaN; underscores
// are ignored anywhere.
func parsePyDecimal(s string) (pyDecimal, bool) {
	var d pyDecimal
	s = strings.ReplaceAll(strings.TrimSpace(s), "_", "")
	if s != "" && (s[0] == '+' || s[0] == '-') {
		d.neg, s = s[0] == '-', s[1:]
	}
	for _, special := range [...]string{"inf", "infinity", "nan", "snan"} {
		if strings.EqualFold(s, special) {
			d.special = true
			return d, true
		}
	}

	mantissa, exp := s, 0
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		var ok bool
		if exp, ok = parsePyExponent(s[i+1:]); !ok {
			return d, false
		}
		mantissa = s[:i]
	}
	intPart, fracPart, _ := strings.Cut(mantissa, ".")
	if !isDigits(intPart) || !isDigits(fracPart) || len(intPart)+len(fracPart) == 0 {
		return d, false
	}
	if intPart = strings.TrimLeft(intPart, "0"); intPart == "" {
		d.digits = strings.TrimLeft(fracPart, "0")
	} else {
		d.digits = intPart + fracPart
	}
	if d.digits == "" {
		d.digits = "0"
	}
	if exp < math.MinInt+len(fracPart) {
		d.exp = math.MinInt
	} else {
		d.exp = exp - len(fracPart)
	}
	return d, true
}

// parsePyExponent parses the exponent of a Python decimal, a signed integer;
// exponents too large for an int32 are clamped, which keeps them too large for
// floatformat.
func parsePyExponent(s string) (int, bool) {
	sign := 1
	if s != "" && (s[0] == '+' || s[0] == '-') {
		if s[0] == '-' {
			sign = -1
		}
		s = s[1:]
	}
	if s == "" || !isDigits(s) {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil || n > math.MaxInt32 {
		n = math.MaxInt32
	}
	return sign * n, true
}

// pyDigits returns s without underscores if s is empty or a run of digits in
// which single underscores may separate digits, like in Python's integers.
func pyDigits(s string) (string, bool) {
	if s != "" && (s[0] == '_' || s[len(s)-1] == '_' || strings.Contains(s, "__")) {
		return "", false
	}
	s = strings.ReplaceAll(s, "_", "")
	return s, isDigits(s)
}

// isDigits reports whether s consists of ASCII digits only; it may be empty.
func isDigits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// isIntegral reports whether d has no fractional part.
func (d pyDecimal) isIntegral() bool {
	if d.exp >= 0 {
		return true
	}
	return strings.Trim(d.digits[max(len(d.digits)+d.exp, 0):], "0") == ""
}

// round formats d with the given number of decimal places, rounding half up
// (away from zero) like Django; a result of zero has no sign.
func (d pyDecimal) round(places int) string {
	// scaled gets the digits of d times ten to the power of places, rounded
	// to an integer.
	keep := len(d.digits) + d.exp + places
	scaled := make([]byte, 0, max(keep, 0)+1)
	if keep > 0 {
		scaled = append(scaled, d.digits[:min(keep, len(d.digits))]...)
		for range keep - len(d.digits) {
			scaled = append(scaled, '0')
		}
	}
	if keep >= 0 && keep < len(d.digits) && d.digits[keep] >= '5' {
		scaled = incrementDigits(scaled)
	}

	scaled = bytes.TrimLeft(scaled, "0")
	intLen := len(scaled) - places
	var b strings.Builder
	b.Grow(len(scaled) + places + 3)
	if d.neg && len(scaled) > 0 {
		b.WriteByte('-')
	}
	if intLen > 0 {
		b.Write(scaled[:intLen])
	} else {
		b.WriteByte('0')
	}
	if places > 0 {
		b.WriteByte('.')
		for range -intLen {
			b.WriteByte('0')
		}
		b.Write(scaled[max(intLen, 0):])
	}
	return b.String()
}

// incrementDigits adds one to the decimal number b, in place unless it
// consists of nines only.
func incrementDigits(b []byte) []byte {
	for i := len(b) - 1; i >= 0; i-- {
		if b[i] < '9' {
			b[i]++
			return b
		}
		b[i] = '0'
	}
	return append([]byte{'1'}, b...)
}

// groupThousands separates the thousands of the integer part of the formatted
// number s with commas, like Django's English number format.
func groupThousands(s string) string {
	var b strings.Builder
	if strings.HasPrefix(s, "-") {
		b.WriteByte('-')
		s = s[1:]
	}
	intPart, frac, hasFrac := strings.Cut(s, ".")
	for i := range len(intPart) {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(intPart[i])
	}
	if hasFrac {
		b.WriteString("." + frac)
	}
	return b.String()
}

// absInt returns the absolute value of n, clamping math.MinInt to math.MaxInt
// so the result is never negative.
func absInt(n int) int {
	if n == math.MinInt {
		return math.MaxInt
	}
	if n < 0 {
		return -n
	}
	return n
}
