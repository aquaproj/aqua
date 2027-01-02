package resolve_test

import (
	"strings"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/lockfile"
	"github.com/aquaproj/aqua/v2/pkg/resolve"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
	"github.com/google/go-cmp/cmp"
)

func resolveVars(t *testing.T, info *registry.PackageInfo, vars map[string]any) []*lockfile.Package {
	t.Helper()
	info.RepoOwner = "foo"
	info.RepoName = "foo"
	info.SupportedEnvs = registry.SupportedEnvs{"linux/amd64"}
	pkgs, err := resolve.Resolve(logger(), &resolve.Param{PkgName: "foo/foo", Version: "v1.0.0", PkgInfo: info, Vars: vars})
	if err != nil {
		t.Fatal(err)
	}
	return pkgs
}

// The values of aqua.yaml win over the defaults, and are recorded in the variants. The
// defaults aren't, and the caller's map is left as it is.
func TestResolve_vars(t *testing.T) {
	t.Parallel()
	info := &registry.PackageInfo{
		Type:  "github_release",
		Asset: "foo_{{.Vars.go_version}}_{{.Vars.channel}}.tar.gz",
		Vars:  []*registry.Var{{Name: "go_version", Required: true}, {Name: "channel", Default: "stable"}},
	}
	vars := map[string]any{"go_version": 1.26}
	pkgs := resolveVars(t, info, vars)
	if len(pkgs) != 1 {
		t.Fatalf("got %d entries, want 1", len(pkgs))
	}
	if want := "foo_1.26_stable.tar.gz"; pkgs[0].Asset != want {
		t.Errorf("asset is %q, want %q", pkgs[0].Asset, want)
	}
	if diff := cmp.Diff(map[string]string{"vars.go_version": "1.26"}, pkgs[0].Variants); diff != "" {
		t.Errorf("variants (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(map[string]any{"go_version": 1.26}, vars); diff != "" {
		t.Errorf("the given variables changed (-want +got):\n%s", diff)
	}
}

// A glibc entry that says what the unconstrained one does is dropped with variables too, and
// one that differs keeps both its libc and the variables.
func TestResolve_varsAndLibc(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		asset string
		want  []map[string]string
	}{
		"redundant": {
			asset: "foo_{{.Vars.channel}}.tar.gz",
			want:  []map[string]string{{"vars.channel": "beta"}},
		},
		"different": {
			asset: "foo_{{.Vars.channel}}_glibc.tar.gz",
			want:  []map[string]string{{"vars.channel": "beta"}, {"libc": "glibc", "vars.channel": "beta"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pkgs := resolveVars(t, &registry.PackageInfo{
				Type:  "github_release",
				Asset: "foo_{{.Vars.channel}}.tar.gz",
				Vars:  []*registry.Var{{Name: "channel", Default: "stable"}},
				Overrides: []*registry.Override{{
					GOOS: "linux", Variants: registry.Variants{{Key: "libc", Value: "glibc"}}, Asset: tt.asset,
				}},
			}, map[string]any{"channel": "beta"})
			got := make([]map[string]string, len(pkgs))
			for i, pkg := range pkgs {
				got[i] = pkg.Variants
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("variants (-want +got):\n%s", diff)
			}
		})
	}
}

// The path is resolved with the variables, defaults included, since the entry doesn't have
// them when it is installed.
func TestResolve_varsInPath(t *testing.T) {
	t.Parallel()
	for _, typ := range []string{"go_install", "github_content"} {
		for want, vars := range map[string]map[string]any{"stable": nil, "beta": {"channel": "beta"}} {
			t.Run(typ+" "+want, func(t *testing.T) {
				t.Parallel()
				pkgs := resolveVars(t, &registry.PackageInfo{
					Type: typ,
					Path: "example.com/{{.Vars.channel}}/cmd",
					Vars: []*registry.Var{{Name: "channel", Default: "stable"}},
				}, vars)
				if p := "example.com/" + want + "/cmd"; pkgs[0].Path != p {
					t.Errorf("path is %q, want %q", pkgs[0].Path, p)
				}
				installed := &config.Package{Package: &aqua.Package{Name: "foo/foo", Version: "v1.0.0"}, PackageInfo: pkgs[0].PackageInfo()}
				p, err := installed.PkgPath(&runtime.Runtime{GOOS: "linux", GOARCH: "amd64"})
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(p, want) {
					t.Errorf("installed at %q, want a path with %q", p, want)
				}
			})
		}
	}
}
