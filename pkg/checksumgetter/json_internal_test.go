package checksumgetter

import (
	"context"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/checksum"
	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/domain"
	"github.com/aquaproj/aqua/v2/pkg/download"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
)

const (
	kiroLinuxAmd64Checksum = "fa9a23ee6acdbf47c3dfd8b5dc52f4bea3ea0c5ad64a9518baf019ce3847f8f7"
	kiroLinuxArm64Checksum = "cdb6f2963c436e84bac844c43d84d350d918620f1caf14a31cc3abf5a268ec6e"
	kiroDarwinChecksum     = "15328b29342b07b404682ddf2b77ad174379c1a54d314083024767a8ce970450"
	// helloChecksum is the SHA256 of "hello", which countingDownloader serves.
	helloChecksum = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
)

// countingDownloader serves "hello" for every asset and records the URLs downloaded.
type countingDownloader struct {
	urls []string
}

func (d *countingDownloader) ReadCloser(_ context.Context, _ *slog.Logger, file *download.File) (io.ReadCloser, int64, error) {
	d.urls = append(d.urls, file.URL)
	return io.NopCloser(strings.NewReader("hello")), 0, nil
}

// newKiroPkg returns a type http package shaped like kiro.dev/kiro-cli: darwin is
// downloaded from a URL of its own, given by overrides.
func newKiroPkg(version string, chk *registry.Checksum) *config.Package {
	return &config.Package{
		Package: &aqua.Package{
			Name:    "kiro.dev/kiro-cli",
			Version: version,
		},
		PackageInfo: &registry.PackageInfo{
			Type:   "http",
			Name:   "kiro.dev/kiro-cli",
			URL:    "https://prod.download.cli.kiro.dev/stable/{{.Version}}/kirocli-{{.Arch}}-linux-musl.zip",
			Format: "zip",
			Replacements: registry.Replacements{
				"amd64": "x86_64",
				"arm64": "aarch64",
			},
			Overrides: []*registry.Override{
				{
					GOOS: "darwin",
					URL:  "https://prod.download.cli.kiro.dev/stable/{{.Version}}/kirocli-universal-darwin.zip",
				},
			},
			SupportedEnvs: registry.SupportedEnvs{"linux", "darwin"},
			Checksum:      chk,
		},
	}
}

func kiroJSONChecksum() *registry.Checksum {
	return &registry.Checksum{
		Type:       "http",
		URL:        "https://prod.download.cli.kiro.dev/stable/latest/manifest.json",
		FileFormat: "json",
		Algorithm:  "sha256",
		Expr:       `Content.version != Version ? {} : fromPairs(map(Content.packages, {[split(.download, "/")[-1], .sha256]}))`,
	}
}

func readKiroManifest(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../checksum/testdata/kiro_manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// kiroChecksumIDs returns the checksum ID of each environment.
func kiroChecksumIDs(t *testing.T, pkg *config.Package) map[string]string {
	t.Helper()
	ids := map[string]string{}
	for _, env := range []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"} {
		goos, goarch, _ := strings.Cut(env, "/")
		rt := &runtime.Runtime{GOOS: goos, GOARCH: goarch}
		pkgInfo := pkg.PackageInfo.Copy()
		pkgInfo.OverrideByRuntime(rt)
		id, err := (&config.Package{Package: pkg.Package, PackageInfo: pkgInfo}).ChecksumID(rt)
		if err != nil {
			t.Fatal(err)
		}
		ids[env] = id
	}
	return ids
}

func TestGetter_GetVerified_json(t *testing.T) { //nolint:funlen
	t.Parallel()
	manifest := readKiroManifest(t)
	// A manifest that lists the version but not darwin's asset.
	withoutDarwin := strings.Replace(manifest, "kirocli-universal-darwin.zip", "kirocli-universal-darwin.tar.gz", 1)
	data := []struct {
		name    string
		version string
		body    string
		exp     map[string]string
		expURLs []string
	}{
		{
			name:    "the manifest lists the version",
			version: "3.13.0",
			body:    manifest,
			exp: map[string]string{
				"linux/amd64":  kiroLinuxAmd64Checksum,
				"linux/arm64":  kiroLinuxArm64Checksum,
				"darwin/amd64": kiroDarwinChecksum,
				"darwin/arm64": kiroDarwinChecksum,
			},
		},
		{
			name:    "the manifest lists another version",
			version: "3.7.0",
			body:    manifest,
			exp: map[string]string{
				"linux/amd64":  helloChecksum,
				"linux/arm64":  helloChecksum,
				"darwin/amd64": helloChecksum,
				"darwin/arm64": helloChecksum,
			},
			expURLs: []string{
				// darwin/amd64 and darwin/arm64 share one asset, which is downloaded once.
				"https://prod.download.cli.kiro.dev/stable/3.7.0/kirocli-universal-darwin.zip",
				"https://prod.download.cli.kiro.dev/stable/3.7.0/kirocli-x86_64-linux-musl.zip",
				"https://prod.download.cli.kiro.dev/stable/3.7.0/kirocli-aarch64-linux-musl.zip",
			},
		},
		{
			name:    "the manifest doesn't list an asset",
			version: "3.13.0",
			body:    withoutDarwin,
			exp: map[string]string{
				"linux/amd64":  kiroLinuxAmd64Checksum,
				"linux/arm64":  kiroLinuxArm64Checksum,
				"darwin/amd64": helloChecksum,
				"darwin/arm64": helloChecksum,
			},
			expURLs: []string{
				"https://prod.download.cli.kiro.dev/stable/3.13.0/kirocli-universal-darwin.zip",
			},
		},
	}
	logger := slog.New(slog.DiscardHandler)
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			pkg := newKiroPkg(d.version, kiroJSONChecksum())
			dl := &countingDownloader{}
			g := &Getter{
				chkDL:                &download.MockChecksumDownloader{Body: d.body},
				downloader:           dl,
				checksumFileVerifier: &MockChecksumFileVerifier{},
			}
			checksums := checksum.New()
			if err := g.GetVerified(t.Context(), logger, checksums, pkg, nil); err != nil {
				t.Fatal(err)
			}
			for env, id := range kiroChecksumIDs(t, pkg) {
				c := checksums.Get(id)
				if c == nil {
					t.Fatalf("no checksum is recorded for %s (%s)", env, id)
				}
				if !strings.EqualFold(c.Checksum, d.exp[env]) {
					t.Fatalf("the checksum of %s is %s, wanted %s", env, c.Checksum, d.exp[env])
				}
				if c.Algorithm != "sha256" {
					t.Fatalf("the algorithm of %s is %s", env, c.Algorithm)
				}
			}
			slices.Sort(dl.urls)
			slices.Sort(d.expURLs)
			if !slices.Equal(dl.urls, d.expURLs) {
				t.Fatalf("downloaded %v, wanted %v", dl.urls, d.expURLs)
			}
		})
	}
}

// A checksum file of the existing formats records every environment of a type http
// package whose overrides give an OS a URL of its own, whichever environment read the
// file first.
func TestGetter_GetVerified_httpOverrideURL(t *testing.T) {
	t.Parallel()
	pkg := newKiroPkg("3.13.0", &registry.Checksum{
		Type:      "http",
		URL:       "https://example.com/{{.Version}}/checksums.txt",
		Algorithm: "sha256",
	})
	body := kiroLinuxAmd64Checksum + "  kirocli-x86_64-linux-musl.zip\n" +
		kiroLinuxArm64Checksum + "  kirocli-aarch64-linux-musl.zip\n" +
		kiroDarwinChecksum + "  kirocli-universal-darwin.zip\n"
	g := &Getter{
		chkDL:                &download.MockChecksumDownloader{Body: body},
		downloader:           &download.Mock{Err: io.ErrUnexpectedEOF},
		checksumFileVerifier: &MockChecksumFileVerifier{},
	}
	checksums := checksum.New()
	if err := g.GetVerified(t.Context(), slog.New(slog.DiscardHandler), checksums, pkg, nil); err != nil {
		t.Fatal(err)
	}
	exp := map[string]string{
		"linux/amd64":  kiroLinuxAmd64Checksum,
		"linux/arm64":  kiroLinuxArm64Checksum,
		"darwin/amd64": kiroDarwinChecksum,
		"darwin/arm64": kiroDarwinChecksum,
	}
	for env, id := range kiroChecksumIDs(t, pkg) {
		c := checksums.Get(id)
		if c == nil || !strings.EqualFold(c.Checksum, exp[env]) {
			t.Fatalf("the checksum of %s (%s) is %+v, wanted %s", env, id, c, exp[env])
		}
	}
	if c := checksums.Get(""); c != nil {
		t.Fatalf("a checksum is recorded without an ID: %+v", c)
	}
}

func TestGetter_GetVerified_jsonInvalidChecksum(t *testing.T) {
	t.Parallel()
	chk := kiroJSONChecksum()
	chk.Algorithm = "sha512"
	g := &Getter{
		chkDL:                &download.MockChecksumDownloader{Body: readKiroManifest(t)},
		downloader:           &countingDownloader{},
		checksumFileVerifier: &MockChecksumFileVerifier{},
	}
	if err := g.GetVerified(t.Context(), slog.New(slog.DiscardHandler), checksum.New(), newKiroPkg("3.13.0", chk), nil); err == nil {
		t.Fatal("a checksum whose length doesn't match the algorithm must not be recorded")
	}
}

// perEnvChecksumDownloader serves a checksum file of its own for each environment.
type perEnvChecksumDownloader struct {
	bodies map[string]string
}

func (d *perEnvChecksumDownloader) DownloadChecksum(_ context.Context, _ *slog.Logger, rt *runtime.Runtime, pkg *config.Package) (io.ReadCloser, int64, error) {
	u, err := pkg.RenderChecksumURL(rt)
	if err != nil {
		return nil, 0, err //nolint:wrapcheck
	}
	body, ok := d.bodies[u]
	if !ok {
		return nil, 0, io.ErrUnexpectedEOF
	}
	return io.NopCloser(strings.NewReader(body)), 0, nil
}

func (d *perEnvChecksumDownloader) GetReleaseAssets(_ context.Context, _ *slog.Logger, _ *config.Package) (domain.ReleaseAssets, error) {
	return nil, nil //nolint:nilnil
}

// A type http package whose asset has the same name in every environment, with a
// checksum file of its own for each, like rust-lang/rustup: each environment records
// the checksum its own file lists.
func TestGetter_GetVerified_checksumFilePerEnv(t *testing.T) {
	t.Parallel()
	pkg := &config.Package{
		Package: &aqua.Package{Name: "rust-lang/rustup", Version: "1.28.2"},
		PackageInfo: &registry.PackageInfo{
			Type:   "http",
			URL:    "https://static.rust-lang.org/rustup/archive/{{.Version}}/{{.Arch}}-{{.OS}}/rustup-init",
			Format: "raw",
			Replacements: registry.Replacements{
				"amd64":  "x86_64",
				"arm64":  "aarch64",
				"darwin": "apple-darwin",
				"linux":  "unknown-linux-gnu",
			},
			SupportedEnvs: registry.SupportedEnvs{"linux", "darwin"},
			Checksum: &registry.Checksum{
				Type:      "http",
				URL:       "https://static.rust-lang.org/rustup/archive/{{.Version}}/{{.Arch}}-{{.OS}}/rustup-init.sha256",
				Algorithm: "sha256",
			},
		},
	}
	exp := map[string]string{
		"linux/amd64":  strings.Repeat("1", 64),
		"linux/arm64":  strings.Repeat("2", 64),
		"darwin/amd64": strings.Repeat("3", 64),
		"darwin/arm64": strings.Repeat("4", 64),
	}
	triples := map[string]string{
		"linux/amd64":  "x86_64-unknown-linux-gnu",
		"linux/arm64":  "aarch64-unknown-linux-gnu",
		"darwin/amd64": "x86_64-apple-darwin",
		"darwin/arm64": "aarch64-apple-darwin",
	}
	bodies := make(map[string]string, len(exp))
	for env, sum := range exp {
		bodies["https://static.rust-lang.org/rustup/archive/1.28.2/"+triples[env]+"/rustup-init.sha256"] = sum + " *./rustup-init\n"
	}
	g := &Getter{
		chkDL:                &perEnvChecksumDownloader{bodies: bodies},
		downloader:           &download.Mock{Err: io.ErrUnexpectedEOF},
		checksumFileVerifier: &MockChecksumFileVerifier{},
	}
	checksums := checksum.New()
	if err := g.GetVerified(t.Context(), slog.New(slog.DiscardHandler), checksums, pkg, nil); err != nil {
		t.Fatal(err)
	}
	for env := range exp {
		goos, goarch, _ := strings.Cut(env, "/")
		id, err := pkg.ChecksumID(&runtime.Runtime{GOOS: goos, GOARCH: goarch})
		if err != nil {
			t.Fatal(err)
		}
		c := checksums.Get(id)
		if c == nil || !strings.EqualFold(c.Checksum, exp[env]) {
			t.Fatalf("the checksum of %s (%s) is %+v, wanted %s", env, id, c, exp[env])
		}
	}
}
