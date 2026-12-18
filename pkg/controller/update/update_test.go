package update_test

import (
	"log/slog"
	"os"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config"
	finder "github.com/aquaproj/aqua/v2/pkg/config-finder"
	reader "github.com/aquaproj/aqua/v2/pkg/config-reader"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/controller/update"
	"github.com/aquaproj/aqua/v2/pkg/controller/which"
	"github.com/aquaproj/aqua/v2/pkg/fuzzyfinder"
	"github.com/aquaproj/aqua/v2/pkg/github"
	rgst "github.com/aquaproj/aqua/v2/pkg/install-registry"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
	"github.com/aquaproj/aqua/v2/pkg/testutil"
	"github.com/aquaproj/aqua/v2/pkg/versiongetter"
	"github.com/google/go-cmp/cmp"
)

func TestController_Update(t *testing.T) { //nolint:funlen,maintidx
	t.Parallel()
	data := []struct {
		name           string
		isErr          bool
		files          map[string]string
		expFiles       map[string]string
		param          *config.Param
		releases       []*github.RepositoryRelease
		tags           []*github.RepositoryTag
		rt             *runtime.Runtime
		idxs           []int
		fuzzyFinderErr error
		findResults    map[string]*which.FindResult
		registries     map[string]*registry.Config
		versions       map[string]string
		// expGetLatestReleaseCalls is the expected number of calls of GetLatestRelease.
		// It isn't checked if it's nil.
		expGetLatestReleaseCalls *int32
	}{
		{
			name: "only registry: invalid repo_name isn't passed to GitHub API",
			param: &config.Param{
				OnlyRegistry: true,
			},
			files: map[string]string{
				pathWorkspaceYaml: `registries:
- name: evil
  type: github_content
  repo_owner: aquaproj
  repo_name: "aqua-registry/releases/latest?"
  ref: v4.0.0
  path: registry.yaml
packages: []
`,
			},
			expFiles: map[string]string{
				pathWorkspaceYaml: `registries:
- name: evil
  type: github_content
  repo_owner: aquaproj
  repo_name: "aqua-registry/releases/latest?"
  ref: v4.0.0
  path: registry.yaml
packages: []
`,
			},
			releases: []*github.RepositoryRelease{
				{
					TagName: "v4.60.0",
				},
			},
			expGetLatestReleaseCalls: new(int32(0)),
			isErr:                    true,
		},
		{
			// The registry without name isn't installed, so it isn't validated by the registry installer.
			// The packages are updated before the registries, so their updates are kept.
			name: "invalid registry without name",
			rt: &runtime.Runtime{
				GOOS:   osDarwin,
				GOARCH: archArm64,
			},
			param: &config.Param{
				CWD: pathWorkspace,
			},
			versions: map[string]string{
				repoSuzukiTfcmt: "v4.0.0",
			},
			registries: map[string]*registry.Config{
				regTypeStandard: {
					PackageInfos: registry.PackageInfos{
						{
							Type:      pkgTypeGitHubRelease,
							RepoOwner: repoOwnerSuzuki,
							RepoName:  pkgNameTfcmt,
							Asset:     tmplTfcmtAsset,
						},
					},
				},
			},
			files: map[string]string{
				pathWorkspaceYaml: `registries:
- type: standard
  ref: v4.0.0
- type: github_content
  repo_owner: aquaproj
  repo_name: "aqua-registry/releases/latest?"
  ref: v4.0.0
  path: registry.yaml
packages:
- name: suzuki-shunsuke/tfcmt@v3.0.0
`,
			},
			expFiles: map[string]string{
				pathWorkspaceYaml: `registries:
- type: standard
  ref: v4.0.0
- type: github_content
  repo_owner: aquaproj
  repo_name: "aqua-registry/releases/latest?"
  ref: v4.0.0
  path: registry.yaml
packages:
- name: suzuki-shunsuke/tfcmt@v4.0.0
`,
			},
			releases: []*github.RepositoryRelease{
				{
					TagName: "v4.60.0",
				},
			},
			isErr: true,
		},
		{
			name: "only registry: ref main is updated",
			param: &config.Param{
				OnlyRegistry: true,
			},
			files: map[string]string{
				pathWorkspaceYaml: `registries:
- name: foo
  type: github_content
  repo_owner: aquaproj
  repo_name: aqua-registry
  ref: main
  path: registry.yaml
packages: []
`,
			},
			expFiles: map[string]string{
				pathWorkspaceYaml: `registries:
- name: foo
  type: github_content
  repo_owner: aquaproj
  repo_name: aqua-registry
  ref: v4.60.0
  path: registry.yaml
packages: []
`,
			},
			releases: []*github.RepositoryRelease{
				{
					TagName: "v4.60.0",
				},
			},
			expGetLatestReleaseCalls: new(int32(1)),
		},
		{ //nolint:dupl
			name: "update commands",
			param: &config.Param{
				Args: []string{pkgNameTfcmt, "gh"},
			},
			versions: map[string]string{
				repoSuzukiTfcmt: "v4.0.0",
				repoCliCli:      "v2.30.0",
			},
			files: map[string]string{
				pathWorkspaceYaml: `registries:
- type: standard
  ref: v4.0.0
packages:
- name: suzuki-shunsuke/tfcmt@v3.0.0
- name: cli/cli@v2.0.0
`,
			},
			expFiles: map[string]string{
				pathWorkspaceYaml: `registries:
- type: standard
  ref: v4.0.0
packages:
- name: suzuki-shunsuke/tfcmt@v4.0.0
- name: cli/cli@v2.30.0
`,
			},
			findResults: map[string]*which.FindResult{
				pkgNameTfcmt: {
					Package: &config.Package{
						Package: &aqua.Package{
							Name:     repoSuzukiTfcmt,
							Registry: regTypeStandard,
							Version:  "v3.0.0",
						},
						PackageInfo: &registry.PackageInfo{
							Type:      pkgTypeGitHubRelease,
							RepoOwner: repoOwnerSuzuki,
							RepoName:  pkgNameTfcmt,
							Asset:     tmplTfcmtAsset,
						},
						Registry: &aqua.Registry{
							Name:      regTypeStandard,
							Type:      pkgTypeGitHubContent,
							RepoOwner: repoOwnerAquaproj,
							RepoName:  regNameAquaRegistry,
							Ref:       "v4.0.0",
							Path:      regFileRegistryYaml,
						},
					},
					File: &registry.File{
						Name: pkgNameTfcmt,
					},
					Config:         &aqua.Config{},
					ExePath:        "/home/foo/.local/share/aquaproj-aqua/pkgs/github_release/github.com/suzuki-shunsuke/tfcmt/v3.0.0/tfcmt_darwin_arm64.tar.gz/tfcmt",
					ConfigFilePath: pathWorkspaceYaml,
				},
				"gh": {
					Package: &config.Package{
						Package: &aqua.Package{
							Name:     repoCliCli,
							Registry: regTypeStandard,
							Version:  "v2.0.0",
						},
						PackageInfo: &registry.PackageInfo{
							Type:      pkgTypeGitHubRelease,
							RepoOwner: repoOwnerCli,
							RepoName:  repoOwnerCli,
							Asset:     tmplGhAsset,
							Files: []*registry.File{
								{
									Name: "gh",
									Src:  tmplGhBinSrc,
								},
							},
						},
						Registry: &aqua.Registry{
							Name:      regTypeStandard,
							Type:      pkgTypeGitHubContent,
							RepoOwner: repoOwnerAquaproj,
							RepoName:  regNameAquaRegistry,
							Ref:       "v4.0.0",
							Path:      regFileRegistryYaml,
						},
					},
					File: &registry.File{
						Name: "gh",
						Src:  tmplGhBinSrc,
					},
					Config:         &aqua.Config{},
					ExePath:        "/home/foo/.local/share/aquaproj-aqua/pkgs/github_release/github.com/cli/cli/v2.0.0/gh_2.0.0_macOS_arm64.zip/gh_2.0.0_macOS_arm64/bin/gh",
					ConfigFilePath: pathWorkspaceYaml,
				},
			},
		},
		{
			name: "no arg",
			rt: &runtime.Runtime{
				GOOS:   osDarwin,
				GOARCH: archArm64,
			},
			param: &config.Param{
				CWD: pathWorkspace,
			},
			versions: map[string]string{
				repoSuzukiTfcmt: "v4.0.0",
				repoCliCli:      "v2.30.0",
			},
			registries: map[string]*registry.Config{
				regTypeStandard: {
					PackageInfos: registry.PackageInfos{
						{
							Type:      pkgTypeGitHubRelease,
							RepoOwner: repoOwnerSuzuki,
							RepoName:  pkgNameTfcmt,
							Asset:     tmplTfcmtAsset,
						},
						{
							Type:      pkgTypeGitHubRelease,
							RepoOwner: repoOwnerCli,
							RepoName:  repoOwnerCli,
							Asset:     tmplGhAsset,
							Files: []*registry.File{
								{
									Name: "gh",
									Src:  tmplGhBinSrc,
								},
							},
						},
					},
				},
			},
			files: map[string]string{
				pathWorkspaceYaml: `checksum:
  enabled: true
registries:
- type: standard
  ref: v4.0.0
packages:
- name: suzuki-shunsuke/tfcmt@v3.0.0
- name: cli/cli@v2.0.0
`,
			},
			expFiles: map[string]string{
				pathWorkspaceYaml: `checksum:
  enabled: true
registries:
- type: standard
  ref: v4.60.0
packages:
- name: suzuki-shunsuke/tfcmt@v4.0.0
- name: cli/cli@v2.30.0
`,
			},
			releases: []*github.RepositoryRelease{
				{
					TagName: "v4.60.0",
				},
			},
		},
		{
			name: "only registry",
			param: &config.Param{
				CWD:          pathWorkspace,
				OnlyRegistry: true,
			},
			files: map[string]string{
				pathWorkspaceYaml: `registries:
- type: standard
  ref: v4.0.0
packages:
- name: suzuki-shunsuke/tfcmt@v3.0.0
- name: cli/cli@v2.0.0
`,
			},
			expFiles: map[string]string{
				pathWorkspaceYaml: `registries:
- type: standard
  ref: v4.60.0
packages:
- name: suzuki-shunsuke/tfcmt@v3.0.0
- name: cli/cli@v2.0.0
`,
			},
			releases: []*github.RepositoryRelease{
				{
					TagName: "v4.60.0",
				},
			},
		},
		{
			name: "only package",
			rt: &runtime.Runtime{
				GOOS:   osDarwin,
				GOARCH: archArm64,
			},
			param: &config.Param{
				CWD:         pathWorkspace,
				OnlyPackage: true,
			},
			versions: map[string]string{
				repoSuzukiTfcmt: "v4.0.0",
				repoCliCli:      "v2.30.0",
			},
			registries: map[string]*registry.Config{
				regTypeStandard: {
					PackageInfos: registry.PackageInfos{
						{
							Type:      pkgTypeGitHubRelease,
							RepoOwner: repoOwnerSuzuki,
							RepoName:  pkgNameTfcmt,
							Asset:     tmplTfcmtAsset,
						},
						{
							Type:      pkgTypeGitHubRelease,
							RepoOwner: repoOwnerCli,
							RepoName:  repoOwnerCli,
							Asset:     tmplGhAsset,
							Files: []*registry.File{
								{
									Name: "gh",
									Src:  tmplGhBinSrc,
								},
							},
						},
					},
				},
			},
			files: map[string]string{
				pathWorkspaceYaml: `registries:
- type: standard
  ref: v4.0.0
packages:
- name: suzuki-shunsuke/tfcmt@v3.0.0
- name: cli/cli@v2.0.0
`,
			},
			expFiles: map[string]string{
				pathWorkspaceYaml: `registries:
- type: standard
  ref: v4.0.0
packages:
- name: suzuki-shunsuke/tfcmt@v4.0.0
- name: cli/cli@v2.30.0
`,
			},
		},
		{
			name: "select packages",
			rt: &runtime.Runtime{
				GOOS:   osDarwin,
				GOARCH: archArm64,
			},
			param: &config.Param{
				CWD:    pathWorkspace,
				Insert: true,
			},
			versions: map[string]string{
				repoSuzukiTfcmt: "v4.0.0",
				repoCliCli:      "v2.30.0",
			},
			registries: map[string]*registry.Config{
				regTypeStandard: {
					PackageInfos: registry.PackageInfos{
						{
							Type:      pkgTypeGitHubRelease,
							RepoOwner: repoOwnerSuzuki,
							RepoName:  pkgNameTfcmt,
							Asset:     tmplTfcmtAsset,
						},
						{
							Type:      pkgTypeGitHubRelease,
							RepoOwner: repoOwnerCli,
							RepoName:  repoOwnerCli,
							Asset:     tmplGhAsset,
							Files: []*registry.File{
								{
									Name: "gh",
									Src:  tmplGhBinSrc,
								},
							},
						},
					},
				},
			},
			idxs: []int{1}, // cli/cli
			files: map[string]string{
				pathWorkspaceYaml: `registries:
- type: standard
  ref: v4.0.0
packages:
- name: suzuki-shunsuke/tfcmt@v3.0.0
- name: cli/cli@v2.0.0
`,
			},
			expFiles: map[string]string{
				pathWorkspaceYaml: `registries:
- type: standard
  ref: v4.0.0
packages:
- name: suzuki-shunsuke/tfcmt@v3.0.0
- name: cli/cli@v2.30.0
`,
			},
		},
		{
			name: "ignore commit hash",
			rt: &runtime.Runtime{
				GOOS:   osDarwin,
				GOARCH: archArm64,
			},
			param: &config.Param{
				CWD: pathWorkspace,
			},
			versions: map[string]string{
				repoSuzukiTfcmt: "v4.0.0",
				repoCliCli:      "v2.30.0",
			},
			registries: map[string]*registry.Config{
				regTypeStandard: {
					PackageInfos: registry.PackageInfos{
						{
							Type:      pkgTypeGitHubRelease,
							RepoOwner: repoOwnerSuzuki,
							RepoName:  pkgNameTfcmt,
							Asset:     tmplTfcmtAsset,
						},
						{
							Type:      pkgTypeGitHubRelease,
							RepoOwner: repoOwnerCli,
							RepoName:  repoOwnerCli,
							Asset:     tmplGhAsset,
							Files: []*registry.File{
								{
									Name: "gh",
									Src:  tmplGhBinSrc,
								},
							},
						},
					},
				},
			},
			files: map[string]string{
				pathWorkspaceYaml: `checksum:
  enabled: true
registries:
- type: standard
  ref: 4da26b32f72963f42a04b099d03604dab32c6844
packages:
- name: suzuki-shunsuke/tfcmt@4da26b32f72963f42a04b099d03604dab32c6844
- name: cli/cli@v2.0.0
`,
			},
			expFiles: map[string]string{
				pathWorkspaceYaml: `checksum:
  enabled: true
registries:
- type: standard
  ref: 4da26b32f72963f42a04b099d03604dab32c6844
packages:
- name: suzuki-shunsuke/tfcmt@4da26b32f72963f42a04b099d03604dab32c6844
- name: cli/cli@v2.30.0
`,
			},
			releases: []*github.RepositoryRelease{
				{
					TagName: "v4.60.0",
				},
			},
		},
		{ //nolint:dupl
			name: "update commands with versions",
			param: &config.Param{
				Args: []string{pkgNameTfcmt, "gh@v2.27.0"},
			},
			versions: map[string]string{
				repoSuzukiTfcmt: "v4.0.0",
				repoCliCli:      "v2.30.0",
			},
			files: map[string]string{
				pathWorkspaceYaml: `registries:
- type: standard
  ref: v4.0.0
packages:
- name: suzuki-shunsuke/tfcmt@v3.0.0
- name: cli/cli@v2.0.0
`,
			},
			expFiles: map[string]string{
				pathWorkspaceYaml: `registries:
- type: standard
  ref: v4.0.0
packages:
- name: suzuki-shunsuke/tfcmt@v4.0.0
- name: cli/cli@v2.27.0
`,
			},
			findResults: map[string]*which.FindResult{
				pkgNameTfcmt: {
					Package: &config.Package{
						Package: &aqua.Package{
							Name:     repoSuzukiTfcmt,
							Registry: regTypeStandard,
							Version:  "v3.0.0",
						},
						PackageInfo: &registry.PackageInfo{
							Type:      pkgTypeGitHubRelease,
							RepoOwner: repoOwnerSuzuki,
							RepoName:  pkgNameTfcmt,
							Asset:     tmplTfcmtAsset,
						},
						Registry: &aqua.Registry{
							Name:      regTypeStandard,
							Type:      pkgTypeGitHubContent,
							RepoOwner: repoOwnerAquaproj,
							RepoName:  regNameAquaRegistry,
							Ref:       "v4.0.0",
							Path:      regFileRegistryYaml,
						},
					},
					File: &registry.File{
						Name: pkgNameTfcmt,
					},
					Config:         &aqua.Config{},
					ExePath:        "/home/foo/.local/share/aquaproj-aqua/pkgs/github_release/github.com/suzuki-shunsuke/tfcmt/v3.0.0/tfcmt_darwin_arm64.tar.gz/tfcmt",
					ConfigFilePath: pathWorkspaceYaml,
				},
				"gh": {
					Package: &config.Package{
						Package: &aqua.Package{
							Name:     repoCliCli,
							Registry: regTypeStandard,
							Version:  "v2.0.0",
						},
						PackageInfo: &registry.PackageInfo{
							Type:      pkgTypeGitHubRelease,
							RepoOwner: repoOwnerCli,
							RepoName:  repoOwnerCli,
							Asset:     tmplGhAsset,
							Files: []*registry.File{
								{
									Name: "gh",
									Src:  tmplGhBinSrc,
								},
							},
						},
						Registry: &aqua.Registry{
							Name:      regTypeStandard,
							Type:      pkgTypeGitHubContent,
							RepoOwner: repoOwnerAquaproj,
							RepoName:  regNameAquaRegistry,
							Ref:       "v4.0.0",
							Path:      regFileRegistryYaml,
						},
					},
					File: &registry.File{
						Name: "gh",
						Src:  tmplGhBinSrc,
					},
					Config:         &aqua.Config{},
					ExePath:        "/home/foo/.local/share/aquaproj-aqua/pkgs/github_release/github.com/cli/cli/v2.0.0/gh_2.0.0_macOS_arm64.zip/gh_2.0.0_macOS_arm64/bin/gh",
					ConfigFilePath: pathWorkspaceYaml,
				},
			},
		},
	}
	logger := slog.New(slog.DiscardHandler)
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			// The paths of the test cases are rooted at a temporary directory.
			dir := t.TempDir()
			testutil.WriteFiles(t, dir, d.files)
			if d.param.CWD == "" {
				d.param.CWD = pathWorkspace
			}
			d.param.CWD = testutil.Abs(dir, d.param.CWD)
			for _, r := range d.findResults {
				r.ConfigFilePath = testutil.Abs(dir, r.ConfigFilePath)
			}
			gh := &github.MockRepositoriesService{
				Releases: d.releases,
				Tags:     d.tags,
			}
			configReader := reader.New(d.param)
			configFinder := finder.NewConfigFinder()
			registryInstaller := &rgst.MockInstaller{
				M: d.registries,
			}
			fuzzyFinder := fuzzyfinder.NewMock(d.idxs, d.fuzzyFinderErr)
			whichCtrl := &which.MockMultiController{
				FindResults: d.findResults,
			}
			fuzzyGetter := versiongetter.NewMockFuzzyGetter(d.versions)
			ctrl := update.New(d.param, gh, configFinder, configReader, registryInstaller, d.rt, fuzzyGetter, fuzzyFinder, whichCtrl)
			checkErr(t, ctrl.Update(ctx, logger, d.param), d.isErr)
			if d.expGetLatestReleaseCalls != nil {
				if diff := cmp.Diff(*d.expGetLatestReleaseCalls, gh.GetLatestReleaseCalls.Load()); diff != "" {
					t.Fatal(diff)
				}
			}
			checkFiles(t, dir, d.expFiles)
		})
	}
}

// checkErr checks if an error is returned as expected.
// It doesn't stop the test when the error is expected, so the test can check what the command left.
func checkErr(t *testing.T, err error, isErr bool) {
	t.Helper()
	if err != nil && !isErr {
		t.Fatal(err)
	}
	if err == nil && isErr {
		t.Fatal("error must be returned")
	}
}

// checkFiles checks the contents of the files.
func checkFiles(t *testing.T, dir string, expFiles map[string]string) {
	t.Helper()
	for path, expBody := range expFiles {
		b, err := os.ReadFile(testutil.Abs(dir, path))
		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff(expBody, string(b)); diff != "" {
			t.Fatal(diff)
		}
	}
}
