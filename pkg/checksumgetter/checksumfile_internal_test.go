package checksumgetter

import (
	"strings"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
)

// A checksum a checksum file gives is recorded only once it is a hex digest of the
// algorithm's length, whatever the file format.
func TestGetter_getChecksumsFromChecksumFile_validate(t *testing.T) { //nolint:funlen
	t.Parallel()
	sha256Sum := strings.Repeat("a", 64)
	sha512Sum := strings.Repeat("b", 128)
	const (
		asset  = "tool-linux-amd64.tar.gz"
		id     = "id-linux-amd64"
		fileID = "checksums.txt"
	)
	data := []struct {
		name       string
		chk        *registry.Checksum
		assetNames assetIDs
		content    string
		want       string
		errMsg     string
	}{
		{
			name:       "default format",
			chk:        &registry.Checksum{Algorithm: "sha256"},
			assetNames: assetIDs{asset: {{id: id, fileID: fileID}}},
			content:    sha256Sum + "  " + asset + "\n",
			want:       sha256Sum,
		},
		{
			name:       "default format: not hex",
			chk:        &registry.Checksum{Algorithm: "sha256"},
			assetNames: assetIDs{asset: {{id: id, fileID: fileID}}},
			content:    "<html>  " + asset + "\n",
			errMsg:     "isn't a hex digest",
		},
		{
			name:       "default format: the length doesn't match the algorithm",
			chk:        &registry.Checksum{Algorithm: "sha256"},
			assetNames: assetIDs{asset: {{id: id, fileID: fileID}}},
			content:    sha512Sum + "  " + asset + "\n",
			errMsg:     "length doesn't match the algorithm",
		},
		{
			name:       "default format: a line no asset is looked up on isn't checked",
			chk:        &registry.Checksum{Algorithm: "sha256"},
			assetNames: assetIDs{asset: {{id: id, fileID: fileID}}},
			content:    "SHA256 hashes:\n" + sha256Sum + "  " + asset + "\n",
			want:       sha256Sum,
		},
		{
			name: "default format: a line for another environment's checksum file isn't checked",
			chk:  &registry.Checksum{Algorithm: "sha256"},
			assetNames: assetIDs{
				asset:                      {{id: id, fileID: fileID}},
				"tool-darwin-arm64.tar.gz": {{id: "id-darwin-arm64", fileID: "darwin-checksums.txt"}},
			},
			content: sha256Sum + "  " + asset + "\nbroken  tool-darwin-arm64.tar.gz\n",
			want:    sha256Sum,
		},
		{
			// Another environment reading the same file is checked too, whether or
			// not its checksum is recorded already.
			name: "default format: a line for another environment reading the file is checked",
			chk:  &registry.Checksum{Algorithm: "sha256"},
			assetNames: assetIDs{
				asset:                      {{id: id, fileID: fileID}},
				"tool-darwin-arm64.tar.gz": {{id: "id-darwin-arm64", fileID: fileID}},
			},
			content: sha256Sum + "  " + asset + "\nbroken  tool-darwin-arm64.tar.gz\n",
			errMsg:  "isn't a hex digest",
		},
		{
			name:       "raw",
			chk:        &registry.Checksum{Algorithm: "sha256", FileFormat: "raw"},
			assetNames: assetIDs{asset: {{id: id, fileID: fileID}}},
			content:    sha256Sum,
			want:       sha256Sum,
		},
		{
			name:       "raw: not hex",
			chk:        &registry.Checksum{Algorithm: "sha256", FileFormat: "raw"},
			assetNames: assetIDs{asset: {{id: id, fileID: fileID}}},
			content:    sha256Sum + "  " + asset,
			errMsg:     "isn't a hex digest",
		},
		{
			name: "regexp: the capture is too broad",
			chk: &registry.Checksum{
				Algorithm:  "sha256",
				FileFormat: "regexp",
				Pattern: &registry.ChecksumPattern{
					Checksum: `^(.+)$`,
					File:     `^\S+\s+(\S+)$`,
				},
			},
			assetNames: assetIDs{asset: {{id: id, fileID: fileID}}},
			content:    sha256Sum + "  " + asset,
			errMsg:     "isn't a hex digest",
		},
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			pkg := &config.Package{
				Package:     &aqua.Package{Name: "foo/tool", Version: "v1.0.0"},
				PackageInfo: &registry.PackageInfo{Type: "github_release", Checksum: d.chk},
			}
			g := &Getter{}
			cs, err := g.getChecksumsFromChecksumFile(pkg, d.assetNames, id, fileID, asset, d.content)
			if d.errMsg != "" {
				if err == nil {
					t.Fatalf("wanted an error, got %+v", cs)
				}
				if !strings.Contains(err.Error(), d.errMsg) {
					t.Fatalf("wanted an error with %q, got %v", d.errMsg, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(cs) != 1 || cs[0].ID != id || cs[0].Checksum != d.want {
				t.Fatalf("wanted one checksum %q for %q, got %+v", d.want, id, cs)
			}
		})
	}
}
