package which_test

import (
	"errors"
	"log/slog"
	"net/http"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config"
	finder "github.com/aquaproj/aqua/v2/pkg/config-finder"
	reader "github.com/aquaproj/aqua/v2/pkg/config-reader"
	"github.com/aquaproj/aqua/v2/pkg/controller/which"
	"github.com/aquaproj/aqua/v2/pkg/cosign"
	"github.com/aquaproj/aqua/v2/pkg/download"
	registry "github.com/aquaproj/aqua/v2/pkg/install-registry"
	"github.com/aquaproj/aqua/v2/pkg/link"
	"github.com/aquaproj/aqua/v2/pkg/lockfile"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
	"github.com/aquaproj/aqua/v2/pkg/slsa"
	"github.com/aquaproj/aqua/v2/pkg/testutil"
	"github.com/suzuki-shunsuke/go-osenv/osenv"
)

// A command of a package whose lock file entry for this machine the registry has no build
// for yet fails with that, rather than falling through to the system's command of the
// same name or to "no such command". Nothing is read from the registry for it, and a
// command the package doesn't have is looked for as usual.
func TestController_Which_pending(t *testing.T) {
	t.Parallel()
	logger := slog.New(slog.DiscardHandler)
	rt := &runtime.Runtime{GOOS: osLinux, GOARCH: archAmd64}
	dir := t.TempDir()
	testutil.WriteFiles(t, dir, map[string]string{
		pathHomeFooWorkspaceAquaYaml: `registries:
- type: standard
  ref: v4.0.0
packages:
- name: cli/cli@v2.1.0
`,
		pathHomeFooWorkspace + "/" + lockfile.FileName: `{"schema_version":"0.1.0","packages":[
{"name":"cli/cli","version":"v2.1.0","registry":{"type":"github_content","repo_owner":"aquaproj","repo_name":"aqua-registry-g2"},
 "os":"linux","arch":"amd64","commands":["gh"],"pending_until":"2026-12-13T23:42:00Z"}]}`,
	})
	param := &config.Param{
		CWD:            pathHomeFooWorkspace,
		ConfigFilePath: "aqua.yaml",
		RootDir:        pathHomeFooLocalShare,
		MaxParallelism: 5,
	}
	testutil.RootParam(dir, param)
	downloader := download.NewGitHubContentFileDownloader(nil, download.NewHTTPDownloader(logger, http.DefaultClient))
	ctrl := which.New(param, finder.NewConfigFinder(), reader.New(param), registry.New(param, downloader, rt, &cosign.MockVerifier{}, &slsa.MockVerifier{}), rt, osenv.NewMock(testutil.RootEnv(dir, nil)), link.New(), nil)

	if _, err := ctrl.Which(t.Context(), logger, param, "gh"); !errors.Is(err, lockfile.ErrPending) {
		t.Errorf("got %v, want lockfile.ErrPending", err)
	}
	if _, err := ctrl.Which(t.Context(), logger, param, "fzf"); errors.Is(err, lockfile.ErrPending) || !errors.Is(err, which.ErrCommandIsNotFound) {
		t.Errorf("got %v for a command the package doesn't have, want ErrCommandIsNotFound", err)
	}
}
