package installpackage_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/checksum"
	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/cosign"
	"github.com/aquaproj/aqua/v2/pkg/download"
	"github.com/aquaproj/aqua/v2/pkg/ghattestation"
	"github.com/aquaproj/aqua/v2/pkg/installpackage"
	"github.com/aquaproj/aqua/v2/pkg/minisign"
	"github.com/aquaproj/aqua/v2/pkg/packslip"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
	"github.com/aquaproj/aqua/v2/pkg/slsa"
	"github.com/aquaproj/aqua/v2/pkg/unarchive"
	"github.com/aquaproj/aqua/v2/pkg/vacuum"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func Test_installer_InstallPackage_vars(t *testing.T) { //nolint:funlen
	t.Parallel()
	data := []struct {
		name   string
		vars   map[string]any
		errMsg string
	}{
		{
			name:   "invalid",
			vars:   map[string]any{"channel": "../x"},
			errMsg: "the package variable must not contain '..'",
		},
		{
			name: "valid",
			vars: map[string]any{"channel": "beta"},
		},
		{
			// The default of the registry isn't validated, though it starts with a hyphen.
			name: "default",
		},
	}
	logger := slog.New(slog.DiscardHandler)
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			requests := &atomic.Int32{}
			// A test server isn't used: its port would be part of the install path, and
			// Windows doesn't allow ':' in a file name.
			client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				requests.Add(1)
				rec := httptest.NewRecorder()
				_, _ = rec.WriteString("foo")
				return rec.Result(), nil
			})}
			pkg := &config.Package{
				Package: &aqua.Package{Name: "foo/foo", Registry: regTypeStandard, Version: "v1.0.0", Vars: d.vars},
				PackageInfo: &registry.PackageInfo{
					Name:   "foo/foo",
					Type:   "http",
					URL:    "https://example.com/{{.Vars.channel}}/foo",
					Format: "raw",
					Files:  []*registry.File{{Name: "foo"}},
					Vars:   []*registry.Var{{Name: "channel", Default: "-stable"}},
				},
				Registry: &aqua.Registry{Name: regTypeStandard, Type: "local"},
			}
			if err := pkg.ApplyVars(); err != nil {
				t.Fatal(err)
			}
			param := &config.Param{RootDir: t.TempDir()}
			rt := &runtime.Runtime{GOOS: osLinux, GOARCH: archAmd64}
			downloader := download.NewDownloader(nil, download.NewHTTPDownloader(logger, client))
			ctrl := installpackage.New(param, downloader, rt, nil, nil, &checksum.Calculator{}, unarchive.New(nil), &cosign.MockVerifier{}, &slsa.MockVerifier{}, &minisign.MockVerifier{}, &packslip.MockVerifier{}, &ghattestation.MockVerifier{}, &installpackage.MockGoInstallInstaller{}, &installpackage.MockGoBuildInstaller{}, &installpackage.MockCargoPackageInstaller{}, vacuum.NewMock(param.RootDir, nil, nil))
			err := ctrl.InstallPackage(t.Context(), logger, &installpackage.ParamInstallPackage{Pkg: pkg, DisablePolicy: true})
			if d.errMsg == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), d.errMsg) {
				t.Fatalf("the error %v doesn't contain %q", err, d.errMsg)
			}
			if n := requests.Load(); n != 0 {
				t.Fatalf("nothing must be downloaded, but %d requests were sent", n)
			}
		})
	}
}
