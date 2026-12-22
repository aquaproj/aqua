package installpackage

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/checksum"
	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/download"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
)

func TestInstaller_verifyChecksum(t *testing.T) { //nolint:funlen
	t.Parallel()
	data := []struct {
		name  string
		param *ParamVerifyChecksum
		isErr bool
		// errMsg is what the error must say, which tells a checksum file giving a
		// broken value from an asset that doesn't match it.
		errMsg string
		// recorded is whether the checksum is recorded. A checksum taken from its
		// source is recorded only once the asset matches it.
		recorded bool
		inst     *Installer
	}{
		{
			name: "normal",
			param: &ParamVerifyChecksum{
				AssetName: "gh_2.17.0_macOS_amd64.tar.gz",
				Pkg: &config.Package{
					PackageInfo: &registry.PackageInfo{
						Type:     pkgTypeGitHubRelease,
						Rosetta2: true,
						Checksum: &registry.Checksum{
							Type:       pkgTypeGitHubRelease,
							Algorithm:  algoSHA256,
							FileFormat: algoTypeRegexp,
							Pattern: &registry.ChecksumPattern{
								Checksum: regexpSHA256,
								File:     "^\\b[A-Fa-f0-9]{64}\\b\\s+(\\S+)$",
							},
						},
						Replacements: map[string]string{
							osDarwin: "macOS",
						},
					},
				},
				Checksums:    checksum.New(),
				ChecksumID:   "github_release/github.com/cli/cli/v2.17.0/gh_2.17.0_darwin_arm64.tar.gz",
				TempFilePath: "/tmp/verify_checksum/tempfile",
			},
			recorded: true,
			inst: &Installer{
				checksumDownloader: &download.MockChecksumDownloader{
					Body: `2005b4aef5fec0336cb552c74f3e4c445dcdd9e9c1e217d8de3acd45ee152470  gh_2.17.0_linux_386.deb
34c0ba49d290ffe108c723ffb0063a4a749a8810979b71fc503434b839688b5c  gh_2.17.0_linux_386.rpm
3516a4d84f7b69ea5752ca2416895a2705910af3ed6815502af789000fc7e963  gh_2.17.0_macOS_amd64.tar.gz
3fb9532fd907547ad1ed89d507f785589c70f3896133ca64de609ba0dcc080d5  gh_2.17.0_linux_armv6.tar.gz
4bd7415b5ccc559b2e9ff7d4bcb8d1fd63c4acce3eaf589da2a70c50035af54f  gh_2.17.0_linux_amd64.deb
5859178d22f0124bbedc8d69c242df8c304ba8da1eb94406f11b1bbe4ec393e8  gh_2.17.0_linux_amd64.rpm
8c403207ed8ab18b4c69d7e97321a553731d9034fe98ba96feebfc267ecd2c91  gh_2.17.0_linux_armv6.deb
96d4e523636446b796b28f069332b6f8ea9a0950c6ef43617203cc5ac5af0d84  gh_2.17.0_windows_amd64.zip
a614f898e229f3d6af3cea88cb42ff71c4c5466a52fefef2118d307f1a11b055  gh_2.17.0_linux_armv6.rpm
c36f5ead31b8d6c41dc5ce97b514133a8cc037739aba239aa2a75b8afe3e618a  gh_2.17.0_linux_arm64.deb
c6ce28981a1fb9acb13ee091b5f3de8eb244a67dc99aff1d106985c1e94c72c6  gh_2.17.0_linux_amd64.tar.gz
cdd97a4afe4ec828fed72811f9b47a9fa4ef8f8fb2fa1e3b9a8cfc3334cbc815  gh_2.17.0_linux_arm64.rpm
d373e305512e53145df7064a0253df696fe17f9ec71804311239f3e2c9e19999  gh_2.17.0_linux_arm64.tar.gz
d3b06f291551ce0357e08334d8ba72810a552b593329e3c0dd3489f51a8712a3  gh_2.17.0_windows_386.zip
ed2ed654e1afb92e5292a43213e17ecb0fe0ec50c19fe69f0d185316a17d39fa  gh_2.17.0_linux_386.tar.gz`,
				},
				runtime: &runtime.Runtime{
					GOOS:   osDarwin,
					GOARCH: "arm64",
				},
				checksumCalculator: &MockChecksumCalculator{
					Checksum: "3516a4d84f7b69ea5752ca2416895a2705910af3ed6815502af789000fc7e963",
				},
			},
		},
		{
			// The checksum file's value is the whole line, which a too broad regular
			// expression captures. It is rejected as a value, not compared with the
			// asset.
			name: "the checksum file gives a value that isn't a checksum",
			param: &ParamVerifyChecksum{
				AssetName: "gh_2.17.0_macOS_amd64.tar.gz",
				Pkg: &config.Package{
					PackageInfo: &registry.PackageInfo{
						Type: pkgTypeGitHubRelease,
						Checksum: &registry.Checksum{
							Type:       pkgTypeGitHubRelease,
							Algorithm:  algoSHA256,
							FileFormat: algoTypeRegexp,
							Pattern: &registry.ChecksumPattern{
								Checksum: "^(.+)$",
								File:     "^\\b[A-Fa-f0-9]{64}\\b\\s+(\\S+)$",
							},
						},
					},
				},
				Checksums:    checksum.New(),
				ChecksumID:   "github_release/github.com/cli/cli/v2.17.0/gh_2.17.0_macOS_amd64.tar.gz",
				TempFilePath: "/tmp/verify_checksum/tempfile",
			},
			isErr:  true,
			errMsg: "isn't a hex digest",
			inst: &Installer{
				checksumDownloader: &download.MockChecksumDownloader{
					Body: `3516a4d84f7b69ea5752ca2416895a2705910af3ed6815502af789000fc7e963  gh_2.17.0_macOS_amd64.tar.gz`,
				},
				runtime: &runtime.Runtime{
					GOOS:   osDarwin,
					GOARCH: "amd64",
				},
				checksumCalculator: &MockChecksumCalculator{
					Checksum: "3516a4d84f7b69ea5752ca2416895a2705910af3ed6815502af789000fc7e963",
				},
			},
		},
		{
			// The checksum file's value is a checksum, but not the asset's. It isn't
			// recorded, so the next install takes it from the checksum file again.
			name: "the asset doesn't match the checksum file",
			param: &ParamVerifyChecksum{
				AssetName: "gh_2.17.0_macOS_amd64.tar.gz",
				Pkg: &config.Package{
					PackageInfo: &registry.PackageInfo{
						Type: pkgTypeGitHubRelease,
						Checksum: &registry.Checksum{
							Type:       pkgTypeGitHubRelease,
							Algorithm:  algoSHA256,
							FileFormat: algoTypeRegexp,
							Pattern: &registry.ChecksumPattern{
								Checksum: regexpSHA256,
								File:     "^\\b[A-Fa-f0-9]{64}\\b\\s+(\\S+)$",
							},
						},
					},
				},
				Checksums:    checksum.New(),
				ChecksumID:   "github_release/github.com/cli/cli/v2.17.0/gh_2.17.0_macOS_amd64.tar.gz",
				TempFilePath: "/tmp/verify_checksum/tempfile",
			},
			isErr:  true,
			errMsg: "checksum is invalid",
			inst: &Installer{
				checksumDownloader: &download.MockChecksumDownloader{
					Body: `3516a4d84f7b69ea5752ca2416895a2705910af3ed6815502af789000fc7e963  gh_2.17.0_macOS_amd64.tar.gz`,
				},
				runtime: &runtime.Runtime{
					GOOS:   osDarwin,
					GOARCH: "amd64",
				},
				checksumCalculator: &MockChecksumCalculator{
					Checksum: "c6ce28981a1fb9acb13ee091b5f3de8eb244a67dc99aff1d106985c1e94c72c6",
				},
			},
		},
	}
	logger := slog.New(slog.DiscardHandler)
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			inst := d.inst

			err := inst.verifyChecksum(ctx, logger, d.param)
			// Whether the checksum is recorded is checked whether it fails or not.
			if recorded := d.param.Checksums.Get(d.param.ChecksumID) != nil; recorded != d.recorded {
				t.Fatalf("wanted the checksum to be recorded: %v, got %v", d.recorded, recorded)
			}
			if err != nil {
				if d.isErr {
					if d.errMsg != "" && !strings.Contains(err.Error(), d.errMsg) {
						t.Fatalf("wanted an error with %q, got %v", d.errMsg, err)
					}
					return
				}
				t.Fatal(err)
			}
			if d.isErr {
				t.Fatal("error must occur")
			}
		})
	}
}
