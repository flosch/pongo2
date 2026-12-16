package pongo2

import (
	"errors"
	"math"
	"testing"
	"time"
)

func TestParserExpressionFixes(t *testing.T) {
	ctx := Context{
		"x":      3,
		"mytime": time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
		"big_u":  uint64(math.MaxUint64),
		"max_i":  uint64(math.MaxInt64),
	}

	tests := []struct {
		name     string
		tpl      string
		expected string
		wantErr  bool
	}{
		// Unary minus / plus precedence and RHS support
		{name: "negative literal with add filter", tpl: `{{ -5|add:10 }}`, expected: "5"},
		{name: "negative literal with escape filter", tpl: `{{ -5|escape }}`, expected: "-5"},
		{name: "negative literal with stringformat", tpl: `{{ -5|stringformat:"%d" }}`, expected: "-5"},
		{name: "unary minus power precedence consistent", tpl: `{{ -2 ^ 2 }}|{{ 0 + -2 ^ 2 }}`, expected: "-4.000000|-4.000000"},
		{name: "unary minus on RHS of mul", tpl: `{{ 2 * -x }}`, expected: "-6"},
		{name: "unary minus on RHS of power", tpl: `{{ 2 ^ -x }}`, expected: "0.125000"},
		{name: "unary minus on RHS of add", tpl: `{{ 10 + -x }}`, expected: "7"},
		{name: "unary minus on parenthesized RHS", tpl: `{{ 2 * -(1 + 2) }}`, expected: "-6"},
		{name: "double unary minus", tpl: `{{ --x }}`, expected: "3"},
		{name: "unary plus on RHS of mul", tpl: `{{ 2 * +3 }}`, expected: "6"},
		{name: "unary plus on non-number errors", tpl: `{{ +"hello" }}`, wantErr: true},

		// Chained comparisons and not in
		{name: "chained less-than true", tpl: `{{ 1 < 2 < 3 }}`, expected: "True"},
		{name: "chained greater-than false", tpl: `{{ 5 > 3 > 10 }}`, expected: "False"},
		{name: "chained mixed bounds false", tpl: `{{ -1 < 2 < 1 }}`, expected: "False"},
		{name: "chained equality", tpl: `{{ 1 == 1 == 1 }}|{{ 1 == 1 == 2 }}`, expected: "True|False"},
		{name: "not in operator", tpl: `{{ "a" not in "bc" }}|{{ "a" not in "abc" }}`, expected: "True|False"},
		{name: "chained in and equality", tpl: `{{ "a" in "abc" == "abc" }}`, expected: "True"},

		// compareOrdered non-numeric types & uint64
		{name: "missing var ordering is false", tpl: `{{ missing <= 0 }}|{{ missing >= 0 }}|{{ missing < 1 }}`, expected: "False|False|False"},
		{name: "bool ordering is false", tpl: `{{ true <= false }}|{{ false >= true }}`, expected: "False|False"},
		{name: "time vs int ordering is false", tpl: `{{ mytime <= 0 }}|{{ mytime < 1.0 }}`, expected: "False|False"},
		{name: "uint64 ordering beyond MaxInt", tpl: `{{ big_u > max_i }}|{{ big_u <= max_i }}`, expected: "True|False"},

		// Float modulo
		{name: "float modulo non-zero", tpl: `{{ 5 % 0.5 }}|{{ 10 % 3.5 }}`, expected: "0.000000|3.000000"},
		{name: "float modulo zero errors", tpl: `{{ 5 % 0.0 }}`, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := FromString(tt.tpl)
			if err != nil {
				t.Fatalf("parse(%q): %v", tt.tpl, err)
			}
			out, err := tpl.Execute(ctx)
			if tt.wantErr {
				if err == nil {
					t.Errorf("got %q, want error", out)
				}
				return
			}
			if err != nil {
				t.Fatalf("execute(%q): %v", tt.tpl, err)
			}
			if out != tt.expected {
				t.Errorf("got %q, want %q", out, tt.expected)
			}
		})
	}

	t.Run("WrapUntilTag empty args preserves token position", func(t *testing.T) {
		_, err := FromString(`{% if true %}x{% elif %}{% endif %}`)
		var pErr *Error
		if !errors.As(err, &pErr) {
			t.Fatalf("expected *Error, got %v", err)
		}
		if pErr.Line != 1 || pErr.Column <= 0 {
			t.Errorf("error location Line=%d Col=%d, want Line=1 Col>0 (%v)", pErr.Line, pErr.Column, err)
		}
	})
}

// TestUnaryPlusNumericLiterals ensures unary '+' on integer and float literals
// folds symmetrically with unary '-' for filters and filter arguments.
func TestUnaryPlusNumericLiterals(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		tpl  string
		want string
	}{
		{name: "positive float with floatformat", tpl: `{{ +1.5|floatformat:1 }}`, want: "1.5"},
		{name: "positive int with stringformat", tpl: `{{ +5|stringformat:"%d" }}`, want: "5"},
		{name: "positive zero with default", tpl: `{{ +0|default:"x" }}`, want: "x"},
		{name: "positive literal as filter arg", tpl: `{{ 5|add:+3 }}`, want: "8"},
		{name: "positive float literal as filter arg", tpl: `{{ 1.5|add:+2.5 }}`, want: "4.000000"},
		{name: "positive literal with power", tpl: `{{ +2 ^ 2 }}`, want: "4.000000"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tpl, err := FromString(tc.tpl)
			if err != nil {
				t.Fatalf("parse(%q): %v", tc.tpl, err)
			}
			got, err := tpl.Execute(nil)
			if err != nil {
				t.Fatalf("execute(%q): %v", tc.tpl, err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
