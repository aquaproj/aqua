package lockupdate

import (
	"context"
	"log/slog"
	"maps"
	"slices"

	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/lockfile"
	"github.com/aquaproj/aqua/v2/pkg/lockresolve"
)

// hasOpenEntries says whether the lock file has entries of the package that the run
// resolves again without --force: entries for an environment aqua-registry-g2 had no
// build for yet, and entries without a checksum.
//
// An entry without a checksum is either a type that takes none, which resolving again
// leaves as it is, or an entry the registry had no build for that a version of aqua
// before pending_until wrote without it. The entry itself doesn't say which, because the
// type is the registry's. Only aqua-registry-g2 records pending environments, so only
// its packages are looked at.
func hasOpenEntries(lf *lockfile.LockFile, cfg *aqua.Config, pkg *aqua.Package) bool {
	if !lockresolve.IsStandard(cfg.Registries[pkg.Registry]) {
		return false
	}
	for _, e := range lf.Entries(pkg.Name, pkg.Version) {
		if e.IsPending() || e.Checksum == "" {
			return true
		}
	}
	return false
}

// updateOpenEntries resolves a package whose lock file entries hasOpenEntries says are
// open again, and replaces those entries with what the registry says now: an entry for an
// environment it has a build for now, a pending one while it is still waiting, and none
// once it has given up. The other entries are compared with the registry, as install
// does, and kept as they are: the lock file exists to keep them.
//
// An entry that doesn't match the registry fails the package, and nothing of it changes:
// the registry was generated again since the entry was written, and which answer is right
// is for "aqua lock update --force" to decide.
func (c *Controller) updateOpenEntries(ctx context.Context, logger *slog.Logger, lf *lockfile.LockFile, rgsts *lockresolve.Registries, pkg *aqua.Package) (bool, error) {
	defs, err := c.resolve(ctx, logger, rgsts, pkg)
	if err != nil {
		return false, err
	}
	entries, err := mergeOpenEntries(lf.Entries(pkg.Name, pkg.Version), defs)
	if err != nil {
		return false, err
	}
	if !lf.Replace(pkg.Name, pkg.Version, entries) {
		return false, nil
	}
	logger.Info("update the entries the registry had no build for", "environments", len(entries))
	return true, nil
}

// mergeOpenEntries is the entries of a package after replacing the open ones with defs, the
// registry's definitions of the package.
func mergeOpenEntries(entries []*lockfile.Entry, defs []*lockfile.Package) ([]*lockfile.Entry, error) {
	kept, open, err := splitOpenEntries(entries, defs)
	if err != nil {
		return nil, err
	}
	merged := kept
	for _, def := range defs {
		if !slices.ContainsFunc(open, func(e *lockfile.Entry) bool { return sameEnvironment(e, def) }) {
			// An environment the lock file had no open entry for. A new one is
			// added by "aqua lock update --force", the way it always has been.
			continue
		}
		if slices.ContainsFunc(kept, func(e *lockfile.Entry) bool { return sameEnvironment(e, def) }) {
			continue
		}
		merged = append(merged, def.Entry())
	}
	return merged, nil
}

// splitOpenEntries divides the entries into those to keep, each checked against the
// registry's definition, and the open ones to replace.
func splitOpenEntries(entries []*lockfile.Entry, defs []*lockfile.Package) ([]*lockfile.Entry, []*lockfile.Entry, error) {
	var kept, open []*lockfile.Entry
	for _, e := range entries {
		if e.IsPending() {
			open = append(open, e)
			continue
		}
		def := describing(defs, e)
		if e.Checksum == "" && (def == nil || def.NeedsChecksum()) {
			// Written without the checksum the type needs: a pending entry a
			// version of aqua before pending_until rewrote.
			open = append(open, e)
			continue
		}
		if def == nil {
			return nil, nil, lockresolve.ErrNotInRegistry
		}
		if err := lockresolve.Check(e, def); err != nil {
			return nil, nil, err //nolint:wrapcheck
		}
		kept = append(kept, e)
	}
	return kept, open, nil
}

// describing is the definition, of an environment the registry has a build for, that the
// entry describes, or nil.
func describing(defs []*lockfile.Package, e *lockfile.Entry) *lockfile.Package {
	for _, def := range defs {
		if !def.IsPending() && e.Describes(def) {
			return def
		}
	}
	return nil
}

// sameEnvironment says whether the entry and the definition are for the same os, arch and
// variants. The linked libc isn't compared: a pending entry has none, and the build added
// for its environment says which it is.
func sameEnvironment(e *lockfile.Entry, def *lockfile.Package) bool {
	return e.OS == def.OS && e.Arch == def.Arch && maps.Equal(e.Variants, def.Variants)
}
