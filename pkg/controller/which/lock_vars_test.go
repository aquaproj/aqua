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
	"github.com/aquaproj/aqua/v2/pkg/lockfile"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
	"github.com/aquaproj/aqua/v2/pkg/slsa"
	"github.com/aquaproj/aqua/v2/pkg/testutil"
	"github.com/suzuki-shunsuke/go-osenv/osenv"
)

// With a lock file, a command runs from the build the variables choose, and a package whose
// build isn't in the lock file stops the search, for the other packages' commands too.
func TestController_Which_lockedVars(t *testing.T) { //nolint:funlen
	t.Parallel()
	for name, tt := range map[string]struct {
		vars    string
		version string
		exeName string
		exePath string
		errMsg  string
	}{
		"no variables":        {vars: "{}", exeName: "foo", exePath: "example.com/stable/foo.tar.gz/foo"},
		"a value":             {vars: "{channel: beta}", exeName: "foo", exePath: "example.com/beta/foo.tar.gz/foo"},
		"not locked":          {vars: "{channel: dev}", exeName: "foo", errMsg: "aqua lock update"},
		"another command":     {vars: "{channel: dev}", exeName: "bar", errMsg: "aqua lock update"},
		"null":                {vars: "{channel: null}", exeName: "bar", errMsg: "must be a string"},
		"template in version": {vars: "{}", version: `'v1{{"."}}{{"."}}'`, exeName: "foo", errMsg: "must not contain '{'"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if tt.version == "" {
				tt.version = "v1.0.0"
			}
			dir := t.TempDir()
			testutil.WriteFiles(t, dir, map[string]string{
				pathHomeFooWorkspaceAquaYaml: `registries:
- {type: local, name: local, path: registry.yaml}
packages:
- {name: foo/foo, version: ` + tt.version + `, registry: local, vars: ` + tt.vars + `}
- {name: foo/bar, version: v1.0.0, registry: local}
`,
				pathHomeFooWorkspaceRegistryYaml: `packages:
- type: http
  repo_owner: foo
  repo_name: foo
  url: https://example.com/{{.Vars.channel}}/foo.tar.gz
  vars: [{name: channel, default: stable}]
- {type: http, repo_owner: foo, repo_name: bar, url: "https://example.com/bar.tar.gz"}
`,
				pathHomeFooWorkspace + "/" + lockfile.FileName: `{"schema_version":"0.1.0","packages":[
{"name":"foo/foo","version":"v1.0.0","registry":{"type":"local"},"os":"linux","arch":"amd64","checksum":"a","checksum_algorithm":"sha256","commands":["foo"]},
{"name":"foo/foo","version":"v1.0.0","registry":{"type":"local"},"os":"linux","arch":"amd64","checksum":"b","checksum_algorithm":"sha256","commands":["foo"],"variants":{"vars.channel":"beta"}},
{"name":"foo/bar","version":"v1.0.0","registry":{"type":"local"},"os":"linux","arch":"amd64","checksum":"c","checksum_algorithm":"sha256","commands":["bar"]}]}`,
			})
			param := &config.Param{CWD: pathHomeFooWorkspace, ConfigFilePath: "aqua.yaml", RootDir: pathHomeFooLocalShare, MaxParallelism: 5}
			testutil.RootParam(dir, param)
			logger := slog.New(slog.DiscardHandler)
			rt := &runtime.Runtime{GOOS: osLinux, GOARCH: archAmd64}
			downloader := download.NewGitHubContentFileDownloader(nil, download.NewHTTPDownloader(logger, http.DefaultClient))
			ctrl := which.New(param, finder.NewConfigFinder(), reader.New(param), registry.New(param, downloader, rt, &cosign.MockVerifier{}, &slsa.MockVerifier{}), rt, osenv.NewMock(testutil.RootEnv(dir, map[string]string{"PATH": ""})), link.New(), nil)
			result, err := ctrl.Which(t.Context(), logger, param, tt.exeName)
			if tt.errMsg != "" {
				if err == nil {
					t.Fatal("an error must be returned")
				}
				checkErrMsg(t, err, tt.errMsg)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if p := strings.ReplaceAll(result.ExePath, `\`, "/"); !strings.HasSuffix(p, tt.exePath) {
				t.Errorf("got %s, want a path ending with %s", p, tt.exePath)
			}
		})
	}
}
