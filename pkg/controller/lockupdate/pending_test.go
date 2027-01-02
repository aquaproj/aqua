package lockupdate_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/controller/lockupdate"
	"github.com/aquaproj/aqua/v2/pkg/g2"
	"github.com/aquaproj/aqua/v2/pkg/lockfile"
	"github.com/google/go-cmp/cmp"
)

// registryResolver answers with the packages it holds, the way aqua-registry-g2 answers for
// a registry.json, and records what it was asked for.
type registryResolver struct {
	pkgs     []*lockfile.Package
	resolved []string
}

func (r *registryResolver) Resolve(_ context.Context, _ *slog.Logger, aquaPkg *aqua.Package, _ []string) (*g2.Resolved, error) {
	r.resolved = append(r.resolved, aquaPkg.Name+"@"+aquaPkg.Version)
	return &g2.Resolved{Packages: r.pkgs}, nil
}

const pendingUntil = "2026-12-13T23:42:00Z"

func g2Registry() *lockfile.Registry {
	return &lockfile.Registry{Type: g2.RegistryType, RepoOwner: "aquaproj", RepoName: "aqua-registry-g2"}
}

// built is a package aqua-registry-g2 has a build of for the environment.
func built(os, arch, checksum string) *lockfile.Package {
	return &lockfile.Package{
		Name: "cli/cli", Version: "v2.1.0", Registry: g2Registry(),
		OS: os, Arch: arch, Type: "github_release", RepoOwner: "cli", RepoName: "cli",
		Asset: "gh_" + os + "_" + arch + ".tar.gz", Checksum: checksum, ChecksumAlgorithm: "sha256",
		Files: []*lockfile.File{{Name: "gh"}},
	}
}

// waiting is a package aqua-registry-g2 is still waiting for a build of.
func waitingDarwin() *lockfile.Package {
	return &lockfile.Package{
		Name: "cli/cli", Version: "v2.1.0", Registry: g2Registry(),
		OS: "darwin", Arch: "arm64", PendingUntil: pendingUntil,
		Files: []*lockfile.File{{Name: "gh"}},
	}
}

// runPending runs the lock update command with a lock file holding entries, and returns
// the lock file before and after.
func runPending(t *testing.T, entries []*lockfile.Entry, resolver *registryResolver, args *lockupdate.Args) (string, string, error) {
	t.Helper()
	dir := t.TempDir()
	cfgFilePath := filepath.Join(dir, "aqua.yaml")
	lockFilePath := filepath.Join(dir, lockfile.FileName)
	lf := lockfile.New()
	lf.Packages = entries
	if err := lockfile.Write(lockFilePath, lf); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(lockFilePath)
	if err != nil {
		t.Fatal(err)
	}
	ctrl := lockupdate.New(
		&fakeFinder{paths: []string{cfgFilePath}},
		&fakeReader{cfg: &aqua.Config{Packages: []*aqua.Package{pkg("cli/cli", "v2.1.0")}}},
		nil, &fakeCommitResolver{}, nil, resolver,
	)
	updateErr := ctrl.Update(t.Context(), slog.New(slog.DiscardHandler), &config.Param{}, args)
	after, err := os.ReadFile(lockFilePath)
	if err != nil {
		t.Fatal(err)
	}
	return string(before), string(after), updateErr
}

func readEntries(t *testing.T, content string) []*lockfile.Entry {
	t.Helper()
	path := filepath.Join(t.TempDir(), lockfile.FileName)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	lf, err := lockfile.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return lf.Packages
}

// The registry added the build it was waiting for: the pending entry becomes an ordinary
// one without --force, and the entry the lock file had is left as it is.
func TestController_Update_pendingAdded(t *testing.T) {
	t.Parallel()
	resolver := &registryResolver{pkgs: []*lockfile.Package{built("linux", "amd64", "aaa"), built("darwin", "arm64", "bbb")}}
	_, after, err := runPending(t, []*lockfile.Entry{
		built("linux", "amd64", "aaa").Entry(),
		waitingDarwin().Entry(),
	}, resolver, &lockupdate.Args{})
	if err != nil {
		t.Fatal(err)
	}
	want := []*lockfile.Entry{
		built("darwin", "arm64", "bbb").Entry(),
		built("linux", "amd64", "aaa").Entry(),
	}
	if diff := cmp.Diff(want, readEntries(t, after)); diff != "" {
		t.Errorf("the entries are wrong (-want +got):\n%s", diff)
	}
}

// The registry is still waiting: the lock file is left as it was, and isn't written.
func TestController_Update_pendingStill(t *testing.T) {
	t.Parallel()
	resolver := &registryResolver{pkgs: []*lockfile.Package{built("linux", "amd64", "aaa"), waitingDarwin()}}
	before, after, err := runPending(t, []*lockfile.Entry{
		built("linux", "amd64", "aaa").Entry(),
		waitingDarwin().Entry(),
	}, resolver, &lockupdate.Args{})
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"cli/cli@v2.1.0"}, resolver.resolved); diff != "" {
		t.Errorf("the package wasn't resolved again (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(before, after); diff != "" {
		t.Errorf("the lock file changed (-before +after):\n%s", diff)
	}
}

// The registry gave up on the environment: the pending entry goes.
func TestController_Update_pendingGaveUp(t *testing.T) {
	t.Parallel()
	resolver := &registryResolver{pkgs: []*lockfile.Package{built("linux", "amd64", "aaa")}}
	_, after, err := runPending(t, []*lockfile.Entry{
		built("linux", "amd64", "aaa").Entry(),
		waitingDarwin().Entry(),
	}, resolver, &lockupdate.Args{})
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]*lockfile.Entry{built("linux", "amd64", "aaa").Entry()}, readEntries(t, after)); diff != "" {
		t.Errorf("the entries are wrong (-want +got):\n%s", diff)
	}
}

// The registry was generated again since the lock file was written: the entry it has
// doesn't match, so the package fails and its pending entry is left as it was, for
// --force to decide.
func TestController_Update_pendingRegenerated(t *testing.T) {
	t.Parallel()
	resolver := &registryResolver{pkgs: []*lockfile.Package{built("linux", "amd64", "changed"), built("darwin", "arm64", "bbb")}}
	before, after, err := runPending(t, []*lockfile.Entry{
		built("linux", "amd64", "aaa").Entry(),
		waitingDarwin().Entry(),
	}, resolver, &lockupdate.Args{})
	if err == nil {
		t.Fatal("a lock file entry the registry no longer matches should fail the run")
	}
	if diff := cmp.Diff(before, after); diff != "" {
		t.Errorf("the lock file changed (-before +after):\n%s", diff)
	}
}

// An entry a version of aqua before pending_until wrote without its checksum is replaced
// with the registry's answer, rather than compared with it.
func TestController_Update_pendingWrittenByOldAqua(t *testing.T) {
	t.Parallel()
	stripped := waitingDarwin().Entry()
	stripped.PendingUntil = ""
	resolver := &registryResolver{pkgs: []*lockfile.Package{built("linux", "amd64", "aaa"), built("darwin", "arm64", "bbb")}}
	_, after, err := runPending(t, []*lockfile.Entry{
		built("linux", "amd64", "aaa").Entry(),
		stripped,
	}, resolver, &lockupdate.Args{})
	if err != nil {
		t.Fatal(err)
	}
	want := []*lockfile.Entry{
		built("darwin", "arm64", "bbb").Entry(),
		built("linux", "amd64", "aaa").Entry(),
	}
	if diff := cmp.Diff(want, readEntries(t, after)); diff != "" {
		t.Errorf("the entries are wrong (-want +got):\n%s", diff)
	}
}

// An environment the lock file has no entry for isn't added without --force, even when
// another environment of the package is resolved again.
func TestController_Update_pendingKeepsOthers(t *testing.T) {
	t.Parallel()
	resolver := &registryResolver{pkgs: []*lockfile.Package{
		built("linux", "amd64", "aaa"), built("darwin", "arm64", "bbb"), built("windows", "amd64", "ccc"),
	}}
	_, after, err := runPending(t, []*lockfile.Entry{
		built("linux", "amd64", "aaa").Entry(),
		waitingDarwin().Entry(),
	}, resolver, &lockupdate.Args{})
	if err != nil {
		t.Fatal(err)
	}
	want := []*lockfile.Entry{
		built("darwin", "arm64", "bbb").Entry(),
		built("linux", "amd64", "aaa").Entry(),
	}
	if diff := cmp.Diff(want, readEntries(t, after)); diff != "" {
		t.Errorf("the entries are wrong (-want +got):\n%s", diff)
	}
}

// An entry for an environment the registry has a build for, but which the lock file
// recorded and the registry now lacks, fails rather than being dropped.
func TestController_Update_pendingEntryGone(t *testing.T) {
	t.Parallel()
	resolver := &registryResolver{pkgs: []*lockfile.Package{built("darwin", "arm64", "bbb")}}
	_, _, err := runPending(t, []*lockfile.Entry{
		built("linux", "amd64", "aaa").Entry(),
		waitingDarwin().Entry(),
	}, resolver, &lockupdate.Args{})
	if err == nil {
		t.Fatal("an entry the registry no longer has should fail the run")
	}
}
