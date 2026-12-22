package aqua_test

import (
	"strings"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"go.yaml.in/yaml/v2"
)

func TestPackage_ValidateVars(t *testing.T) {
	t.Parallel()
	const (
		dotDot    = "the package variable must not contain '..'"
		forbidden = "the package variable must not contain '?'"
		hyphen    = "the package variable must not start with '-'"
	)
	// The variables are written in YAML so that the values have the types aqua.yaml gives them.
	data := []struct {
		name   string
		vars   string
		errMsg string
	}{
		{name: "no variable", vars: `{}`},
		{name: "string", vars: `{channel: stable}`},
		{name: "version", vars: `{go_version: 1.26.4}`},
		{name: "float", vars: `{go_version: 1.25}`},
		{name: "int", vars: `{a: 1}`},
		{name: "bool", vars: `{a: true}`},
		{name: "null", vars: `{a: null}`},
		{name: "empty", vars: `{a: ""}`},
		{name: "slash, @, + and hyphen", vars: `{a: "a/b@c+d-e"}`},
		{name: "list", vars: `{a: [x, 1, {b: c}]}`},
		{name: "parent directory", vars: `{a: ../x}`, errMsg: dotDot},
		{name: "two dots in a segment", vars: `{a: x..y}`, errMsg: dotDot},
		{name: "encoded parent directory", vars: `{a: "%2e%2e/x"}`, errMsg: forbidden},
		{name: "query", vars: `{a: "x?y"}`, errMsg: forbidden},
		{name: "fragment", vars: `{a: "x#y"}`, errMsg: forbidden},
		{name: "backslash", vars: `{a: 'x\y'}`, errMsg: forbidden},
		{name: "control character", vars: `{a: "x\ny"}`, errMsg: forbidden},
		{name: "leading hyphen", vars: `{a: -x}`, errMsg: hyphen},
		{name: "negative number", vars: `{a: -1}`, errMsg: hyphen},
		{name: "in a list", vars: `{a: [x, ../y]}`, errMsg: dotDot},
		{name: "in a nested map", vars: `{a: {b: [{c: ../y}]}}`, errMsg: dotDot},
		{name: "in a map key", vars: `{a: {../b: c}}`, errMsg: dotDot},
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			pkg := &aqua.Package{}
			if err := yaml.Unmarshal([]byte("name: foo/foo@v1.0.0\nvars: "+d.vars), pkg); err != nil {
				t.Fatal(err)
			}
			err := pkg.ValidateVars()
			if d.errMsg == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil {
				t.Fatal("error must be returned")
			}
			if !strings.Contains(err.Error(), d.errMsg) {
				t.Fatalf("the error %q doesn't contain %q", err, d.errMsg)
			}
		})
	}
}

func TestPackage_ValidateVars_order(t *testing.T) {
	t.Parallel()
	pkg := &aqua.Package{Vars: map[string]any{"c": "x..y", "b": "-x", "a": "x"}}
	for range 20 {
		if err := pkg.ValidateVars(); err == nil || err.Error() != "the package variable must not start with '-'" {
			t.Fatalf("the first invalid variable by name must be reported: %v", err)
		}
	}
}
