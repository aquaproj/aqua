package which_test

import (
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config"
	finder "github.com/aquaproj/aqua/v2/pkg/config-finder"
	reader "github.com/aquaproj/aqua/v2/pkg/config-reader"
	"github.com/aquaproj/aqua/v2/pkg/controller/which"
	"github.com/aquaproj/aqua/v2/pkg/cosign"
	"github.com/aquaproj/aqua/v2/pkg/download"
	registry "github.com/aquaproj/aqua/v2/pkg/install-registry"
	"github.com/aquaproj/aqua/v2/pkg/link"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
	"github.com/aquaproj/aqua/v2/pkg/slsa"
	"github.com/aquaproj/aqua/v2/pkg/testutil"
	"github.com/suzuki-shunsuke/go-osenv/osenv"
)

func Test_controller_Which_vars(t *testing.T) { //nolint:funlen
	t.Parallel()
	files := map[string]string{
		pathHomeFooWorkspaceAquaYaml: `registries:
- type: local
  name: standard
  path: registry.yaml
packages:
- name: foo/invalid@v1.0.0
  vars:
    channel: ../x
- name: foo/valid@v1.0.0
  vars:
    channel: beta
- name: foo/default@v1.0.0
`,
		pathHomeFooWorkspaceRegistryYaml: `packages:
- type: http
  repo_owner: foo
  repo_name: invalid
  url: https://example.com/{{.Vars.channel}}/invalid.tar.gz
  vars:
  - name: channel
    default: stable
- type: http
  repo_owner: foo
  repo_name: valid
  url: https://example.com/{{.Vars.channel}}/valid.tar.gz
  vars:
  - name: channel
    default: stable
- type: http
  repo_owner: foo
  repo_name: default
  url: https://example.com/{{.Vars.channel}}/default.tar.gz
  files:
  - name: Default
  - name: default
  vars:
  - name: channel
    default: -stable
`,
	}
	data := []struct {
		name    string
		exeName string
		errMsg  string
		exePath string
	}{
		{
			name:    "invalid",
			exeName: "invalid",
			errMsg:  "the package variable must not contain '..'",
		},
		{
			name:    "an invalid variable of another package doesn't matter",
			exeName: "valid",
			exePath: "example.com/beta/valid.tar.gz/valid",
		},
		{
			// "Default" matches first, and applies the default of the registry, which
			// isn't validated when "default" is looked at.
			name:    "default",
			exeName: "default",
			exePath: "example.com/-stable/default.tar.gz/default",
		},
	}
	logger := slog.New(slog.DiscardHandler)
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			rt := &runtime.Runtime{GOOS: osLinux, GOARCH: archAmd64}
			param := &config.Param{
				CWD:            pathHomeFooWorkspace,
				ConfigFilePath: "aqua.yaml",
				RootDir:        pathHomeFooLocalShare,
				MaxParallelism: 5,
			}
			dir := t.TempDir()
			testutil.WriteFiles(t, dir, files)
			testutil.RootParam(dir, param)
			env := testutil.RootEnv(dir, map[string]string{"PATH": ""})
			downloader := download.NewGitHubContentFileDownloader(nil, download.NewHTTPDownloader(logger, http.DefaultClient))
			ctrl := which.New(param, finder.NewConfigFinder(), reader.New(param), registry.New(param, downloader, rt, &cosign.MockVerifier{}, &slsa.MockVerifier{}), rt, osenv.NewMock(env), link.New(), nil)
			result, err := ctrl.Which(t.Context(), logger, param, d.exeName)
			if d.errMsg != "" {
				if err == nil {
					t.Fatal("error must be returned")
				}
				checkErrMsg(t, err, d.errMsg)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if p := strings.ReplaceAll(result.ExePath, `\`, "/"); !strings.HasSuffix(p, d.exePath) {
				t.Fatalf("wanted a path ending with %s, got %s", d.exePath, p)
			}
		})
	}
}
