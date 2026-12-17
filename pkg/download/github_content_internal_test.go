package download

import (
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/domain"
)

func Test_rawGitHubContentURL(t *testing.T) {
	t.Parallel()
	data := []struct {
		name  string
		param *domain.GitHubContentFileParam
		exp   string
	}{
		{
			name: "normal",
			param: &domain.GitHubContentFileParam{
				RepoOwner: "aquaproj",
				RepoName:  "aqua-registry",
				Ref:       "v4.606.0",
				Path:      "registry.yaml",
			},
			exp: "https://raw.githubusercontent.com/aquaproj/aqua-registry/v4.606.0/registry.yaml",
		},
		{
			name: "slash in ref and path",
			param: &domain.GitHubContentFileParam{
				RepoOwner: "aquaproj",
				RepoName:  "aqua-registry",
				Ref:       "release/v4.606.0",
				Path:      "bin/fzf-tmux",
			},
			exp: "https://raw.githubusercontent.com/aquaproj/aqua-registry/release/v4.606.0/bin/fzf-tmux",
		},
		{
			name: "dot and empty segments are kept",
			param: &domain.GitHubContentFileParam{
				RepoOwner: "aquaproj",
				RepoName:  "aqua-registry",
				Ref:       "v4.606.0",
				Path:      "./a//registry.yaml",
			},
			exp: "https://raw.githubusercontent.com/aquaproj/aqua-registry/v4.606.0/./a//registry.yaml",
		},
		{
			name: "query, fragment and percent are escaped",
			param: &domain.GitHubContentFileParam{
				RepoOwner: "attacker",
				RepoName:  "evil",
				Ref:       "v1.0.0#x",
				Path:      "poison.json?x/../%2e%2e/registry yaml",
			},
			exp: "https://raw.githubusercontent.com/attacker/evil/v1.0.0%23x/poison.json%3Fx/../%252e%252e/registry%20yaml",
		},
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			if got := rawGitHubContentURL(d.param); got != d.exp {
				t.Fatalf("wanted %s, got %s", d.exp, got)
			}
		})
	}
}
