package config_test

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
)

func TestListPackages_invalidVars(t *testing.T) { //nolint:funlen
	t.Parallel()
	registries := map[string]*registry.Config{
		"standard": {
			PackageInfos: registry.PackageInfos{
				{
					Type:      "http",
					RepoOwner: "foo",
					RepoName:  "foo",
					URL:       "https://example.com/{{.Vars.channel}}/{{.Vars.suffix}}/foo.tar.gz",
					Vars: []*registry.Var{
						{Name: "channel", Default: "stable"},
						// The registry's own default isn't validated.
						{Name: "suffix", Default: "-musl"},
					},
				},
			},
		},
	}
	lists := map[string]func(logger *slog.Logger, cfg *aqua.Config) ([]*config.Package, bool){
		"ListPackages": func(logger *slog.Logger, cfg *aqua.Config) ([]*config.Package, bool) {
			return config.ListPackages(logger, cfg, &runtime.Runtime{GOOS: "linux", GOARCH: "amd64"}, registries)
		},
		"ListPackagesNotOverride": func(logger *slog.Logger, cfg *aqua.Config) ([]*config.Package, bool) {
			return config.ListPackagesNotOverride(logger, cfg, registries)
		},
	}
	for name, list := range lists {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cfg := &aqua.Config{
				Packages: []*aqua.Package{
					{Name: "foo/foo", Registry: "standard", Version: "v1.0.0", Vars: map[string]any{"channel": "../x"}},
					{Name: "foo/foo", Registry: "standard", Version: "v2.0.0", Vars: map[string]any{"undeclared": "../x"}},
					{Name: "foo/foo", Registry: "standard", Version: "v3.0.0", Vars: map[string]any{"channel": "beta"}},
					{Name: "foo/foo", Registry: "standard", Version: "v4.0.0"},
				},
				Registries: aqua.Registries{
					"standard": {Name: "standard", Type: "local", Path: "registry.yaml"},
				},
			}
			buf := &bytes.Buffer{}
			pkgs, failed := list(slog.New(slog.NewTextHandler(buf, nil)), cfg)
			if !failed {
				t.Error("failed should be true")
			}
			versions := make([]string, len(pkgs))
			for i, pkg := range pkgs {
				versions[i] = pkg.Package.Version
			}
			if got := strings.Join(versions, ","); got != "v3.0.0,v4.0.0" {
				t.Errorf("only the valid packages should be listed: %s", got)
			}
			for _, s := range []string{
				`msg="ignore a package because a package variable is invalid"`,
				`error="the package variable must not contain '..'"`,
				"package_name=foo/foo",
				"package_version=v1.0.0",
				"var_name=channel",
				"var_name=undeclared",
				"var_value=../x",
			} {
				if out := buf.String(); !strings.Contains(out, s) {
					t.Errorf("the log doesn't contain %s: %s", s, out)
				}
			}
		})
	}
}

func TestPackage_ValidateVars(t *testing.T) {
	t.Parallel()
	pkgInfo := &registry.PackageInfo{
		Vars: []*registry.Var{
			{Name: "suffix", Default: "-musl"},
			{Name: "no_default"},
		},
	}
	data := []struct {
		name  string
		vars  map[string]any
		isErr bool
	}{
		{name: "no variable"},
		{name: "valid", vars: map[string]any{"suffix": "gnu", "no_default": "x"}},
		{name: "another value than the default", vars: map[string]any{"suffix": "-gnu"}, isErr: true},
		{name: "the default of another variable", vars: map[string]any{"no_default": "-musl"}, isErr: true},
		{name: "undeclared", vars: map[string]any{"foo": "../x"}, isErr: true},
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			pkg := &config.Package{Package: &aqua.Package{Vars: d.vars}, PackageInfo: pkgInfo}
			if err := pkg.ApplyVars(); err != nil {
				t.Fatal(err)
			}
			if err := pkg.ValidateVars(); (err != nil) != d.isErr {
				t.Fatalf("isErr %v, got %v", d.isErr, err)
			}
		})
	}
}
