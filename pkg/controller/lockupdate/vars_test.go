package lockupdate_test

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/controller/lockupdate"
	"github.com/aquaproj/aqua/v2/pkg/g2"
	"github.com/aquaproj/aqua/v2/pkg/lockfile"
	"github.com/google/go-cmp/cmp"
)

func varsInfo(typ string) *registry.PackageInfo {
	info := &registry.PackageInfo{
		Name: "foo/foo", Type: typ, RepoOwner: "foo", RepoName: "foo",
		Vars:          []*registry.Var{{Name: "channel", Default: "stable"}},
		SupportedEnvs: registry.SupportedEnvs{"linux/amd64"},
	}
	if typ == "github_content" {
		info.Path = "bin/{{.Vars.channel}}"
	} else {
		info.Asset = "foo_{{.Vars.channel}}.tar.gz"
	}
	return info
}

func varsPkg(vars map[string]any) *aqua.Package {
	return &aqua.Package{Name: "foo/foo", Version: "v1.0.0", Registry: "foo", Vars: vars}
}

func fooEntry(variants map[string]string) *lockfile.Entry {
	return &lockfile.Entry{Name: "foo/foo", Version: "v1.0.0", OS: "linux", Arch: "amd64", Checksum: "old", Registry: &lockfile.Registry{Type: "local"}, Variants: variants}
}

// updateVars runs the command on a lock file holding entries, and returns the checksum of
// each entry of the result by its variables.
func updateVars(t *testing.T, info *registry.PackageInfo, pkgs []*aqua.Package, entries []*lockfile.Entry, args *lockupdate.Args) (map[string]string, error) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, lockfile.FileName)
	lf := lockfile.New()
	lf.Packages = entries
	if err := lockfile.Write(path, lf); err != nil {
		t.Fatal(err)
	}
	ctrl := lockupdate.New(
		&fakeFinder{paths: []string{filepath.Join(dir, "aqua.yaml")}},
		&fakeReader{cfg: &aqua.Config{
			Registries: aqua.Registries{"foo": {Name: "foo", Type: "local", Path: "registry.yaml"}},
			Packages:   pkgs,
		}},
		&fakeRegistryInstaller{pkgInfo: info}, &fakeCommitResolver{},
		&fakeChecksumGetter{checksum: "new"}, &fakeResolver{},
	)
	updateErr := ctrl.Update(t.Context(), slog.New(slog.DiscardHandler), &config.Param{}, args)
	got, err := lockfile.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	checksums := map[string]string{}
	for _, e := range got.Packages {
		checksums[e.Name+" "+lockfile.DescribeVars(e.Variants)] = e.Checksum
	}
	return checksums, updateErr //nolint:wrapcheck
}

func TestController_Update_vars(t *testing.T) { //nolint:funlen
	t.Parallel()
	beta := map[string]any{"channel": "beta"}
	for name, tt := range map[string]struct {
		info    *registry.PackageInfo
		pkgs    []*aqua.Package
		entries []*lockfile.Entry
		args    *lockupdate.Args
		want    map[string]string
		wantErr bool
	}{
		"a value": {
			pkgs: []*aqua.Package{varsPkg(beta)},
			want: map[string]string{"foo/foo channel=beta": "new"},
		},
		"the default": {
			pkgs: []*aqua.Package{varsPkg(nil)},
			want: map[string]string{"foo/foo (none)": "new"},
		},
		"a required variable": {
			info: func() *registry.PackageInfo {
				info := varsInfo("github_release")
				info.Vars = []*registry.Var{{Name: "channel", Required: true}}
				return info
			}(),
			pkgs: []*aqua.Package{varsPkg(beta)},
			want: map[string]string{"foo/foo channel=beta": "new"},
		},
		"a value in the path": {
			info: varsInfo("github_content"),
			pkgs: []*aqua.Package{varsPkg(beta)},
			want: map[string]string{"foo/foo channel=beta": "new"},
		},
		// Filling in the default of x mustn't change which entry the package is.
		"a value and a default": {
			info: func() *registry.PackageInfo {
				info := varsInfo("github_release")
				info.Asset = "foo_{{.Vars.channel}}_{{.Vars.x}}.tar.gz"
				info.Vars = append(info.Vars, &registry.Var{Name: "x", Default: "1"})
				return info
			}(),
			pkgs: []*aqua.Package{varsPkg(beta)},
			want: map[string]string{"foo/foo channel=beta": "new"},
		},
		"the default in the path": {
			info: varsInfo("github_content"),
			pkgs: []*aqua.Package{varsPkg(nil)},
			want: map[string]string{"foo/foo (none)": "new"},
		},
		// Also a lock file written before the variables were recorded.
		"changed": {
			pkgs:    []*aqua.Package{varsPkg(beta)},
			entries: []*lockfile.Entry{fooEntry(nil)},
			want:    map[string]string{"foo/foo channel=beta": "new"},
		},
		"changed, naming the package": {
			pkgs:    []*aqua.Package{varsPkg(beta)},
			entries: []*lockfile.Entry{fooEntry(nil)},
			args:    &lockupdate.Args{Packages: []string{"foo/foo"}},
			want:    map[string]string{"foo/foo (none)": "old", "foo/foo channel=beta": "new"},
		},
		"unchanged": {
			pkgs:    []*aqua.Package{varsPkg(beta)},
			entries: []*lockfile.Entry{fooEntry(map[string]string{"vars.channel": "beta"})},
			want:    map[string]string{"foo/foo channel=beta": "old"},
		},
		"two builds of a version": {
			pkgs: []*aqua.Package{varsPkg(beta), varsPkg(nil), varsPkg(map[string]any{"channel": "dev"})},
			want: map[string]string{"foo/foo channel=beta": "new", "foo/foo (none)": "new", "foo/foo channel=dev": "new"},
		},
		// The entries of a package that can't be locked are kept, and the others updated.
		"a value that can't be recorded": {
			pkgs:    []*aqua.Package{varsPkg(map[string]any{"channel": nil}), {Name: "foo/bar", Version: "v1.0.0", Registry: "foo"}},
			entries: []*lockfile.Entry{fooEntry(nil), {Name: "foo/gone", Version: "v1.0.0", OS: "linux", Arch: "amd64"}},
			info: func() *registry.PackageInfo {
				info := varsInfo("github_release")
				info.Name = "foo/bar"
				return info
			}(),
			want:    map[string]string{"foo/foo (none)": "old", "foo/bar (none)": "new"},
			wantErr: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if tt.info == nil {
				tt.info = varsInfo("github_release")
			}
			if tt.args == nil {
				tt.args = &lockupdate.Args{}
			}
			got, err := updateVars(t, tt.info, tt.pkgs, tt.entries, tt.args)
			if (err != nil) != tt.wantErr {
				t.Fatalf("got the error %v, want one: %v", err, tt.wantErr)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("(-want +got):\n%s", diff)
			}
		})
	}
}

// varsResolver has the beta build and the default build of every package, and answers for any
// other variables as aqua-registry-g2 does.
type varsResolver struct{}

func (varsResolver) Resolve(_ context.Context, _ *slog.Logger, pkg *aqua.Package, _ []string) (*g2.Resolved, error) {
	variants, err := lockfile.VarVariants(pkg.Vars)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	if len(variants) != 0 && variants["vars.channel"] != "beta" {
		return nil, g2.ErrNoVars
	}
	return &g2.Resolved{Packages: []*lockfile.Package{{
		Name: pkg.Name, Version: pkg.Version, OS: "linux", Arch: "amd64", Type: "github_release", Checksum: "x", Variants: variants,
	}}}, nil
}

// The entry aqua-registry-g2 has for the variables is locked. A package it has none for fails
// the command, and the others are still locked.
func TestController_Update_varsStandard(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	beta := pkg("foo/beta", "v1.0.0")
	beta.Vars = map[string]any{"channel": "beta"}
	dev := pkg("foo/dev", "v1.0.0")
	dev.Vars = map[string]any{"channel": "dev"}
	ctrl := lockupdate.New(
		&fakeFinder{paths: []string{filepath.Join(dir, "aqua.yaml")}},
		&fakeReader{cfg: &aqua.Config{Packages: []*aqua.Package{dev, beta, pkg("foo/default", "v1.0.0")}}},
		nil, &fakeCommitResolver{}, nil, varsResolver{},
	)
	if err := ctrl.Update(t.Context(), slog.New(slog.DiscardHandler), &config.Param{}, &lockupdate.Args{}); err == nil {
		t.Error("an error must be returned for the package without a build")
	}
	lf, err := lockfile.ReadFile(filepath.Join(dir, lockfile.FileName))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]map[string]string{}
	for _, e := range lf.Packages {
		got[e.Name] = e.Variants
	}
	if diff := cmp.Diff(map[string]map[string]string{"foo/beta": {"vars.channel": "beta"}, "foo/default": nil}, got); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}
}
