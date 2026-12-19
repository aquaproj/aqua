package config_test

import (
	"path/filepath"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
)

func TestPackage_RenderAsset(t *testing.T) { //nolint:funlen
	t.Parallel()
	data := []struct {
		title string
		exp   string
		pkg   *config.Package
		rt    *runtime.Runtime
	}{
		{
			title: pkgTypeGitHubArchive,
			exp:   "",
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{
					Type: pkgTypeGitHubArchive,
				},
			},
		},
		{
			title: pkgTypeGitHubContent,
			exp:   "foo",
			pkg: &config.Package{
				Package: &aqua.Package{
					Version: versionV1,
				},
				PackageInfo: &registry.PackageInfo{
					Type: pkgTypeGitHubContent,
					Path: "foo",
				},
			},
		},
		{
			title: pkgTypeGitHubRelease,
			exp:   "foo-1.0.0.zip",
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{
					Type:   pkgTypeGitHubRelease,
					Asset:  "foo-{{trimV .Version}}.{{.Format}}",
					Format: formatZip,
				},
				Package: &aqua.Package{
					Version: versionV1,
				},
			},
		},
		{
			title: pkgTypeHTTP,
			exp:   "foo-1.0.0.zip",
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{
					Type:   pkgTypeHTTP,
					URL:    "https://example.com/foo-{{trimV .Version}}.{{.Format}}",
					Format: formatZip,
				},
				Package: &aqua.Package{
					Version: versionV1,
				},
			},
		},
		{
			title: "windows add .exe",
			exp:   "foo-windows-amd64.exe",
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{
					Type:   pkgTypeGitHubRelease,
					Asset:  "foo-{{.OS}}-{{.Arch}}",
					Format: "raw",
				},
				Package: &aqua.Package{
					Version: versionV1,
				},
			},
			rt: &runtime.Runtime{
				GOOS:   osWindows,
				GOARCH: archAmd64,
			},
		},
		{
			title: "windows add .exe without Format",
			exp:   "foo-windows-amd64.exe",
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{
					Type:  pkgTypeGitHubRelease,
					Asset: "foo-{{.OS}}-{{.Arch}}",
				},
				Package: &aqua.Package{
					Version: versionV1,
				},
			},
			rt: &runtime.Runtime{
				GOOS:   osWindows,
				GOARCH: archAmd64,
			},
		},
		{
			title: osWindows,
			exp:   "foo-windows-amd64.tar.gz",
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{
					Type:  pkgTypeGitHubRelease,
					Asset: "foo-{{.OS}}-{{.Arch}}.tar.gz",
				},
				Package: &aqua.Package{
					Version: versionV1,
				},
			},
			rt: &runtime.Runtime{
				GOOS:   osWindows,
				GOARCH: archAmd64,
			},
		},
	}
	rt := runtime.New(t.Context())
	for _, d := range data {
		t.Run(d.title, func(t *testing.T) {
			t.Parallel()
			if d.rt == nil {
				d.rt = rt
			}
			asset, err := d.pkg.RenderAsset(d.rt)
			if err != nil {
				t.Fatal(err)
			}
			if asset != d.exp {
				t.Fatalf("wanted %v, got %v", d.exp, asset)
			}
		})
	}
}

func TestPackageInfo_PkgPath(t *testing.T) { //nolint:funlen
	t.Parallel()
	rootDir := "/tmp/aqua"
	data := []struct {
		title string
		exp   string
		pkg   *config.Package
	}{
		{
			title: pkgTypeGitHubArchive,
			exp:   "/tmp/aqua/pkgs/github_archive/github.com/tfutils/tfenv/v2.2.2",
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{
					Type:      pkgTypeGitHubArchive,
					RepoOwner: repoOwnerTfutils,
					RepoName:  repoNameTfenv,
				},
				Package: &aqua.Package{
					Version: "v2.2.2",
				},
			},
		},
		{
			title: pkgTypeGitHubContent,
			exp:   "/tmp/aqua/pkgs/github_content/github.com/aquaproj/aqua-installer/v0.2.0/aqua-installer",
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{
					Type:      pkgTypeGitHubContent,
					Path:      repoNameAquaInstaller,
					RepoOwner: repoOwnerAquaproj,
					RepoName:  repoNameAquaInstaller,
				},
				Package: &aqua.Package{
					Version: "v0.2.0",
				},
			},
		},
		{
			title: pkgTypeGitHubRelease,
			exp:   "/tmp/aqua/pkgs/github_release/github.com/suzuki-shunsuke/ci-info/v0.7.7/ci-info.tar.gz",
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{
					Type:      pkgTypeGitHubRelease,
					RepoOwner: "suzuki-shunsuke",
					RepoName:  "ci-info",
					Asset:     "ci-info.{{.Format}}",
					Format:    "tar.gz",
				},
				Package: &aqua.Package{
					Version: "v0.7.7",
				},
			},
		},
		{
			title: "forgejo_release",
			exp:   "/tmp/aqua/pkgs/forgejo_release/codeberg.org/mergiraf/mergiraf/v0.20.0/mergiraf.tar.gz",
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{
					Type:      "forgejo_release",
					Host:      "codeberg.org",
					RepoOwner: "mergiraf",
					RepoName:  "mergiraf",
					Asset:     "mergiraf.{{.Format}}",
					Format:    "tar.gz",
				},
				Package: &aqua.Package{
					Version: "v0.20.0",
				},
			},
		},
		{
			title: "gitea_release",
			exp:   "/tmp/aqua/pkgs/gitea_release/gitea.com/gitea/tea/v0.16.0/tea.xz",
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{
					Type:      "gitea_release",
					Host:      "gitea.com",
					RepoOwner: "gitea",
					RepoName:  "tea",
					Asset:     "tea.{{.Format}}",
					Format:    "xz",
				},
				Package: &aqua.Package{
					Version: "v0.16.0",
				},
			},
		},
		{
			title: "gitlab_release",
			exp:   "/tmp/aqua/pkgs/gitlab_release/gitlab.com/gitlab-org/cli/v1.122.0/glab.tar.gz",
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{
					Type:      "gitlab_release",
					Host:      "gitlab.com",
					RepoOwner: "gitlab-org",
					RepoName:  "cli",
					Asset:     "glab.{{.Format}}",
					Format:    "tar.gz",
				},
				Package: &aqua.Package{
					Version: "v1.122.0",
				},
			},
		},
		{
			title: pkgTypeHTTP,
			exp:   "/tmp/aqua/pkgs/http/example.com/foo-1.0.0.zip",
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{
					Type:   pkgTypeHTTP,
					URL:    "https://example.com/foo-{{trimV .Version}}.{{.Format}}",
					Format: formatZip,
				},
				Package: &aqua.Package{
					Version: versionV1,
				},
			},
		},
	}
	rt := runtime.New(t.Context())
	for _, d := range data {
		t.Run(d.title, func(t *testing.T) {
			t.Parallel()
			pkgPath, err := d.pkg.AbsPkgPath(rootDir, rt)
			if err != nil {
				t.Fatal(err)
			}
			if exp := filepath.FromSlash(d.exp); pkgPath != exp {
				t.Fatalf("wanted %v, got %v", exp, pkgPath)
			}
		})
	}
}

func TestPackage_PkgPath_outside(t *testing.T) { //nolint:funlen
	t.Parallel()
	ghRelease := func(version, asset string) *config.Package {
		return &config.Package{
			PackageInfo: &registry.PackageInfo{
				Type:      "github_release",
				RepoOwner: "cli",
				RepoName:  "cli",
				Asset:     asset,
			},
			Package: &aqua.Package{Version: version},
		}
	}
	data := []struct {
		title string
		pkg   *config.Package
		isErr bool
	}{
		{
			title: "github_release version with ..",
			pkg:   ghRelease("../../../../../attacker/evil/releases/download/v1/pwn.tar.gz?x=", "gh.tar.gz"),
			isErr: true,
		},
		{
			title: "github_release version . is under the package directory",
			pkg:   ghRelease(".", "gh.tar.gz"),
		},
		{
			title: "github_release asset starting with ..",
			pkg:   ghRelease("v1.0.0", "..gh.tar.gz"),
		},
		{
			title: "github_release version with a slash",
			pkg:   ghRelease("cli/v1.0.0", "gh.tar.gz"),
		},
		{
			title: "github_archive version .",
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{Type: "github_archive", RepoOwner: "tfutils", RepoName: "tfenv"},
				Package:     &aqua.Package{Version: "."},
			},
			isErr: true,
		},
		{
			title: "cargo version v",
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{Type: "cargo", Crate: "foo"},
				Package:     &aqua.Package{Version: "v"},
			},
			isErr: true,
		},
		{
			title: "cargo version v.",
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{Type: "cargo", Crate: "foo"},
				Package:     &aqua.Package{Version: "v."},
			},
			isErr: true,
		},
		{
			title: "http path with encoded dot segments",
			pkg: &config.Package{
				PackageInfo: &registry.PackageInfo{
					Type: "http",
					URL:  "https://example.com/foo/{{.Version}}/foo.tar.gz",
				},
				Package: &aqua.Package{Version: "%2e%2e/%2e%2e/%2e%2e/%2e%2e"},
			},
			isErr: true,
		},
	}
	rt := runtime.New(t.Context())
	for _, d := range data {
		t.Run(d.title, func(t *testing.T) {
			t.Parallel()
			_, err := d.pkg.PkgPath(rt)
			if d.isErr {
				if err == nil {
					t.Fatal("error must be returned")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPackage_ExePath_goBuildOutside(t *testing.T) {
	t.Parallel()
	pkg := &config.Package{
		PackageInfo: &registry.PackageInfo{Type: "go_build", RepoOwner: "foo", RepoName: "bar"},
		Package:     &aqua.Package{Version: "../../../../x"},
	}
	if _, err := pkg.ExePath("/tmp/aqua", &registry.File{Name: "bar"}, runtime.New(t.Context())); err == nil {
		t.Fatal("error must be returned")
	}
	pkg.Package.Version = "v1.0.0"
	p, err := pkg.ExePath("/tmp/aqua", &registry.File{Name: "bar"}, runtime.New(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	if exp := filepath.FromSlash("/tmp/aqua/pkgs/go_build/github.com/foo/bar/v1.0.0/bin/bar"); p != exp {
		t.Fatalf("wanted %s, got %s", exp, p)
	}
}

func TestCheckPathUnder(t *testing.T) {
	t.Parallel()
	data := []struct {
		p     string
		isErr bool
	}{
		{p: "pkgs/a/b/v1", isErr: false},
		{p: "pkgs/a/b/..v1", isErr: false},
		{p: "pkgs/a/b", isErr: true},
		{p: "pkgs/a", isErr: true},
		{p: "pkgs/a/c", isErr: true},
		{p: "x", isErr: true},
	}
	for _, d := range data {
		t.Run(d.p, func(t *testing.T) {
			t.Parallel()
			err := config.CheckPathUnder("pkgs/a/b", d.p)
			if d.isErr != (err != nil) {
				t.Fatalf("isErr %v, got %v", d.isErr, err)
			}
		})
	}
}

func TestCheckDirectChild(t *testing.T) {
	t.Parallel()
	data := []struct {
		dir   string
		p     string
		isErr bool
	}{
		{dir: "root/bin", p: "root/bin/gh", isErr: false},
		{dir: "./dist/", p: "dist/gh", isErr: false},
		{dir: "dist", p: "./dist/gh", isErr: false},
		{dir: "root/bin", p: "root/bin/..foo", isErr: false},
		{dir: "root/bin", p: "root/bin", isErr: true},
		{dir: "root/bin", p: "root/bin/a/gh", isErr: true},
		{dir: "root/bin", p: "root/x", isErr: true},
		{dir: "root/bin", p: "root/bin/../../.bashrc", isErr: true},
	}
	for _, d := range data {
		t.Run(d.dir+" "+d.p, func(t *testing.T) {
			t.Parallel()
			err := config.CheckDirectChild(d.dir, d.p)
			if d.isErr != (err != nil) {
				t.Fatalf("isErr %v, got %v", d.isErr, err)
			}
		})
	}
}
