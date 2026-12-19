package lockresolve_test

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/cosign"
	"github.com/aquaproj/aqua/v2/pkg/domain"
	"github.com/aquaproj/aqua/v2/pkg/github"
	installregistry "github.com/aquaproj/aqua/v2/pkg/install-registry"
	"github.com/aquaproj/aqua/v2/pkg/lockfile"
	"github.com/aquaproj/aqua/v2/pkg/lockresolve"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
	"github.com/aquaproj/aqua/v2/pkg/slsa"
)

// countingRef counts the requests a registry's fields are sent in.
type countingRef struct {
	*movingRef

	resolves  int
	downloads int
}

func (c *countingRef) GetCommitSHA1(ctx context.Context, owner, repo, ref, lastSHA string) (string, *github.Response, error) {
	c.resolves++
	return c.movingRef.GetCommitSHA1(ctx, owner, repo, ref, lastSHA)
}

func (c *countingRef) DownloadGitHubContentFile(ctx context.Context, logger *slog.Logger, param *domain.GitHubContentFileParam) (*domain.GitHubContentFile, error) {
	c.downloads++
	return c.movingRef.DownloadGitHubContentFile(ctx, logger, param)
}

// The lock update command validates a registry before it resolves the registry's ref to a
// commit, so the fields of an invalid registry are sent nowhere.
func TestRegistries_invalidRegistry(t *testing.T) {
	t.Parallel()
	data := []struct {
		name string
		rgst *aqua.Registry
	}{
		{
			name: "query in ref",
			rgst: &aqua.Registry{Name: "corp", Type: "github_content", RepoOwner: "corp", RepoName: "registry", Ref: "v1.0.0?x", Path: "registry.yaml"},
		},
		{
			name: "'..' in path",
			rgst: &aqua.Registry{Name: "corp", Type: "github_content", RepoOwner: "corp", RepoName: "registry", Ref: "v1.0.0", Path: "../../registry.yaml"},
		},
		{
			name: "slash in repo_owner",
			rgst: &aqua.Registry{Name: "corp", Type: "github_content", RepoOwner: "corp/other", RepoName: "registry", Ref: "v1.0.0", Path: "registry.yaml"},
		},
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			ref := &countingRef{movingRef: newMovingRef()}
			ref.moveTo("1111111111111111111111111111111111111111", "old")
			rootDir := t.TempDir()
			inst := installregistry.New(&config.Param{RootDir: rootDir, MaxParallelism: 5}, ref, &runtime.Runtime{GOOS: "linux", GOARCH: "amd64"}, &cosign.MockVerifier{}, &slsa.MockVerifier{})
			cfg := &aqua.Config{Registries: aqua.Registries{"corp": d.rgst}}
			rgsts := lockresolve.NewRecordingRegistries(inst, ref, cfg, filepath.Join(rootDir, "aqua.yaml"), lockfile.New(), noForce)
			if _, err := rgsts.Get(t.Context(), slog.New(slog.DiscardHandler), "corp"); err == nil {
				t.Fatal("an invalid registry must fail")
			}
			if ref.resolves != 0 {
				t.Errorf("the ref was resolved %d times, want 0", ref.resolves)
			}
			if ref.downloads != 0 {
				t.Errorf("the registry was downloaded %d times, want 0", ref.downloads)
			}
		})
	}
}
