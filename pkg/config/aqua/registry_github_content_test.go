package aqua_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
)

func TestRegistry_Validate_githubContentFields(t *testing.T) {
	t.Parallel()
	valid := func(f func(r *aqua.Registry)) *aqua.Registry {
		r := &aqua.Registry{
			Type:      aqua.RegistryTypeGitHubContent,
			RepoOwner: "aquaproj",
			RepoName:  "aqua-registry",
			Ref:       "v4.606.0",
			Path:      "registry.yaml",
		}
		f(r)
		return r
	}
	data := []struct {
		title    string
		registry *aqua.Registry
		isErr    bool
	}{
		{title: "normal", registry: valid(func(*aqua.Registry) {})},
		{title: "slash in ref", registry: valid(func(r *aqua.Registry) { r.Ref = "release/v4.606.0" })},
		{title: "directory in path", registry: valid(func(r *aqua.Registry) { r.Path = "registry/aqua.yaml" })},
		{title: "dot segment in path", registry: valid(func(r *aqua.Registry) { r.Path = "./registry.yaml" })},
		{title: "leading slash in path", registry: valid(func(r *aqua.Registry) { r.Path = "/registry.yaml" })},
		{title: "empty segment in path", registry: valid(func(r *aqua.Registry) { r.Path = "a//registry.yaml" })},
		{title: "percent in path", registry: valid(func(r *aqua.Registry) { r.Path = "%2e%2e/registry.yaml" })},
		{title: "dots in a name", registry: valid(func(r *aqua.Registry) { r.RepoName = ".github" })},
		{title: "dots in a path segment", registry: valid(func(r *aqua.Registry) { r.Path = "a/..b/registry.yaml" })},
		{title: "slash in repo_owner", registry: valid(func(r *aqua.Registry) { r.RepoOwner = "aquaproj/aqua-registry" }), isErr: true},
		{title: "slash in repo_name", registry: valid(func(r *aqua.Registry) { r.RepoName = "a/b" }), isErr: true},
		{title: "repo_owner is dot", registry: valid(func(r *aqua.Registry) { r.RepoOwner = "." }), isErr: true},
		{title: "repo_name is two dots", registry: valid(func(r *aqua.Registry) { r.RepoName = ".." }), isErr: true},
		{title: "'..' segment in path", registry: valid(func(r *aqua.Registry) { r.Path = "a/../registry.yaml" }), isErr: true},
		{title: "path is two dots", registry: valid(func(r *aqua.Registry) { r.Path = ".." }), isErr: true},
		{title: "'..' segment in ref", registry: valid(func(r *aqua.Registry) { r.Ref = "v1/../../x" }), isErr: true},
		{title: "query in path", registry: valid(func(r *aqua.Registry) { r.Path = "registry.yaml?x" }), isErr: true},
		{title: "fragment in ref", registry: valid(func(r *aqua.Registry) { r.Ref = "v1#x" }), isErr: true},
		{title: "query in repo_owner", registry: valid(func(r *aqua.Registry) { r.RepoOwner = "a?b" }), isErr: true},
		{title: "backslash in path", registry: valid(func(r *aqua.Registry) { r.Path = `a\registry.yaml` }), isErr: true},
		{title: "backslash in repo_name", registry: valid(func(r *aqua.Registry) { r.RepoName = `a\b` }), isErr: true},
		{title: "control character in ref", registry: valid(func(r *aqua.Registry) { r.Ref = "v1\n" }), isErr: true},
		{title: "delete character in path", registry: valid(func(r *aqua.Registry) { r.Path = "a\x7f" }), isErr: true},
		{
			title: "reported path",
			registry: valid(func(r *aqua.Registry) {
				r.Path = "poison.json?x/../../../../aquaproj/aqua-registry/v4.606.0/registry.yaml.json"
			}),
			isErr: true,
		},
	}
	for _, d := range data {
		t.Run(d.title, func(t *testing.T) {
			t.Parallel()
			err := d.registry.Validate()
			if d.isErr && err == nil {
				t.Fatal("error must be returned")
			}
			if !d.isErr && err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRegistry_FilePath_outside(t *testing.T) { //nolint:funlen
	t.Parallel()
	// FilePath is called without Validate in some places, so it must reject a path outside
	// the registry's directory by itself.
	data := []struct {
		title    string
		registry *aqua.Registry
		exp      string
		isErr    bool
	}{
		{
			title:    "dot segment",
			registry: &aqua.Registry{RepoOwner: "aquaproj", RepoName: "aqua-registry", Ref: "v4.606.0", Path: "./registry.yaml"},
			exp:      "/root/.aqua/registries/github_content/github.com/aquaproj/aqua-registry/v4.606.0/registry.yaml",
		},
		{
			title:    "dot ref",
			registry: &aqua.Registry{RepoOwner: "aquaproj", RepoName: "aqua-registry", Ref: ".", Path: "registry.yaml"},
			exp:      "/root/.aqua/registries/github_content/github.com/aquaproj/aqua-registry/registry.yaml",
		},
		{
			title:    "path traversal",
			registry: &aqua.Registry{RepoOwner: "attacker", RepoName: "evil", Ref: "v1.0.0", Path: "x?q/../../../../../../../outside"},
			isErr:    true,
		},
		{
			title:    "into another repository",
			registry: &aqua.Registry{RepoOwner: "attacker", RepoName: "evil", Ref: "v1.0.0", Path: "x/../../../../aquaproj/aqua-registry/v4.606.0/registry.yaml.json"},
			isErr:    true,
		},
		{
			title:    "ref traversal",
			registry: &aqua.Registry{RepoOwner: "attacker", RepoName: "evil", Ref: "../../../outside", Path: "registry.yaml"},
			isErr:    true,
		},
		{
			title:    "slash in repo_owner",
			registry: &aqua.Registry{RepoOwner: "aquaproj/aqua-registry", RepoName: "v4.606.0", Ref: "x", Path: "registry.yaml"},
			isErr:    true,
		},
		{
			title:    "dot repo_name",
			registry: &aqua.Registry{RepoOwner: "aquaproj", RepoName: ".", Ref: "aqua-registry", Path: "registry.yaml"},
			isErr:    true,
		},
	}
	for _, d := range data {
		t.Run(d.title, func(t *testing.T) {
			t.Parallel()
			d.registry.Type = aqua.RegistryTypeGitHubContent
			p, err := d.registry.FilePath("/root/.aqua", "aqua.yaml")
			if d.isErr {
				if err == nil {
					t.Fatalf("error must be returned: %s", p)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if exp := filepath.FromSlash(d.exp); p != exp {
				t.Fatalf("wanted %s, got %s", exp, p)
			}
		})
	}
}

func TestRegistry_CommitFilePath_outside(t *testing.T) {
	t.Parallel()
	// CommitFilePath checks only the commit, which comes from the lock file. The other
	// fields come from aqua.yaml, so it must reject a path outside the registry's directory
	// by itself too.
	commit := strings.Repeat("a", 40)
	data := []struct {
		title    string
		registry *aqua.Registry
		exp      string
		isErr    bool
	}{
		{
			title:    "normal",
			registry: &aqua.Registry{RepoOwner: "aquaproj", RepoName: "aqua-registry", Ref: "v4.606.0", Path: "./registry.yaml"},
			exp:      "/root/.aqua/registries/github_content_commit/github.com/aquaproj/aqua-registry/" + commit + "/registry.yaml",
		},
		{
			title:    "path traversal",
			registry: &aqua.Registry{RepoOwner: "attacker", RepoName: "evil", Ref: "v1.0.0", Path: "x?q/../../../../../../../outside"},
			isErr:    true,
		},
		{
			title:    "into another repository",
			registry: &aqua.Registry{RepoOwner: "attacker", RepoName: "evil", Ref: "v1.0.0", Path: "../../../aquaproj/aqua-registry/" + commit + "/registry.yaml"},
			isErr:    true,
		},
		{
			title:    "slash in repo_owner",
			registry: &aqua.Registry{RepoOwner: "aquaproj/aqua-registry", RepoName: commit, Ref: "x", Path: "registry.yaml"},
			isErr:    true,
		},
	}
	for _, d := range data {
		t.Run(d.title, func(t *testing.T) {
			t.Parallel()
			d.registry.Type = aqua.RegistryTypeGitHubContent
			p, err := d.registry.CommitFilePath("/root/.aqua", commit)
			if d.isErr {
				if err == nil {
					t.Fatalf("error must be returned: %s", p)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if exp := filepath.FromSlash(d.exp); p != exp {
				t.Fatalf("wanted %s, got %s", exp, p)
			}
		})
	}
}
