package aqua_test

import (
	"path/filepath"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
)

func TestRegistry_Validate(t *testing.T) { //nolint:funlen
	t.Parallel()
	data := []struct {
		title    string
		registry *aqua.Registry
		isErr    bool
	}{
		{
			title: pkgTypeGitHubContent,
			registry: &aqua.Registry{
				RepoOwner: regOwnerAquaproj,
				RepoName:  regNameAquaRegistry,
				Ref:       versionV080,
				Path:      pkgFooYaml,
				Type:      pkgTypeGitHubContent,
			},
		},
		{
			title: "github_content repo_owner is required",
			registry: &aqua.Registry{
				RepoName: regNameAquaRegistry,
				Ref:      versionV080,
				Path:     pkgFooYaml,
				Type:     pkgTypeGitHubContent,
			},
			isErr: true,
		},
		{
			title: "github_content repo_name is required",
			registry: &aqua.Registry{
				RepoOwner: regOwnerAquaproj,
				Ref:       versionV080,
				Path:      pkgFooYaml,
				Type:      pkgTypeGitHubContent,
			},
			isErr: true,
		},
		{
			title: "github_content ref is required",
			registry: &aqua.Registry{
				RepoOwner: regOwnerAquaproj,
				RepoName:  regNameAquaRegistry,
				Path:      pkgFooYaml,
				Type:      pkgTypeGitHubContent,
			},
			isErr: true,
		},
		{
			title: regTypeLocal,
			registry: &aqua.Registry{
				Path: pkgFooYaml,
				Type: regTypeLocal,
			},
		},
		{
			title: "local path is required",
			registry: &aqua.Registry{
				Type: regTypeLocal,
			},
			isErr: true,
		},
		{
			title: "invalid type",
			registry: &aqua.Registry{
				Type: "invalid-type",
			},
			isErr: true,
		},
	}
	for _, d := range data {
		t.Run(d.title, func(t *testing.T) {
			t.Parallel()
			if err := d.registry.Validate(); err != nil {
				if d.isErr {
					return
				}
				t.Fatal(err)
			}
			if d.isErr {
				t.Fatal("error must be returned")
			}
		})
	}
}

func TestRegistry_ValidateRepo(t *testing.T) {
	t.Parallel()
	data := []struct {
		title     string
		repoOwner string
		repoName  string
		ref       string
		isErr     bool
	}{
		{title: "valid", repoOwner: regOwnerAquaproj, repoName: regNameAquaRegistry, ref: versionV080},
		// ref is replaced by the command, so it isn't validated.
		{title: "ref main", repoOwner: regOwnerAquaproj, repoName: regNameAquaRegistry, ref: "main"},
		{title: "empty ref", repoOwner: regOwnerAquaproj, repoName: regNameAquaRegistry},
		{title: "invalid ref", repoOwner: regOwnerAquaproj, repoName: regNameAquaRegistry, ref: "../v1?"},
		{title: "empty repo_owner", repoName: regNameAquaRegistry, isErr: true},
		{title: "empty repo_name", repoOwner: regOwnerAquaproj, isErr: true},
		{title: "repo_owner with question", repoOwner: "aquaproj?", repoName: regNameAquaRegistry, isErr: true},
		{title: "repo_name with question", repoOwner: regOwnerAquaproj, repoName: "aqua-registry/releases/latest?", isErr: true},
		{title: "repo_name with hash", repoOwner: regOwnerAquaproj, repoName: "aqua-registry#", isErr: true},
		{title: "repo_name with backslash", repoOwner: regOwnerAquaproj, repoName: `aqua\registry`, isErr: true},
		{title: "repo_name with control character", repoOwner: regOwnerAquaproj, repoName: "aqua\nregistry", isErr: true},
		{title: "repo_owner with slash", repoOwner: "aquaproj/aqua-registry", repoName: regNameAquaRegistry, isErr: true},
		{title: "repo_owner dot", repoOwner: ".", repoName: regNameAquaRegistry, isErr: true},
		{title: "repo_name double dots", repoOwner: regOwnerAquaproj, repoName: "..", isErr: true},
	}
	for _, d := range data {
		t.Run(d.title, func(t *testing.T) {
			t.Parallel()
			r := &aqua.Registry{
				Type:      pkgTypeGitHubContent,
				RepoOwner: d.repoOwner,
				RepoName:  d.repoName,
				Ref:       d.ref,
				Path:      pkgFooYaml,
			}
			if err := r.ValidateRepo(); err != nil {
				if d.isErr {
					return
				}
				t.Fatal(err)
			}
			if d.isErr {
				t.Fatal("error must be returned")
			}
		})
	}
}

func TestRegistry_FilePath(t *testing.T) {
	t.Parallel()
	data := []struct {
		title       string
		exp         string
		registry    *aqua.Registry
		rootDir     string
		homeDir     string
		cfgFilePath string
		isErr       bool
	}{
		{
			title:       "normal",
			exp:         "ci/foo.yaml",
			rootDir:     "/root/.aqua",
			homeDir:     "/root",
			cfgFilePath: "ci/aqua.yaml",
			registry: &aqua.Registry{
				Path: pkgFooYaml,
				Type: regTypeLocal,
			},
		},
		{
			title:   pkgTypeGitHubContent,
			exp:     "/root/.aqua/registries/github_content/github.com/aquaproj/aqua-registry/v0.8.0/foo.yaml",
			rootDir: "/root/.aqua",
			registry: &aqua.Registry{
				RepoOwner: regOwnerAquaproj,
				RepoName:  regNameAquaRegistry,
				Ref:       versionV080,
				Path:      pkgFooYaml,
				Type:      pkgTypeGitHubContent,
			},
		},
	}
	for _, d := range data {
		t.Run(d.title, func(t *testing.T) {
			t.Parallel()
			p, err := d.registry.FilePath(d.rootDir, d.cfgFilePath)
			if err != nil {
				if d.isErr {
					return
				}
				t.Fatal(err)
			}
			if d.isErr {
				t.Fatal("error must be returned")
			}
			if exp := filepath.FromSlash(d.exp); p != exp {
				t.Fatalf("wanted %s, got %s", exp, p)
			}
		})
	}
}
