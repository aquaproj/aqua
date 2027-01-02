package installpackage

import (
	"context"
	"log/slog"

	"github.com/aquaproj/aqua/v2/pkg/checksum"
	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/lockfile"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
	"golang.org/x/sync/errgroup"
)

// Target is a package to install, together with the checksum its download must match
// when one is already known.
//
// The checksum travels beside the package rather than inside it because it belongs to
// one downloaded artifact, whereas config.Package describes the package itself. It
// fills ParamInstallPackage.Checksum, the same slot a checksum read from
// aqua-checksums.json fills; a package resolved from a registry leaves it empty and
// the installer looks the checksum up as it always has.
type Target struct {
	Pkg      *config.Package
	Checksum *checksum.Checksum
	// Locked says the package came from the lock file. Its signatures were verified
	// when the entry was written, and the checksum the entry recorded stands for them,
	// so the install verifies the checksum alone unless the caller asks for more.
	Locked bool
	// Entry is the lock file entry a locked target came from, until the installer has
	// read the definition from the registry. Until then Pkg knows only the package's
	// name and the lock file's commands, and nothing to download from.
	Entry *lockfile.Entry
}

// LockSource reads the definition of a locked package from its registry. See
// lockresolve.Locked.
type LockSource interface {
	Locked(ctx context.Context, logger *slog.Logger, pkg *aqua.Package, entry *lockfile.Entry) (*lockfile.Package, error)
}

// SplitByLockFile divides the packages in cfg into those to install from the lock
// file and those to resolve through a registry.
//
// A package the lock file describes but not for this machine is in neither: it has no
// build here, which aqua passes over rather than fails on. One whose entry for this
// machine is one the registry has no build for yet is locked, and the installer fails it
// after creating its links (see resolveLockedTargets).
//
// Which one a package takes is decided by the lock file as a whole, not per package.
// No lock file means the repository hasn't adopted one, so everything goes to the
// registries exactly as before. A lock file that exists is the authority on what is
// installed: every package must be in it, and one that is missing is reported rather
// than looked up, because silently reading a registry would install something the lock
// file never recorded a checksum for.
//
// Nothing is read from a registry here. A locked target carries the entry, and the
// installer reads the definition, and compares the commands with it, before it creates
// any link. A pending entry has no definition to read, and its commands are used as the
// lock file has them: they only make links to aqua-proxy, which then says the build
// isn't there yet.
func SplitByLockFile(logger *slog.Logger, lf *lockfile.LockFile, cfg *aqua.Config, rt *runtime.Runtime) ([]*Target, []*aqua.Package, error) {
	if lf == nil {
		return nil, cfg.Packages, nil
	}
	locked := make([]*Target, 0, len(cfg.Packages))
	failed := false
	for _, pkg := range cfg.Packages {
		logger := logger.With("package_name", pkg.Name, "package_version", pkg.Version)
		t, err := lockedTarget(lf, cfg, pkg, rt)
		if err != nil {
			failed = true
			slogerr.WithError(logger, err).Error("install the package from the lock file")
			continue
		}
		if t == nil {
			// The package supports no build for this machine. That is a property
			// of the package rather than a problem with the lock file, and aqua
			// has always passed over such a package rather than failing on it.
			logger.Debug("the package isn't supported on this environment")
			continue
		}
		logger.Debug("install the package from the lock file")
		locked = append(locked, t)
	}
	if failed {
		return nil, nil, errLockFile
	}
	return locked, nil, nil
}

func lockedTarget(lf *lockfile.LockFile, cfg *aqua.Config, pkg *aqua.Package, rt *runtime.Runtime) (*Target, error) {
	if pkg.Name == "" {
		return nil, errPkgNameIsEmpty
	}
	if pkg.Version == "" {
		return nil, errPkgVersionIsEmpty
	}
	if err := aqua.ValidateVersion(pkg.Version); err != nil {
		return nil, err //nolint:wrapcheck
	}
	if err := pkg.ValidateVars(); err != nil {
		return nil, err //nolint:wrapcheck
	}
	// The aliases come from aqua.yaml and are joined into the paths of the links, which
	// are created for every target, a pending one included, before it is installed.
	if err := pkg.ValidateCommandAliases(); err != nil {
		return nil, err //nolint:wrapcheck
	}
	key, err := lockfile.NewKey(pkg)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	entry := lf.Find(key, rt)
	if entry == nil {
		// Two different things look the same here, and the lock file tells them
		// apart. Entries for the package but none for this machine means the
		// package has no build for it, which is what supported_envs says and what
		// aqua passes over. No entries at all means the lock file doesn't know the
		// package, which is a file to bring up to date.
		if lf.Has(key) {
			return nil, nil //nolint:nilnil
		}
		return nil, slogerr.With(errNotInLockFile, "vars", key.Vars()) //nolint:wrapcheck
	}
	if err := entry.CheckCommands(); err != nil {
		return nil, err //nolint:wrapcheck
	}
	return &Target{
		Pkg: &config.Package{
			Package:     pkg,
			PackageInfo: CommandsPackageInfo(pkg.Name, entry),
			Registry:    cfg.Registries[pkg.Registry],
		},
		Locked: true,
		Entry:  entry,
	}, nil
}

// CommandsPackageInfo is a package definition holding nothing but the entry's commands.
//
// It stands in for the definition until the registry's has been read, and where only the
// command names matter, such as finding the package a command belongs to. It names no
// download, so nothing can be installed from it.
func CommandsPackageInfo(name string, entry *lockfile.Entry) *registry.PackageInfo {
	files := make([]*registry.File, len(entry.Commands))
	for i, cmd := range entry.Commands {
		files[i] = &registry.File{Name: cmd}
	}
	return &registry.PackageInfo{
		Name:  name,
		Files: files,
	}
}

// resolveLockedTargets reads the definition of every locked target from its registry, and
// says whether one couldn't be read. A target that couldn't is dropped.
//
// It runs before links are created, including for "aqua install -l": a link is created for
// every command of a package, and the commands are the lock file's until they have been
// compared with the registry's definition. A lock file listing a command such as git for a
// package that doesn't have it would otherwise shadow the system's git.
//
// A target whose entry the registry has no build for yet is failed without reading its
// registry, and returned apart, to get links and nothing else. A link of its commands
// leads to aqua-proxy, which says the build isn't there yet, rather than to the system's
// command of the same name or to none: the commands are the ones the package had before,
// which are what the project expects to run.
//
// The targets are read in parallel, as many at a time as installing them, since reading
// one is mostly a download. The targets come back in the order they were given, and a
// failure is logged once they have all been read, in that order too.
//
// A locked target the tags or the names leave out is dropped without reading its
// registry, and gets no links either. Reading it would let a registry the run doesn't
// need, such as a private one the machine can't reach, fail the run.
func (is *Installer) resolveLockedTargets(ctx context.Context, logger *slog.Logger, targets []*Target, param *ParamInstallPackages) ([]*Target, []*Target, bool) {
	kept, pending := filterLockedTargets(targets, param)
	failed := false
	for _, t := range pending {
		slogerr.WithError(targetLogger(logger, t), t.Entry.PendingError()).Error("install the package")
		failed = true
	}

	resolved := make([]*Target, len(kept))
	errs := make([]error, len(kept))
	eg := &errgroup.Group{}
	eg.SetLimit(is.maxParallelism)
	for i, t := range kept {
		if t.Entry == nil {
			resolved[i] = t
			continue
		}
		eg.Go(func() error {
			// A failure drops the target and the others go on, so nothing is
			// returned to the group.
			resolved[i], errs[i] = resolveLocked(ctx, targetLogger(logger, t), param.LockSource, t, is.runtime)
			return nil
		})
	}
	_ = eg.Wait()

	ret := make([]*Target, 0, len(kept))
	for i, t := range kept {
		if err := errs[i]; err != nil {
			slogerr.WithError(targetLogger(logger, t), err).Error("read the package from its registry")
			failed = true
			continue
		}
		ret = append(ret, resolved[i])
	}
	return ret, pending, failed
}

// filterLockedTargets drops the locked targets the tags or the names leave out, and sets
// apart the ones the registry has no build for yet.
//
// Filtered first, one at a time: the names a target matches are recorded in
// param.FoundNames. They are recorded here because a target whose registry can't be read
// is dropped later, and would otherwise be reported as not found too.
func filterLockedTargets(targets []*Target, param *ParamInstallPackages) ([]*Target, []*Target) {
	kept := make([]*Target, 0, len(targets))
	var pending []*Target
	for _, t := range targets {
		if t.Entry == nil {
			kept = append(kept, t)
			continue
		}
		if !aqua.FilterPackageByTag(t.Pkg.Package, param.Tags, param.ExcludedTags) || !filterPackageByNames(t.Pkg, param.Names, param.FoundNames) {
			continue
		}
		if t.Entry.IsPending() {
			pending = append(pending, t)
			continue
		}
		kept = append(kept, t)
	}
	return kept, pending
}

func targetLogger(logger *slog.Logger, t *Target) *slog.Logger {
	return logger.With(
		"package_name", t.Pkg.Package.Name,
		"package_version", t.Pkg.Package.Version,
		"registry", t.Pkg.Package.Registry,
	)
}

// resolveLocked reads the definition of a locked target from its registry, with the
// checksum the lock file recorded.
func resolveLocked(ctx context.Context, logger *slog.Logger, src LockSource, t *Target, rt *runtime.Runtime) (*Target, error) {
	if src == nil {
		return nil, errNoLockSource
	}
	def, err := src.Locked(ctx, logger, t.Pkg.Package, t.Entry)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	// The file names come from the registry's definition, and are joined into the paths
	// of the links, which are created before the package is installed.
	if err := def.PackageInfo().ValidateFileNames(); err != nil {
		return nil, err //nolint:wrapcheck
	}
	return NewTarget(t.Pkg.Package, def, t.Pkg.Registry, rt)
}

// NewTarget is a target to install a locked package from its definition, which carries
// the lock file's checksum.
func NewTarget(pkg *aqua.Package, def *lockfile.Package, rgst *aqua.Registry, rt *runtime.Runtime) (*Target, error) {
	if def.Checksum == "" && def.NeedsChecksum() {
		return nil, errNoChecksumInLockFile
	}
	p := &config.Package{
		Package:     pkg,
		PackageInfo: def.PackageInfo(),
		Registry:    rgst,
	}
	t := &Target{Pkg: p, Locked: true}
	if def.Checksum == "" {
		return t, nil
	}
	// The ID is what aqua-checksums.json keys an entry by. Nothing reads it here,
	// since the checksum is already in hand, but computing it keeps a verification
	// failure naming the same thing it would on the registry path.
	id, err := p.ChecksumID(rt)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	t.Checksum = &checksum.Checksum{
		ID:        id,
		Checksum:  def.Checksum,
		Algorithm: def.ChecksumAlgorithm,
	}
	return t, nil
}

// listTargets returns everything to install: the packages the lock file describes,
// followed by the ones resolved through a registry.
func (is *Installer) listTargets(logger *slog.Logger, param *ParamInstallPackages) ([]*Target, bool) {
	fromRegistry, failed := config.ListPackages(logger, param.Config, is.runtime, param.Registries)
	targets := make([]*Target, 0, len(fromRegistry)+len(param.LockedPackages))
	for _, pkg := range fromRegistry {
		targets = append(targets, &Target{Pkg: pkg})
	}
	return append(targets, param.LockedPackages...), failed
}

// targetPackages drops the checksums, for the steps that only need the packages.
func targetPackages(targets []*Target) []*config.Package {
	pkgs := make([]*config.Package, len(targets))
	for i, t := range targets {
		pkgs[i] = t.Pkg
	}
	return pkgs
}
