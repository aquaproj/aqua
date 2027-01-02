package expr_test

import (
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/expr"
	"github.com/google/go-cmp/cmp"
)

func TestEvaluateChecksum(t *testing.T) { //nolint:funlen
	t.Parallel()
	content := map[string]any{
		"version": "3.13.0",
		"packages": []any{
			map[string]any{"download": "3.13.0/foo-linux.zip", "sha256": "aaaa"},
			map[string]any{"download": "3.13.0/foo-darwin.zip", "sha256": "bbbb"},
		},
	}
	const fromPairs = `Content.version != Version ? {} : fromPairs(map(Content.packages, {[split(.download, "/")[-1], .sha256]}))`
	data := []struct {
		name       string
		expression string
		version    string
		exp        map[string]string
		isErr      bool
	}{
		{
			name:       "fromPairs",
			expression: fromPairs,
			version:    "3.13.0",
			exp:        map[string]string{"foo-linux.zip": "aaaa", "foo-darwin.zip": "bbbb"},
		},
		{
			name:       "another version",
			expression: fromPairs,
			version:    "3.7.0",
			exp:        map[string]string{},
		},
		{
			name:       "map literal",
			expression: `{"foo-linux.zip": Content.packages[0].sha256}`,
			exp:        map[string]string{"foo-linux.zip": "aaaa"},
		},
		{
			name:       "nil",
			expression: `nil`,
			exp:        map[string]string{},
		},
		{
			name:       "not a map",
			expression: `Content.version`,
			isErr:      true,
		},
		{
			name:       "not a string",
			expression: `{"foo-linux.zip": 1}`,
			isErr:      true,
		},
		{
			name:       "not a string key",
			expression: `fromPairs([[1, "aaaa"]])`,
			isErr:      true,
		},
		{
			name:       "syntax error",
			expression: `{`,
			isErr:      true,
		},
		{
			name:       "evaluation error",
			expression: `Content.packages[5].sha256`,
			isErr:      true,
		},
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			m, err := expr.EvaluateChecksum(d.expression, content, d.version)
			if d.isErr {
				if err == nil {
					t.Fatal("error must be returned")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(d.exp, m); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}
