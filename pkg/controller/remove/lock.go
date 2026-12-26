package remove

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/lockfile"
	"github.com/aquaproj/aqua/v2/pkg/lockresolve"
	"github.com/aquaproj/aqua/v2/pkg/runtime"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

// lockedTarget is a package of aqua.yaml with the lock file entry it is resolved through.
type lockedTarget struct {
	pkg   *aqua.Package
	entry *lockfile.Entry
}

// removeLockedPackages removes the packages named on the command line that the lock file
// has, reading only what each of them needs, and returns the names it couldn't find there.
//
// Without a lock file, where a package is defined is only known by reading every registry.
// The lock file says which registry each package was resolved from, and the standard
// registry is read a package and a version at a time from aqua-registry-g2, so a package
// it has is resolved as which resolves one: an unreadable registry the package doesn't
// come from can't fail removing it.
//
// The paths removed are those of the locked version's definition. For most package types
// the path is the repository's directory, every version of it included. Which repository
// another version uses isn't known from one version's definition, so it isn't looked at.
func (c *Controller) removeLockedPackages(ctx context.Context, logger *slog.Logger, cfg *aqua.Config, cfgFilePath string, pkgNames []string) ([]string, error) {
	lf, err := lockfile.ReadFile(filepath.Join(filepath.Dir(cfgFilePath), lockfile.FileName))
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	if lf == nil {
		return pkgNames, nil
	}
	src := lockresolve.NewSource(c.g2, lockresolve.NewRegistries(c.registryInstaller, cfg, cfgFilePath, lf))
	var rest []string
	for _, pkgName := range pkgNames {
		targets, err := lockedTargets(cfg, lf, c.runtime, pkgName)
		if err != nil {
			return nil, err
		}
		if targets == nil {
			// Not declared in aqua.yaml, or not in the lock file: found the way it is
			// without a lock file, among every registry.
			rest = append(rest, pkgName)
			continue
		}
		logger := logger.With("package_name", pkgName)
		pkgInfos, err := c.lockedPackageInfos(ctx, logger, src, pkgName, targets)
		if err != nil {
			return nil, err
		}
		for _, pkgInfo := range pkgInfos {
			if err := c.removePackage(logger, c.rootDir, pkgInfo); err != nil {
				return nil, fmt.Errorf("remove a package: %w", slogerr.With(err,
					"package_name", pkgName,
				))
			}
		}
	}
	return rest, nil
}

// lockedPackageInfos reads the definition of every version of the package, and checks the
// paths and the file names of each before any version is removed: the definitions come
// from registries that aqua.yaml may name without the policy allowing them, and one with an
// invalid path or file name leaves every version of the package as it is. The file names
// are checked only when links are removed, since only the links' paths are built from them.
func (c *Controller) lockedPackageInfos(ctx context.Context, logger *slog.Logger, src *lockresolve.Source, pkgName string, targets []*lockedTarget) ([]*registry.PackageInfo, error) {
	pkgInfos := make([]*registry.PackageInfo, 0, len(targets))
	for _, t := range targets {
		// A lock file that disagrees with the registry fails here, as it does for
		// which: it is to be brought up to date rather than worked around by
		// reading every registry.
		def, err := src.Locked(ctx, logger, t.pkg, t.entry)
		if err != nil {
			return nil, fmt.Errorf("read the package from its registry: %w", slogerr.With(err,
				"package_name", pkgName,
				"package_version", t.pkg.Version,
			))
		}
		pkgInfo := def.PackageInfo()
		if c.mode.Package {
			if _, err := pkgInfo.PkgPaths(); err != nil {
				return nil, fmt.Errorf("get the paths of the package: %w", slogerr.With(err,
					"package_name", pkgName,
					"package_version", t.pkg.Version,
				))
			}
		}
		if c.mode.Link {
			if err := pkgInfo.ValidateFileNames(); err != nil {
				return nil, fmt.Errorf("validate the file names of the package: %w", slogerr.With(err,
					"package_name", pkgName,
					"package_version", t.pkg.Version,
				))
			}
		}
		pkgInfos = append(pkgInfos, pkgInfo)
	}
	return pkgInfos, nil
}

// lockedTargets is the packages of aqua.yaml a package name on the command line names, each
// with the lock file entry to resolve it through, or nil when there is none or one of them
// has no entry. A version whose entries are all ones the registry has no build for yet has
// nothing installed, and is no target.
//
// A name carries no version, so every version aqua.yaml declares the package at is a
// target. The entry for this environment is preferred, and another environment's entry of
// the same version is used when there is none: the definition it resolves to has the same
// paths for every package type whose path doesn't depend on the environment.
func lockedTargets(cfg *aqua.Config, lf *lockfile.LockFile, rt *runtime.Runtime, arg string) ([]*lockedTarget, error) {
	registryName, name := parsePkgName(arg)
	var targets []*lockedTarget
	declared := false
	for _, pkg := range cfg.Packages {
		if pkg == nil || pkg.Registry != registryName || pkg.Name != name {
			continue
		}
		declared = true
		key, err := lockfile.NewKey(pkg)
		if err != nil {
			return nil, err //nolint:wrapcheck
		}
		if !lf.Has(key) {
			return nil, nil
		}
		entry := entryToRemove(lf, key, rt)
		if entry == nil {
			// Every entry of the version is one the registry has no build for yet,
			// so nothing of it can have been installed.
			continue
		}
		targets = append(targets, &lockedTarget{pkg: pkg, entry: entry})
	}
	if declared && targets == nil {
		// Found, with nothing installed to remove: not something to look for among
		// every registry.
		return []*lockedTarget{}, nil
	}
	return targets, nil
}

// entryToRemove is the entry the package's paths are read through: the one for this
// environment, or another environment's when there is none or the registry has no build
// for this one yet. It is nil when every entry is one the registry has no build for yet.
func entryToRemove(lf *lockfile.LockFile, key *lockfile.Key, rt *runtime.Runtime) *lockfile.Entry {
	if entry := lf.Find(key, rt); entry != nil && !entry.IsPending() {
		return entry
	}
	return anyEntry(lf, key)
}

// anyEntry is an entry of the package for whichever environment comes first,
// leaving out the entries the registry has no build for yet: there is no definition to read
// the paths from.
func anyEntry(lf *lockfile.LockFile, key *lockfile.Key) *lockfile.Entry {
	for _, e := range lf.Packages {
		if key.Match(e) && !e.IsPending() {
			return e
		}
	}
	return nil
}
