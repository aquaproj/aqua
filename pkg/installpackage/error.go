package installpackage

import "errors"

// ErrPrepareFailure is returned when some packages fail before they are installed: their
// definitions can't be resolved from the registries, or their links can't be created.
// The other packages are still processed, so a caller can go on to other configuration
// files and fail at the end.
var ErrPrepareFailure = errors.New("it failed to resolve or link some packages")

var (
	errExePathIsDirectory    = errors.New("exe_path is directory")
	errChmod                 = errors.New("add the permission to execute the command")
	errInstallFailure        = errors.New("it failed to install some packages")
	errGoInstallForbidLatest = errors.New(`the version "latest" is forbidden. Please specify Git tag or commit sha`)
	errInvalidChecksum       = errors.New("checksum is invalid")
	errChecksumIsRequired    = errors.New("checksum is required")
	errNoAsset               = errors.New("no asset is released for this version")
	// errCargoVersionLeadingHyphen is returned when the version passed to cargo starts with '-',
	// which cargo would read as an option.
	errCargoVersionLeadingHyphen = errors.New("the version passed to cargo must not start with '-'")
)

var (
	errNoChecksumInLockFile = errors.New("the lock file entry has no checksum")
	errPkgNameIsEmpty       = errors.New("the package name is empty")
	errPkgVersionIsEmpty    = errors.New("the package version is empty")
	// errNotInLockFile is what a package missing from an existing lock file gets.
	// The lock file is what aqua installs from, so the fix is to put the package in
	// it, not to work around it.
	errNotInLockFile = errors.New(`the package isn't in the lock file. Please run "aqua lock update"`)
	errLockFile      = errors.New("some packages can't be installed from the lock file")
	errNoLockSource  = errors.New("a package from the lock file can't be installed without its registry")
)
