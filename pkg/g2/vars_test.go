package g2_test

import (
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/g2"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

const (
	defaultOnlyFile = `{"assets":[{"os":"linux","arch":"amd64","type":"http","url":"https://example.com/stable"}]}`
	varsFile        = `{"assets":[
{"os":"linux","arch":"amd64","type":"http","url":"https://example.com/stable"},
{"os":"linux","arch":"amd64","type":"http","url":"https://example.com/beta","variants":{"vars.channel":"beta"}}],
"pending":{"until":"2999-01-01T00:00:00Z","environments":[
{"os":"darwin","arch":"arm64"},
{"os":"darwin","arch":"arm64","variants":{"vars.channel":"beta"}}]}}`
)

func cliPackage(vars map[string]any) *aqua.Package {
	return &aqua.Package{Name: "cli/cli", Version: "v2.1.0", Vars: vars}
}

// Only the build the variables choose comes back, pending environments included.
func TestClient_Resolve_vars(t *testing.T) {
	t.Parallel()
	for want, vars := range map[string]map[string]any{"stable": nil, "beta": {"channel": "beta"}} {
		t.Run(want, func(t *testing.T) {
			t.Parallel()
			resolved, err := g2.New(&fakeDownloader{content: varsFile}, nil, "", "").Resolve(t.Context(), discardLogger(), cliPackage(vars), nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(resolved.Packages) != 2 {
				t.Fatalf("got %d entries, want the build and the pending environment", len(resolved.Packages))
			}
			if url := resolved.Packages[0].URL; url != "https://example.com/"+want {
				t.Errorf("url is %q, want the %s build", url, want)
			}
			if !resolved.Packages[1].IsPending() {
				t.Error("the second entry must be the pending one")
			}
		})
	}
}

// A build the registry doesn't have is an error that says which there are, and not the
// default build.
func TestClient_Resolve_varsNotFound(t *testing.T) {
	t.Parallel()
	_, err := g2.New(&fakeDownloader{content: varsFile}, nil, "", "").Resolve(t.Context(), discardLogger(), cliPackage(map[string]any{"channel": "dev"}), nil)
	if !errors.Is(err, g2.ErrNoVars) {
		t.Fatalf("got %v, want ErrNoVars", err)
	}
	buf := &strings.Builder{}
	slogerr.WithError(slog.New(slog.NewTextHandler(buf, nil)), err).Error("resolve")
	for _, s := range []string{"vars=", "channel=dev", "available_vars=", "(none) channel=beta"} {
		if !strings.Contains(buf.String(), s) {
			t.Errorf("logged %q, want it to have %q", buf.String(), s)
		}
	}
}

// A build added to a version after it was cached is found by reading the version once more,
// and the cache answers from then on.
func TestClient_Definitions_varsStaleCache(t *testing.T) {
	t.Parallel()
	cache := g2.NewCache(&config.Param{CacheDir: t.TempDir()})
	if err := cache.Write(cache.Path("aquaproj", "aqua-registry-g2", "cli/cli", "v2.1.0"), []byte(defaultOnlyFile)); err != nil {
		t.Fatal(err)
	}
	dl := &fakeDownloader{content: varsFile}
	client := g2.New(dl, cache, "", "")
	for range 2 {
		resolved, err := client.Definitions(t.Context(), discardLogger(), cliPackage(map[string]any{"channel": "beta"}), nil)
		if err != nil {
			t.Fatal(err)
		}
		if url := resolved.Packages[0].URL; url != "https://example.com/beta" {
			t.Errorf("url is %q, want the beta build", url)
		}
	}
	if dl.calls != 1 {
		t.Errorf("downloaded %d times, want once", dl.calls)
	}
}

// A template is expanded with the variables.
func TestClient_Resolve_templateVars(t *testing.T) {
	t.Parallel()
	dl := newTemplateDownloader(t)
	dl.files[g2.PackageDir(templateID)+"/"+g2.TemplateFileName] = `{"name":"example/cli","type":"http","url":"https://example.com/{{.Vars.channel}}.tar.gz","vars":[{"name":"channel","default":"stable"}]}`
	resolved, err := g2.New(dl, nil, "", "").Resolve(t.Context(), discardLogger(),
		&aqua.Package{Name: "example/cli", Version: "v2.1.0", Vars: map[string]any{"channel": "beta"}}, []string{"linux/amd64"})
	if err != nil {
		t.Fatal(err)
	}
	if len(resolved.Packages) != 1 || resolved.Packages[0].URL != "https://example.com/beta.tar.gz" {
		t.Errorf("got %+v, want the beta build", resolved.Packages)
	}
}
