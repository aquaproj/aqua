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
	"github.com/google/go-cmp/cmp"
)

func TestListPackages(t *testing.T) { //nolint:funlen
	t.Parallel()
	registries := map[string]*registry.Config{
		"standard": {
			PackageInfos: registry.PackageInfos{
				{
					Type:      "github_release",
					RepoOwner: "suzuki-shunsuke",
					RepoName:  "tfcmt",
					Asset:     "tfcmt_{{.OS}}_{{.Arch}}.tar.gz",
				},
				{
					Type:      "github_release",
					RepoOwner: "suzuki-shunsuke",
					RepoName:  "required-var",
					Asset:     "required-var_{{.OS}}_{{.Arch}}.tar.gz",
					Vars: []*registry.Var{
						{
							Name:     "foo",
							Required: true,
						},
					},
				},
			},
		},
	}
	data := []struct {
		name     string
		pkg      *aqua.Package
		pkgNames []string
		failed   bool
		logs     []string
	}{
		{
			name: "valid package",
			pkg: &aqua.Package{
				Name:     "suzuki-shunsuke/tfcmt",
				Registry: "standard",
				Version:  "v4.0.0",
			},
			pkgNames: []string{"suzuki-shunsuke/tfcmt"},
		},
		{
			name: "package isn't found in the registry",
			pkg: &aqua.Package{
				Name:     "suzuki-shunsuke/no-such-package",
				Registry: "standard",
				Version:  "v1.0.0",
			},
			pkgNames: []string{},
			failed:   true,
			logs: []string{
				`msg="ignore a package because aqua can't resolve the package config"`,
				`error="get the package config from the registry: package isn't found in the registry"`,
			},
		},
		{
			name: "registry isn't found",
			pkg: &aqua.Package{
				Name:     "suzuki-shunsuke/tfcmt",
				Registry: "no-such-registry",
				Version:  "v4.0.0",
			},
			pkgNames: []string{},
			failed:   true,
			logs: []string{
				`msg="ignore a package because aqua can't resolve the package config"`,
				`error="get the package config from the registry: registry isn't found"`,
			},
		},
		{
			name: "required variable isn't set",
			pkg: &aqua.Package{
				Name:     "suzuki-shunsuke/required-var",
				Registry: "standard",
				Version:  "v1.0.0",
			},
			pkgNames: []string{},
			failed:   true,
			logs: []string{
				`msg="ignore a package because aqua can't resolve the package config"`,
				`error="apply the package variable: apply a variable: a variable is required"`,
				`var_name=foo`,
			},
		},
		{
			name: "version is empty",
			pkg: &aqua.Package{
				Name:     "suzuki-shunsuke/tfcmt",
				Registry: "standard",
			},
			pkgNames: []string{},
			failed:   true,
			logs: []string{
				`msg="ignore a package because the package version is empty"`,
			},
		},
	}
	rt := &runtime.Runtime{
		GOOS:   "linux",
		GOARCH: "amd64",
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			buf := &bytes.Buffer{}
			logger := slog.New(slog.NewTextHandler(buf, nil))
			cfg := &aqua.Config{
				Packages: []*aqua.Package{d.pkg},
				Registries: aqua.Registries{
					"standard": {
						Name: "standard",
						Type: "local",
						Path: "registry.yaml",
					},
				},
			}
			pkgs, failed := config.ListPackages(logger, cfg, rt, registries)
			if failed != d.failed {
				t.Errorf("failed: wanted %v, got %v", d.failed, failed)
			}
			pkgNames := make([]string, len(pkgs))
			for i, pkg := range pkgs {
				pkgNames[i] = pkg.Package.Name
			}
			if diff := cmp.Diff(d.pkgNames, pkgNames); diff != "" {
				t.Error(diff)
			}
			out := buf.String()
			for _, log := range d.logs {
				if !strings.Contains(out, log) {
					t.Errorf("the log doesn't contain %q: %s", log, out)
				}
			}
			if len(d.logs) == 0 && out != "" {
				t.Errorf("unexpected log: %s", out)
			}
		})
	}
}
