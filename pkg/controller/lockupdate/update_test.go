package lockupdate_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/checksum"
	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/controller/lockupdate"
	"github.com/aquaproj/aqua/v2/pkg/g2"
	"github.com/aquaproj/aqua/v2/pkg/github"
	"github.com/aquaproj/aqua/v2/pkg/lockfile"
	"github.com/aquaproj/aqua/v2/pkg/resolve"
	"github.com/google/go-cmp/cmp"
)

type fakeFinder struct {
	paths []string
}

func (f *fakeFinder) Finds(_, _ string) []string { return f.paths }

type fakeReader struct {
	cfg *aqua.Config
}

// Read gives the configuration the standard registry, as "type: standard" in aqua.yaml
// reads, unless the test declares registries of its own.
func (r *fakeReader) Read(_ *slog.Logger, _ string, cfg *aqua.Config) error {
	*cfg = *r.cfg
	if cfg.Registries == nil {
		cfg.Registries = aqua.Registries{"standard": standardRegistry()}
	}
	return nil
}

func standardRegistry() *aqua.Registry {
	return &aqua.Registry{Name: "standard", Type: "github_content", RepoOwner: "aquaproj", RepoName: "aqua-registry", Ref: "v4.0.0", Path: "registry.yaml"}
}

type fakeResolver struct {
	// resolved records every package version the controller asked for, which is how
	// the tests tell "left alone" apart from "resolved to the same thing".
	resolved []string
	err      error
}

func (r *fakeResolver) Resolve(_ context.Context, _ *slog.Logger, aquaPkg *aqua.Package, _ []string) (*g2.Resolved, error) {
	r.resolved = append(r.resolved, aquaPkg.Name+"@"+aquaPkg.Version)
	if r.err != nil {
		return nil, r.err
	}
	return &g2.Resolved{Packages: []*lockfile.Package{
		{Name: aquaPkg.Name, Version: aquaPkg.Version, OS: "linux", Arch: "amd64", Type: "github_release", Checksum: "x"},
		{Name: aquaPkg.Name, Version: aquaPkg.Version, OS: "darwin", Arch: "arm64", Type: "github_release", Checksum: "y"},
	}}, nil
}

// fakeCommitResolver resolves every ref to commit, or fails with err.
type fakeCommitResolver struct {
	commit string
	err    error
}

func (r *fakeCommitResolver) GetCommitSHA1(context.Context, string, string, string, string) (string, *github.Response, error) {
	if r.err != nil {
		return "", nil, r.err
	}
	if r.commit == "" {
		return strings.Repeat("c", 40), nil, nil
	}
	return r.commit, nil, nil
}

// fakeRegistryInstaller answers with one package definition, whatever is asked for. With
// rootDir, it writes a github_content registry's file where the real installer would.
type fakeRegistryInstaller struct {
	pkgInfo *registry.PackageInfo
	rootDir string
}

func (i *fakeRegistryInstaller) DownloadRegistry(ctx context.Context, logger *slog.Logger, rgst *aqua.Registry, _ string, chks *checksum.Checksums) (*registry.Config, error) {
	return i.InstallRegistry(ctx, logger, rgst, "aqua.yaml", chks)
}

func (i *fakeRegistryInstaller) InstallLockedRegistry(ctx context.Context, logger *slog.Logger, rgst *aqua.Registry, _ string, chk *checksum.Checksum) (*registry.Config, error) {
	chks := checksum.New()
	chks.Set(chk.ID, chk)
	return i.InstallRegistry(ctx, logger, rgst, "", chks)
}

func (i *fakeRegistryInstaller) InstallRegistry(_ context.Context, _ *slog.Logger, rgst *aqua.Registry, cfgFilePath string, chks *checksum.Checksums) (*registry.Config, error) {
	if i.rootDir != "" && rgst.Type == aqua.RegistryTypeGitHubContent {
		// The real installer checksums a file it downloads into the set.
		if err := checksum.CheckRegistry(rgst, chks, []byte("packages: []\n")); err != nil {
			return nil, err //nolint:wrapcheck
		}
		p, err := rgst.FilePath(i.rootDir, cfgFilePath)
		if err != nil {
			return nil, err //nolint:wrapcheck
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return nil, err //nolint:wrapcheck
		}
		if err := os.WriteFile(p, []byte("packages: []\n"), 0o600); err != nil {
			return nil, err //nolint:wrapcheck
		}
	}
	return &registry.Config{PackageInfos: registry.PackageInfos{i.pkgInfo}}, nil
}

// fakeChecksumGetter answers with one checksum for every environment, under the
// identifier the entry computes for itself.
type fakeChecksumGetter struct {
	checksum string
}

func (g *fakeChecksumGetter) GetVerified(_ context.Context, logger *slog.Logger, checksums *checksum.Checksums, pkg *config.Package, supportedEnvs []string) error {
	if g.checksum == "" {
		return nil
	}
	rts, err := resolve.Runtimes(pkg.PackageInfo, supportedEnvs)
	if err != nil {
		return fmt.Errorf("get the runtimes: %w", err)
	}
	for _, rt := range rts {
		info := pkg.PackageInfo.Copy()
		info.OverrideByRuntime(rt)
		p := &config.Package{Package: pkg.Package, PackageInfo: info}
		id, err := p.ChecksumID(rt)
		if err != nil {
			return fmt.Errorf("get a checksum id: %w", err)
		}
		checksums.Set(id, &checksum.Checksum{ID: id, Checksum: g.checksum, Algorithm: "sha256"})
	}
	return nil
}

func pkg(name, version string) *aqua.Package {
	return &aqua.Package{Name: name, Version: version, Registry: aqua.RegistryTypeStandard}
}

func run(t *testing.T, cfg *aqua.Config, resolver *fakeResolver, args *lockupdate.Args) (string, error) {
	t.Helper()
	dir := t.TempDir()
	cfgFilePath := filepath.Join(dir, "aqua.yaml")
	ctrl := lockupdate.New(&fakeFinder{paths: []string{cfgFilePath}}, &fakeReader{cfg: cfg}, nil, &fakeCommitResolver{}, nil, resolver)
	err := ctrl.Update(t.Context(), slog.New(slog.DiscardHandler), &config.Param{}, args)
	return filepath.Join(dir, lockfile.FileName), err
}

func TestController_Update(t *testing.T) {
	t.Parallel()
	resolver := &fakeResolver{}
	cfg := &aqua.Config{Packages: []*aqua.Package{pkg("cli/cli", "v2.1.0")}}

	lockFilePath, err := run(t, cfg, resolver, &lockupdate.Args{})
	if err != nil {
		t.Fatal(err)
	}

	lf, err := lockfile.ReadFile(lockFilePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(lf.Packages) != 2 {
		t.Fatalf("got %d entries, want 2", len(lf.Packages))
	}
	if lf.SchemaVersion != lockfile.SchemaVersion {
		t.Errorf("schema version is %q, want %q", lf.SchemaVersion, lockfile.SchemaVersion)
	}
}

// A package already in the lock file keeps its entry. Re-resolving it would make the
// recorded answer depend on when the command last ran, which is what the file exists
// to prevent.
func TestController_Update_alreadyLocked(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfgFilePath := filepath.Join(dir, "aqua.yaml")
	lockFilePath := filepath.Join(dir, lockfile.FileName)

	lf := lockfile.New()
	lf.Packages = []*lockfile.Entry{
		{Name: "cli/cli", Version: "v2.1.0", OS: "linux", Arch: "amd64", Checksum: "old"},
	}
	if err := lockfile.Write(lockFilePath, lf); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(lockFilePath)
	if err != nil {
		t.Fatal(err)
	}

	resolver := &fakeResolver{}
	ctrl := lockupdate.New(
		&fakeFinder{paths: []string{cfgFilePath}},
		&fakeReader{cfg: &aqua.Config{Packages: []*aqua.Package{pkg("cli/cli", "v2.1.0")}}},
		nil, &fakeCommitResolver{}, nil, resolver,
	)
	if err := ctrl.Update(t.Context(), slog.New(slog.DiscardHandler), &config.Param{}, &lockupdate.Args{}); err != nil {
		t.Fatal(err)
	}

	if len(resolver.resolved) != 0 {
		t.Errorf("resolved %v, want nothing", resolver.resolved)
	}
	after, err := os.ReadFile(lockFilePath)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(string(before), string(after)); diff != "" {
		t.Errorf("the lock file changed (-before +after):\n%s", diff)
	}
}

// --force replaces the entries rather than adding to them: the new resolution may
// cover different environments, and an entry left behind for a dropped one would be
// installed from.
func TestController_Update_force(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfgFilePath := filepath.Join(dir, "aqua.yaml")
	lockFilePath := filepath.Join(dir, lockfile.FileName)

	lf := lockfile.New()
	lf.Packages = []*lockfile.Entry{
		{Name: "cli/cli", Version: "v2.1.0", OS: "windows", Arch: "amd64", Checksum: "old"},
	}
	if err := lockfile.Write(lockFilePath, lf); err != nil {
		t.Fatal(err)
	}

	resolver := &fakeResolver{}
	ctrl := lockupdate.New(
		&fakeFinder{paths: []string{cfgFilePath}},
		&fakeReader{cfg: &aqua.Config{Packages: []*aqua.Package{pkg("cli/cli", "v2.1.0")}}},
		nil, &fakeCommitResolver{}, nil, resolver,
	)
	if err := ctrl.Update(t.Context(), slog.New(slog.DiscardHandler), &config.Param{}, &lockupdate.Args{Force: true}); err != nil {
		t.Fatal(err)
	}

	got, err := lockfile.ReadFile(lockFilePath)
	if err != nil {
		t.Fatal(err)
	}
	oses := make([]string, 0, len(got.Packages))
	for _, p := range got.Packages {
		oses = append(oses, p.OS)
	}
	if diff := cmp.Diff([]string{"darwin", "linux"}, oses); diff != "" {
		t.Errorf("the environments are wrong (-want +got):\n%s", diff)
	}
}

func TestController_Update_selectPackages(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{
			name: "every package",
			want: []string{"cli/cli@v2.1.0", "suzuki-shunsuke/tfcmt@v4.0.0"},
		},
		{
			name: "by name",
			args: []string{"cli/cli"},
			want: []string{"cli/cli@v2.1.0"},
		},
		{
			// The version is a filter, not an instruction: a name@version that
			// doesn't match aqua.yaml selects nothing rather than locking a version
			// aqua.yaml doesn't ask for.
			name: "by name and version",
			args: []string{"cli/cli@v1.0.0"},
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			resolver := &fakeResolver{}
			cfg := &aqua.Config{Packages: []*aqua.Package{
				pkg("cli/cli", "v2.1.0"),
				pkg("suzuki-shunsuke/tfcmt", "v4.0.0"),
			}}
			if _, err := run(t, cfg, resolver, &lockupdate.Args{Packages: tt.args}); err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.want, resolver.resolved); diff != "" {
				t.Errorf("the resolved packages are wrong (-want +got):\n%s", diff)
			}
		})
	}
}

// A version the machine decides can't be locked, and failing the run over it would
// cost every other package its entry.
func TestController_Update_skipNoVersion(t *testing.T) {
	t.Parallel()
	resolver := &fakeResolver{}
	cfg := &aqua.Config{Packages: []*aqua.Package{
		{Name: "cli/cli", Registry: aqua.RegistryTypeStandard},
		pkg("suzuki-shunsuke/tfcmt", "v4.0.0"),
	}}
	if _, err := run(t, cfg, resolver, &lockupdate.Args{}); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"suzuki-shunsuke/tfcmt@v4.0.0"}, resolver.resolved); diff != "" {
		t.Errorf("the resolved packages are wrong (-want +got):\n%s", diff)
	}
}

// A version that isn't valid fails the run, unlike one that isn't written, and its
// package isn't resolved. The other packages still are.
func TestController_Update_invalidVersion(t *testing.T) {
	t.Parallel()
	resolver := &fakeResolver{}
	cfg := &aqua.Config{Packages: []*aqua.Package{
		pkg("cli/cli", "../../x"),
		pkg("suzuki-shunsuke/tfcmt", "v4.0.0"),
	}}
	if _, err := run(t, cfg, resolver, &lockupdate.Args{}); err == nil {
		t.Fatal("an error must be returned")
	}
	if diff := cmp.Diff([]string{"suzuki-shunsuke/tfcmt@v4.0.0"}, resolver.resolved); diff != "" {
		t.Errorf("the resolved packages are wrong (-want +got):\n%s", diff)
	}
}

func TestController_Update_invalidVars(t *testing.T) {
	t.Parallel()
	resolver := &fakeResolver{}
	invalid := pkg("cli/cli", "v2.1.0")
	invalid.Vars = map[string]any{"foo": "../x"}
	cfg := &aqua.Config{Packages: []*aqua.Package{invalid, pkg("suzuki-shunsuke/tfcmt", "v4.0.0")}}
	if _, err := run(t, cfg, resolver, &lockupdate.Args{}); err == nil {
		t.Fatal("an error must be returned")
	}
	if diff := cmp.Diff([]string{"suzuki-shunsuke/tfcmt@v4.0.0"}, resolver.resolved); diff != "" {
		t.Errorf("the resolved packages are wrong (-want +got):\n%s", diff)
	}
}

// A package the lock file already has isn't resolved, but its version and variables are
// checked all the same.
func TestController_Update_alreadyLockedInvalid(t *testing.T) {
	t.Parallel()
	invalidVars := pkg("cli/cli", "v2.1.0")
	invalidVars.Vars = map[string]any{"foo": "../x"}
	for name, p := range map[string]*aqua.Package{
		"version":  pkg("cli/cli", "../../x"),
		"variable": invalidVars,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			lf := lockfile.New()
			lf.Packages = []*lockfile.Entry{
				{Name: p.Name, Version: p.Version, OS: "linux", Arch: "amd64", Checksum: "old"},
			}
			if err := lockfile.Write(filepath.Join(dir, lockfile.FileName), lf); err != nil {
				t.Fatal(err)
			}
			ctrl := lockupdate.New(
				&fakeFinder{paths: []string{filepath.Join(dir, "aqua.yaml")}},
				&fakeReader{cfg: &aqua.Config{Packages: []*aqua.Package{p}}},
				nil, &fakeCommitResolver{}, nil, &fakeResolver{},
			)
			if err := ctrl.Update(t.Context(), slog.New(slog.DiscardHandler), &config.Param{}, &lockupdate.Args{}); err == nil {
				t.Fatal("an error must be returned")
			}
		})
	}
}

// A package from a registry other than the standard one has no branch in
// aqua-registry-g2, so it is resolved from its own registry rather than asked for
// there.
func TestController_Update_otherRegistry(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfgFilePath := filepath.Join(dir, "aqua.yaml")
	cfg := &aqua.Config{
		Registries: aqua.Registries{
			"foo": {Name: "foo", Type: "github_content", RepoOwner: "suzuki-shunsuke", RepoName: "my-registry", Ref: "v1.0.0", Path: "registry.yaml"},
		},
		Packages: []*aqua.Package{{Name: "foo/foo", Version: "v1.0.0", Registry: "foo"}},
	}
	g2 := &fakeResolver{}
	rootDir := t.TempDir()
	ctrl := lockupdate.New(
		&fakeFinder{paths: []string{cfgFilePath}},
		&fakeReader{cfg: cfg},
		&fakeRegistryInstaller{rootDir: rootDir, pkgInfo: &registry.PackageInfo{
			Name:          "foo/foo",
			Type:          "github_release",
			RepoOwner:     "foo",
			RepoName:      "foo",
			Asset:         "foo_{{.OS}}_{{.Arch}}.tar.gz",
			Format:        "tar.gz",
			SupportedEnvs: registry.SupportedEnvs{"linux/amd64"},
		}},
		&fakeCommitResolver{},
		&fakeChecksumGetter{checksum: "abc"},
		g2,
	)
	if err := ctrl.Update(t.Context(), slog.New(slog.DiscardHandler), &config.Param{RootDir: rootDir}, &lockupdate.Args{}); err != nil {
		t.Fatal(err)
	}

	if len(g2.resolved) != 0 {
		t.Errorf("g2 was asked for %v, want nothing", g2.resolved)
	}
	lf, err := lockfile.ReadFile(filepath.Join(dir, lockfile.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if len(lf.Packages) != 1 {
		t.Fatalf("got %d entries, want 1", len(lf.Packages))
	}
	got := lf.Packages[0]
	if got.OS != "linux" || got.Arch != "amd64" {
		t.Errorf("the environment is %s/%s, want linux/amd64", got.OS, got.Arch)
	}
	checkOtherRegistryEntry(t, lf)
}

func checkOtherRegistryEntry(t *testing.T, lf *lockfile.LockFile) {
	t.Helper()
	got := lf.Packages[0]
	// The checksum comes from the getter, not from the registry.
	if got.Checksum != "abc" {
		t.Errorf("the checksum is %q, want abc", got.Checksum)
	}
	// The entry records which registry answered.
	if got.Registry == nil || got.Registry.RepoName != "my-registry" {
		t.Errorf("the registry is %+v, want my-registry", got.Registry)
	}
	// And the lock file records the checksum of the registry file it was read from,
	// since that file decides where the package is downloaded from.
	if len(lf.Registries) != 1 || lf.Registries[0].Ref != "v1.0.0" || lf.Registries[0].Checksum == "" {
		t.Errorf("the registries are %+v", lf.Registries)
	}
}

// A lock file that has a package but not the checksum of the registry it comes from gets
// the checksum, and the package is resolved again: the usual reason is a ref aqua.yaml
// changed, and the entries were resolved from the file at the old ref. A registry no
// package uses any more is dropped.
func TestController_Update_recordRegistry(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	rootDir := t.TempDir()
	cfgFilePath := filepath.Join(dir, "aqua.yaml")
	lockFilePath := filepath.Join(dir, lockfile.FileName)
	cfg := &aqua.Config{
		Registries: aqua.Registries{
			"foo": {Name: "foo", Type: "github_content", RepoOwner: "suzuki-shunsuke", RepoName: "my-registry", Ref: "v2.0.0", Path: "registry.yaml"},
		},
		Packages: []*aqua.Package{{Name: "foo/foo", Version: "v1.0.0", Registry: "foo"}},
	}
	lf := lockfile.New()
	lf.Packages = []*lockfile.Entry{
		{Name: "foo/foo", Version: "v1.0.0", OS: "linux", Arch: "amd64", Checksum: "abc", Commands: []string{"foo"}},
	}
	// The ref aqua.yaml used before.
	lf.Registries = []*lockfile.Registry{
		{Type: "github_content", RepoOwner: "suzuki-shunsuke", RepoName: "my-registry", Ref: "v1.0.0", Path: "registry.yaml", Checksum: "old", ChecksumAlgorithm: "sha256"},
	}
	if err := lockfile.Write(lockFilePath, lf); err != nil {
		t.Fatal(err)
	}
	ctrl := lockupdate.New(
		&fakeFinder{paths: []string{cfgFilePath}},
		&fakeReader{cfg: cfg},
		&fakeRegistryInstaller{rootDir: rootDir, pkgInfo: &registry.PackageInfo{
			Name:          "foo/foo",
			Type:          "github_release",
			RepoOwner:     "foo",
			RepoName:      "foo",
			Asset:         "foo_{{.OS}}_{{.Arch}}.tar.gz",
			SupportedEnvs: registry.SupportedEnvs{"linux/amd64"},
		}},
		&fakeCommitResolver{},
		&fakeChecksumGetter{checksum: "new"},
		&fakeResolver{},
	)
	if err := ctrl.Update(t.Context(), slog.New(slog.DiscardHandler), &config.Param{RootDir: rootDir}, &lockupdate.Args{}); err != nil {
		t.Fatal(err)
	}
	got, err := lockfile.ReadFile(lockFilePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Registries) != 1 || got.Registries[0].Ref != "v2.0.0" || got.Registries[0].Checksum == "" {
		t.Errorf("the registries are %+v, want the checksum of v2.0.0 alone", got.Registries)
	}
	if len(got.Packages) != 1 || got.Packages[0].Checksum != "new" {
		t.Errorf("the package entry wasn't resolved again: %+v", got.Packages)
	}
}

// The lock file has to carry a checksum for anything aqua downloads, so a package
// whose checksum can't be found is an error rather than an entry without one.
func TestController_Update_otherRegistry_noChecksum(t *testing.T) {
	t.Parallel()
	cfg := &aqua.Config{
		Registries: aqua.Registries{"foo": {Name: "foo", Type: "github_content"}},
		Packages:   []*aqua.Package{{Name: "foo/foo", Version: "v1.0.0", Registry: "foo"}},
	}
	ctrl := lockupdate.New(
		&fakeFinder{paths: []string{filepath.Join(t.TempDir(), "aqua.yaml")}},
		&fakeReader{cfg: cfg},
		&fakeRegistryInstaller{pkgInfo: &registry.PackageInfo{
			Type:          "github_release",
			RepoOwner:     "foo",
			RepoName:      "foo",
			Asset:         "foo_{{.OS}}_{{.Arch}}.tar.gz",
			SupportedEnvs: registry.SupportedEnvs{"linux/amd64"},
		}},
		&fakeCommitResolver{},
		&fakeChecksumGetter{},
		&fakeResolver{},
	)
	if err := ctrl.Update(t.Context(), slog.New(slog.DiscardHandler), &config.Param{}, &lockupdate.Args{}); err == nil {
		t.Fatal("an error must be returned")
	}
}

// A failure on one package must not cost the others their entries, so the run finishes
// and writes what it resolved before reporting.
func TestController_Update_resolveError(t *testing.T) {
	t.Parallel()
	resolver := &fakeResolver{err: errors.New("no such version")}
	cfg := &aqua.Config{Packages: []*aqua.Package{pkg("cli/cli", "v2.1.0")}}
	lockFilePath, err := run(t, cfg, resolver, &lockupdate.Args{})
	if err == nil {
		t.Fatal("an error must be returned")
	}
	if _, err := os.Stat(lockFilePath); !os.IsNotExist(err) {
		t.Error("the lock file must not be written when nothing was resolved")
	}
}

// Nothing to do must not rewrite the file. A command that always touched it would show
// up as a change in git even when the answer is the same.
func TestController_Update_noPackage(t *testing.T) {
	t.Parallel()
	lockFilePath, err := run(t, &aqua.Config{}, &fakeResolver{}, &lockupdate.Args{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(lockFilePath); !os.IsNotExist(err) {
		t.Error("the lock file must not be created when there is no package")
	}
}

// A definition that keeps everything in version_overrides has no asset name at the
// top level. The checksums have to be fetched from the definition for this version,
// not from the one the registry holds.
//
// suzuki-shunsuke/tfcmt is written that way — version_constraint "false" at the top
// and an asset in every override — and the fetch asked for an empty asset name,
// which failed with "the asset isn't found".
func TestController_Update_otherRegistry_versionOverrides(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := &aqua.Config{
		Registries: aqua.Registries{"foo": {Name: "foo", Type: "local", Path: "registry.yaml"}},
		Packages:   []*aqua.Package{{Name: "foo/foo", Version: "v1.0.0", Registry: "foo"}},
	}
	getter := &recordingChecksumGetter{inner: &fakeChecksumGetter{checksum: "abc"}}
	ctrl := lockupdate.New(
		&fakeFinder{paths: []string{filepath.Join(dir, "aqua.yaml")}},
		&fakeReader{cfg: cfg},
		&fakeRegistryInstaller{pkgInfo: &registry.PackageInfo{
			Name:               "foo/foo",
			Type:               "github_release",
			RepoOwner:          "foo",
			RepoName:           "foo",
			VersionConstraints: "false",
			VersionOverrides: []*registry.VersionOverride{
				{
					VersionConstraints: "true",
					Asset:              "foo_{{.OS}}_{{.Arch}}.tar.gz",
					Format:             "tar.gz",
					SupportedEnvs:      registry.SupportedEnvs{"linux/amd64"},
				},
			},
		}},
		&fakeCommitResolver{},
		getter,
		&fakeResolver{},
	)
	if err := ctrl.Update(t.Context(), slog.New(slog.DiscardHandler), &config.Param{}, &lockupdate.Args{}); err != nil {
		t.Fatal(err)
	}
	if getter.asset != "foo_{{.OS}}_{{.Arch}}.tar.gz" {
		t.Errorf("the checksums were fetched for asset %q, want the one the override defines", getter.asset)
	}
	lf, err := lockfile.ReadFile(filepath.Join(dir, lockfile.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if len(lf.Packages) != 1 || lf.Packages[0].Checksum != "abc" {
		t.Errorf("the entries are %+v", lf.Packages)
	}
}

// recordingChecksumGetter remembers the definition it was asked about.
type recordingChecksumGetter struct {
	inner *fakeChecksumGetter
	asset string
}

func (g *recordingChecksumGetter) GetVerified(ctx context.Context, logger *slog.Logger, checksums *checksum.Checksums, pkg *config.Package, supportedEnvs []string) error {
	g.asset = pkg.PackageInfo.Asset
	return g.inner.GetVerified(ctx, logger, checksums, pkg, supportedEnvs)
}

// A package that fails to be resolved again from a registry whose ref changed leaves the
// registry unrecorded. Recording the new file's checksum beside entries resolved from the
// old one would make the next run take the registry as recorded and keep those entries.
func TestController_Update_recordRegistry_failure(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	rootDir := t.TempDir()
	lockFilePath := filepath.Join(dir, lockfile.FileName)
	cfg := &aqua.Config{
		Registries: aqua.Registries{
			"foo": {Name: "foo", Type: "github_content", RepoOwner: "suzuki-shunsuke", RepoName: "my-registry", Ref: "v2.0.0", Path: "registry.yaml"},
		},
		Packages: []*aqua.Package{{Name: "foo/foo", Version: "v1.0.0", Registry: "foo"}},
	}
	lf := lockfile.New()
	lf.Packages = []*lockfile.Entry{
		{Name: "foo/foo", Version: "v1.0.0", OS: "linux", Arch: "amd64", Checksum: "abc", Commands: []string{"foo"}},
	}
	if err := lockfile.Write(lockFilePath, lf); err != nil {
		t.Fatal(err)
	}
	ctrl := lockupdate.New(
		&fakeFinder{paths: []string{filepath.Join(dir, "aqua.yaml")}},
		&fakeReader{cfg: cfg},
		&fakeRegistryInstaller{rootDir: rootDir, pkgInfo: &registry.PackageInfo{
			Name: "foo/foo", Type: "github_release", RepoOwner: "foo", RepoName: "foo",
			Asset: "foo_{{.OS}}_{{.Arch}}.tar.gz", SupportedEnvs: registry.SupportedEnvs{"linux/amd64"},
		}},
		&fakeCommitResolver{},
		// No checksum can be found, so resolving the package fails.
		&fakeChecksumGetter{},
		&fakeResolver{},
	)
	if err := ctrl.Update(t.Context(), slog.New(slog.DiscardHandler), &config.Param{RootDir: rootDir}, &lockupdate.Args{}); err == nil {
		t.Fatal("an error must be returned")
	}
	got, err := lockfile.ReadFile(lockFilePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Registries) != 0 {
		t.Errorf("the registry must stay unrecorded, got %+v", got.Registries)
	}
}

// A run that names some of the packages of a registry doesn't record the registry: the
// packages it leaves alone keep entries from whatever file was there before, and a recorded
// registry would keep the next run from resolving them again.
func TestController_Update_recordRegistry_named(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	rootDir := t.TempDir()
	lockFilePath := filepath.Join(dir, lockfile.FileName)
	cfg := &aqua.Config{
		Registries: aqua.Registries{
			"foo": {Name: "foo", Type: "github_content", RepoOwner: "suzuki-shunsuke", RepoName: "my-registry", Ref: "v2.0.0", Path: "registry.yaml"},
		},
		Packages: []*aqua.Package{
			{Name: "foo/foo", Version: "v1.0.0", Registry: "foo"},
			{Name: "foo/bar", Version: "v1.0.0", Registry: "foo"},
		},
	}
	ctrl := lockupdate.New(
		&fakeFinder{paths: []string{filepath.Join(dir, "aqua.yaml")}},
		&fakeReader{cfg: cfg},
		&fakeRegistryInstaller{rootDir: rootDir, pkgInfo: &registry.PackageInfo{
			Name: "foo/foo", Type: "github_release", RepoOwner: "foo", RepoName: "foo",
			Asset: "foo_{{.OS}}_{{.Arch}}.tar.gz", SupportedEnvs: registry.SupportedEnvs{"linux/amd64"},
		}},
		&fakeCommitResolver{},
		&fakeChecksumGetter{checksum: "abc"},
		&fakeResolver{},
	)
	if err := ctrl.Update(t.Context(), slog.New(slog.DiscardHandler), &config.Param{RootDir: rootDir}, &lockupdate.Args{Packages: []string{"foo/foo"}}); err != nil {
		t.Fatal(err)
	}
	got, err := lockfile.ReadFile(lockFilePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Registries) != 0 {
		t.Errorf("the registry must stay unrecorded, got %+v", got.Registries)
	}
	if key, err := lockfile.NewKey(cfg.Packages[0]); err != nil || !got.Has(key) {
		t.Error("the named package must be locked")
	}
}

// --force on some of a registry's packages checks the registry against the recorded
// checksum instead of replacing it: the checksum isn't recorded again for a run that leaves
// packages of the registry alone, and the packages it resolves mustn't be read from a file
// the recorded checksum doesn't describe.
func TestController_Update_forceNamed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	rootDir := t.TempDir()
	lockFilePath := filepath.Join(dir, lockfile.FileName)
	rgst := &aqua.Registry{Name: "foo", Type: "github_content", RepoOwner: "suzuki-shunsuke", RepoName: "my-registry", Ref: "main", Path: "registry.yaml"}
	cfg := &aqua.Config{
		Registries: aqua.Registries{"foo": rgst},
		Packages: []*aqua.Package{
			{Name: "foo/foo", Version: "v1.0.0", Registry: "foo"},
			{Name: "foo/bar", Version: "v1.0.0", Registry: "foo"},
		},
	}
	lf := lockfile.New()
	// The registry served something else when it was recorded.
	lf.Registries = []*lockfile.Registry{
		{Type: "github_content", RepoOwner: "suzuki-shunsuke", RepoName: "my-registry", Ref: "main", Path: "registry.yaml", Commit: strings.Repeat("a", 40), Checksum: "0000", ChecksumAlgorithm: "sha256"},
	}
	if err := lockfile.Write(lockFilePath, lf); err != nil {
		t.Fatal(err)
	}
	ctrl := lockupdate.New(
		&fakeFinder{paths: []string{filepath.Join(dir, "aqua.yaml")}},
		&fakeReader{cfg: cfg},
		&fakeRegistryInstaller{rootDir: rootDir, pkgInfo: &registry.PackageInfo{
			Name: "foo/foo", Type: "github_release", RepoOwner: "foo", RepoName: "foo",
			Asset: "foo_{{.OS}}_{{.Arch}}.tar.gz", SupportedEnvs: registry.SupportedEnvs{"linux/amd64"},
		}},
		&fakeCommitResolver{},
		&fakeChecksumGetter{checksum: "abc"},
		&fakeResolver{},
	)
	if err := ctrl.Update(t.Context(), slog.New(slog.DiscardHandler), &config.Param{RootDir: rootDir}, &lockupdate.Args{Force: true, Packages: []string{"foo/foo"}}); err == nil {
		t.Fatal("an error must be returned: the registry no longer matches its checksum")
	}
	got, err := lockfile.ReadFile(lockFilePath)
	if err != nil {
		t.Fatal(err)
	}
	if key, err := lockfile.NewKey(cfg.Packages[0]); err != nil || got.Has(key) {
		t.Error("the package must not be resolved from a registry its checksum doesn't describe")
	}
}

// The lock file records a registry file, and two names in aqua.yaml can point at the same
// one. A package failing under one name keeps the file unrecorded, even though every
// package under the other name succeeded.
func TestController_Update_recordRegistry_sameFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	rootDir := t.TempDir()
	lockFilePath := filepath.Join(dir, lockfile.FileName)
	file := func(name string) *aqua.Registry {
		return &aqua.Registry{Name: name, Type: "github_content", RepoOwner: "suzuki-shunsuke", RepoName: "my-registry", Ref: "v2.0.0", Path: "registry.yaml"}
	}
	cfg := &aqua.Config{
		Registries: aqua.Registries{"a": file("a"), "b": file("b")},
		Packages: []*aqua.Package{
			// The registry has no such package.
			{Name: "foo/missing", Version: "v1.0.0", Registry: "a"},
			{Name: "foo/foo", Version: "v1.0.0", Registry: "b"},
		},
	}
	ctrl := lockupdate.New(
		&fakeFinder{paths: []string{filepath.Join(dir, "aqua.yaml")}},
		&fakeReader{cfg: cfg},
		&fakeRegistryInstaller{rootDir: rootDir, pkgInfo: &registry.PackageInfo{
			Name: "foo/foo", Type: "github_release", RepoOwner: "foo", RepoName: "foo",
			Asset: "foo_{{.OS}}_{{.Arch}}.tar.gz", SupportedEnvs: registry.SupportedEnvs{"linux/amd64"},
		}},
		&fakeCommitResolver{},
		&fakeChecksumGetter{checksum: "abc"},
		&fakeResolver{},
	)
	if err := ctrl.Update(t.Context(), slog.New(slog.DiscardHandler), &config.Param{RootDir: rootDir}, &lockupdate.Args{}); err == nil {
		t.Fatal("an error must be returned")
	}
	got, err := lockfile.ReadFile(lockFilePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Registries) != 0 {
		t.Errorf("the registry file must stay unrecorded, got %+v", got.Registries)
	}
}

// commitTestConfig is a configuration with one package from a github_content registry, and
// a lock file that has the package and a record of the registry without the commit, as
// one written before the commit was recorded has.
func commitTestConfig(t *testing.T) (*aqua.Config, string, *lockfile.LockFile) {
	t.Helper()
	cfg := &aqua.Config{
		Registries: aqua.Registries{
			"foo": {Name: "foo", Type: "github_content", RepoOwner: "suzuki-shunsuke", RepoName: "my-registry", Ref: "v1.0.0", Path: "registry.yaml"},
		},
		Packages: []*aqua.Package{{Name: "foo/foo", Version: "v1.0.0", Registry: "foo"}},
	}
	lf := lockfile.New()
	lf.Packages = []*lockfile.Entry{
		{Name: "foo/foo", Version: "v1.0.0", OS: "linux", Arch: "amd64", Checksum: "abc", Commands: []string{"foo"}},
	}
	lf.Registries = []*lockfile.Registry{
		{Type: "github_content", RepoOwner: "suzuki-shunsuke", RepoName: "my-registry", Ref: "v1.0.0", Path: "registry.yaml", Checksum: "old", ChecksumAlgorithm: "sha256"},
	}
	lockFilePath := filepath.Join(t.TempDir(), lockfile.FileName)
	if err := lockfile.Write(lockFilePath, lf); err != nil {
		t.Fatal(err)
	}
	return cfg, lockFilePath, lf
}

func commitTestController(cfg *aqua.Config, lockFilePath, rootDir string, resolver *fakeCommitResolver) *lockupdate.Controller {
	return lockupdate.New(
		&fakeFinder{paths: []string{filepath.Join(filepath.Dir(lockFilePath), "aqua.yaml")}},
		&fakeReader{cfg: cfg},
		&fakeRegistryInstaller{rootDir: rootDir, pkgInfo: &registry.PackageInfo{
			Name: "foo/foo", Type: "github_release", RepoOwner: "foo", RepoName: "foo",
			Asset: "foo_{{.OS}}_{{.Arch}}.tar.gz", SupportedEnvs: registry.SupportedEnvs{"linux/amd64"},
		}},
		resolver,
		&fakeChecksumGetter{checksum: "new"},
		&fakeResolver{},
	)
}

// A record without the commit is recorded again without --force, with the commit, and the
// package beside it is resolved again.
func TestController_Update_recordCommit(t *testing.T) {
	t.Parallel()
	rootDir := t.TempDir()
	cfg, lockFilePath, _ := commitTestConfig(t)
	commit := strings.Repeat("e", 40)
	ctrl := commitTestController(cfg, lockFilePath, rootDir, &fakeCommitResolver{commit: commit})
	if err := ctrl.Update(t.Context(), slog.New(slog.DiscardHandler), &config.Param{RootDir: rootDir}, &lockupdate.Args{}); err != nil {
		t.Fatal(err)
	}
	got, err := lockfile.ReadFile(lockFilePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Registries) != 1 || got.Registries[0].Commit != commit || got.Registries[0].Checksum == "old" {
		t.Errorf("the registries are %+v, want the commit and the checksum recorded again", got.Registries)
	}
	if len(got.Packages) != 1 || got.Packages[0].Checksum != "new" {
		t.Errorf("the package entry wasn't resolved again: %+v", got.Packages)
	}
}

// A ref that can't be resolved to a commit fails the run and leaves the record as it was.
func TestController_Update_unresolvableRef(t *testing.T) {
	t.Parallel()
	rootDir := t.TempDir()
	cfg, lockFilePath, lf := commitTestConfig(t)
	ctrl := commitTestController(cfg, lockFilePath, rootDir, &fakeCommitResolver{err: errors.New("not found")})
	if err := ctrl.Update(t.Context(), slog.New(slog.DiscardHandler), &config.Param{RootDir: rootDir}, &lockupdate.Args{}); err == nil {
		t.Fatal("an error must be returned")
	}
	got, err := lockfile.ReadFile(lockFilePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Registries) != 1 || *got.Registries[0] != *lf.Registries[0] {
		t.Errorf("the registries are %+v, want the record left as it was", got.Registries)
	}
}
