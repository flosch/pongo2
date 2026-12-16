package pongo2_test

import (
	"math"
	"strings"
	"testing"

	"github.com/flosch/pongo2/v8"
)

// TestRangeExtremeBounds checks that range counts its numbers without
// overflowing at the bounds of int.
func TestRangeExtremeBounds(t *testing.T) {
	ctx := pongo2.Context{"lo": math.MinInt, "hi": math.MaxInt}
	tests := []struct {
		tpl, want, wantErr string
	}{
		{tpl: `{{ range(lo, hi)|length }}`, wantErr: "range of 18446744073709551615 numbers is too large"},
		{tpl: `{{ range(hi, lo, -1)|length }}`, wantErr: "range of 18446744073709551615 numbers is too large"},
		{tpl: `{{ range(hi, lo, lo)|join:"," }}`, want: "9223372036854775807,-1"},
		{tpl: `{{ range(lo, hi, hi)|join:"," }}`, want: "-9223372036854775808,-1,9223372036854775806"},
		{tpl: `{{ range(hi - 2, hi)|join:"," }}`, want: "9223372036854775805,9223372036854775806"},
	}
	for _, tt := range tests {
		t.Run(tt.tpl, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.tpl)
			if err != nil {
				t.Fatal(err)
			}
			got, err := tpl.Execute(ctx)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("got error %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRuntimeErrorsOmitContextValues(t *testing.T) {
	t.Parallel()
	secret := "DUMMY_SECRET_" + strings.Repeat("S", 200) + "\nFORGED_LOG: admin=true"
	ctx := pongo2.Context{
		"secret":      secret,
		"secret_many": "a,b,c," + secret,
	}
	cases := []struct {
		name string
		tpl  string
	}{
		{"range non-integer", `{{ range(secret) }}`},
		{"yesno too few", `{{ true|yesno:secret }}`},
		{"yesno too many", `{{ true|yesno:secret_many }}`},
		{"removetags invalid tag", `{{ "x"|removetags:secret }}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tpl, err := pongo2.FromString(tc.tpl)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			_, err = tpl.Execute(ctx)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			msg := err.Error()
			if strings.Contains(msg, "DUMMY_SECRET") || strings.Contains(msg, "FORGED_LOG") || strings.Contains(msg, "\n") {
				t.Errorf("error message leaked runtime context value: %q", msg)
			}
		})
	}
}
