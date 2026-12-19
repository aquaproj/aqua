package updatechecksum_test

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/checksumgetter"
	"github.com/aquaproj/aqua/v2/pkg/config"
	reader "github.com/aquaproj/aqua/v2/pkg/config-reader"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/controller/updatechecksum"
	"github.com/aquaproj/aqua/v2/pkg/domain"
	"github.com/aquaproj/aqua/v2/pkg/download"
	rgst "github.com/aquaproj/aqua/v2/pkg/install-registry"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
)

func TestController_UpdateChecksum(t *testing.T) { //nolint:funlen,maintidx
	t.Parallel()
	data := []struct {
		name               string
		param              *config.Param
		cfgFiles           []string
		cfgReader          updatechecksum.ConfigReader
		registryInstaller  updatechecksum.RegistryInstaller
		registryDownloader updatechecksum.GitHubContentFileDownloader
		// expChecksums are IDs that must appear in the checksum file the command
		// writes next to the configuration file.
		expChecksums []string
		// unexpChecksums are IDs that must not appear in the checksum file.
		unexpChecksums []string
		// expContents are strings the checksum file must contain.
		expContents []string
		// expRegistryDownloads is the expected number of calls of the registry downloader.
		// It isn't checked if it's nil.
		expRegistryDownloads *int32
		verifier             *checksumgetter.MockChecksumFileVerifier
		rt                   *runtime.Runtime
		chkDL                download.ChecksumDownloader
		downloader           download.ClientAPI
		isErr                bool
	}{
		{
			name: "invalid registry without name isn't downloaded",
			param: &config.Param{
				All: true,
			},
			cfgFiles: []string{"aqua.yaml"},
			expChecksums: []string{
				"github_release/github.com/cli/cli/v2.17.0/",
			},
			unexpChecksums: []string{
				"registries/github_content/",
			},
			expRegistryDownloads: new(int32(0)),
			isErr:                true,
			cfgReader: &reader.MockConfigReader{
				Cfg: &aqua.Config{
					Checksum: &aqua.Checksum{
						Enabled: new(true),
					},
					Registries: aqua.Registries{
						"": {
							Type:      "github_content",
							RepoOwner: "aquaproj",
							RepoName:  "aqua-registry/contents/registry.yaml?ref=v4.0.0#",
							Ref:       "v4.0.0",
							Path:      "registry.yaml",
						},
					},
					Packages: []*aqua.Package{
						{
							Name:     "cli/cli",
							Version:  "v2.17.0",
							Registry: "standard",
						},
					},
				},
			},
			registryInstaller: &rgst.MockInstaller{
				M: map[string]*registry.Config{
					"standard": {
						PackageInfos: registry.PackageInfos{
							{
								RepoOwner: "cli",
								RepoName:  "cli",
								Type:      "github_release",
								Asset:     "gh_{{trimV .Version}}_{{.OS}}_{{.Arch}}.{{.Format}}",
							},
						},
					},
				},
			},
			registryDownloader: &domain.MockGitHubContentFileDownloader{
				File: &domain.GitHubContentFile{
					String: "packages: []\n",
				},
			},
			rt: &runtime.Runtime{
				GOOS:   "darwin",
				GOARCH: "arm64",
			},
			chkDL: &download.MockChecksumDownloader{},
			downloader: &download.Mock{
				RC: io.NopCloser(strings.NewReader("hello")),
			},
		},
		{
			name: "normal",
			param: &config.Param{
				All: true,
			},
			cfgFiles: []string{"aqua.yaml"},
			expChecksums: []string{
				"github_release/github.com/cli/cli/v2.17.0/",
			},
			cfgReader: &reader.MockConfigReader{
				Cfg: &aqua.Config{
					Checksum: &aqua.Checksum{
						Enabled: new(true),
					},
					Packages: []*aqua.Package{
						{
							Name:     "cli/cli",
							Version:  "v2.17.0",
							Registry: "standard",
						},
					},
				},
			},
			registryInstaller: &rgst.MockInstaller{
				M: map[string]*registry.Config{
					"standard": {
						PackageInfos: registry.PackageInfos{
							{
								RepoOwner: "cli",
								RepoName:  "cli",
								Type:      "github_release",
								Asset:     "gh_{{trimV .Version}}_{{.OS}}_{{.Arch}}.{{.Format}}",
							},
						},
					},
				},
			},
			registryDownloader: &domain.MockGitHubContentFileDownloader{
				File: &domain.GitHubContentFile{
					String: `type: github_release
repo_owner: cli
repo_name: cli
asset: gh_{{trimV .Version}}_{{.OS}}_{{.Arch}}.{{.Format}}
`,
				},
			},
			rt: &runtime.Runtime{
				GOOS:   "darwin",
				GOARCH: "arm64",
			},
			chkDL: &download.MockChecksumDownloader{},
			downloader: &download.Mock{
				RC: io.NopCloser(strings.NewReader("hello")),
			},
		},
		{
			name: "enabled",
			param: &config.Param{
				All: true,
			},
			cfgFiles: []string{"aqua.yaml"},
			expChecksums: []string{
				"github_release/github.com/cli/cli/v2.17.0/",
			},
			cfgReader: &reader.MockConfigReader{
				Cfg: &aqua.Config{
					Checksum: &aqua.Checksum{
						Enabled: new(true),
					},
					Packages: []*aqua.Package{
						{
							Name:     "cli/cli",
							Version:  "v2.17.0",
							Registry: "standard",
						},
					},
				},
			},
			registryInstaller: &rgst.MockInstaller{
				M: map[string]*registry.Config{
					"standard": {
						PackageInfos: registry.PackageInfos{
							{
								RepoOwner: "cli",
								RepoName:  "cli",
								Type:      "github_release",
								Asset:     "gh_{{trimV .Version}}_{{.OS}}_{{.Arch}}.tar.gz",
								Checksum: &registry.Checksum{
									Type:       "github_release",
									Asset:      "gh_{{trimV .Version}}_checksums.txt",
									FileFormat: "regexp",
									Algorithm:  "sha256",
									Pattern: &registry.ChecksumPattern{
										Checksum: `^(\b[A-Fa-f0-9]{64}\b)`,
										File:     "^\\b[A-Fa-f0-9]{64}\\b\\s+(\\S+)$",
									},
								},
							},
						},
					},
				},
			},
			registryDownloader: &domain.MockGitHubContentFileDownloader{
				File: &domain.GitHubContentFile{
					String: `type: github_release
repo_owner: cli
repo_name: cli
asset: gh_{{trimV .Version}}_{{.OS}}_{{.Arch}}.tar.gz
`,
				},
			},
			rt: &runtime.Runtime{
				GOOS:   "darwin",
				GOARCH: "arm64",
			},
			chkDL: &download.MockChecksumDownloader{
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
			downloader: &download.Mock{},
		},
		{
			// The asset's signature is verified before the checksum is recorded, and
			// the entry records it so that an install can skip it.
			name: "signed asset",
			param: &config.Param{
				All: true,
			},
			cfgFiles: []string{"aqua.yaml"},
			expChecksums: []string{
				"github_release/github.com/aquaproj/ar2/v0.15.14/ar2_darwin_arm64.tar.gz",
			},
			expContents: []string{`"verified": [
        "github_artifact_attestations"
      ]`},
			verifier:           &checksumgetter.MockChecksumFileVerifier{Kinds: []string{"github_artifact_attestations"}},
			cfgReader:          newAr2ConfigReader(),
			registryInstaller:  newAr2RegistryInstaller(),
			registryDownloader: &domain.MockGitHubContentFileDownloader{},
			rt: &runtime.Runtime{
				GOOS:   "darwin",
				GOARCH: "arm64",
			},
			chkDL: &download.MockChecksumDownloader{},
			downloader: &download.Mock{
				RC: io.NopCloser(strings.NewReader("hello")),
			},
		},
		{
			// A signed checksum file ties the digest to the publisher, so the asset
			// isn't downloaded, and the entry records the checksum file's verification.
			name: "signed checksum file",
			param: &config.Param{
				All: true,
			},
			cfgFiles: []string{"aqua.yaml"},
			expChecksums: []string{
				"github_release/github.com/aquaproj/ar2/v0.15.14/ar2_darwin_arm64.tar.gz",
			},
			expContents: []string{`"verified": [
        "checksum.github_artifact_attestations"
      ]`},
			verifier: &checksumgetter.MockChecksumFileVerifier{
				Kinds:         []string{"github_artifact_attestations"},
				ChecksumKinds: []string{"checksum.github_artifact_attestations"},
			},
			cfgReader: newAr2ConfigReader(),
			registryInstaller: &rgst.MockInstaller{
				M: map[string]*registry.Config{
					"standard": {
						PackageInfos: registry.PackageInfos{
							{
								RepoOwner:                  "aquaproj",
								RepoName:                   "ar2",
								Type:                       "github_release",
								Asset:                      "ar2_{{.OS}}_{{.Arch}}.tar.gz",
								GitHubArtifactAttestations: &registry.GitHubArtifactAttestations{},
								Checksum: &registry.Checksum{
									Type:                       "github_release",
									Asset:                      "ar2_checksums.txt",
									Algorithm:                  "sha256",
									GitHubArtifactAttestations: &registry.GitHubArtifactAttestations{},
								},
							},
						},
					},
				},
			},
			registryDownloader: &domain.MockGitHubContentFileDownloader{},
			rt: &runtime.Runtime{
				GOOS:   "darwin",
				GOARCH: "arm64",
			},
			chkDL: &download.MockChecksumDownloader{
				Body: `cd76fbe5150c06f4928c8c00759bf54237c85c4cff829d4a6a19628709ca2aa7  ar2_darwin_arm64.tar.gz
`,
			},
			downloader: &download.Mock{
				Err: errors.New("the asset must not be downloaded"),
			},
		},
		{
			name: "invalid signature",
			param: &config.Param{
				All: true,
			},
			cfgFiles:           []string{"aqua.yaml"},
			verifier:           &checksumgetter.MockChecksumFileVerifier{Err: errors.New("invalid signature")},
			cfgReader:          newAr2ConfigReader(),
			registryInstaller:  newAr2RegistryInstaller(),
			registryDownloader: &domain.MockGitHubContentFileDownloader{},
			rt: &runtime.Runtime{
				GOOS:   "darwin",
				GOARCH: "arm64",
			},
			chkDL: &download.MockChecksumDownloader{},
			downloader: &download.Mock{
				RC: io.NopCloser(strings.NewReader("hello")),
			},
			isErr: true,
		},
	}
	logger := slog.New(slog.DiscardHandler)
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			// The configuration files don't have to exist. Only the directory
			// they are in matters, because the checksum file is created there.
			dir := t.TempDir()
			d.param.CWD = dir
			cfgFiles := make([]string, len(d.cfgFiles))
			for i, f := range d.cfgFiles {
				cfgFiles[i] = filepath.Join(dir, f)
			}
			cfgFinder := &updatechecksum.MockConfigFinder{Files: cfgFiles}
			verifier := d.verifier
			if verifier == nil {
				verifier = &checksumgetter.MockChecksumFileVerifier{}
			}
			getter := checksumgetter.New(d.chkDL, d.downloader, verifier)
			ctrl := updatechecksum.New(d.param, cfgFinder, d.cfgReader, d.registryInstaller, d.rt, getter, d.registryDownloader)
			err := ctrl.UpdateChecksum(ctx, logger, d.param)
			checkErr(t, err, d.isErr)
			if d.expRegistryDownloads != nil {
				checkRegistryDownloads(t, d.registryDownloader, *d.expRegistryDownloads)
			}
			if err != nil && len(d.expChecksums)+len(d.expContents)+len(d.unexpChecksums) == 0 {
				// The command failed as expected, and nothing is expected of the checksum file.
				return
			}
			// The checksums are written next to the configuration file. Without
			// this the test only checks that the command doesn't fail, which it
			// also doesn't when every checksum is silently discarded.
			for _, f := range cfgFiles {
				checkChecksumFile(t, filepath.Join(filepath.Dir(f), "aqua-checksums.json"), append(d.expChecksums, d.expContents...), d.unexpChecksums)
			}
		})
	}
}

// checkErr checks that err is returned if and only if isErr is true.
func checkErr(t *testing.T, err error, isErr bool) {
	t.Helper()
	if err != nil && !isErr {
		t.Fatal(err)
	}
	if err == nil && isErr {
		t.Fatal("error should be returned")
	}
}

// checkRegistryDownloads checks the number of calls of the registry downloader.
func checkRegistryDownloads(t *testing.T, downloader updatechecksum.GitHubContentFileDownloader, exp int32) {
	t.Helper()
	m, ok := downloader.(*domain.MockGitHubContentFileDownloader)
	if !ok {
		t.Fatal("the registry downloader must be *domain.MockGitHubContentFileDownloader to check the number of calls")
	}
	if n := m.Calls.Load(); n != exp {
		t.Fatalf("the registry downloader was called %d times, want %d", n, exp)
	}
}

// checkChecksumFile checks that the checksum file has expIDs and doesn't have unexpIDs.
func checkChecksumFile(t *testing.T, p string, expIDs, unexpIDs []string) {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range expIDs {
		if !strings.Contains(string(b), id) {
			t.Fatalf("%s doesn't have the checksum of %s: %s", p, id, string(b))
		}
	}
	for _, id := range unexpIDs {
		if strings.Contains(string(b), id) {
			t.Fatalf("%s must not have the checksum of %s: %s", p, id, string(b))
		}
	}
}

func newAr2ConfigReader() *reader.MockConfigReader {
	return &reader.MockConfigReader{
		Cfg: &aqua.Config{
			Checksum: &aqua.Checksum{
				Enabled:       new(true),
				SupportedEnvs: []string{"darwin/arm64"},
			},
			Packages: []*aqua.Package{
				{
					Name:     "aquaproj/ar2",
					Version:  "v0.15.14",
					Registry: "standard",
				},
			},
		},
	}
}

func newAr2RegistryInstaller() *rgst.MockInstaller {
	return &rgst.MockInstaller{
		M: map[string]*registry.Config{
			"standard": {
				PackageInfos: registry.PackageInfos{
					{
						RepoOwner:                  "aquaproj",
						RepoName:                   "ar2",
						Type:                       "github_release",
						Asset:                      "ar2_{{.OS}}_{{.Arch}}.tar.gz",
						GitHubArtifactAttestations: &registry.GitHubArtifactAttestations{},
					},
				},
			},
		},
	}
}
