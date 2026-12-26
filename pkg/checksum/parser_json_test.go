package checksum_test

import (
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/checksum"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
)

const kiroExpr = `Content.version != Version ? {} : fromPairs(map(Content.packages, {[split(.download, "/")[-1], .sha256]}))`

func kiroChecksumConfig() *registry.Checksum {
	return &registry.Checksum{
		Type:       "http",
		URL:        "https://prod.download.cli.kiro.dev/stable/latest/manifest.json",
		FileFormat: "json",
		Algorithm:  "sha256",
		Expr:       kiroExpr,
	}
}

func readKiroManifest(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/kiro_manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestGetChecksumOfVersion_json(t *testing.T) { //nolint:funlen
	t.Parallel()
	manifest := readKiroManifest(t)
	data := []struct {
		name      string
		content   string
		asset     string
		version   string
		cfg       func(c *registry.Checksum)
		exp       string
		notListed bool
		isErr     bool
	}{
		{
			name:    "listed",
			content: manifest,
			asset:   "kirocli-x86_64-linux-musl.zip",
			version: "3.13.0",
			exp:     "fa9a23ee6acdbf47c3dfd8b5dc52f4bea3ea0c5ad64a9518baf019ce3847f8f7",
		},
		{
			name:      "another version",
			content:   manifest,
			asset:     "kirocli-x86_64-linux-musl.zip",
			version:   "3.7.0",
			notListed: true,
		},
		{
			name:      "asset not listed",
			content:   manifest,
			asset:     "kirocli-x86_64-linux.zip",
			version:   "3.13.0",
			notListed: true,
		},
		{
			name:    "no expr",
			content: manifest,
			asset:   "kirocli-x86_64-linux-musl.zip",
			version: "3.13.0",
			cfg:     func(c *registry.Checksum) { c.Expr = "" },
			isErr:   true,
		},
		{
			name:    "not JSON",
			content: "fa9a23ee6acdbf47c3dfd8b5dc52f4bea3ea0c5ad64a9518baf019ce3847f8f7  kirocli-x86_64-linux-musl.zip",
			asset:   "kirocli-x86_64-linux-musl.zip",
			version: "3.13.0",
			isErr:   true,
		},
		{
			name:    "not a map",
			content: manifest,
			asset:   "kirocli-x86_64-linux-musl.zip",
			version: "3.13.0",
			cfg:     func(c *registry.Checksum) { c.Expr = "Content.packages" },
			isErr:   true,
		},
		{
			name:    "not hex",
			content: `{"sha256": "<html>"}`,
			asset:   "foo.zip",
			cfg:     func(c *registry.Checksum) { c.Expr = `{"foo.zip": Content.sha256}` },
			isErr:   true,
		},
		{
			name:    "the length doesn't match the algorithm",
			content: manifest,
			asset:   "kirocli-x86_64-linux-musl.zip",
			version: "3.13.0",
			cfg:     func(c *registry.Checksum) { c.Algorithm = "sha512" },
			isErr:   true,
		},
	}
	logger := slog.New(slog.DiscardHandler)
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			cfg := kiroChecksumConfig()
			if d.cfg != nil {
				d.cfg(cfg)
			}
			s, err := checksum.GetChecksumOfVersion(logger, d.asset, d.content, cfg, d.version)
			if d.notListed {
				if !errors.Is(err, checksum.ErrNoChecksumInJSON) {
					t.Fatalf("wanted ErrNoChecksumInJSON, got %v", err)
				}
				return
			}
			if d.isErr {
				if err == nil {
					t.Fatal("error must be returned")
				}
				if errors.Is(err, checksum.ErrNoChecksumInJSON) {
					t.Fatalf("a broken definition or file must not be taken for an unlisted asset: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if s != d.exp {
				t.Fatalf("wanted %s, got %s", d.exp, s)
			}
		})
	}
}

func TestParseChecksumFileOfVersion_json(t *testing.T) {
	t.Parallel()
	manifest := readKiroManifest(t)
	m, s, err := checksum.ParseChecksumFileOfVersion(manifest, kiroChecksumConfig(), "3.13.0")
	if err != nil {
		t.Fatal(err)
	}
	if s != "" {
		t.Fatalf("a JSON checksum file has no single checksum: %s", s)
	}
	if len(m) != 3 {
		t.Fatalf("wanted the three assets, got %v", m)
	}
	if _, _, err := checksum.ParseChecksumFileOfVersion(manifest, kiroChecksumConfig(), "3.7.0"); !errors.Is(err, checksum.ErrNoChecksumInJSON) {
		t.Fatalf("wanted ErrNoChecksumInJSON, got %v", err)
	}
	// The functions without a version give the expression an empty one.
	if _, _, err := checksum.ParseChecksumFile(manifest, kiroChecksumConfig()); !errors.Is(err, checksum.ErrNoChecksumInJSON) {
		t.Fatalf("wanted ErrNoChecksumInJSON, got %v", err)
	}
}

func TestValidateChecksum(t *testing.T) {
	t.Parallel()
	data := []struct {
		name      string
		checksum  string
		algorithm string
		isErr     bool
	}{
		{name: "sha256", checksum: strings.Repeat("a", 64), algorithm: "sha256"},
		{name: "upper case", checksum: strings.Repeat("A", 64), algorithm: "sha256"},
		{name: "sha512", checksum: strings.Repeat("0", 128), algorithm: "sha512"},
		{name: "md5", checksum: strings.Repeat("0", 32), algorithm: "md5"},
		{name: "sha1", checksum: strings.Repeat("0", 40), algorithm: "sha1"},
		{name: "unknown algorithm", checksum: "abcd", algorithm: "blake3"},
		{name: "short", checksum: strings.Repeat("a", 63), algorithm: "sha256", isErr: true},
		{name: "sha512 recorded as sha256", checksum: strings.Repeat("0", 128), algorithm: "sha256", isErr: true},
		{name: "not hex", checksum: strings.Repeat("g", 64), algorithm: "sha256", isErr: true},
		{name: "empty", checksum: "", algorithm: "blake3", isErr: true},
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			err := checksum.ValidateChecksum(d.checksum, d.algorithm)
			if d.isErr && err == nil {
				t.Fatal("error must be returned")
			}
			if !d.isErr && err != nil {
				t.Fatal(err)
			}
		})
	}
}
