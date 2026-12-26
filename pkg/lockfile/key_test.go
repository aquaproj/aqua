package lockfile_test

import (
	"strings"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/lockfile"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
	"github.com/google/go-cmp/cmp"
)

func newKey(t *testing.T, name, version string, vars map[string]any) *lockfile.Key {
	t.Helper()
	key, err := lockfile.NewKey(&aqua.Package{Name: name, Version: version, Vars: vars})
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestVarVariants(t *testing.T) {
	t.Parallel()
	got, err := lockfile.VarVariants(map[string]any{
		"channel": "beta", "int": 3, "uint": uint64(4), "float": 1.25, "bool": true, "empty": "", "libc": "musl",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"vars.channel": "beta", "vars.int": "3", "vars.uint": "4", "vars.float": "1.25", "vars.bool": "true", "vars.empty": "", "vars.libc": "musl",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}
}

func TestNewKey_invalid(t *testing.T) {
	t.Parallel()
	for name, pkg := range map[string]*aqua.Package{
		"list":                {Version: "v1.0.0", Vars: map[string]any{"x": []any{"a"}}},
		"map":                 {Version: "v1.0.0", Vars: map[string]any{"x": map[string]any{"a": "b"}}},
		"null":                {Version: "v1.0.0", Vars: map[string]any{"x": nil}},
		"template in a value": {Version: "v1.0.0", Vars: map[string]any{"x": `{{"."}}{{"."}}`}},
		"one brace":           {Version: "v1.0.0", Vars: map[string]any{"x": "a{"}},
		"dots in a value":     {Version: "v1.0.0", Vars: map[string]any{"x": "../x"}},
		"dots in version":     {Version: "../x"},
		"template in version": {Version: `v1{{"."}}{{"."}}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := lockfile.NewKey(pkg); err == nil || !strings.Contains(err.Error(), "must") {
				t.Errorf("got %v, want an error saying what is allowed", err)
			}
		})
	}
}

func TestLockFile_Find_vars(t *testing.T) {
	t.Parallel()
	entry := func(checksum string, variants map[string]string) *lockfile.Entry {
		return &lockfile.Entry{Name: "foo/foo", Version: "v1.0.0", OS: "linux", Arch: "amd64", Checksum: checksum, Variants: variants}
	}
	lf := &lockfile.LockFile{Packages: []*lockfile.Entry{
		entry("beta", map[string]string{"vars.channel": "beta"}),
		entry("beta-musl", map[string]string{"vars.channel": "beta", "libc": "musl"}),
		entry("beta-x", map[string]string{"vars.channel": "beta", "vars.x": "1"}),
		entry("libc-var", map[string]string{"vars.libc": "musl"}),
		entry("default", nil),
	}}
	for name, tt := range map[string]struct {
		vars map[string]any
		libc string
		want string
	}{
		"no variables":                 {want: "default"},
		"no variables on musl":         {libc: "musl", want: "default"},
		"a value":                      {vars: map[string]any{"channel": "beta"}, libc: "glibc", want: "beta"},
		"a value and libc":             {vars: map[string]any{"channel": "beta"}, libc: "musl", want: "beta-musl"},
		"two variables":                {vars: map[string]any{"channel": "beta", "x": 1}, want: "beta-x"},
		"a variable named libc":        {vars: map[string]any{"libc": "musl"}, libc: "glibc", want: "libc-var"},
		"another value":                {vars: map[string]any{"channel": "stable"}},
		"a variable no entry has":      {vars: map[string]any{"channel": "beta", "y": "1"}},
		"a subset of an entry's names": {vars: map[string]any{"x": "1"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			key := newKey(t, "foo/foo", "v1.0.0", tt.vars)
			got := ""
			if e := lf.Find(key, &runtime.Runtime{GOOS: "linux", GOARCH: "amd64", LibC: tt.libc}); e != nil {
				got = e.Checksum
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
			if has := lf.Has(key); has != (tt.want != "") {
				t.Errorf("Has returned %v", has)
			}
		})
	}
}

// Removing one build of a package leaves the others.
func TestLockFile_Remove_vars(t *testing.T) {
	t.Parallel()
	lf := &lockfile.LockFile{Packages: []*lockfile.Entry{
		{Name: "foo/foo", Version: "v1.0.0", Checksum: "default"},
		{Name: "foo/foo", Version: "v1.0.0", Checksum: "beta", Variants: map[string]string{"vars.channel": "beta"}},
	}}
	lf.Remove(newKey(t, "foo/foo", "v1.0.0", nil))
	if len(lf.Packages) != 1 || lf.Packages[0].Checksum != "beta" {
		t.Errorf("got %+v, want only the entry with the variable", lf.Packages)
	}
}
