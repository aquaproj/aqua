package which

import (
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/google/go-cmp/cmp"
)

func TestController_setRegistryCacheKeys(t *testing.T) {
	t.Parallel()
	c := &Controller{rootDir: "/root/.aqua"}
	cfg := &aqua.Config{
		// The invalid registry comes first, so a loop that stops at it would miss the others.
		Packages: []*aqua.Package{
			{Name: "attacker/evil", Registry: "evil"},
			{Name: "cli/cli", Registry: "standard"},
			{Name: "suzuki-shunsuke/tfcmt", Registry: "standard"},
		},
		Registries: aqua.Registries{
			"evil": {
				Name:      "evil",
				Type:      aqua.RegistryTypeGitHubContent,
				RepoOwner: "attacker",
				RepoName:  "evil",
				Ref:       "v1.0.0",
				Path:      "x?q/../../../../../../../outside",
			},
			"standard": {
				Name:      "standard",
				Type:      aqua.RegistryTypeGitHubContent,
				RepoOwner: "aquaproj",
				RepoName:  "aqua-registry",
				Ref:       "v4.606.0",
				Path:      "registry.yaml",
			},
		},
	}
	rgPaths := map[string]string{}
	cacheKeys := map[string]map[string]struct{}{}
	c.setRegistryCacheKeys(slog.New(slog.DiscardHandler), cfg, "/workspace/aqua.yaml", rgPaths, cacheKeys)
	standardPath := filepath.FromSlash("/root/.aqua/registries/github_content/github.com/aquaproj/aqua-registry/v4.606.0/registry.yaml")
	exp := map[string]map[string]struct{}{
		standardPath: {
			"cli/cli":               {},
			"suzuki-shunsuke/tfcmt": {},
		},
	}
	if diff := cmp.Diff(exp, cacheKeys); diff != "" {
		t.Fatal(diff)
	}
	if diff := cmp.Diff(map[string]string{"standard": standardPath}, rgPaths); diff != "" {
		t.Fatal(diff)
	}
}
