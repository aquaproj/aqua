package installpackage

import (
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/checksum"
	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/download"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
)

func TestInstaller_verifyChecksum_json(t *testing.T) { //nolint:funlen
	t.Parallel()
	b, err := os.ReadFile("../checksum/testdata/kiro_manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	const (
		listed     = "fa9a23ee6acdbf47c3dfd8b5dc52f4bea3ea0c5ad64a9518baf019ce3847f8f7"
		calculated = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
		checksumID = "http/prod.download.cli.kiro.dev/stable/3.13.0/kirocli-x86_64-linux-musl.zip"
	)
	data := []struct {
		name       string
		version    string
		algorithm  string
		calculated string
		exp        string
		expAlgo    string
		isErr      bool
	}{
		{
			name:       "the manifest lists the asset",
			version:    "3.13.0",
			algorithm:  "sha256",
			expAlgo:    "sha256",
			calculated: listed,
			exp:        listed,
		},
		{
			name:       "the asset doesn't match the manifest",
			version:    "3.13.0",
			algorithm:  "sha256",
			calculated: calculated,
			isErr:      true,
		},
		{
			name:       "the manifest lists another version",
			version:    "3.7.0",
			algorithm:  "sha256",
			expAlgo:    "sha256",
			calculated: calculated,
			exp:        calculated,
		},
		{
			// The checksum calculated is sha256 whatever the configuration's
			// algorithm, and is recorded as such.
			name:       "the manifest lists another version, sha512",
			version:    "3.7.0",
			algorithm:  "sha512",
			calculated: calculated,
			exp:        calculated,
			expAlgo:    "sha256",
		},
	}
	logger := slog.New(slog.DiscardHandler)
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			checksums := checksum.New()
			param := &ParamVerifyChecksum{
				AssetName: "kirocli-x86_64-linux-musl.zip",
				Pkg: &config.Package{
					Package: &aqua.Package{Name: "kiro.dev/kiro-cli", Version: d.version},
					PackageInfo: &registry.PackageInfo{
						Type: "http",
						URL:  "https://prod.download.cli.kiro.dev/stable/{{.Version}}/kirocli-{{.Arch}}-linux-musl.zip",
						Checksum: &registry.Checksum{
							Type:       "http",
							URL:        "https://prod.download.cli.kiro.dev/stable/latest/manifest.json",
							FileFormat: "json",
							Algorithm:  d.algorithm,
							Expr:       `Content.version != Version ? {} : fromPairs(map(Content.packages, {[split(.download, "/")[-1], .sha256]}))`,
						},
					},
				},
				Checksums:    checksums,
				ChecksumID:   checksumID,
				TempFilePath: "/tmp/verify_checksum/tempfile",
			}
			inst := &Installer{
				checksumDownloader: &download.MockChecksumDownloader{Body: string(b)},
				runtime:            &runtime.Runtime{GOOS: "linux", GOARCH: "amd64"},
				checksumCalculator: &MockChecksumCalculator{Checksum: d.calculated},
			}
			err := inst.verifyChecksum(t.Context(), logger, param)
			if d.isErr {
				if err == nil {
					t.Fatal("error must occur")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			c := checksums.Get(checksumID)
			if c == nil || !strings.EqualFold(c.Checksum, d.exp) || c.Algorithm != d.expAlgo {
				t.Fatalf("recorded %+v, wanted %s %s", c, d.expAlgo, d.exp)
			}
		})
	}
}
