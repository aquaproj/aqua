package unarchive

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/aquaproj/aqua/v2/pkg/osexec"
	"github.com/aquaproj/aqua/v2/pkg/osfile"
	"github.com/mholt/archives"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

const goosWindows = "windows"

var (
	errEscapeDest = errors.New("the file path escapes the extraction directory")
	// errSparseMemberName is returned when a GNU sparse entry's name cannot be
	// handed to the system tar command as a member operand without the risk of
	// selecting other entries. See validateSparseMember.
	errSparseMemberName = errors.New("the GNU sparse file name cannot be passed to the system tar command safely")
)

type handler struct {
	executor Executor
	dest     string
	filename string
	logger   *slog.Logger
	// sparseMembers records the GNU sparse entries found during the walk. Go's
	// archive/tar cannot restore them as sparse files, so after the walk
	// unarchive re-extracts only these specific members with the system tar
	// command. Recording individual members -- rather than re-extracting the
	// whole archive -- keeps every symlink, directory, and regular file under
	// the hardened Go walk's containment checks; the system tar only ever
	// extracts the members validated by extractSparseMembers, and only into a
	// staging directory outside the walk's output.
	sparseMembers []sparseMember
	// entryNames records the name of every entry seen during the walk, in
	// archive order. extractSparseMembers needs them because the system tar
	// selects members by pattern, not by literal name: a sparse member may only
	// be handed to it once no other entry can be selected by the same operand.
	entryNames []string
}

// sparseMember identifies a GNU sparse entry to hand to the system tar command.
type sparseMember struct {
	// name is the entry's name as stored in the archive. It is passed to the
	// system tar as the member to extract, and it is where the system tar writes
	// the member inside the staging directory.
	name string
	// dstPath is the normalized destination path, validated for containment
	// before the member is moved there.
	dstPath string
}

func (h *handler) HandleFile(_ context.Context, f archives.FileInfo) error {
	h.entryNames = append(h.entryNames, f.NameInArchive)
	dstPath := filepath.Join(h.dest, h.normalizePath(f.NameInArchive))
	if !h.withinDest(dstPath) {
		return fmt.Errorf("%w: %s", errEscapeDest, f.NameInArchive)
	}

	// GNU sparse entries (PAX GNU.sparse.* or the old GNU sparse type) cannot be
	// restored as sparse files by Go's archive/tar, so they are re-extracted by
	// the system tar command after the walk (see extractSparseMembers). Do not
	// read the body here -- reading a sparse body would materialize its full
	// logical size (up to many GiB of zeros). The walk is not aborted: it
	// continues so every remaining entry stays under the containment checks
	// below, and the sparse member's containment is re-validated once all
	// symlinks are planted, just before the member is moved into place.
	if isGNUSparse(f) {
		h.sparseMembers = append(h.sparseMembers, sparseMember{name: f.NameInArchive, dstPath: dstPath})
		return nil
	}
	parentDir := filepath.Dir(dstPath)
	// Reject an entry whose parent directory resolves outside dest through a
	// symlink planted by an earlier entry. Creating the parent directories or
	// writing the entry would otherwise follow that symlink and escape dest.
	// The root entry ("./") is exempt: its dstPath equals dest, so its parent is
	// legitimately outside dest. dest itself is validated in the handlers below.
	if dstPath != filepath.Clean(h.dest) && h.escapesDest(parentDir) {
		return fmt.Errorf("%w: %s", errEscapeDest, f.NameInArchive)
	}
	if err := osfile.MkdirAll(parentDir); err != nil {
		slogerr.WithError(h.logger, err).Warn("create a directory")
		return nil
	}

	if f.IsDir() {
		return h.handleDir(dstPath, f)
	}

	if f.LinkTarget != "" {
		if f.Mode()&os.ModeSymlink != 0 {
			h.handleSymlink(dstPath, f.LinkTarget)
		}
		return nil
	}

	return h.handleRegularFile(dstPath, f)
}

func (h *handler) Unarchive(ctx context.Context, _ *slog.Logger, src *File) error {
	tempFilePath, err := src.Body.Path()
	if err != nil {
		return fmt.Errorf("get a temporary file path: %w", err)
	}
	if err := h.unarchive(ctx, src.Filename, tempFilePath); err != nil {
		return slogerr.With(err, "archived_file", tempFilePath, "archived_filename", src.Filename) //nolint:wrapcheck
	}
	return nil
}

func (h *handler) handleDir(dstPath string, f archives.FileInfo) error {
	// Guard against a directory entry whose path was planted as an escaping
	// symlink by an earlier entry; MkdirAll would otherwise follow it.
	if h.escapesDest(dstPath) {
		return fmt.Errorf("%w: %s", errEscapeDest, f.NameInArchive)
	}
	if err := os.MkdirAll(dstPath, f.Mode()|0o700); err != nil { //nolint:mnd
		slogerr.WithError(h.logger, err).Warn("create a directory")
	}
	return nil
}

func (h *handler) handleRegularFile(dstPath string, f archives.FileInfo) error {
	// Refuse to write through an escaping symlink planted at dstPath itself. An
	// archive can create "pwn -> /outside" and then a regular file entry "pwn";
	// opening it with O_CREATE would follow the symlink and write outside dest.
	if h.escapesDest(dstPath) {
		return fmt.Errorf("%w: %s", errEscapeDest, f.NameInArchive)
	}

	reader, err := f.Open()
	if err != nil {
		slogerr.WithError(h.logger, err).Warn("open a file")
		return nil
	}
	defer reader.Close()

	dstFile, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY, f.Mode())
	if err != nil {
		slogerr.WithError(h.logger, err).Warn("create a file")
		return nil
	}
	defer dstFile.Close()

	if _, err := io.Copy(dstFile, reader); err != nil {
		slogerr.WithError(h.logger, err).Warn("copy a file")
	}
	return nil
}

// handleSymlink creates a symlink at dstPath pointing to target. The symlink is
// created even when target resolves outside h.dest: the symlink inode itself
// writes nothing outside the extraction directory, and such symlinks are common
// in legitimate archives (e.g. a root filesystem's "var/run -> /run"). Escaping
// through the symlink is instead prevented at write time by escapesDest, which
// rejects any later entry that would follow it out of h.dest. The caller has
// already verified dstPath's parent directory stays within h.dest.
func (h *handler) handleSymlink(dstPath, target string) {
	if err := os.Symlink(target, dstPath); err != nil {
		slogerr.WithError(h.logger, err).Warn("create a symlink", "link_target", target, "link_dest", dstPath)
	}
}

// maxSymlinkHops bounds how many symlinks escapesDest follows before giving up,
// guarding against symlink cycles. It matches the conventional MAXSYMLINKS.
const maxSymlinkHops = 255

// escapesDest reports whether writing to path would land outside h.dest once the
// symlinks along path are followed. Unlike filepath.EvalSymlinks it does not
// require path's final target to exist, so it also catches a dangling symlink
// planted at path that a later O_CREATE write would follow out of h.dest. It
// detects a symlink planted at path itself as well as an escaping symlink in any
// parent directory. h.dest is resolved too because it may itself contain
// symlinks (e.g. macOS /var -> /private/var), which would otherwise make every
// entry look like an escape.
func (h *handler) escapesDest(p string) bool {
	return h.escapesDestOn(p, runtime.GOOS == goosWindows)
}

// escapesDestOn is escapesDest for the given OS family, so that tests can run
// the Windows checks on any OS.
//
// On Unix, the path is resolved the way the kernel does (resolveSymlinks).
// Windows resolves a path differently: it cleans the path as text before
// following symlinks, and cleans a link target together with the rest of the
// path, so a ".." after a symlink cancels the symlink instead of stepping up
// from where it leads. The unit tests do not run on Windows in CI, so on
// Windows the path is checked three ways -- as on Unix, the way Windows
// resolves it, and the way aqua checked it before (resolveSymlinksLexical) --
// and it escapes if any of them says so.
func (h *handler) escapesDestOn(p string, windows bool) bool {
	if strings.ContainsRune(p, 0) {
		// No OS accepts NUL in a path: Go refuses to pass it to a system call,
		// so nothing is written through p, and creating it fails with a
		// warning as it did before. filepath.Abs fails on such a path on
		// Windows, so this is decided before any of the checks below.
		return false
	}
	absDest, err := absPath(h.dest, windows)
	if err != nil {
		return true
	}
	p, err = absPath(p, windows)
	if err != nil {
		return true
	}
	dest, err := filepath.EvalSymlinks(absDest)
	if err != nil {
		dest = absDest
	}
	if resolved, ok := resolveSymlinks(p, false); !ok || !within(dest, resolved) {
		return true
	}
	return windows && h.escapesDestWindows(p, dest)
}

// escapesDestWindows runs the checks escapesDestOn adds on Windows: the way
// Windows resolves p, and the way aqua checked it before.
func (h *handler) escapesDestWindows(p, dest string) bool {
	if resolved, ok := resolveSymlinks(p, true); !ok || !within(dest, resolved) {
		return true
	}
	resolved, ok := h.resolveSymlinksLexical(p, 0)
	return !ok || !within(dest, resolved)
}

// absPath returns p as an absolute path, resolving a relative p from the
// working directory the way the OS does. On Windows that is the working
// directory as a string (filepath.Abs, which uses GetFullPathName). On Unix the
// kernel resolves ".." from the directory itself, so the working directory's
// symlinks are resolved first: filepath.Abs would join p to os.Getwd, which may
// return $PWD with symlinks in it, and cleaning a leading ".." against it as
// text would point at another directory than the kernel's.
func absPath(p string, windows bool) (string, error) {
	if windows {
		return filepath.Abs(p) //nolint:wrapcheck
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p), nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("get the working directory: %w", err)
	}
	wd, err = filepath.EvalSymlinks(wd)
	if err != nil {
		return "", fmt.Errorf("resolve the working directory: %w", err)
	}
	return filepath.Join(wd, p), nil
}

// resolveSymlinks resolves the symlinks in the absolute path p, even when p's
// final target does not exist yet (which filepath.EvalSymlinks refuses to do).
// It walks p one component at a time, keeping a resolved prefix that holds no
// symlinks. Components that do not exist are kept literally. It returns false if
// more than maxSymlinkHops symlinks are followed (a cycle), a link cannot be
// read, or a link target's starting point is not known.
//
// By default it resolves p the way the Unix kernel does: a symlink's target is
// spliced in front of the remaining components and resolved from the directory
// the symlink really lives in, and a ".." always steps up from the resolved
// prefix. Joining a link target and cleaning it as text instead would cancel
// "s/.." before following the symlink s, which the kernel does not do.
//
// With windowsClean it resolves p the way Windows does instead: a link target
// is joined with the resolved prefix and the remaining components and the whole
// is cleaned as text before the walk goes on, as os.Root models it on Windows.
func resolveSymlinks(p string, windowsClean bool) (string, bool) {
	// Fast path: a fully existing path resolves cleanly. Not for windowsClean:
	// filepath.EvalSymlinks steps ".." up from where a symlink leads even on
	// Windows, so an existing path would skip the Windows resolution.
	if !windowsClean {
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			return resolved, true
		}
	}
	resolved, rest := splitRoot(p)
	hops := 0
	for len(rest) > 0 {
		c := rest[0]
		rest = rest[1:]
		switch c {
		case ".":
			continue
		case "..":
			resolved = filepath.Dir(resolved)
			continue
		}
		next := filepath.Join(resolved, c)
		target, isLink, err := readSymlink(next)
		if err != nil {
			return "", false
		}
		if !isLink {
			// next is a directory, a file, or does not exist: keep it literally.
			resolved = next
			continue
		}
		hops++
		if hops > maxSymlinkHops {
			return "", false
		}
		var ok bool
		resolved, rest, ok = followLink(resolved, target, rest, windowsClean)
		if !ok {
			return "", false
		}
	}
	return normalizeExisting(resolved), true
}

// readSymlink returns the target of p if p is a symlink. It returns false
// without an error if p is not a symlink, does not exist, or has a name that is
// not a valid file name, in which case the walk keeps p literally.
func readSymlink(p string) (string, bool, error) {
	fi, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || invalidName(p, err) {
		// p does not exist, a component before it is not a directory, or p's
		// name is not a valid file name: the OS cannot follow p either.
		return "", false, nil
	}
	if err != nil {
		// Any other error (e.g. ENAMETOOLONG once the resolved path outgrows
		// PATH_MAX, which the kernel walking one directory at a time does not
		// hit) leaves it unknown whether p is a symlink.
		return "", false, fmt.Errorf("get a file's information: %w", err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		return "", false, nil
	}
	target, err := os.Readlink(p)
	if err != nil {
		return "", false, fmt.Errorf("read a symlink: %w", err)
	}
	return target, true, nil
}

// errWindowsInvalidName is ERROR_INVALID_NAME, returned on Windows for a
// name with a character a file name cannot have (e.g. "?" or "*").
const errWindowsInvalidName = syscall.Errno(123)

// invalidName reports whether err from stat'ing p says p's name is not a valid
// file name. The OS can then neither create nor follow it, so nothing is
// written through it, and the walk may keep it literally like a component that
// does not exist. Extraction then fails to create the entry with a warning, as
// it did before.
//
// ENAMETOOLONG says so only when p as a whole is shorter than PATH_MAX: p holds
// no symlinks, so the error then comes from a component longer than the file
// system's NAME_MAX. Otherwise it may come from the length of p alone, which
// the walk builds by expanding symlinks while the kernel follows them one at a
// time, so the kernel may still follow p. A name's length in bytes does not
// tell either: APFS accepts names up to 255 characters, not bytes.
func invalidName(p string, err error) bool {
	if errors.Is(err, syscall.ENAMETOOLONG) {
		return len(p) < pathMax()
	}
	return runtime.GOOS == goosWindows && errors.Is(err, errWindowsInvalidName)
}

// pathMax returns the length of the longest path the OS accepts, erring on the
// short side for an OS not listed.
func pathMax() int {
	if runtime.GOOS == "linux" {
		return 4096 //nolint:mnd
	}
	return 1024 //nolint:mnd
}

// followLink continues resolveSymlinks' walk through a symlink whose target is
// target, found in the resolved directory with the components rest left to
// walk. It returns the new resolved prefix and the components left, or false if
// target's starting point is not known.
func followLink(resolved, target string, rest []string, windowsClean bool) (string, []string, bool) {
	switch {
	case !filepath.IsAbs(target) && filepath.VolumeName(target) != "":
		// A drive-relative target such as "C:x" (Windows) resolves against that
		// drive's working directory, which is not known here.
		return "", nil, false
	case !filepath.IsAbs(target) && target != "" && os.IsPathSeparator(target[0]):
		// A target rooted without a volume such as `\x` (Windows): which volume
		// it starts from is not certain.
		return "", nil, false
	case windowsClean:
		if !filepath.IsAbs(target) {
			target = filepath.Join(resolved, target)
		}
		root, parts := splitRoot(filepath.Join(append([]string{target}, rest...)...))
		return root, parts, true
	case filepath.IsAbs(target):
		root, parts := splitRoot(target)
		return root, append(parts, rest...), true
	default:
		return resolved, append(splitPath(target), rest...), true
	}
}

// normalizeExisting rewrites the longest existing prefix of p, which holds no
// symlinks, with filepath.EvalSymlinks and re-attaches the rest. The prefix
// resolves to itself, but EvalSymlinks also normalizes how it is spelled (on
// Windows the case, short 8.3 names and the drive letter), so the result
// compares equal to the extraction directory, which is resolved the same way.
func normalizeExisting(p string) string {
	q := p
	var rest []string
	for {
		if resolved, err := filepath.EvalSymlinks(q); err == nil {
			return filepath.Join(append([]string{resolved}, rest...)...)
		}
		parent := filepath.Dir(q)
		if parent == q {
			return p
		}
		rest = append([]string{filepath.Base(q)}, rest...)
		q = parent
	}
}

// splitRoot splits p into its root (the volume and the leading separator, or
// "" for a relative path) and the remaining components.
func splitRoot(p string) (string, []string) {
	vol := filepath.VolumeName(p)
	rest := p[len(vol):]
	root := vol
	if rest != "" && os.IsPathSeparator(rest[0]) {
		root += string(filepath.Separator)
	}
	return root, splitPath(rest)
}

// splitPath splits p into its non-empty components. "/" separates them on
// every OS, as it does on Windows besides the backslash.
func splitPath(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool {
		return r == '/' || r == filepath.Separator
	})
}

// resolveSymlinksLexical is how aqua resolved a path before resolveSymlinks: it
// joins a dangling symlink's target to the symlink's lexical parent and cleans
// it as text. It is kept as one of the checks on Windows (see escapesDestOn).
// It returns false if a symlink cycle or an unreadable link is hit.
func (h *handler) resolveSymlinksLexical(p string, hops int) (string, bool) {
	if hops > maxSymlinkHops {
		return "", false
	}
	// Fast path: a fully existing path resolves cleanly.
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved, true
	}
	// p did not fully resolve. If p itself is a symlink (possibly dangling),
	// follow its target manually.
	if fi, err := os.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(p)
		if err != nil {
			return "", false
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(p), target)
		}
		return h.resolveSymlinksLexical(target, hops+1)
	}
	// p does not exist and is not a symlink. Resolve its parent so an escaping
	// symlink in an ancestor is still followed, then re-attach the base name.
	parent := filepath.Dir(p)
	if parent == p {
		return p, true
	}
	resolvedParent, ok := h.resolveSymlinksLexical(parent, hops)
	if !ok {
		return "", false
	}
	return filepath.Join(resolvedParent, filepath.Base(p)), true
}

// withinDest reports whether the cleaned path is h.dest itself or located inside
// it. It is used to reject archive entries whose destination escapes the
// extraction directory (e.g. via ".." in the archived path).
func (h *handler) withinDest(p string) bool {
	return within(h.dest, p)
}

// within reports whether the cleaned path p is dir itself or located inside it.
// It compares the paths lexically; it does not resolve symlinks (escapesDest
// does that).
func within(dir, p string) bool {
	p = filepath.Clean(p)
	dir = filepath.Clean(dir)
	if p == dir {
		return true
	}
	return strings.HasPrefix(p, dir+string(filepath.Separator))
}

func (h *handler) normalizePath(nameInArchive string) string {
	slashCount := strings.Count(nameInArchive, "/")
	backSlashCount := strings.Count(nameInArchive, "\\")
	if backSlashCount > slashCount && filepath.Separator != '\\' {
		return strings.ReplaceAll(nameInArchive, "\\", string(filepath.Separator))
	}
	return nameInArchive
}

func (h *handler) unarchive(ctx context.Context, fileName, file string) error {
	archiveFile, err := os.Open(file)
	if err != nil {
		return fmt.Errorf("open a files: %w", err)
	}
	defer archiveFile.Close()

	format, input, err := identify(ctx, fileName, archiveFile)
	if err != nil {
		return err
	}

	if extractor, ok := format.(archives.Extractor); ok {
		if err := osfile.MkdirAll(h.dest); err != nil {
			return fmt.Errorf("create a destination directory: %w", err)
		}

		if err := extractor.Extract(ctx, input, h.HandleFile); err != nil {
			return fmt.Errorf("extract files: %w", err)
		}
		if len(h.sparseMembers) > 0 {
			return h.extractSparseMembers(ctx, file)
		}
		return nil
	}
	if decomp, ok := format.(archives.Decompressor); ok {
		return h.decompress(input, decomp)
	}
	return errUnsupportedFileFormat
}

// identify returns the archive's format, going by its name and then, when that fails,
// by the content alone.
//
// A name is taken at its word first. A name ending in .tar.gz matches gzip, and the
// gzip reader then opens the content to look for the archive inside -- which fails for a release that named a plain tar or an
// xz-compressed tar that way: grampelberg/kty v0.2.1's kty-0.2.1-darwin-arm64.tar.gz,
// awslabs/dynein v0.2.0's .tar.gz assets and librespeed/speedtest-cli before v1.0.4
// are all of these. The content's magic bytes say what it actually is.
func identify(ctx context.Context, fileName string, file io.Reader) (archives.Format, io.Reader, error) {
	format, input, err := archives.Identify(ctx, fileName, file)
	if err == nil {
		return format, input, nil
	}
	// Identify hands back the stream at where it started, even when it fails: a file is
	// sought back, and anything else is replayed from what it buffered.
	format, input, contentErr := archives.Identify(ctx, "", input)
	if contentErr != nil {
		// The error by name is the one that says what the name promised.
		return nil, nil, fmt.Errorf("identify the format: %w", err)
	}
	return format, input, nil
}

// isGNUSparse reports whether f is a GNU sparse tar entry. Such entries are
// stored either in the old GNU sparse format (Typeflag TypeGNUSparse) or the
// PAX-based GNU sparse 0.x/1.0 format (a GNU.sparse.* extended header record).
// Go's archive/tar cannot reliably extract these, so aqua falls back to the
// system tar command when one is found.
func isGNUSparse(f archives.FileInfo) bool {
	th, ok := f.Header.(*tar.Header)
	if !ok {
		return false
	}
	if th.Typeflag == tar.TypeGNUSparse {
		return true
	}
	for k := range th.PAXRecords {
		if strings.HasPrefix(k, "GNU.sparse.") {
			return true
		}
	}
	return false
}

// extractSparseMembers restores the archive's GNU sparse members as sparse files
// with the system tar command, which Go's archive/tar cannot do (it rejects some
// GNU sparse archives outright, e.g. "sparse file contains unreferenced data").
// Only the sparse members recorded during the walk are extracted; every other
// entry (symlinks, directories, regular files) has already been written under the
// hardened Go walk's containment checks.
//
// The system tar applies no containment of its own, so it is kept away from the
// install directory entirely: it extracts into an empty staging directory, and
// aqua then moves each member to its validated destination itself. Two properties
// are needed for that to be airtight, and both are enforced below:
//
//   - the system tar must not select any entry other than the sparse members
//     (validateSparseMember), otherwise it could plant a symlink pointing outside
//     the staging directory and write a later entry through it; and
//   - each member's destination must not resolve outside dest through a symlink
//     the walk planted (escapesDest, re-checked at the moment of the move).
//
// A tar binary on PATH is required; on macOS and Linux it is available by
// default. The system tar auto-detects the compression (gzip, xz, zstd, ...) from
// the archive content, so no compression flag is needed.
func (h *handler) extractSparseMembers(ctx context.Context, file string) error {
	for _, m := range h.sparseMembers {
		if err := h.validateSparseMember(m); err != nil {
			return err
		}
	}
	if h.executor == nil {
		return errors.New("cannot extract a GNU sparse archive: no command executor is available")
	}
	h.logger.Warn("the archive contains GNU sparse files unsupported by the Go tar reader; extracting them with the system tar command")

	// The staging directory is created inside dest so that it is on the same
	// filesystem, which keeps the move below a rename that preserves each file's
	// sparse allocation. It is removed again whether or not the extraction
	// succeeds.
	stagingDir, err := os.MkdirTemp(h.dest, ".aqua-sparse-")
	if err != nil {
		return fmt.Errorf("create a staging directory for GNU sparse files: %w", err)
	}
	defer os.RemoveAll(stagingDir)

	args, cmdDir, removeArchive, err := sparseTarArgs(stagingDir, file)
	if err != nil {
		return err
	}
	defer removeArchive()
	for _, m := range h.sparseMembers {
		args = append(args, m.name)
	}
	cmd := osexec.Command(ctx, "tar", args...)
	cmd.Dir = cmdDir
	if _, err := h.executor.ExecAndOutputWhenFailure(cmd); err != nil {
		return fmt.Errorf("extract GNU sparse files with the system tar command (a `tar` binary on PATH is required for GNU sparse archives): %w", err)
	}

	for _, m := range h.sparseMembers {
		if err := h.moveSparseMember(stagingDir, m); err != nil {
			return err
		}
	}
	return nil
}

// sparseTarArgs returns the arguments of the system tar that extracts the
// archive file into stagingDir, without the member operands, the directory to
// run it in, and a function that removes what it created.
func sparseTarArgs(stagingDir, file string) ([]string, string, func(), error) {
	if runtime.GOOS != goosWindows {
		// "--" terminates option parsing so a member name starting with "-" is
		// treated as an operand, not a flag.
		return []string{"-x", "-f", file, "-C", stagingDir, "--"}, "", func() {}, nil
	}
	// On Windows the tar runs in the staging directory and is given the archive
	// by a path relative to it, so it gets no absolute path. The tar of Git for
	// Windows (GNU tar built on MSYS) fails on a path like "C:\...": it takes
	// the archive name for host:path on a remote host because of the colon
	// ("Cannot connect to C: resolve failed"), and can't open it as the
	// directory of -C.
	// Other OSes keep the absolute paths: they resolve ".." physically, so a
	// relative path built lexically breaks when dest is reached through a
	// symbolic link. Windows folds ".." lexically.
	archive, removeArchive, err := archivePathFrom(stagingDir, file)
	if err != nil {
		return nil, "", nil, err
	}
	return []string{"-x", "-f", archive, "--"}, stagingDir, removeArchive, nil
}

// archivePathFrom returns the path of the archive file relative to dir, with
// slashes, which both GNU tar and bsdtar on Windows accept. It starts with
// "..", so it has no colon before the first slash. On Windows no relative path
// leads to another volume, so if the archive is on another volume than dir, it
// is copied next to dir first. The returned function removes the copy.
func archivePathFrom(dir, file string) (string, func(), error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", nil, fmt.Errorf("get the absolute path of the staging directory for GNU sparse files: %w", err)
	}
	absFile, err := filepath.Abs(file)
	if err != nil {
		return "", nil, fmt.Errorf("get the absolute path of the archive: %w", err)
	}
	if rel, err := filepath.Rel(absDir, absFile); err == nil {
		return filepath.ToSlash(rel), func() {}, nil
	}
	cp, err := copyToTemp(filepath.Dir(absDir), absFile)
	if err != nil {
		return "", nil, fmt.Errorf("copy the archive next to the staging directory for GNU sparse files: %w", err)
	}
	remove := func() { _ = os.Remove(cp) }
	rel, err := filepath.Rel(absDir, cp)
	if err != nil {
		remove()
		return "", nil, fmt.Errorf("get the relative path of the archive: %w", err)
	}
	return filepath.ToSlash(rel), remove, nil
}

// copyToTemp copies the file src to a new temporary file in dir, and returns its path.
func copyToTemp(dir, src string) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", fmt.Errorf("open a file: %w", err)
	}
	defer in.Close()
	out, err := os.CreateTemp(dir, ".aqua-sparse-archive-")
	if err != nil {
		return "", fmt.Errorf("create a temporary file: %w", err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(out.Name())
		return "", fmt.Errorf("copy a file: %w", err)
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(out.Name())
		return "", fmt.Errorf("close a file: %w", err)
	}
	return out.Name(), nil
}

// tarMemberMetaChars are the characters a sparse member's name may not contain.
// bsdtar -- the tar of macOS, FreeBSD and Windows -- matches the member operands
// of an extraction as shell globs, so an entry named "*" would make it extract
// every member of the archive. Backslash is rejected too: it is the escape
// character of that glob syntax, and it is the one character normalizePath
// rewrites, so a name containing it would be validated at a different path from
// the one the system tar writes.
const tarMemberMetaChars = `*?[\`

// validateSparseMember reports whether m's name can be handed to the system tar
// as a member operand without selecting any other entry of the archive. tar
// matches an operand as a pattern rather than as a literal name: bsdtar
// glob-matches it, and every tar also selects the entries below "<name>/". A
// member that selected other entries would let the system tar write entries the
// Go walk never validated -- including a symlink pointing outside the staging
// directory followed by a regular file written through it, which escapes.
func (h *handler) validateSparseMember(m sparseMember) error {
	if strings.ContainsAny(m.name, tarMemberMetaChars) {
		return fmt.Errorf("%w: %s", errSparseMemberName, m.name)
	}
	name := cleanMemberName(m.name)
	selected := 0
	for _, entry := range h.entryNames {
		switch e := cleanMemberName(entry); {
		case e == name:
			// The member selects itself once; a second entry of the same name is
			// selected too, and the system tar would extract both.
			selected++
		case strings.HasPrefix(e, name+"/"):
			return fmt.Errorf("%w: %s also selects %s", errSparseMemberName, m.name, entry)
		}
	}
	if selected != 1 {
		return fmt.Errorf("%w: %s selects %d entries", errSparseMemberName, m.name, selected)
	}
	return nil
}

// cleanMemberName normalizes an entry name the way tar does before matching it,
// so that "./foo" and "foo" compare equal. Names in a tar archive are always
// slash-separated, hence path rather than filepath.
func cleanMemberName(name string) string {
	return path.Clean("/" + name)
}

// moveSparseMember moves one extracted sparse member out of the staging
// directory to its destination. os.Rename preserves the file's sparse allocation
// and, unlike an O_CREATE write, replaces a symlink standing at dstPath rather
// than following it.
func (h *handler) moveSparseMember(stagingDir string, m sparseMember) error {
	srcPath := filepath.Join(stagingDir, m.name)
	if !within(stagingDir, srcPath) {
		return fmt.Errorf("%w: %s", errEscapeDest, m.name)
	}
	// Re-validate the destination now that the walk has planted every symlink the
	// archive contains. A member whose destination resolves outside dest --
	// through a symlink planted by any entry, regardless of archive order -- must
	// not be moved there, because creating its parent directories would follow
	// that symlink out of dest.
	if h.escapesDest(m.dstPath) {
		return fmt.Errorf("%w: %s", errEscapeDest, m.name)
	}
	if err := osfile.MkdirAll(filepath.Dir(m.dstPath)); err != nil {
		return fmt.Errorf("create a directory for a GNU sparse file: %w", err)
	}
	if err := os.Rename(srcPath, m.dstPath); err != nil {
		return fmt.Errorf("move an extracted GNU sparse file to the extraction directory: %w", err)
	}
	return nil
}

func (h *handler) decompress(input io.Reader, decomp archives.Decompressor) error {
	rc, err := decomp.OpenReader(input)
	if err != nil {
		return fmt.Errorf("open a decompressed file: %w", err)
	}
	defer rc.Close()
	if err := osfile.MkdirAll(h.dest); err != nil {
		return fmt.Errorf("create a directory (%s): %w", h.dest, err)
	}
	dst, err := os.Create(filepath.Join(h.dest, decompressedName(h.filename)))
	if err != nil {
		return fmt.Errorf("create a destination file: %w", err)
	}
	defer dst.Close()
	if _, err := io.Copy(dst, rc); err != nil {
		return fmt.Errorf("copy decompressed data: %w", err)
	}
	return nil
}
