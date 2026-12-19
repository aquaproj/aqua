package unarchive_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/download"
	"github.com/aquaproj/aqua/v2/pkg/osexec"
	"github.com/aquaproj/aqua/v2/pkg/unarchive"
	"github.com/mholt/archives"
)

func TestIsUnarchived(t *testing.T) {
	t.Parallel()
	data := []struct {
		title       string
		archiveType string
		assetName   string
		exp         bool
	}{
		{
			title:     "tar.gz",
			assetName: "foo.tar.gz",
			exp:       false,
		},
		{
			title:     "archive is empty and assetName has no extension",
			assetName: "foo",
			exp:       true,
		},
		{
			title:       "archiveType is raw",
			assetName:   "foo-v3.0.0",
			archiveType: "raw",
			exp:         true,
		},
		{
			title:       "archiveType is set and isn't raw",
			assetName:   "foo",
			archiveType: "tar.gz",
			exp:         false,
		},
		{
			title:     ".exe is raw",
			assetName: "foo.exe",
			exp:       true,
		},
		{
			title:     ".dmg",
			assetName: "foo.dmg",
			exp:       false,
		},
	}
	for _, d := range data {
		t.Run(d.title, func(t *testing.T) {
			t.Parallel()
			f := unarchive.IsUnarchived(d.archiveType, d.assetName)
			if f != d.exp {
				t.Fatalf("wanted %v, got %v", d.exp, f)
			}
		})
	}
}

type tarEntry struct {
	hdr     *tar.Header
	payload []byte
}

// buildTarGz builds a gzip-compressed tar archive from the given entries. When
// an entry has a payload, its header Size is set from the payload length.
func buildTarGz(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for _, e := range entries {
		e.hdr.Size = int64(len(e.payload))
		if err := tw.WriteHeader(e.hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(e.payload); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestUnarchiver_Unarchive_symlinkTraversal verifies that an archive cannot use
// a symlink pointing outside the extraction directory followed by a regular file
// entry at the same path to write outside the destination.
// See https://github.com/aquaproj/aqua/security/advisories/GHSA-mf5c-hw34-4hpp
func TestUnarchiver_Unarchive_symlinkTraversal(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	logger := slog.New(slog.DiscardHandler)

	dest := t.TempDir()
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "outside-target")
	if err := os.WriteFile(outside, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}

	// A symlink "pwn" -> outside target, then a regular file "pwn" whose write
	// would follow the planted symlink.
	archive := buildTarGz(
		t,
		tarEntry{hdr: &tar.Header{Name: "pwn", Typeflag: tar.TypeSymlink, Linkname: outside, Mode: 0o777}},
		tarEntry{hdr: &tar.Header{Name: "pwn", Typeflag: tar.TypeReg, Mode: 0o644}, payload: []byte("PWNED_BY_AQUA_SYMLINK_TRAVERSAL")},
	)

	src := &unarchive.File{
		Filename: "malicious.tar.gz",
		Body:     download.NewDownloadedFile(io.NopCloser(bytes.NewReader(archive)), nil),
	}
	if err := unarchive.New(nil).Unarchive(ctx, logger, src, dest); err == nil {
		t.Fatal("an error must be returned for a regular file that follows a symlink escaping the extraction directory")
	}

	got, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "original" {
		t.Fatalf("the outside file was modified through a symlink: %q", got)
	}
}

// TestUnarchiver_Unarchive_symlinkDirTraversal verifies that a regular file
// whose path descends through a symlink pointing outside the extraction
// directory cannot be written outside it. This is the multi-entry variant of
// the traversal: "pwn" -> outside dir, then "pwn/file".
// See https://github.com/aquaproj/aqua/security/advisories/GHSA-mf5c-hw34-4hpp
func TestUnarchiver_Unarchive_symlinkDirTraversal(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	logger := slog.New(slog.DiscardHandler)

	dest := t.TempDir()
	outsideDir := t.TempDir()

	// A symlink "pwn" -> outside dir, then a regular file "pwn/file" whose write
	// would descend through the planted symlink.
	archive := buildTarGz(
		t,
		tarEntry{hdr: &tar.Header{Name: "pwn", Typeflag: tar.TypeSymlink, Linkname: outsideDir, Mode: 0o777}},
		tarEntry{hdr: &tar.Header{Name: "pwn/file", Typeflag: tar.TypeReg, Mode: 0o644}, payload: []byte("PWNED_BY_AQUA_SYMLINK_DIR_TRAVERSAL")},
	)

	src := &unarchive.File{
		Filename: "malicious.tar.gz",
		Body:     download.NewDownloadedFile(io.NopCloser(bytes.NewReader(archive)), nil),
	}
	if err := unarchive.New(nil).Unarchive(ctx, logger, src, dest); err == nil {
		t.Fatal("an error must be returned for a file escaping via a symlinked directory")
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "file")); !os.IsNotExist(err) {
		t.Fatalf("a file was written outside dest through a symlinked directory: %v", err)
	}
}

// TestUnarchiver_Unarchive_danglingSymlinkTraversal verifies that a symlink
// whose target does not exist yet, followed by a regular file at the same path,
// cannot create a file outside the extraction directory. filepath.EvalSymlinks
// fails on such a dangling link, so the escape guard must not rely on the final
// target already existing.
// See https://github.com/aquaproj/aqua/security/advisories/GHSA-mf5c-hw34-4hpp
func TestUnarchiver_Unarchive_danglingSymlinkTraversal(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	logger := slog.New(slog.DiscardHandler)

	dest := t.TempDir()
	outsideDir := t.TempDir()
	// The target intentionally does not exist yet.
	outside := filepath.Join(outsideDir, "created-outside-target")

	// A symlink "pwn" -> not-yet-existing outside target, then a regular file
	// "pwn" whose O_CREATE write would follow the dangling symlink.
	archive := buildTarGz(
		t,
		tarEntry{hdr: &tar.Header{Name: "pwn", Typeflag: tar.TypeSymlink, Linkname: outside, Mode: 0o777}},
		tarEntry{hdr: &tar.Header{Name: "pwn", Typeflag: tar.TypeReg, Mode: 0o644}, payload: []byte("PWNED_BY_AQUA_DANGLING_SYMLINK")},
	)

	src := &unarchive.File{
		Filename: "malicious.tar.gz",
		Body:     download.NewDownloadedFile(io.NopCloser(bytes.NewReader(archive)), nil),
	}
	if err := unarchive.New(nil).Unarchive(ctx, logger, src, dest); err == nil {
		t.Fatal("an error must be returned for a regular file that follows a dangling symlink escaping the extraction directory")
	}
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatalf("a file was created outside dest through a dangling symlink: %v", err)
	}
}

// TestUnarchiver_Unarchive_symlinkOutsideAllowed verifies that a symlink whose
// target points outside the extraction directory is created successfully when
// no later entry follows it to write outside. Such symlinks are common in
// legitimate archives such as root filesystem images (e.g. "var/run -> /run"),
// so extraction must not fail on their mere presence.
func TestUnarchiver_Unarchive_symlinkOutsideAllowed(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	logger := slog.New(slog.DiscardHandler)

	dest := t.TempDir()

	// An absolute symlink escaping dest (mirroring a rootfs "var/run -> /run")
	// followed by a normal file that must still be extracted.
	archive := buildTarGz(
		t,
		tarEntry{hdr: &tar.Header{Name: "var/run", Typeflag: tar.TypeSymlink, Linkname: "/run", Mode: 0o777}},
		tarEntry{hdr: &tar.Header{Name: "bin/tool", Typeflag: tar.TypeReg, Mode: 0o755}, payload: []byte("hello")},
	)

	src := &unarchive.File{
		Filename: "rootfs.tar.gz",
		Body:     download.NewDownloadedFile(io.NopCloser(bytes.NewReader(archive)), nil),
	}
	if err := unarchive.New(nil).Unarchive(ctx, logger, src, dest); err != nil {
		t.Fatalf("extraction must succeed for a benign escaping symlink: %v", err)
	}

	target, err := os.Readlink(filepath.Join(dest, "var/run"))
	if err != nil {
		t.Fatalf("the escaping symlink must be created: %v", err)
	}
	// os.Symlink converts the slashes of the target to backslashes on Windows.
	if exp := filepath.FromSlash("/run"); target != exp {
		t.Fatalf("unexpected symlink target: %q, want %q", target, exp)
	}
	got, err := os.ReadFile(filepath.Join(dest, "bin/tool"))
	if err != nil {
		t.Fatalf("the regular file must be extracted: %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("unexpected file content: %q", got)
	}
}

// TestUnarchiver_Unarchive_rootEntry verifies that an archive whose first entry
// is the root directory "./" (as produced by e.g. crate-ci/typos releases)
// extracts successfully. Its dstPath equals dest, so its parent is legitimately
// outside dest and must not be treated as an escape.
func TestUnarchiver_Unarchive_rootEntry(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	logger := slog.New(slog.DiscardHandler)

	dest := t.TempDir()

	archive := buildTarGz(
		t,
		tarEntry{hdr: &tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0o755}},
		tarEntry{hdr: &tar.Header{Name: "./tool", Typeflag: tar.TypeReg, Mode: 0o755}, payload: []byte("hello")},
	)

	src := &unarchive.File{
		Filename: "tool.tar.gz",
		Body:     download.NewDownloadedFile(io.NopCloser(bytes.NewReader(archive)), nil),
	}
	if err := unarchive.New(nil).Unarchive(ctx, logger, src, dest); err != nil {
		t.Fatalf("extraction must succeed for an archive with a \"./\" root entry: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dest, "tool"))
	if err != nil {
		t.Fatalf("the regular file must be extracted: %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("unexpected file content: %q", got)
	}
}

// TestUnarchiver_Unarchive_pathTraversal verifies that an archive entry whose
// path contains ".." cannot write outside the extraction directory.
// See https://github.com/aquaproj/aqua/security/advisories/GHSA-mf5c-hw34-4hpp
func TestUnarchiver_Unarchive_pathTraversal(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	logger := slog.New(slog.DiscardHandler)

	parent := t.TempDir()
	dest := filepath.Join(parent, "dest")
	outside := filepath.Join(parent, "outside-target")
	if err := os.WriteFile(outside, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}

	// A single regular file whose name escapes dest via "..".
	archive := buildTarGz(
		t,
		tarEntry{hdr: &tar.Header{Name: "../outside-target", Typeflag: tar.TypeReg, Mode: 0o644}, payload: []byte("PWNED_BY_AQUA_PATH_TRAVERSAL")},
	)

	src := &unarchive.File{
		Filename: "malicious.tar.gz",
		Body:     download.NewDownloadedFile(io.NopCloser(bytes.NewReader(archive)), nil),
	}
	if err := unarchive.New(nil).Unarchive(ctx, logger, src, dest); err == nil {
		t.Fatal("an error must be returned for an entry escaping the extraction directory")
	}

	got, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "original" {
		t.Fatalf("the outside file was modified via path traversal: %q", got)
	}
}

// pkgutilStub stands in for the pkgutil command. It records whether the
// destination existed when the command was invoked, then creates it as
// "pkgutil --expand-full" does.
type pkgutilStub struct {
	args        []string
	destExisted bool
}

func (e *pkgutilStub) ExecAndOutputWhenFailure(cmd *osexec.Cmd) (int, error) {
	e.args = cmd.Args
	dest := cmd.Args[len(cmd.Args)-1]
	if _, err := os.Stat(dest); err == nil {
		e.destExisted = true
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return 1, fmt.Errorf("create the destination: %w", err)
	}
	return 0, nil
}

// newPkgFile returns a pkg format source file along with a destination
// directory that the caller has already created, as Installer.unarchive does.
func newPkgFile(t *testing.T) (*unarchive.File, string) {
	t.Helper()
	dest := filepath.Join(t.TempDir(), "dest")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	return &unarchive.File{
		Filename: "s3deploy_2.16.0_darwin-universal.pkg",
		Type:     unarchive.FormatPKG,
		Body:     download.NewDownloadedFile(io.NopCloser(strings.NewReader("pkg")), nil),
	}, dest
}

// TestUnarchiver_Unarchive_pkg verifies that the destination handed to
// "pkgutil --expand-full" does not exist when the command runs. pkgutil refuses
// to expand into an existing path and fails with "File exists", so every pkg
// format package failed to install once the caller started creating the
// extraction directory itself.
// See https://github.com/aquaproj/aqua/issues/5040
func TestUnarchiver_Unarchive_pkg(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	logger := slog.New(slog.DiscardHandler)

	src, dest := newPkgFile(t)
	executor := &pkgutilStub{}

	if err := unarchive.New(executor).Unarchive(ctx, logger, src, dest); err != nil {
		t.Fatal(err)
	}

	if executor.destExisted {
		t.Fatal("the destination must not exist when pkgutil --expand-full is executed")
	}
	if len(executor.args) != 4 || executor.args[1] != "--expand-full" || executor.args[3] != dest {
		t.Fatalf("unexpected command: %v", executor.args)
	}
	if _, err := os.Stat(dest); err != nil {
		t.Fatal("the destination must be created by pkgutil")
	}
}

// A destination that already holds files belongs to something else, so it must
// not be removed to make room for pkgutil.
func TestUnarchiver_Unarchive_pkg_destNotEmpty(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	logger := slog.New(slog.DiscardHandler)

	src, dest := newPkgFile(t)
	payload := filepath.Join(dest, "Payload")
	if err := os.WriteFile(payload, []byte("installed by someone else"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := unarchive.New(&pkgutilStub{}).Unarchive(ctx, logger, src, dest); err == nil {
		t.Fatal("an error must be returned for a destination that is not empty")
	}

	b, err := os.ReadFile(payload)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "installed by someone else" {
		t.Fatalf("the existing file is %q, want %q", b, "installed by someone else")
	}
}

func getReadCloser(ctx context.Context, downloader download.HTTPDownloader, body, url string) (io.ReadCloser, int64, error) {
	if body != "" {
		return io.NopCloser(strings.NewReader(body)), 0, nil
	}
	return downloader.Download(ctx, url) //nolint:wrapcheck
}

func TestUnarchiver_Unarchive(t *testing.T) {
	t.Parallel()
	data := []struct {
		title string
		src   *unarchive.File
		body  string
		url   string
		isErr bool
	}{
		{
			title: "raw",
			src: &unarchive.File{
				Filename: "aqua-installer",
			},
			body: `foo`,
		},
		{
			title: "tarball",
			url:   "https://github.com/suzuki-shunsuke/archives-for-test/raw/main/README.md.tar.gz",
			src: &unarchive.File{
				Filename: "README.md.tar.gz",
			},
		},
		{
			title: "decompressor",
			url:   "https://github.com/suzuki-shunsuke/archives-for-test/raw/main/README.md.bz2",
			src: &unarchive.File{
				Filename: "README.md.bz2",
			},
		},
	}
	logger := slog.New(slog.DiscardHandler)
	httpDownloader := download.NewHTTPDownloader(logger, http.DefaultClient)
	for _, d := range data {
		t.Run(d.title, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			body, _, err := getReadCloser(ctx, httpDownloader, d.body, d.url)
			if body != nil {
				defer body.Close()
			}
			if err != nil {
				t.Fatal(err)
			}
			d.src.Body = download.NewDownloadedFile(body, nil)
			unarchiver := unarchive.New(nil)
			if err := unarchiver.Unarchive(ctx, logger, d.src, t.TempDir()); err != nil {
				if d.isErr {
					return
				}
				t.Fatal(err)
			}
			if d.isErr {
				t.Fatal("error must be returned")
			}
		})
	}
}

// TestUnarchiver_Unarchive_gnuSparse verifies that an archive containing a GNU
// sparse file (PAX GNU.sparse.* records), which Go's archive/tar cannot reliably
// extract, is extracted by falling back to the system tar command.
// testdata/gnu-sparse.tar.gz holds a well-formed GNU sparse 1.0 member
// "sparse.img" of logical size 131072 with "HELLO" at offset 0 and a hole after.
func TestUnarchiver_Unarchive_gnuSparse(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("the system tar command is required to extract GNU sparse archives")
	}
	ctx := t.Context()
	logger := slog.New(slog.DiscardHandler)

	archive, err := os.ReadFile(filepath.Join("testdata", "gnu-sparse.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}

	dest := t.TempDir()
	src := &unarchive.File{
		Filename: "gnu-sparse.tar.gz",
		Body:     download.NewDownloadedFile(io.NopCloser(bytes.NewReader(archive)), nil),
	}
	if err := unarchive.New(osexec.New()).Unarchive(ctx, logger, src, dest); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join(dest, "sparse.img"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 131072 {
		t.Fatalf("extracted file size: want 131072, got %d", len(got))
	}
	if string(got[:5]) != "HELLO" {
		t.Fatalf("extracted file head: want HELLO, got %q", got[:5])
	}
	if got[70000] != 0 {
		t.Fatalf("the hole region must be zero, got %d at offset 70000", got[70000])
	}
}

// TestUnarchiver_Unarchive_gnuSparse_relativeDest verifies that GNU sparse
// files are extracted into a relative extraction directory, where the staging
// directory the system tar extracts to is relative too. It changes the working
// directory, so it cannot run in parallel.
func TestUnarchiver_Unarchive_gnuSparse_relativeDest(t *testing.T) {
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("the system tar command is required to extract GNU sparse archives")
	}
	archive, err := os.ReadFile(filepath.Join("testdata", "gnu-sparse.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	t.Chdir(base)

	src := &unarchive.File{
		Filename: "gnu-sparse.tar.gz",
		Body:     download.NewDownloadedFile(io.NopCloser(bytes.NewReader(archive)), nil),
	}
	if err := unarchive.New(osexec.New()).Unarchive(t.Context(), slog.New(slog.DiscardHandler), src, "out"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(base, "out", "sparse.img"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 131072 || string(got[:5]) != "HELLO" {
		t.Fatalf("unexpected extracted file: size %d, head %q", len(got), got[:min(5, len(got))])
	}
}

// TestUnarchiver_Unarchive_gnuSparse_symlinkedDest verifies that GNU sparse
// files are extracted when the extraction directory is reached through a
// symbolic link, such as a home directory on another mount. A path to the
// archive relative to the staging directory would climb out of the link's
// target on Unix, where ".." is resolved physically.
func TestUnarchiver_Unarchive_gnuSparse_symlinkedDest(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("the system tar command is required to extract GNU sparse archives")
	}
	archive, err := os.ReadFile(filepath.Join("testdata", "gnu-sparse.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	target := filepath.Join(base, "a", "b", "c")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(link, "out")

	src := &unarchive.File{
		Filename: "gnu-sparse.tar.gz",
		Body:     download.NewDownloadedFile(io.NopCloser(bytes.NewReader(archive)), nil),
	}
	if err := unarchive.New(osexec.New()).Unarchive(t.Context(), slog.New(slog.DiscardHandler), src, dest); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(target, "out", "sparse.img"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 131072 || string(got[:5]) != "HELLO" {
		t.Fatalf("unexpected extracted file: size %d, head %q", len(got), got[:min(5, len(got))])
	}
}

// TestUnarchiver_Unarchive_gnuSparse_symlinkTraversal verifies that a GNU sparse
// member cannot be used to bypass the symlink-traversal guards. Extracting a
// sparse member shells out to the system tar, which applies no containment of its
// own, so a sparse member must neither disable aqua's checks on the archive's
// other entries nor let the system tar write through an escaping symlink.
// The archive plants a symlink whose backslash name aqua rewrites to "x/evil"
// pointing outside dest, then a sparse member reaching the system-tar fallback,
// then a regular file "x/evil/pwned" whose write would follow the planted
// symlink -- the layout of the reported bypass.
// See https://github.com/aquaproj/aqua/security/advisories/GHSA-286g-rf2x-cv99
func TestUnarchiver_Unarchive_gnuSparse_symlinkTraversal(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("the system tar command is required to extract GNU sparse archives")
	}
	ctx := t.Context()
	logger := slog.New(slog.DiscardHandler)

	dest := t.TempDir()
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "outside-target")
	if err := os.WriteFile(outside, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}

	archive := buildSparseTarGz(
		t,
		[]tarEntry{{hdr: &tar.Header{Name: `x\evil`, Typeflag: tar.TypeSymlink, Linkname: outside, Mode: 0o777}}},
		[]tarEntry{{hdr: &tar.Header{Name: "x/evil/pwned", Typeflag: tar.TypeReg, Mode: 0o644}, payload: []byte("PWNED_BY_AQUA_SPARSE_FALLBACK")}},
	)

	src := &unarchive.File{
		Filename: "malicious.tar.gz",
		Body:     download.NewDownloadedFile(io.NopCloser(bytes.NewReader(archive)), nil),
	}
	if err := unarchive.New(osexec.New()).Unarchive(ctx, logger, src, dest); err == nil {
		t.Fatal("an error must be returned for an archive that escapes the extraction directory through the sparse fallback")
	}

	got, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "original" {
		t.Fatalf("the outside file was modified through the sparse fallback: %q", got)
	}
}

// buildSparseTarGz builds a gzip-compressed tar archive containing the leading
// entries, then the real GNU sparse member from testdata (so the extraction
// triggers aqua's system-tar fallback), then the trailing entries. It lets a
// test reproduce an archive that mixes attacker-controlled entries with a GNU
// sparse member that Go's archive/tar cannot synthesize.
func buildSparseTarGz(t *testing.T, leading, trailing []tarEntry) []byte {
	t.Helper()
	var raw bytes.Buffer
	for _, e := range leading {
		raw.Write(tarEntryBlocks(t, e))
	}
	raw.Write(sparseMemberBlocks(t))
	for _, e := range trailing {
		raw.Write(tarEntryBlocks(t, e))
	}
	return gzipTarBlocks(t, raw.Bytes())
}

// gzipTarBlocks terminates a stream of raw tar blocks with the two zero blocks
// that end an archive and gzips the result.
func gzipTarBlocks(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if _, err := gw.Write(make([]byte, 1024)); err != nil { // two zero blocks terminate the archive
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// tarEntryBlocks returns the raw tar blocks (header plus padded payload) for a
// single entry, with the trailing zero-block trailer that tar.Writer.Close
// appends removed so the blocks can be spliced next to other entries.
func tarEntryBlocks(t *testing.T, e tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	e.hdr.Size = int64(len(e.payload))
	if err := tw.WriteHeader(e.hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(e.payload); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()[:buf.Len()-1024]
}

// sparseMemberBlocks returns the raw tar blocks of the GNU sparse member
// "sparse.img" stored in testdata/gnu-sparse.tar.gz, with the archive's trailing
// zero blocks removed so the member can be spliced between other entries.
func sparseMemberBlocks(t *testing.T) []byte {
	t.Helper()
	gzb, err := os.ReadFile(filepath.Join("testdata", "gnu-sparse.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	gr, err := gzip.NewReader(bytes.NewReader(gzb))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(gr)
	if err != nil {
		t.Fatal(err)
	}
	for len(raw) >= 512 {
		block := raw[len(raw)-512:]
		zero := true
		for _, c := range block {
			if c != 0 {
				zero = false
				break
			}
		}
		if !zero {
			break
		}
		raw = raw[:len(raw)-512]
	}
	return raw
}

// TestUnarchiver_Unarchive_gnuSparse_globMemberName verifies that a GNU sparse
// member whose name is a glob pattern is rejected instead of being handed to the
// system tar as a member operand. bsdtar -- the tar of macOS, FreeBSD and Windows
// -- matches those operands as shell globs, so a member named "*" would make it
// extract every member of the archive, i.e. entries the Go walk never validated
// at the path the system tar writes them to.
func TestUnarchiver_Unarchive_gnuSparse_globMemberName(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("the system tar command is required to extract GNU sparse archives")
	}
	dest := t.TempDir()

	var raw bytes.Buffer
	// aqua's Go walk writes this entry to "a/b" because normalizePath rewrites the
	// backslash; the system tar writes it to the literal name `a\b` instead.
	raw.Write(tarEntryBlocks(t, tarEntry{
		hdr:     &tar.Header{Name: `a\b`, Typeflag: tar.TypeReg, Mode: 0o644},
		payload: []byte("written-by-the-system-tar"),
	}))
	raw.Write(renamedSparseMemberBlocks(t, "*"))

	src := &unarchive.File{
		Filename: "malicious.tar.gz",
		Body:     download.NewDownloadedFile(io.NopCloser(bytes.NewReader(gzipTarBlocks(t, raw.Bytes()))), nil),
	}
	if err := unarchive.New(osexec.New()).Unarchive(t.Context(), slog.New(slog.DiscardHandler), src, dest); err == nil {
		t.Fatal("an error must be returned for a GNU sparse member whose name is a glob pattern")
	}
	if runtime.GOOS == "windows" {
		// On Windows `a\b` is the path "a/b" the Go walk wrote the entry to, so
		// whether the system tar wrote it can't be told from the path.
		return
	}
	if _, err := os.Lstat(filepath.Join(dest, `a\b`)); err == nil {
		t.Fatal(`the system tar extracted "a\b", an entry the Go walk never validated at that path`)
	}
}

// TestUnarchiver_Unarchive_gnuSparse_prefixMemberName verifies that a GNU sparse
// member is rejected when the archive also holds entries below "<name>/". Every
// tar selects those entries along with the named member, which hands the system
// tar -- which applies no containment of its own -- entries the Go walk never
// wrote. The archive below is the escape this buys: the Go walk completes with
// warnings only, because the symlink entry cannot be created over the regular
// file of the same name, so the write through it lands on a plain file inside
// dest. A system tar replaying those three entries instead unlinks the regular
// file, plants the symlink pointing outside dest, and writes through it.
func TestUnarchiver_Unarchive_gnuSparse_prefixMemberName(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("the system tar command is required to extract GNU sparse archives")
	}
	dest := t.TempDir()
	outsideDir := t.TempDir()

	var raw bytes.Buffer
	for _, e := range []tarEntry{
		{hdr: &tar.Header{Name: "x/link", Typeflag: tar.TypeReg, Mode: 0o644}, payload: []byte("decoy")},
		{hdr: &tar.Header{Name: "x/link", Typeflag: tar.TypeSymlink, Linkname: outsideDir, Mode: 0o777}},
		{hdr: &tar.Header{Name: "x/link/pwned", Typeflag: tar.TypeReg, Mode: 0o644}, payload: []byte("PWNED_BY_AQUA_SPARSE_MEMBER_PREFIX")},
	} {
		raw.Write(tarEntryBlocks(t, e))
	}
	raw.Write(renamedSparseMemberBlocks(t, "x"))

	src := &unarchive.File{
		Filename: "malicious.tar.gz",
		Body:     download.NewDownloadedFile(io.NopCloser(bytes.NewReader(gzipTarBlocks(t, raw.Bytes()))), nil),
	}
	if err := unarchive.New(osexec.New()).Unarchive(t.Context(), slog.New(slog.DiscardHandler), src, dest); err == nil {
		t.Fatal("an error must be returned for a GNU sparse member that also selects the entries below it")
	}

	if _, err := os.Lstat(filepath.Join(outsideDir, "pwned")); err == nil {
		t.Fatal("a file was written outside the extraction directory")
	}
	// The system tar must not have replaced the regular file the Go walk wrote
	// with the escaping symlink: planting it is the first half of the escape, and
	// whether the write through it then succeeds is up to the host tar.
	fi, err := os.Lstat(filepath.Join(dest, "x", "link"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		t.Fatal("the system tar planted a symlink pointing outside the extraction directory")
	}
}

// TestUnarchiver_Unarchive_gnuSparse_subDir verifies that a GNU sparse member
// stored in a subdirectory is moved out of the staging directory to the right
// place, and that the staging directory itself does not survive the extraction.
func TestUnarchiver_Unarchive_gnuSparse_subDir(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("the system tar command is required to extract GNU sparse archives")
	}
	dest := t.TempDir()

	src := &unarchive.File{
		Filename: "gnu-sparse.tar.gz",
		Body: download.NewDownloadedFile(
			io.NopCloser(bytes.NewReader(gzipTarBlocks(t, renamedSparseMemberBlocks(t, "d/sparse.img")))), nil),
	}
	if err := unarchive.New(osexec.New()).Unarchive(t.Context(), slog.New(slog.DiscardHandler), src, dest); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join(dest, "d", "sparse.img"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 131072 || string(got[:5]) != "HELLO" {
		t.Fatalf("extracted file: want 131072 bytes starting with HELLO, got %d bytes starting with %q", len(got), got[:5])
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "d" {
		t.Fatalf(`the extraction directory must hold only "d", got %v`, entries)
	}
}

// renamedSparseMemberBlocks returns the raw tar blocks of the GNU sparse member
// stored in testdata/gnu-sparse.tar.gz with its GNU.sparse.name PAX record
// rewritten to name, so a test can control the member name aqua passes to the
// system tar. Go's archive/tar cannot write sparse members, hence the rewrite of
// a real one.
func renamedSparseMemberBlocks(t *testing.T, name string) []byte {
	t.Helper()
	raw := sparseMemberBlocks(t)
	if len(raw) < 1024 {
		t.Fatalf("the sparse member must hold a PAX header block and its records, got %d bytes", len(raw))
	}
	records := rewritePAXRecord(t, raw[512:1024], "GNU.sparse.name", name)
	if len(records) > 512 {
		t.Fatalf("the rewritten PAX records must fit in one block, got %d bytes", len(records))
	}

	out := make([]byte, 0, len(raw))
	hdr := make([]byte, 512)
	copy(hdr, raw[:512])
	// The PAX extended header's payload size changed, so rewrite the size field
	// (12 bytes at offset 124) and the header checksum.
	copy(hdr[124:136], fmt.Sprintf("%011o\x00", len(records)))
	setTarChecksum(hdr)
	out = append(out, hdr...)
	block := make([]byte, 512)
	copy(block, records)
	out = append(out, block...)
	return append(out, raw[1024:]...)
}

// rewritePAXRecord returns the PAX extended header records in data with key's
// value replaced by value, keeping every other record untouched.
func rewritePAXRecord(t *testing.T, data []byte, key, value string) []byte {
	t.Helper()
	var out strings.Builder
	for len(data) > 0 && data[0] != 0 {
		sp := bytes.IndexByte(data, ' ')
		if sp < 0 {
			t.Fatalf("a PAX record must start with its length, got %q", data)
		}
		size, err := strconv.Atoi(string(data[:sp]))
		if err != nil || size > len(data) {
			t.Fatalf("invalid PAX record length %q: %v", data[:sp], err)
		}
		record := string(data[:size])
		if k, _, ok := strings.Cut(record[sp+1:], "="); ok && k == key {
			record = paxRecord(key, value)
		}
		out.WriteString(record)
		data = data[size:]
	}
	return []byte(out.String())
}

// paxRecord formats a PAX extended header record, whose length prefix counts the
// length prefix itself.
func paxRecord(key, value string) string {
	body := " " + key + "=" + value + "\n"
	for digits := 1; ; digits++ {
		record := strconv.Itoa(len(body)+digits) + body
		if len(record) == len(body)+digits {
			return record
		}
	}
}

// setTarChecksum stores the checksum of a 512 byte tar header block in its
// chksum field, which is computed with that field filled with spaces.
func setTarChecksum(hdr []byte) {
	for i := 148; i < 156; i++ {
		hdr[i] = ' '
	}
	sum := 0
	for _, c := range hdr {
		sum += int(c)
	}
	copy(hdr[148:], fmt.Sprintf("%06o\x00 ", sum))
}

func buildTar(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		e.hdr.Size = int64(len(e.payload))
		if err := tw.WriteHeader(e.hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(e.payload); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func xzCompress(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := archives.Xz{}.OpenWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestUnarchiver_Unarchive_misnamed verifies that an archive whose name names a format
// its content isn't is extracted as what its content is. grampelberg/kty v0.2.1 and
// awslabs/dynein v0.2.0 published plain tars as .tar.gz, and librespeed/speedtest-cli
// xz-compressed tars as .tar.gz.
func TestUnarchiver_Unarchive_misnamed(t *testing.T) {
	t.Parallel()
	plain := buildTar(t, tarEntry{hdr: &tar.Header{Name: "tool", Typeflag: tar.TypeReg, Mode: 0o755}, payload: []byte("hello")})
	data := []struct {
		title   string
		archive []byte
	}{
		{title: "a plain tar named .tar.gz", archive: plain},
		{title: "an xz-compressed tar named .tar.gz", archive: xzCompress(t, plain)},
	}
	for _, d := range data {
		t.Run(d.title, func(t *testing.T) {
			t.Parallel()
			dest := t.TempDir()
			src := &unarchive.File{
				Filename: "tool.tar.gz",
				Body:     download.NewDownloadedFile(io.NopCloser(bytes.NewReader(d.archive)), nil),
			}
			if err := unarchive.New(nil).Unarchive(t.Context(), slog.New(slog.DiscardHandler), src, dest); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(filepath.Join(dest, "tool"))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != "hello" {
				t.Fatalf("unexpected file content: %q", got)
			}
		})
	}
}

// TestUnarchiver_Unarchive_notAnArchive verifies that content no format matches still
// fails, with the error the name gave.
func TestUnarchiver_Unarchive_notAnArchive(t *testing.T) {
	t.Parallel()
	src := &unarchive.File{
		Filename: "tool.tar.gz",
		Body:     download.NewDownloadedFile(io.NopCloser(strings.NewReader("not an archive")), nil),
	}
	err := unarchive.New(nil).Unarchive(t.Context(), slog.New(slog.DiscardHandler), src, t.TempDir())
	if err == nil {
		t.Fatal("content that is no archive must fail")
	}
	if !strings.Contains(err.Error(), "gzip") {
		t.Fatalf("want the error the name gave, got %v", err)
	}
}

func dirEntry(name string) tarEntry {
	return tarEntry{hdr: &tar.Header{Name: name, Typeflag: tar.TypeDir, Mode: 0o755}}
}

func symlinkEntry(name, target string) tarEntry {
	return tarEntry{hdr: &tar.Header{Name: name, Typeflag: tar.TypeSymlink, Linkname: target, Mode: 0o777}}
}

func fileEntry(name, content string) tarEntry {
	return tarEntry{hdr: &tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o755}, payload: []byte(content)}
}

// unarchiveTarGz extracts a tar.gz archive built from entries into dest.
func unarchiveTarGz(t *testing.T, dest string, entries ...tarEntry) error {
	t.Helper()
	src := &unarchive.File{
		Filename: "test.tar.gz",
		Body:     download.NewDownloadedFile(io.NopCloser(bytes.NewReader(buildTarGz(t, entries...))), nil),
	}
	return unarchive.New(nil).Unarchive(t.Context(), slog.New(slog.DiscardHandler), src, dest) //nolint:wrapcheck
}

// requireSymlinks fails the test unless every path is a symlink. aqua only
// warns when it cannot create a symlink (e.g. on Windows without the privilege
// to create one), which would make a test pass without testing anything.
func requireSymlinks(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatalf("a symlink must be created at %s: %v", p, err)
		}
		if fi.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%s must be a symlink", p)
		}
	}
}

// TestUnarchiver_Unarchive_symlinkResolution verifies that the escape guard
// resolves symlinks the way the OS does: a dangling symlink's relative target is
// resolved from the directory the symlink really lives in, and a ".." after a
// symlink in a link target steps up from where the symlink leads. Windows cleans
// a path as text before following symlinks, so on Windows a path is rejected if
// it escapes under either reading.
// See https://github.com/aquaproj/aqua/security/advisories/GHSA-3pmf-2pq6-v4mp
func TestUnarchiver_Unarchive_symlinkResolution(t *testing.T) { //nolint:funlen
	t.Parallel()
	windows := runtime.GOOS == "windows"
	tests := []symlinkResolutionTest{
		{
			// The archive of the advisory: "d" resolves to dest, so "l" is
			// created in dest and its target is resolved from there.
			name: "dangling symlink under a symlinked parent",
			entries: []tarEntry{
				dirEntry("a/"), dirEntry("a/b/"), dirEntry("a/b/c/"),
				symlinkEntry("a/b/c/d", "../../.."),
				symlinkEntry("a/b/c/d/l", "../../../bin/ls"),
				fileEntry("a/b/c/d/l", "PWNED"),
			},
			links:   []string{"a/b/c/d", "l"},
			escape:  true,
			outside: []string{"bin/ls"},
		},
		{
			name: "dangling symlink under a symlinked parent reaching the aqua root",
			entries: []tarEntry{
				dirEntry("a/"), dirEntry("a/b/"), dirEntry("a/b/c/"),
				symlinkEntry("a/b/c/d", "../../.."),
				symlinkEntry("a/b/c/d/l", "../../bin/ls"),
				fileEntry("a/b/c/d/l", "PWNED"),
			},
			links:   []string{"a/b/c/d", "l"},
			escape:  true,
			outside: []string{"root/bin/ls"},
		},
		{
			name: "directory under a dangling symlink under a symlinked parent",
			entries: []tarEntry{
				dirEntry("a/"), dirEntry("a/b/"), dirEntry("a/b/c/"),
				symlinkEntry("a/b/c/d", "../../.."),
				symlinkEntry("a/b/c/d/l", "../../../evil"),
				dirEntry("a/b/c/d/l/"),
				fileEntry("a/b/c/d/l/x", "PWNED"),
			},
			links:   []string{"a/b/c/d", "l"},
			escape:  true,
			outside: []string{"evil"},
		},
		{
			// "s/.." steps up from where s leads, not back to dest.
			name: "dotdot after a symlink in a link target",
			entries: []tarEntry{
				symlinkEntry("s", "../.."),
				symlinkEntry("l", "s/../bin/ls"),
				fileEntry("l", "PWNED"),
			},
			links:   []string{"s", "l"},
			escape:  true,
			outside: []string{"bin/ls"},
		},
		{
			name: "symlink cycle",
			entries: []tarEntry{
				symlinkEntry("c1", "c2/x"),
				symlinkEntry("c2", "c1/y"),
				fileEntry("c1", "PWNED"),
			},
			links:  []string{"c1", "c2"},
			escape: true,
		},
		{
			name: "dangling symlink under a symlinked parent staying inside",
			entries: []tarEntry{
				dirEntry("a/"), dirEntry("a/b/"), dirEntry("a/b/c/"), dirEntry("sub/"),
				symlinkEntry("a/b/c/d", "../../.."),
				symlinkEntry("a/b/c/d/l", "sub/y"),
				fileEntry("a/b/c/d/l", "OK"),
			},
			links:  []string{"a/b/c/d", "l"},
			inside: map[string]string{"sub/y": "OK"},
		},
		{
			// Lexically e/../../../y is outside, but e/l lives in a/b/c.
			name: "dangling symlink looking outside lexically",
			entries: []tarEntry{
				dirEntry("a/"), dirEntry("a/b/"), dirEntry("a/b/c/"),
				symlinkEntry("e", "a/b/c"),
				symlinkEntry("e/l", "../../../y"),
				fileEntry("e/l", "OK"),
			},
			links:  []string{"e", "a/b/c/l"},
			escape: windows,
			inside: map[string]string{"y": "OK"},
		},
		{
			// s/../../y steps up from a/b/c on Unix; Windows cleans it as text.
			name: "dotdot after a symlink staying inside on Unix",
			entries: []tarEntry{
				dirEntry("a/"), dirEntry("a/b/"), dirEntry("a/b/c/"),
				symlinkEntry("s", "a/b/c"),
				symlinkEntry("l", "s/../../y"),
				fileEntry("l", "OK"),
			},
			links:  []string{"s", "l"},
			escape: windows,
			inside: map[string]string{"a/y": "OK"},
		},
		{
			// On Unix this writes dest/p/X. Windows resolves l from dest and
			// cleans s/../../X as text, which leads out of dest.
			name: "dangling symlink under a symlinked parent with dotdot after a symlink",
			entries: []tarEntry{
				dirEntry("a/"), dirEntry("a/b/"), dirEntry("a/b/c/"),
				dirEntry("p/"), dirEntry("p/q/"), dirEntry("p/q/r/"),
				symlinkEntry("a/b/c/d", "../../.."),
				symlinkEntry("s", "p/q/r"),
				symlinkEntry("a/b/c/d/l", "s/../../X"),
				fileEntry("a/b/c/d/l", "OK"),
			},
			links:   []string{"a/b/c/d", "s", "l"},
			escape:  windows,
			outside: []string{"root/temp/X"},
			inside:  map[string]string{"p/X": "OK"},
		},
		{
			// On Unix this writes the existing dest/y. Windows writes a new file
			// outside dest.
			name: "dotdot after a symlink to an existing file",
			entries: []tarEntry{
				dirEntry("a/"), dirEntry("a/b/"),
				fileEntry("y", ""),
				symlinkEntry("s", "a/b"),
				symlinkEntry("l", "s/../../y"),
				fileEntry("l", "OK"),
			},
			links:   []string{"s", "l"},
			escape:  windows,
			outside: []string{"root/temp/y"},
			inside:  map[string]string{"y": "OK"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.run(t)
		})
	}
}

type symlinkResolutionTest struct {
	name    string
	entries []tarEntry
	// links are the symlinks the archive creates, relative to dest.
	links []string
	// escape reports whether the extraction must fail.
	escape bool
	// outside are the paths, relative to the base directory, that must not be
	// created.
	outside []string
	// inside maps paths relative to dest to their content when the extraction
	// succeeds.
	inside map[string]string
}

// run extracts the archive into <base>/root/temp/rand, mirroring where aqua
// extracts a package (<root dir>/temp/<random>).
func (tt *symlinkResolutionTest) run(t *testing.T) {
	t.Helper()
	base := t.TempDir()
	dest := filepath.Join(base, "root", "temp", "rand")
	// Create the parents of the outside paths, so that an escaping write would
	// succeed if the guard let it through.
	for _, dir := range []string{dest, filepath.Join(base, "bin"), filepath.Join(base, "root", "bin")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	err := unarchiveTarGz(t, dest, tt.entries...)
	links := make([]string, len(tt.links))
	for i, l := range tt.links {
		links[i] = filepath.Join(dest, l)
	}
	requireSymlinks(t, links...)
	tt.checkOutside(t, base)
	if tt.escape {
		if err == nil {
			t.Fatal("an error must be returned for an entry escaping the extraction directory")
		}
		return
	}
	if err != nil {
		t.Fatalf("extraction must succeed: %v", err)
	}
	for p, want := range tt.inside {
		got, err := os.ReadFile(filepath.Join(dest, p))
		if err != nil {
			t.Fatalf("%s must be written in dest: %v", p, err)
		}
		if string(got) != want {
			t.Fatalf("unexpected content of %s: %q", p, got)
		}
	}
}

func (tt *symlinkResolutionTest) checkOutside(t *testing.T, base string) {
	t.Helper()
	for _, p := range tt.outside {
		if _, err := os.Lstat(filepath.Join(base, p)); !os.IsNotExist(err) {
			t.Errorf("%s must not be created outside dest: %v", p, err)
		}
	}
}

// The TestUnarchiver_Unarchive_relativeDest* tests verify that the escape guard
// resolves a relative extraction directory the way the OS does, including a
// ".." above the working directory. They change the working directory, so they
// cannot run in parallel.
// See https://github.com/aquaproj/aqua/security/advisories/GHSA-3pmf-2pq6-v4mp

func TestUnarchiver_Unarchive_relativeDestEscaping(t *testing.T) {
	base := t.TempDir()
	for _, dir := range []string{filepath.Join(base, "w"), filepath.Join(base, "rand")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(filepath.Join(base, "w"))
	err := unarchiveTarGz(t, "rand",
		symlinkEntry("l", "../../rand/y"),
		fileEntry("l", "PWNED"),
	)
	requireSymlinks(t, filepath.Join(base, "w", "rand", "l"))
	if err == nil {
		t.Fatal("an error must be returned for an entry escaping the extraction directory")
	}
	if _, err := os.Lstat(filepath.Join(base, "rand", "y")); !os.IsNotExist(err) {
		t.Fatalf("a file must not be created outside dest: %v", err)
	}
}

func TestUnarchiver_Unarchive_relativeDestInside(t *testing.T) {
	base := t.TempDir()
	t.Chdir(base)
	if err := unarchiveTarGz(t, "d",
		dirEntry("sub/"),
		symlinkEntry("s", "sub"),
		symlinkEntry("l", "s/../new"),
		fileEntry("l", "OK"),
	); err != nil {
		t.Fatalf("extraction must succeed: %v", err)
	}
	requireSymlinks(t, filepath.Join(base, "d", "s"), filepath.Join(base, "d", "l"))
	got, err := os.ReadFile(filepath.Join(base, "d", "new"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "OK" {
		t.Fatalf("unexpected content: %q", got)
	}
}

func TestUnarchiver_Unarchive_relativeDestSymlinkedWorkingDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		// Windows resolves ".." from the working directory as a string.
		t.Skip("Unix only")
	}
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "x", "w"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "x", "w"), filepath.Join(base, "lnk")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(base, "lnk"))
	// os.Getwd returns $PWD when it names the working directory, so a
	// shell that entered through the symlink leaves it there.
	t.Setenv("PWD", filepath.Join(base, "lnk"))
	err := unarchiveTarGz(t, "../d",
		symlinkEntry("l", "../../escape"),
		fileEntry("l", "PWNED"),
	)
	requireSymlinks(t, filepath.Join(base, "x", "d", "l"))
	if err == nil {
		t.Fatal("an error must be returned for an entry escaping the extraction directory")
	}
	if _, err := os.Lstat(filepath.Join(base, "escape")); !os.IsNotExist(err) {
		t.Fatalf("a file must not be created outside dest: %v", err)
	}
}

// TestUnarchiver_Unarchive_windowsRootedTarget verifies that a link target
// rooted without a volume (`\x`) or relative to a drive (`C:x`) is rejected on
// Windows, where it does not resolve from the symlink's directory.
// See https://github.com/aquaproj/aqua/security/advisories/GHSA-3pmf-2pq6-v4mp
func TestUnarchiver_Unarchive_windowsRootedTarget(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "windows" {
		t.Skip("Windows only")
	}
	outsideDir := t.TempDir()
	rooted := strings.TrimPrefix(filepath.Join(outsideDir, "x"), filepath.VolumeName(outsideDir))
	for _, target := range []string{rooted, filepath.VolumeName(outsideDir) + "x"} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()
			dest := t.TempDir()
			err := unarchiveTarGz(t, dest,
				symlinkEntry("l", target),
				fileEntry("l", "PWNED"),
			)
			requireSymlinks(t, filepath.Join(dest, "l"))
			if err == nil {
				t.Fatal("an error must be returned for an entry escaping the extraction directory")
			}
			if _, err := os.Lstat(filepath.Join(outsideDir, "x")); !os.IsNotExist(err) {
				t.Fatalf("a file must not be created outside dest: %v", err)
			}
		})
	}
}

// TestUnarchiver_Unarchive_longResolvedPath verifies that a symlink is not
// skipped when the path resolved so far outgrows PATH_MAX. The kernel walks one
// directory at a time and can still follow it, so the guard must not treat a
// component it cannot stat as one that does not exist.
// See https://github.com/aquaproj/aqua/security/advisories/GHSA-3pmf-2pq6-v4mp
func TestUnarchiver_Unarchive_longResolvedPath(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	dest := filepath.Join(base, "root", "temp", "rand")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	// Each level adds a 250-character directory to the resolved path while the
	// entry name grows by two characters, so 18 levels exceed PATH_MAX on
	// Linux (4096) and macOS (1024).
	const levels = 18
	long := strings.Repeat("a", 250)
	entries := make([]tarEntry, 0, 2*levels+4)
	entries = append(entries, dirEntry(long+"/"), symlinkEntry("s", long))
	name := "s"
	for range levels {
		entries = append(entries,
			dirEntry(name+"/"+long+"/"),
			symlinkEntry(name+"/x", long),
		)
		name += "/x"
	}
	entries = append(entries,
		symlinkEntry(name+"/evil", strings.Repeat("../", levels+2)+"outside"),
		fileEntry(name+"/evil", "PWNED"),
	)
	if err := unarchiveTarGz(t, dest, entries...); err == nil {
		t.Fatal("an error must be returned for an entry escaping the extraction directory")
	}
	if _, err := os.Lstat(filepath.Join(base, "root", "temp", "outside")); !os.IsNotExist(err) {
		t.Fatalf("a file must not be created outside dest: %v", err)
	}
}

// TestUnarchiver_Unarchive_invalidName verifies that an entry whose name the OS
// cannot create is skipped with a warning and does not fail the extraction:
// the escape guard must not treat it as escaping.
func TestUnarchiver_Unarchive_invalidName(t *testing.T) {
	t.Parallel()
	dest := t.TempDir()
	if err := unarchiveTarGz(t, dest,
		fileEntry(strings.Repeat("a", 300), "too long"),
		fileEntry("bin/tool", "OK"),
	); err != nil {
		t.Fatalf("extraction must succeed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "bin", "tool"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "OK" {
		t.Fatalf("unexpected content: %q", got)
	}
}

// TestUnarchiver_Unarchive_longNameAfterSymlinks verifies that a long name is
// not skipped as invalid when the path resolved through symlinks, not the name,
// is what the OS finds too long. APFS accepts the 300-byte name below, and the
// kernel follows the short entry path one symlink at a time, so the escaping
// symlink must still be followed by the guard.
// See https://github.com/aquaproj/aqua/security/advisories/GHSA-3pmf-2pq6-v4mp
func TestUnarchiver_Unarchive_longNameAfterSymlinks(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	dest := filepath.Join(base, "root", "temp", "rand")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	a := strings.Repeat("a", 250)
	b := strings.Repeat("b", 250)
	c := strings.Repeat("c", 250)
	evil := strings.Repeat("\u3042", 100) // 300 bytes in UTF-8
	outside := filepath.Join(base, "outside")
	err := unarchiveTarGz(t, dest,
		dirEntry(a+"/"), dirEntry(a+"/"+b+"/"), dirEntry(a+"/"+b+"/"+c+"/"),
		symlinkEntry("p", a),
		symlinkEntry(a+"/q", b),
		symlinkEntry(a+"/"+b+"/r", c),
		symlinkEntry("p/q/r/"+evil, outside),
		fileEntry("p/q/r/"+evil, "PWNED"),
	)
	if _, statErr := os.Lstat(outside); !os.IsNotExist(statErr) {
		t.Fatalf("a file must not be created outside dest: %v (extraction error: %v)", statErr, err)
	}
}

// TestUnarchiver_Unarchive_nulName verifies that a zip entry whose name contains
// NUL, which no OS accepts, is skipped with a warning and does not fail the
// extraction.
func TestUnarchiver_Unarchive_nulName(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range []struct{ name, content string }{{"a\x00b", "NUL"}, {"bin/tool", "OK"}} {
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	src := &unarchive.File{
		Filename: "test.zip",
		Body:     download.NewDownloadedFile(io.NopCloser(bytes.NewReader(buf.Bytes())), nil),
	}
	if err := unarchive.New(nil).Unarchive(t.Context(), slog.New(slog.DiscardHandler), src, dest); err != nil {
		t.Fatalf("extraction must succeed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "bin", "tool"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "OK" {
		t.Fatalf("unexpected content: %q", got)
	}
}
