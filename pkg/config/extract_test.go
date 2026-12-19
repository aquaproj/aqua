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
			name: "invalid version",
			pkg: &aqua.Package{
				Name:     "suzuki-shunsuke/tfcmt",
				Registry: "standard",
				Version:  "../../../../../attacker/evil/releases/download/v1/pwn.tar.gz?x=",
			},
			pkgNames: []string{},
			failed:   true,
			logs: []string{
				`msg="ignore a package because the package version is invalid"`,
				`error="the package version must not contain '..'"`,
				`package_name=suzuki-shunsuke/tfcmt`,
				`package_version="../../../../../attacker/evil/releases/download/v1/pwn.tar.gz?x="`,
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

func TestListPackagesNotOverride_invalidVersion(t *testing.T) {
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
			},
		},
	}
	cfg := &aqua.Config{
		Packages: []*aqua.Package{
			{Name: "suzuki-shunsuke/tfcmt", Registry: "standard", Version: "v4.0.0%2e%2e"},
			{Name: "suzuki-shunsuke/tfcmt", Registry: "standard", Version: "v4.0.0"},
		},
		Registries: aqua.Registries{
			"standard": {Name: "standard", Type: "local", Path: "registry.yaml"},
		},
	}
	buf := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(buf, nil))
	pkgs, failed := config.ListPackagesNotOverride(logger, cfg, registries)
	if !failed {
		t.Error("failed should be true")
	}
	if len(pkgs) != 1 || pkgs[0].Package.Version != "v4.0.0" {
		t.Errorf("only the valid package should be listed: %+v", pkgs)
	}
	if out := buf.String(); !strings.Contains(out, `msg="ignore a package because the package version is invalid"`) {
		t.Errorf("unexpected log: %s", out)
	}
}

func TestListPackages_invalidCommandName(t *testing.T) { //nolint:funlen
	t.Parallel()
	// ListPackages applies the overrides to the definitions it is given, so each call
	// gets its own registries.
	newRegistries := func() map[string]*registry.Config {
		return map[string]*registry.Config{
			"local": {
				PackageInfos: registry.PackageInfos{
					{
						Type:      "github_release",
						RepoOwner: "suzuki-shunsuke",
						RepoName:  "tfcmt",
						Asset:     "tfcmt_{{.OS}}_{{.Arch}}.tar.gz",
					},
					{
						Type:      "github_release",
						RepoOwner: "example",
						RepoName:  "files",
						Asset:     "files.tar.gz",
						Files:     []*registry.File{{Name: "../../home/victim2.txt"}},
					},
					{
						Type:      "github_release",
						RepoOwner: "example",
						RepoName:  "../../home/victim3.txt",
						Asset:     "default.tar.gz",
					},
					{
						Type:      "github_release",
						RepoOwner: "example",
						RepoName:  "override",
						Asset:     "override.tar.gz",
						Overrides: []*registry.Override{
							{GOOS: "linux", Files: []*registry.File{{Name: "../x"}}},
						},
					},
				},
			},
		}
	}
	cfg := &aqua.Config{
		Packages: []*aqua.Package{
			{
				Name: "suzuki-shunsuke/tfcmt", Registry: "local", Version: "v4.0.0",
				CommandAliases: []*aqua.CommandAlias{{Command: "tfcmt", Alias: "../../home/victim.txt"}},
			},
			{
				Name: "suzuki-shunsuke/tfcmt", Registry: "local", Version: "v4.0.0",
				CommandAliases: []*aqua.CommandAlias{{Command: "a/tfcmt", Alias: "tfcmt2"}},
			},
			{Name: "example/files", Registry: "local", Version: "v1.0.0"},
			{Name: "example/../../home/victim3.txt", Registry: "local", Version: "v1.0.0"},
			{Name: "example/override", Registry: "local", Version: "v1.0.0"},
			{
				Name: "suzuki-shunsuke/tfcmt", Registry: "local", Version: "v4.1.0",
				CommandAliases: []*aqua.CommandAlias{{Command: "tfcmt", Alias: "tfcmt2"}},
			},
		},
		Registries: aqua.Registries{
			"local": {Name: "local", Type: "local", Path: "registry.yaml"},
		},
	}
	rt := &runtime.Runtime{GOOS: "linux", GOARCH: "amd64"}
	buf := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(buf, nil))
	pkgs, failed := config.ListPackages(logger, cfg, rt, newRegistries())
	if !failed {
		t.Error("failed should be true")
	}
	if len(pkgs) != 1 || pkgs[0].Package.Version != "v4.1.0" {
		t.Errorf("only the valid package should be listed: %+v", pkgs)
	}
	out := buf.String()
	for _, attr := range []string{
		"command_alias=../../home/victim.txt",
		"command_alias_command=a/tfcmt",
		"file_name=../../home/victim2.txt",
		"file_name=../../home/victim3.txt",
		"file_name=../x",
	} {
		if !strings.Contains(out, attr) {
			t.Errorf("the log doesn't contain %q: %s", attr, out)
		}
	}
	if !strings.Contains(out, `msg="ignore a package because a command name is invalid"`) {
		t.Errorf("unexpected log: %s", out)
	}

	pkgs, failed = config.ListPackagesNotOverride(slog.New(slog.DiscardHandler), cfg, newRegistries())
	if !failed {
		t.Error("failed should be true")
	}
	// The override isn't applied, so example/override is listed.
	if len(pkgs) != 2 {
		t.Errorf("only the valid packages should be listed: %+v", pkgs)
	}
}
