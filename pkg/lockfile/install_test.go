package lockfile_test

import (
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/lockfile"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
	"github.com/google/go-cmp/cmp"
)

func TestLockFile_Find(t *testing.T) {
	t.Parallel()
	lf := &lockfile.LockFile{
		Packages: []*lockfile.Entry{
			{Name: "cli/cli", Version: "v2.1.0", OS: "darwin", Arch: "arm64", Checksum: "darwin-arm64"},
			{Name: "cli/cli", Version: "v2.1.0", OS: "linux", Arch: "amd64", Checksum: "linux-amd64"},
			{Name: "cli/cli", Version: "v2.1.0", OS: "linux", Arch: "amd64", Checksum: "linux-amd64-musl", Variants: map[string]string{"libc": "musl"}},
			{Name: "cli/cli", Version: "v2.0.0", OS: "darwin", Arch: "arm64", Checksum: "old"},
			{Name: "cli/cli", Version: "v2.1.0", OS: "linux", Arch: "amd64", Checksum: "unknown-variant", Variants: map[string]string{"distro": "alpine"}},
		},
	}
	tests := []struct {
		name string
		rt   *runtime.Runtime
		want string
	}{
		{
			name: "os and arch",
			rt:   &runtime.Runtime{GOOS: "darwin", GOARCH: "arm64"},
			want: "darwin-arm64",
		},
		{
			// The entry constraining libc wins over the one constraining nothing.
			name: "the most specific variant",
			rt:   &runtime.Runtime{GOOS: "linux", GOARCH: "amd64", LibC: "musl"},
			want: "linux-amd64-musl",
		},
		{
			// The unconstrained entry is the fallback, not something the musl entry
			// shadows.
			name: "a variant that doesn't apply",
			rt:   &runtime.Runtime{GOOS: "linux", GOARCH: "amd64", LibC: "glibc"},
			want: "linux-amd64",
		},
		{
			name: "no entry for the environment",
			rt:   &runtime.Runtime{GOOS: "windows", GOARCH: "amd64"},
			want: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := lf.Find(newKey(t, "cli/cli", "v2.1.0", nil), tt.rt)
			if tt.want == "" {
				if got != nil {
					t.Fatalf("got %+v, want nothing", got)
				}
				return
			}
			if got == nil {
				t.Fatal("no entry was found")
			}
			if got.Checksum != tt.want {
				t.Errorf("got %q, want %q", got.Checksum, tt.want)
			}
		})
	}
}

// A variant key aqua doesn't evaluate can't be shown to hold, so the entry must not be
// installed on the strength of the keys that do.
// A release publishing a glibc and a musl build has an entry for each and none constraining
// nothing. A machine that is neither, or whose libc can't be told, gets the static build.
func TestLockFile_Find_static(t *testing.T) {
	t.Parallel()
	lf := &lockfile.LockFile{
		Packages: []*lockfile.Entry{
			{Name: "foo/foo", Version: "v1.0.0", OS: "linux", Arch: "amd64", Checksum: "gnu", LinkedLibc: "glibc", Variants: map[string]string{"libc": "glibc"}},
			{Name: "foo/foo", Version: "v1.0.0", OS: "linux", Arch: "amd64", Checksum: "musl", LinkedLibc: "static", Variants: map[string]string{"libc": "musl"}},
			{Name: "foo/foo", Version: "v1.0.0", OS: "linux", Arch: "arm64", Checksum: "gnu", LinkedLibc: "glibc", Variants: map[string]string{"libc": "glibc"}},
			{Name: "foo/foo", Version: "v1.0.0", OS: "linux", Arch: "arm64", Checksum: "musl", LinkedLibc: "musl", Variants: map[string]string{"libc": "musl"}},
		},
	}
	for _, tc := range []struct {
		name string
		rt   *runtime.Runtime
		want string
	}{
		{name: "glibc", rt: &runtime.Runtime{GOOS: "linux", GOARCH: "amd64", LibC: "glibc"}, want: "gnu"},
		{name: "musl", rt: &runtime.Runtime{GOOS: "linux", GOARCH: "amd64", LibC: "musl"}, want: "musl"},
		{name: "unknown libc", rt: &runtime.Runtime{GOOS: "linux", GOARCH: "amd64"}, want: "musl"},
		// Neither build of arm64 is static, so nothing runs on a machine that is neither.
		{name: "no static build", rt: &runtime.Runtime{GOOS: "linux", GOARCH: "arm64"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := lf.Find(newKey(t, "foo/foo", "v1.0.0", nil), tc.rt)
			asset := ""
			if got != nil {
				asset = got.Checksum
			}
			if asset != tc.want {
				t.Errorf("got %q, want %q", asset, tc.want)
			}
		})
	}
}

func TestLockFile_Find_unsupportedVariantKey(t *testing.T) {
	t.Parallel()
	lf := &lockfile.LockFile{
		Packages: []*lockfile.Entry{
			{Name: "foo/foo", Version: "v1.0.0", OS: "linux", Arch: "amd64", Variants: map[string]string{"distro": "alpine"}},
		},
	}
	if got := lf.Find(newKey(t, "foo/foo", "v1.0.0", nil), &runtime.Runtime{GOOS: "linux", GOARCH: "amd64"}); got != nil {
		t.Errorf("got %+v, want nothing", got)
	}
}

func TestPackage_PackageInfo(t *testing.T) {
	t.Parallel()
	pkg := &lockfile.Package{
		Name:      "cli/cli",
		Version:   "v2.1.0",
		OS:        "darwin",
		Arch:      "arm64",
		Type:      "github_release",
		RepoOwner: "cli",
		RepoName:  "cli",
		Asset:     "gh_2.1.0_macOS_arm64.zip",
		Format:    "zip",
		Files:     []*lockfile.File{{Name: "gh", Src: "gh_2.1.0_macOS_arm64/bin/gh"}},
	}
	got := pkg.PackageInfo()
	if got.Asset != pkg.Asset {
		t.Errorf("Asset is %q, want %q", got.Asset, pkg.Asset)
	}
	if diff := cmp.Diff([]string{"gh"}, []string{got.Files[0].Name}); diff != "" {
		t.Errorf("the files are wrong (-want +got):\n%s", diff)
	}
	// The name is already final, so nothing may append to it.
	if got.GetAppendExt() {
		t.Error("append_ext must be off")
	}
	if got.CompleteWindowsExt == nil || *got.CompleteWindowsExt {
		t.Error("complete_windows_ext must be off")
	}
}

func TestPackage_NeedsChecksum(t *testing.T) {
	t.Parallel()
	tests := map[string]bool{
		"github_release": true,
		"github_content": true,
		"github_archive": true,
		"http":           true,
		"go_build":       true,
		// go_install and cargo build through another tool, and aqua downloads
		// nothing it could check.
		"go_install": false,
		"cargo":      false,
	}
	for typ, want := range tests {
		t.Run(typ, func(t *testing.T) {
			t.Parallel()
			if got := (&lockfile.Package{Type: typ}).NeedsChecksum(); got != want {
				t.Errorf("NeedsChecksum is %v, want %v", got, want)
			}
		})
	}
}

// Installing from the lock file reads the instance the release is on, which is the
// difference between downloading from codeberg.org and downloading from github.com.
func TestPackage_PackageInfo_instance(t *testing.T) {
	t.Parallel()
	p := &lockfile.Package{
		Name:      "codeberg.org/mergiraf/mergiraf",
		Version:   "v0.20.0",
		Type:      "forgejo_release",
		Host:      "codeberg.org",
		RepoOwner: "mergiraf",
		RepoName:  "mergiraf",
		Asset:     "mergiraf_x86_64-unknown-linux-gnu.tar.gz",
	}
	if pkgInfo := p.PackageInfo(); pkgInfo.Host != "codeberg.org" {
		t.Fatalf("Host is %q, want the instance the release is on", pkgInfo.Host)
	}
}

// An entry running the amd64 build under emulation says so as a definition too.
func TestPackage_PackageInfo_emulation(t *testing.T) {
	t.Parallel()
	for _, p := range []*lockfile.Package{
		{Name: "o/r", OS: "darwin", Arch: "arm64", Type: "github_release", Asset: "r_darwin_amd64.tar.gz", Rosetta2: true},
		{Name: "o/r", OS: "windows", Arch: "arm64", Type: "github_release", Asset: "r_windows_amd64.zip", WindowsARMEmulation: true},
	} {
		info := p.PackageInfo()
		if info.Rosetta2 != p.Rosetta2 || info.WindowsARMEmulation != p.WindowsARMEmulation {
			t.Errorf("%s/%s: got rosetta2=%v windows_arm_emulation=%v", p.OS, p.Arch, info.Rosetta2, info.WindowsARMEmulation)
		}
	}
}

// An entry the registry has no build for yet is found only when no other entry can be
// installed: a static build that is there beats a glibc one that isn't yet.
func TestLockFile_Find_pending(t *testing.T) {
	t.Parallel()
	glibc := &lockfile.Entry{Name: "a/b", Version: "v1", OS: "linux", Arch: "amd64", Variants: map[string]string{"libc": "glibc"}, PendingUntil: "2026-12-13T00:00:00Z"}
	static := &lockfile.Entry{Name: "a/b", Version: "v1", OS: "linux", Arch: "amd64", Variants: map[string]string{"libc": "musl"}, LinkedLibc: "static", Checksum: "x"}
	rt := &runtime.Runtime{GOOS: "linux", GOARCH: "amd64", LibC: "glibc"}

	lf := &lockfile.LockFile{Packages: []*lockfile.Entry{glibc, static}}
	if got := lf.Find(newKey(t, "a/b", "v1", nil), rt); got != static {
		t.Errorf("got %+v, want the static build", got)
	}
	lf = &lockfile.LockFile{Packages: []*lockfile.Entry{glibc}}
	if got := lf.Find(newKey(t, "a/b", "v1", nil), rt); got != glibc {
		t.Errorf("got %+v, want the pending entry", got)
	}
	matching := &lockfile.Entry{Name: "a/b", Version: "v1", OS: "linux", Arch: "amd64", Variants: map[string]string{"libc": "glibc"}, Checksum: "y"}
	lf = &lockfile.LockFile{Packages: []*lockfile.Entry{glibc, matching}}
	if got := lf.Find(newKey(t, "a/b", "v1", nil), rt); got != matching {
		t.Errorf("got %+v, want the entry that isn't pending", got)
	}
}
