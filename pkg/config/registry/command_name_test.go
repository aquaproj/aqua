package registry_test

import (
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config/registry"
)

func TestValidateCommandName(t *testing.T) {
	t.Parallel()
	invalid := []string{
		"",
		".",
		"..",
		"../a",
		"../../../../.bashrc",
		"a/b",
		`a\b`,
		`..\a`,
		"/abs",
		"C:foo",
		"a:b",
		"a\x00",
		"a\n",
		"a\x1f",
		"a\x7f",
	}
	for _, name := range invalid {
		t.Run("invalid "+name, func(t *testing.T) {
			t.Parallel()
			if err := registry.ValidateCommandName(name); err == nil {
				t.Fatalf("command name %q should be rejected", name)
			}
		})
	}
	valid := []string{
		"gh",
		"gh2",
		"kubectl-1.30",
		"foo.exe",
		"..foo",
		"foo..bar",
		"-x",
		"foo_bar+baz@1",
	}
	for _, name := range valid {
		t.Run("valid "+name, func(t *testing.T) {
			t.Parallel()
			if err := registry.ValidateCommandName(name); err != nil {
				t.Fatalf("command name %q should be accepted: %v", name, err)
			}
		})
	}
}

func TestPackageInfo_ValidateFileNames(t *testing.T) {
	t.Parallel()
	data := []struct {
		name    string
		pkgInfo *registry.PackageInfo
		isErr   bool
	}{
		{
			name: "valid",
			pkgInfo: &registry.PackageInfo{
				Type: "github_release", RepoOwner: "cli", RepoName: "cli", Asset: "x",
				Files: []*registry.File{{Name: "gh"}, {Name: "gh2"}},
			},
		},
		{
			name: "invalid file name",
			pkgInfo: &registry.PackageInfo{
				Type: "github_release", RepoOwner: "cli", RepoName: "cli", Asset: "x",
				Files: []*registry.File{{Name: "gh"}, {Name: "../../.bashrc"}},
			},
			isErr: true,
		},
		{
			name: "valid default command name",
			pkgInfo: &registry.PackageInfo{
				Type: "github_release", RepoOwner: "cli", RepoName: "cli", Asset: "x",
			},
		},
		{
			name: "invalid default command name from repo_name",
			pkgInfo: &registry.PackageInfo{
				Type: "github_release", RepoOwner: "example", RepoName: "../../home/victim.txt", Asset: "x",
			},
			isErr: true,
		},
		{
			name: "invalid default command name from go_install path",
			pkgInfo: &registry.PackageInfo{
				Type: "go_install", Path: "example.com/..",
			},
			isErr: true,
		},
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			err := d.pkgInfo.ValidateFileNames()
			if d.isErr != (err != nil) {
				t.Fatalf("isErr %v, got %v", d.isErr, err)
			}
			if err := d.pkgInfo.Validate(); d.isErr != (err != nil) {
				t.Fatalf("Validate: isErr %v, got %v", d.isErr, err)
			}
		})
	}
}
