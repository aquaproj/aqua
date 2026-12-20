package registry_test

import (
	"path/filepath"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config/registry"
)

// aqua remove reads these paths from a registry without the policy being checked, and
// removes what they match, so a value that would lead out of the type's directory is an
// error, and a missing value is no path at all.
func TestPackageInfo_PkgPaths(t *testing.T) { //nolint:funlen
	t.Parallel()
	data := []struct {
		title   string
		pkgInfo *registry.PackageInfo
		exp     []string
		isErr   bool
	}{
		{
			title: "github_release",
			pkgInfo: &registry.PackageInfo{
				Type: "github_release", RepoOwner: "cli", RepoName: "cli", Asset: "gh",
			},
			exp: []string{filepath.Join("github_release", "github.com", "cli", "cli")},
		},
		{
			title: "a name beginning with a dot",
			pkgInfo: &registry.PackageInfo{
				Type: "github_release", RepoOwner: "an-owner", RepoName: ".github", Asset: "x",
			},
			exp: []string{filepath.Join("github_release", "github.com", "an-owner", ".github")},
		},
		{
			title: "github_release owner out of the packages",
			pkgInfo: &registry.PackageInfo{
				Type: "github_release", RepoOwner: "../../../..", RepoName: "victim", Asset: "x",
			},
			isErr: true,
		},
		{
			title: "github_release name that is a parent directory",
			pkgInfo: &registry.PackageInfo{
				Type: "github_release", RepoOwner: "example", RepoName: "..", Asset: "x",
			},
			isErr: true,
		},
		{
			title: "github_archive owner with a backslash",
			pkgInfo: &registry.PackageInfo{
				Type: "github_archive", RepoOwner: `..\..`, RepoName: "victim",
			},
			isErr: true,
		},
		{
			title: "github_content owner that is a pattern",
			pkgInfo: &registry.PackageInfo{
				Type: "github_content", RepoOwner: "*", RepoName: "tool", Path: "tool",
			},
			isErr: true,
		},
		{
			title: "go_build name with a separator",
			pkgInfo: &registry.PackageInfo{
				Type: "go_build", RepoOwner: "example", RepoName: "../victim",
			},
			isErr: true,
		},
		{
			title: "github_release without an owner",
			pkgInfo: &registry.PackageInfo{
				Type: "github_release", RepoName: "tool", Asset: "x",
			},
		},
		{
			title: "cargo",
			pkgInfo: &registry.PackageInfo{
				Type: "cargo", Crate: "broot",
			},
			exp: []string{filepath.Join("cargo", "crates.io", "broot")},
		},
		{
			title: "cargo crate out of the packages",
			pkgInfo: &registry.PackageInfo{
				Type: "cargo", Crate: "../../../../victim",
			},
			isErr: true,
		},
		{
			title: "go_install",
			pkgInfo: &registry.PackageInfo{
				Type: "go_install", Path: "golang.org/x/tools/cmd/goimports",
			},
			exp: []string{filepath.Join("go_install", "golang.org", "x", "tools", "cmd", "goimports")},
		},
		{
			title: "go_install from the repository",
			pkgInfo: &registry.PackageInfo{
				Type: "go_install", RepoOwner: "suzuki-shunsuke", RepoName: "tfcmt",
			},
			exp: []string{filepath.Join("go_install", "github.com", "suzuki-shunsuke", "tfcmt")},
		},
		{
			title: "go_install with a template",
			pkgInfo: &registry.PackageInfo{
				Type: "go_install", Path: "github.com/example/tool/{{.Version}}/cmd/tool",
			},
			exp: []string{filepath.Join("go_install", "github.com", "example", "tool", "*", "cmd", "tool")},
		},
		{
			title: "go_install path out of the packages",
			pkgInfo: &registry.PackageInfo{
				Type: "go_install", Path: "../../../victim",
			},
			isErr: true,
		},
		{
			title: "go_install path with a backslash",
			pkgInfo: &registry.PackageInfo{
				Type: "go_install", Path: `example.com\..\..\victim`,
			},
			isErr: true,
		},
		{
			title: "go_install path that is the type's directory",
			pkgInfo: &registry.PackageInfo{
				Type: "go_install", Path: "/",
			},
			isErr: true,
		},
		{
			title: "http",
			pkgInfo: &registry.PackageInfo{
				Type: "http", URL: "https://releases.hashicorp.com/terraform/{{trimV .Version}}/terraform_{{trimV .Version}}_{{.OS}}_{{.Arch}}.zip",
			},
			exp: []string{filepath.Join("http", "releases.hashicorp.com", "terraform", "*", "terraform_*_*_*.zip")},
		},
		{
			title: "http path out of the packages",
			pkgInfo: &registry.PackageInfo{
				Type: "http", URL: "https://example.com/../../../../victim",
			},
			isErr: true,
		},
		{
			title: "http path with an escaped dot segment",
			pkgInfo: &registry.PackageInfo{
				Type: "http", URL: "https://example.com/%2e%2e/%2E%2E/victim",
			},
			isErr: true,
		},
		{
			title: "http host that is a parent directory",
			pkgInfo: &registry.PackageInfo{
				Type: "http", URL: "https://../../victim",
			},
			isErr: true,
		},
		{
			title: "http URL with no host",
			pkgInfo: &registry.PackageInfo{
				Type: "http", URL: "https:../../victim",
			},
			isErr: true,
		},
		{
			title: "http URL with no path",
			pkgInfo: &registry.PackageInfo{
				Type: "http", URL: "https://example.com",
			},
			isErr: true,
		},
		{
			title: "http URL that can't be parsed",
			pkgInfo: &registry.PackageInfo{
				Type: "http", URL: "https://%2e%2e/victim",
			},
			isErr: true,
		},
		{
			title: "http path with a backslash",
			pkgInfo: &registry.PackageInfo{
				Type: "http", URL: `https://example.com/a\..\..\victim`,
			},
			isErr: true,
		},
		{
			title: "a package without an asset",
			pkgInfo: &registry.PackageInfo{
				Type: "github_release", RepoOwner: "../..", RepoName: "victim", NoAsset: true,
			},
		},
		{
			title: "version overrides",
			pkgInfo: &registry.PackageInfo{
				Type: "github_release", RepoOwner: "example", RepoName: "tool", Asset: "x",
				VersionOverrides: []*registry.VersionOverride{
					{VersionConstraints: `semver("< 1.0.0")`, RepoName: "old-tool"},
				},
			},
			exp: []string{
				filepath.Join("github_release", "github.com", "example", "tool"),
				filepath.Join("github_release", "github.com", "example", "old-tool"),
			},
		},
		{
			title: "one of the version overrides is invalid",
			pkgInfo: &registry.PackageInfo{
				Type: "github_release", RepoOwner: "example", RepoName: "tool", Asset: "x",
				VersionOverrides: []*registry.VersionOverride{
					{VersionConstraints: `semver("< 1.0.0")`, RepoName: "old-tool"},
					{VersionConstraints: `semver("< 0.1.0")`, RepoOwner: "../../../.."},
				},
			},
			isErr: true,
		},
	}
	for _, d := range data {
		t.Run(d.title, func(t *testing.T) {
			t.Parallel()
			paths, err := d.pkgInfo.PkgPaths()
			assertPkgPaths(t, paths, err, d.isErr, d.exp)
		})
	}
}

func assertPkgPaths(t *testing.T, paths map[string]struct{}, err error, isErr bool, exp []string) {
	t.Helper()
	if isErr {
		if err == nil {
			t.Fatalf("wanted an error, got %v", paths)
		}
		if len(paths) != 0 {
			t.Fatalf("wanted no path with the error, got %v", paths)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != len(exp) {
		t.Fatalf("wanted %v, got %v", exp, paths)
	}
	for _, e := range exp {
		if _, ok := paths[e]; !ok {
			t.Fatalf("wanted %v, got %v", exp, paths)
		}
	}
}
