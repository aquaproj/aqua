package g2_test

import (
	"os"
	"testing"
	"time"

	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/g2"
	"github.com/aquaproj/aqua/v2/pkg/lockfile"
	"github.com/google/go-cmp/cmp"
)

const pendingUntil = "2026-12-13T23:42:00Z"

func at(t *testing.T, s string) time.Time {
	t.Helper()
	tm, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return tm
}

func pendingRegistry() *g2.Registry {
	return &g2.Registry{
		Pending: &g2.Pending{
			Until: pendingUntil,
			Environments: []*g2.PendingEnvironment{
				{OS: "linux", Arch: "amd64", From: "v2.0.0", Commands: []string{"gh"}},
				{OS: "linux", Arch: "arm64", Variants: map[string]string{"libc": "musl"}, From: "v2.0.0", Commands: []string{"gh"}},
				// Added already, and left in the list: what was added is what there is.
				{OS: "darwin", Arch: "arm64", From: "v2.0.0", Commands: []string{"gh"}},
			},
		},
		Assets: []*g2.Asset{
			{OS: "darwin", Arch: "arm64", Type: "github_release", Asset: "gh.zip", Checksum: "aaa", ChecksumAlgorithm: "sha256"},
		},
	}
}

func lockRegistry() *lockfile.Registry {
	return &lockfile.Registry{Type: "github_content", RepoOwner: "aquaproj", RepoName: "aqua-registry-g2"}
}

// An environment the registry is waiting for becomes an entry that says so until
// Pending.Until, with the commands and nothing to install from.
func TestClient_LockPackages_pending(t *testing.T) {
	t.Parallel()
	c := g2.New(nil, nil, "", "")
	g2.SetNow(c, func() time.Time { return at(t, "2026-12-12T00:00:00Z") })
	got := c.LockPackages(pendingRegistry(), "cli/cli", "v2.1.0")
	want := []*lockfile.Package{
		{
			Name: "cli/cli", Version: "v2.1.0", Registry: lockRegistry(),
			OS: "darwin", Arch: "arm64", Type: "github_release", Asset: "gh.zip", Checksum: "aaa", ChecksumAlgorithm: "sha256",
		},
		{
			Name: "cli/cli", Version: "v2.1.0", Registry: lockRegistry(),
			OS: "linux", Arch: "amd64", PendingUntil: pendingUntil,
			Files: []*lockfile.File{{Name: "gh"}},
		},
		{
			Name: "cli/cli", Version: "v2.1.0", Registry: lockRegistry(),
			OS: "linux", Arch: "arm64", Variants: map[string]string{"libc": "musl"}, PendingUntil: pendingUntil,
			Files: []*lockfile.File{{Name: "gh"}},
		},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("the entries are wrong (-want +got):\n%s", diff)
	}
	entry := got[1].Entry()
	if entry.PendingUntil != pendingUntil || !entry.IsPending() {
		t.Errorf("the entry doesn't say it is pending: %+v", entry)
	}
	if diff := cmp.Diff([]string{"gh"}, entry.Commands); diff != "" {
		t.Errorf("the commands are wrong (-want +got):\n%s", diff)
	}
}

// Once Pending.Until has passed, the environments left are ones the registry gave up on,
// and they get no entry. An Until that can't be read counts as passed.
func TestClient_LockPackages_pendingExpired(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		now   string
		until string
	}{
		"passed":     {now: pendingUntil, until: pendingUntil},
		"unreadable": {now: "2026-12-12T00:00:00Z", until: "next week"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := g2.New(nil, nil, "", "")
			g2.SetNow(c, func() time.Time { return at(t, tc.now) })
			reg := pendingRegistry()
			reg.Pending.Until = tc.until
			got := c.LockPackages(reg, "cli/cli", "v2.1.0")
			if len(got) != 1 || got[0].IsPending() {
				t.Errorf("got %d entries, want the one asset alone", len(got))
			}
		})
	}
}

// NewRegistry writes no asset for a pending entry.
func TestNewRegistry_pending(t *testing.T) {
	t.Parallel()
	c := g2.New(nil, nil, "", "")
	g2.SetNow(c, func() time.Time { return at(t, "2026-12-12T00:00:00Z") })
	reg := g2.NewRegistry(c.LockPackages(pendingRegistry(), "cli/cli", "v2.1.0"))
	if len(reg.Assets) != 1 || reg.Assets[0].OS != "darwin" {
		t.Errorf("got %d assets, want darwin's alone", len(reg.Assets))
	}
}

const pendingFile = `{"pending":{"until":"` + pendingUntil + `","environments":[{"os":"linux","arch":"amd64","from":"v2.0.0","commands":["gh"]}]},
"assets":[{"os":"darwin","arch":"arm64","type":"github_release","checksum":"aaa","checksum_algorithm":"sha256"}]}`

// cachePending caches pendingFile as fetched at fetched, and returns a client reading the
// cache and the downloader it fetches with.
func cachePending(t *testing.T, fetched time.Time) (*g2.Client, *fakeDownloader) {
	t.Helper()
	cache := g2.NewCache(&config.Param{CacheDir: t.TempDir()})
	path := cache.Path("aquaproj", "aqua-registry-g2", "cli/cli", "v2.1.0")
	if err := cache.Write(path, []byte(pendingFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, fetched, fetched); err != nil {
		t.Fatal(err)
	}
	dl := &fakeDownloader{content: pendingFile}
	return g2.New(dl, cache, "", ""), dl
}

// The lock update command fetches a cached registry.json with pending environments again
// until a day after Pending.Until, whether Until has passed or not, and uses the cache
// after that.
func TestClient_Resolve_pendingCache(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		fetched string
		calls   int
	}{
		"before until":                {fetched: "2026-12-12T00:00:00Z", calls: 1},
		"after until, within the day": {fetched: "2026-12-14T10:00:00Z", calls: 1},
		"a day after until":           {fetched: "2026-12-14T23:42:00Z", calls: 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, dl := cachePending(t, at(t, tc.fetched))
			if _, err := c.Resolve(t.Context(), discardLogger(), &aqua.Package{Name: "cli/cli", Version: "v2.1.0"}, nil); err != nil {
				t.Fatal(err)
			}
			if dl.calls != tc.calls {
				t.Errorf("downloaded %d times, want %d", dl.calls, tc.calls)
			}
		})
	}
}

// Install and exec use any cached copy, and RefreshDefinitions none.
func TestClient_Definitions_pendingCache(t *testing.T) {
	t.Parallel()
	c, dl := cachePending(t, at(t, "2026-12-12T00:00:00Z"))
	if _, err := c.Definitions(t.Context(), discardLogger(), &aqua.Package{Name: "cli/cli", Version: "v2.1.0"}, nil); err != nil {
		t.Fatal(err)
	}
	if dl.calls != 0 {
		t.Errorf("Definitions downloaded %d times, want 0", dl.calls)
	}
	if _, err := c.RefreshDefinitions(t.Context(), discardLogger(), &aqua.Package{Name: "cli/cli", Version: "v2.1.0"}, nil); err != nil {
		t.Fatal(err)
	}
	if dl.calls != 1 {
		t.Errorf("RefreshDefinitions downloaded %d times, want 1", dl.calls)
	}
}
