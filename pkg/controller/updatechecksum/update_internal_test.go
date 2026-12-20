package updatechecksum

import (
	"strings"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/checksum"
	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
)

func newGitHubReleasePkg(t *testing.T, owner, repoName, version, asset string, rt *runtime.Runtime) (*config.Package, string) {
	t.Helper()
	pkg := &config.Package{
		Package: &aqua.Package{
			Name:    owner + "/" + repoName,
			Version: version,
		},
		PackageInfo: &registry.PackageInfo{
			Type:      "github_release",
			RepoOwner: owner,
			RepoName:  repoName,
			Asset:     asset,
		},
	}
	id, err := pkg.ChecksumID(rt)
	if err != nil {
		t.Fatalf("ChecksumID: %v", err)
	}
	return pkg, id
}

func TestAllChecksumsCached(t *testing.T) { //nolint:funlen
	t.Parallel()
	rtLinux := &runtime.Runtime{GOOS: "linux", GOARCH: "amd64"}
	rtDarwin := &runtime.Runtime{GOOS: "darwin", GOARCH: "arm64"}

	pkgLinux, idLinux := newGitHubReleasePkg(t, "cli", "cli", "v2.17.0", "gh_linux_amd64.tar.gz", rtLinux)
	pkgDarwin, idDarwin := newGitHubReleasePkg(t, "cli", "cli", "v2.17.0", "gh_darwin_arm64.tar.gz", rtDarwin)

	pkgs := map[string]*config.Package{
		runtimeKey(rtLinux):  pkgLinux,
		runtimeKey(rtDarwin): pkgDarwin,
	}
	rts := []*runtime.Runtime{rtLinux, rtDarwin}

	const algo = "sha256"
	mkSum := func(id string) *checksum.Checksum {
		return &checksum.Checksum{ID: id, Checksum: "x", Algorithm: algo}
	}

	t.Run("empty rts is vacuously true", func(t *testing.T) {
		t.Parallel()
		if !allChecksumsCached(checksum.New(), pkgs, nil) {
			t.Fatal("want true for empty rts")
		}
	})

	t.Run("all cached", func(t *testing.T) {
		t.Parallel()
		c := checksum.New()
		c.Set(idLinux, mkSum(idLinux))
		c.Set(idDarwin, mkSum(idDarwin))
		if !allChecksumsCached(c, pkgs, rts) {
			t.Fatal("want true when every runtime checksum is present")
		}
	})

	t.Run("none cached", func(t *testing.T) {
		t.Parallel()
		if allChecksumsCached(checksum.New(), pkgs, rts) {
			t.Fatal("want false when no runtime checksum is present")
		}
	})

	t.Run("partial cached returns false", func(t *testing.T) {
		t.Parallel()
		c := checksum.New()
		c.Set(idLinux, mkSum(idLinux))
		// darwin missing
		if allChecksumsCached(c, pkgs, rts) {
			t.Fatal("want false when one runtime checksum is missing")
		}
	})

	t.Run("runtime missing from pkgs is skipped", func(t *testing.T) {
		t.Parallel()
		rtWindows := &runtime.Runtime{GOOS: "windows", GOARCH: "amd64"}
		c := checksum.New()
		c.Set(idLinux, mkSum(idLinux))
		c.Set(idDarwin, mkSum(idDarwin))
		// rtWindows has no entry in pkgs (e.g. cargo/go_install filtered by getPkgs);
		// it must not cause false.
		if !allChecksumsCached(c, pkgs, []*runtime.Runtime{rtLinux, rtDarwin, rtWindows}) {
			t.Fatal("runtime missing from pkgs should be skipped, not counted as missing")
		}
	})
}

// An asset on a GitLab instance can be named by the path its release link was created
// with, while the checksum file names the file. The checksum has to be recorded under the
// asset, because that is what installing it then looks for.
func TestController_getChecksumsFromChecksumFile_nestedAsset(t *testing.T) {
	t.Parallel()
	rt := &runtime.Runtime{GOOS: "linux", GOARCH: "amd64"}
	pkg := &config.Package{
		Package: &aqua.Package{
			Name:    "gitlab.com/ns/proj",
			Version: "v1.0.0",
		},
		PackageInfo: &registry.PackageInfo{
			Type:      "gitlab_release",
			RepoOwner: "ns",
			RepoName:  "proj",
			Asset:     "binaries/tool-{{.OS}}-{{.Arch}}",
			Format:    "raw",
			Checksum: &registry.Checksum{
				Type:      "gitlab_release",
				Asset:     "checksums.txt",
				Algorithm: "sha256",
			},
		},
	}
	assetName, err := pkg.RenderAsset(rt)
	if err != nil {
		t.Fatalf("RenderAsset: %v", err)
	}
	if assetName != "binaries/tool-linux-amd64" {
		t.Fatalf("the asset is %q", assetName)
	}
	wantID, err := pkg.ChecksumID(rt)
	if err != nil {
		t.Fatalf("ChecksumID: %v", err)
	}

	c := &Controller{}
	const want = "89f744a88dad0e73866d06e79afccd5476152770c70101361566b234b0722101"
	cs, err := c.getChecksumsFromChecksumFile(pkg,
		map[string]struct{}{assetName: {}}, wantID, assetName,
		want+"  tool-linux-amd64\n"+
			"1182217e827a44e22df22be4b95e5392f52530eaed52da5195b5f026d06f41f4  tool-darwin-arm64\n")
	if err != nil {
		t.Fatalf("getChecksumsFromChecksumFile: %v", err)
	}
	if len(cs) != 1 {
		t.Fatalf("wanted one checksum, got %d", len(cs))
	}
	if cs[0].ID != wantID {
		t.Fatalf("wanted the checksum to be recorded as %q, got %q", wantID, cs[0].ID)
	}
	if cs[0].Checksum != want {
		t.Fatalf("wanted %q, got %q", want, cs[0].Checksum)
	}
}

// A checksum file's checksums are recorded only once each looked up for the package's
// assets is a hex digest of the algorithm's length. Lines no asset is looked up on can
// hold anything.
func TestController_getChecksumsFromChecksumFile_validate(t *testing.T) { //nolint:funlen
	t.Parallel()
	rt := &runtime.Runtime{GOOS: "linux", GOARCH: "amd64"}
	sha256Sum := strings.Repeat("a", 64)
	sha512Sum := strings.Repeat("b", 128)
	const (
		linuxAsset  = "tool-linux-amd64.tar.gz"
		darwinAsset = "tool-darwin-arm64.tar.gz"
	)
	assetNames := map[string]struct{}{linuxAsset: {}, darwinAsset: {}}
	data := []struct {
		name       string
		fileFormat string
		content    string
		want       int
		errMsg     string
	}{
		{
			name:    "default format",
			content: "SHA256 hashes:\n" + sha256Sum + "  " + linuxAsset + "\n" + sha256Sum + "  " + darwinAsset + "\nbroken  other.tar.gz\n",
			want:    2,
		},
		{
			name:    "default format: the value of another runtime's asset isn't hex",
			content: sha256Sum + "  " + linuxAsset + "\n<html>  " + darwinAsset + "\n",
			errMsg:  "isn't a hex digest",
		},
		{
			name:    "default format: the length doesn't match the algorithm",
			content: sha512Sum + "  " + linuxAsset + "\n",
			errMsg:  "length doesn't match the algorithm",
		},
		{
			name:       "raw",
			fileFormat: "raw",
			content:    sha256Sum,
			want:       1,
		},
		{
			name:       "raw: not hex",
			fileFormat: "raw",
			content:    sha256Sum + "  " + linuxAsset,
			errMsg:     "isn't a hex digest",
		},
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			pkg, checksumID := newGitHubReleasePkg(t, "owner", "tool", "v1.0.0", "tool-{{.OS}}-{{.Arch}}.tar.gz", rt)
			pkg.PackageInfo.Checksum = &registry.Checksum{
				Type:       "github_release",
				Asset:      "checksums.txt",
				Algorithm:  "sha256",
				FileFormat: d.fileFormat,
			}
			c := &Controller{}
			cs, err := c.getChecksumsFromChecksumFile(pkg, assetNames, checksumID, linuxAsset, d.content)
			if d.errMsg != "" {
				if err == nil {
					t.Fatalf("wanted an error, got %d checksums", len(cs))
				}
				if !strings.Contains(err.Error(), d.errMsg) {
					t.Fatalf("wanted an error with %q, got %v", d.errMsg, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(cs) != d.want {
				t.Fatalf("wanted %d checksums, got %d", d.want, len(cs))
			}
		})
	}
}
