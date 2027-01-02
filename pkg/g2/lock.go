package g2

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/domain"
	"github.com/aquaproj/aqua/v2/pkg/lockfile"
	"github.com/aquaproj/aqua/v2/pkg/resolve"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

// RegistryType is the registry type recorded in a lock entry resolved from g2.
//
// g2 is read as files in a GitHub repository, the same way a github_content registry
// is, so an entry from it names that type rather than inventing one. What makes it g2
// is the repository, which the entry also records.
const RegistryType = "github_content"

// LockPackages converts a package version's registry.json into lock file entries,
// one per environment.
//
// The conversion is a copy rather than a transformation: registry.json is already
// resolved for each environment, and a lock entry is the same thing plus the package
// name, the version and where it came from. Anything computed here would be a second
// place for the two formats to disagree.
//
// An environment the registry is still waiting for becomes an entry too, one that says
// so and holds nothing to install from but the names of its commands (see
// lockfile.Package.PendingUntil). Once Pending.Until has passed, the environments left
// are ones the registry gave up on, and they get no entry.
func (c *Client) LockPackages(reg *Registry, pkgName, version string) []*lockfile.Package {
	pending := reg.ActivePending(c.now())
	pkgs := make([]*lockfile.Package, 0, len(reg.Assets)+len(pendingEnvironments(pending)))
	for _, asset := range reg.Assets {
		pkgs = append(pkgs, &lockfile.Package{
			Name:    pkgName,
			Version: version,
			Registry: &lockfile.Registry{
				Type:      RegistryType,
				RepoOwner: c.repoOwner,
				RepoName:  c.repoName,
			},
			OS:                         asset.OS,
			Arch:                       asset.Arch,
			Variants:                   asset.Variants,
			LinkedLibc:                 asset.LinkedLibc,
			Rosetta2:                   asset.Rosetta2,
			WindowsARMEmulation:        asset.WindowsARMEmulation,
			Checksum:                   asset.Checksum,
			ChecksumAlgorithm:          asset.ChecksumAlgorithm,
			Type:                       asset.Type,
			RepoOwner:                  asset.RepoOwner,
			RepoName:                   asset.RepoName,
			RepoID:                     asset.RepoID,
			Host:                       asset.Host,
			Asset:                      asset.Asset,
			URL:                        asset.URL,
			Format:                     asset.Format,
			Path:                       asset.Path,
			Crate:                      asset.Crate,
			Cargo:                      asset.Cargo,
			Files:                      lockFiles(asset.Files),
			Private:                    asset.Private,
			Cosign:                     asset.Cosign,
			GitHubArtifactAttestations: asset.GitHubArtifactAttestations,
			Minisign:                   asset.Minisign,
			Packslip:                   asset.Packslip,
			SLSAProvenance:             asset.SLSAProvenance,
		})
	}
	for _, env := range pendingEnvironments(pending) {
		if hasAsset(reg.Assets, env) {
			// The environment was added and the pending list not updated with it.
			// What was added is what there is.
			continue
		}
		pkgs = append(pkgs, &lockfile.Package{
			Name:    pkgName,
			Version: version,
			Registry: &lockfile.Registry{
				Type:      RegistryType,
				RepoOwner: c.repoOwner,
				RepoName:  c.repoName,
			},
			OS:           env.OS,
			Arch:         env.Arch,
			Variants:     env.Variants,
			PendingUntil: pending.Until,
			Files:        commandFiles(env.Commands),
		})
	}
	return pkgs
}

func pendingEnvironments(pending *Pending) []*PendingEnvironment {
	if pending == nil {
		return nil
	}
	return pending.Environments
}

// hasAsset says whether an asset is for the environment.
func hasAsset(assets []*Asset, env *PendingEnvironment) bool {
	for _, asset := range assets {
		if asset.OS == env.OS && asset.Arch == env.Arch && maps.Equal(asset.Variants, env.Variants) {
			return true
		}
	}
	return false
}

// commandFiles are files named after the commands, with nowhere inside a package to find
// them: a pending entry has no package to look in.
func commandFiles(commands []string) []*lockfile.File {
	if len(commands) == 0 {
		return nil
	}
	files := make([]*lockfile.File, len(commands))
	for i, cmd := range commands {
		files[i] = &lockfile.File{Name: cmd}
	}
	return files
}

func lockFiles(files []*File) []*lockfile.File {
	if len(files) == 0 {
		return nil
	}
	out := make([]*lockfile.File, len(files))
	for i, f := range files {
		out[i] = &lockfile.File{
			Name: f.Name,
			Src:  f.Src,
		}
	}
	return out
}

// Resolved is a package version resolved for every environment it supports.
type Resolved struct {
	Packages []*lockfile.Package
	// PkgInfo is the definition of the version the entries were expanded from, for a
	// package served as a template. Its entries carry no checksum, since nothing verified
	// them ahead of time, and fetching the checksums needs it. It is nil for a generated
	// registry.json, whose entries carry their checksums already.
	PkgInfo *registry.PackageInfo
}

// Resolve returns the lock file entries for one package version.
//
// It is the g2 arm of the lock update command's resolution order. The version's
// registry.json answers when the registry generated one; otherwise the package's template
// does, expanded for supportedEnvs. Only a package served as a template has one, so a
// version of any other package never falls through to it.
//
// The template is read from the registry every time rather than from the cache: its
// definition can be fixed after it is written, and what is locked is what it says now.
func (c *Client) Resolve(ctx context.Context, logger *slog.Logger, pkg *aqua.Package, supportedEnvs []string) (*Resolved, error) {
	// Both names reach the package: the table maps a name a repository used to have to
	// the one it has now, and both of them to the same id. So resolving is the
	// fetch's business, and what is left here is saying that the configuration asks for
	// a name the registry no longer calls it.
	resolved, err := c.definitions(ctx, logger, pkg, supportedEnvs, readSettled)
	if err != nil {
		return nil, err
	}
	c.sayRenamed(logger, pkg.Name, c.cachedNames().Resolve(pkg.Name))
	return resolved, nil
}

// Definitions returns the definitions of one package version, the way Resolve does, for
// installing a locked package.
//
// It says nothing about a rename. Install and exec run it, and exec runs on every command
// through aqua-proxy: a warning there would be printed beside the output of the tool
// itself, every time. "aqua lock update" is where the rename is said.
//
// A template cached within TemplateTTL answers without the network, and so does one of any
// age when the registry can't be read: a package installed already keeps running offline,
// as a generated one does.
func (c *Client) Definitions(ctx context.Context, logger *slog.Logger, pkg *aqua.Package, supportedEnvs []string) (*Resolved, error) {
	return c.definitions(ctx, logger, pkg, supportedEnvs, readCached)
}

// RefreshDefinitions is Definitions without the cached registry.json and template, for
// when the cached ones lack the entry the lock file has.
//
// That is what a registry.json with pending environments looks like after one of them
// was added: the lock update command recorded the new entry from a fresh copy, and the
// copy cached here was fetched before. Fetching again on the miss rather than after an
// age keeps exec, which runs on every command, off the network otherwise.
func (c *Client) RefreshDefinitions(ctx context.Context, logger *slog.Logger, pkg *aqua.Package, supportedEnvs []string) (*Resolved, error) {
	return c.definitions(ctx, logger, pkg, supportedEnvs, readFresh)
}

// definitions reads the definitions of the build the package's variables choose.
//
// A generated registry.json has an entry for each value of a variable, and one can be added
// to a version after it was cached. When the copy read has none for the variables, it is
// read once more without the cache.
func (c *Client) definitions(ctx context.Context, logger *slog.Logger, pkg *aqua.Package, supportedEnvs []string, mode readMode) (*Resolved, error) {
	key, err := lockfile.NewKey(pkg)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	all, err := c.allDefinitions(ctx, logger, pkg, supportedEnvs, mode)
	if err != nil {
		return nil, err
	}
	resolved := selectByVars(all, key)
	if len(resolved.Packages) == 0 && mode != readFresh {
		logger.Debug("the registry.json has no build with the package's variables, so it is read again")
		all, err = c.allDefinitions(ctx, logger, pkg, supportedEnvs, readFresh)
		if err != nil {
			return nil, err
		}
		resolved = selectByVars(all, key)
	}
	if len(resolved.Packages) == 0 {
		return nil, slogerr.With(ErrNoVars, //nolint:wrapcheck
			"vars", key.Vars(),
			"available_vars", availableVars(all.Packages),
		)
	}
	return resolved, nil
}

// selectByVars keeps the definitions of the build the key's variables choose. Those expanded
// from a template were expanded with the variables already, and all of them are kept.
func selectByVars(resolved *Resolved, key *lockfile.Key) *Resolved {
	pkgs := make([]*lockfile.Package, 0, len(resolved.Packages))
	for _, pkg := range resolved.Packages {
		if key.MatchVars(pkg.Variants) {
			pkgs = append(pkgs, pkg)
		}
	}
	return &Resolved{Packages: pkgs, PkgInfo: resolved.PkgInfo}
}

// availableVars lists the variables the registry has a build with, for a message.
func availableVars(pkgs []*lockfile.Package) string {
	vars := make([]string, len(pkgs))
	for i, pkg := range pkgs {
		vars[i] = lockfile.DescribeVars(pkg.Variants)
	}
	slices.Sort(vars)
	return strings.Join(slices.Compact(vars), " ")
}

// allDefinitions reads the definitions of the version. Those of a generated registry.json
// are for every value of the package's variables.
func (c *Client) allDefinitions(ctx context.Context, logger *slog.Logger, pkg *aqua.Package, supportedEnvs []string, mode readMode) (*Resolved, error) {
	if mode == readCached {
		if reg := c.cachedRegistry(logger, pkg.Name, pkg.Version); reg != nil {
			return &Resolved{Packages: c.LockPackages(reg, pkg.Name, pkg.Version)}, nil
		}
		if tmpl := c.cachedTemplate(pkg.Name, TemplateTTL); tmpl != nil {
			return c.expand(logger, tmpl, pkg, supportedEnvs)
		}
	}
	reg, err := c.get(ctx, logger, pkg.Name, pkg.Version, mode)
	if err == nil {
		// The entry is named the way aqua.yaml asked for it, not the way the registry
		// holds it. That name is what ties the entry to the configuration, so install
		// and exec find it without resolving anything -- which is what keeps the table
		// off the path that runs on every command.
		return &Resolved{Packages: c.LockPackages(reg, pkg.Name, pkg.Version)}, nil
	}
	if !errors.Is(err, domain.ErrGitHubContentNotFound) {
		return c.fallBack(logger, pkg, supportedEnvs, mode, err)
	}
	tmpl, tmplErr := c.fetchTemplate(ctx, logger, pkg.Name)
	if tmplErr == nil {
		return c.expand(logger, tmpl, pkg, supportedEnvs)
	}
	if errors.Is(tmplErr, domain.ErrGitHubContentNotFound) {
		return nil, fmt.Errorf("%w: %w", ErrNoTemplate, err)
	}
	return c.fallBack(logger, pkg, supportedEnvs, mode, tmplErr)
}

// fallBack answers from a cached template of any age when the registry couldn't be read,
// for install and exec. The lock update command fails instead: what it records has to be
// what the registry says now.
func (c *Client) fallBack(logger *slog.Logger, pkg *aqua.Package, supportedEnvs []string, mode readMode, err error) (*Resolved, error) {
	if mode != readSettled {
		if tmpl := c.staleTemplate(logger, pkg.Name); tmpl != nil {
			return c.expand(logger, tmpl, pkg, supportedEnvs)
		}
	}
	return nil, err
}

// cachedRegistry is the version's cached registry.json, or nil.
func (c *Client) cachedRegistry(logger *slog.Logger, pkgName, version string) *Registry {
	if c.cache == nil {
		return nil
	}
	return c.readCache(logger, c.cache.Path(c.repoOwner, c.repoName, pkgName, version), readCached)
}

// expand resolves a template for one version, for every environment in supportedEnvs (every
// environment the definition supports when it is empty).
func (c *Client) expand(logger *slog.Logger, tmpl *Config, pkg *aqua.Package, supportedEnvs []string) (*Resolved, error) {
	versioned, err := tmpl.Versioned(logger, pkg.Version)
	if err != nil {
		return nil, fmt.Errorf("apply version_overrides to the template: %w", err)
	}
	pkgs, err := resolve.Resolve(logger, &resolve.Param{
		PkgName:       pkg.Name,
		Version:       pkg.Version,
		Vars:          pkg.Vars,
		PkgInfo:       versioned,
		SupportedEnvs: supportedEnvs,
	})
	if err != nil {
		return nil, fmt.Errorf("expand the template: %w", err)
	}
	for _, p := range pkgs {
		p.Registry = &lockfile.Registry{
			Type:      RegistryType,
			RepoOwner: c.repoOwner,
			RepoName:  c.repoName,
		}
	}
	return &Resolved{Packages: pkgs, PkgInfo: versioned}, nil
}

// sayRenamed tells whoever is watching that the package has another name now.
//
// Said on every run rather than once, because nothing here changes aqua.yaml: the file
// keeps asking for the old name until a person decides otherwise, and a warning that
// stopped would leave that decision unmade and unmentioned.
func (c *Client) sayRenamed(logger *slog.Logger, asked, found string) {
	if asked == found {
		return
	}
	logger.Warn("the registry knows this package by another name now",
		"package", asked, "renamed_to", found)
}

// NewDefault creates a Client reading aqua-registry-g2.
//
// The dependency injection graph has no string to pass, so the repository is fixed
// here rather than plumbed through as configuration nobody sets.
func NewDefault(dl Downloader, cache *Cache) *Client {
	return New(dl, cache, "", "")
}

// NewRegistry builds a package version's registry.json from resolved entries.
//
// It is the reverse of LockPackages, and exists so that what generates aqua-registry-g2
// and what reads it agree on the format by construction rather than by two
// descriptions of it being kept in step. The package name, the version and the
// registry are dropped: the path already says which package and which
// version this is, and the registry is the repository the file sits in.
//
// An entry for an environment the registry is waiting for isn't an asset, and is left
// out. Pending says more about such an environment than the entry does, its From for one,
// so whoever writes the file sets Pending itself.
func NewRegistry(pkgs []*lockfile.Package) *Registry {
	reg := &Registry{Assets: make([]*Asset, 0, len(pkgs))}
	for _, pkg := range pkgs {
		if pkg.IsPending() {
			continue
		}
		reg.Assets = append(reg.Assets, &Asset{
			OS:                         pkg.OS,
			Arch:                       pkg.Arch,
			Variants:                   pkg.Variants,
			LinkedLibc:                 pkg.LinkedLibc,
			Rosetta2:                   pkg.Rosetta2,
			WindowsARMEmulation:        pkg.WindowsARMEmulation,
			Type:                       pkg.Type,
			RepoOwner:                  pkg.RepoOwner,
			RepoName:                   pkg.RepoName,
			RepoID:                     pkg.RepoID,
			Host:                       pkg.Host,
			Asset:                      pkg.Asset,
			URL:                        pkg.URL,
			Format:                     pkg.Format,
			Path:                       pkg.Path,
			Crate:                      pkg.Crate,
			Cargo:                      pkg.Cargo,
			Checksum:                   pkg.Checksum,
			ChecksumAlgorithm:          pkg.ChecksumAlgorithm,
			Files:                      registryFiles(pkg.Files),
			Private:                    pkg.Private,
			Cosign:                     pkg.Cosign,
			GitHubArtifactAttestations: pkg.GitHubArtifactAttestations,
			Minisign:                   pkg.Minisign,
			Packslip:                   pkg.Packslip,
			SLSAProvenance:             pkg.SLSAProvenance,
		})
	}
	return reg
}

func registryFiles(files []*lockfile.File) []*File {
	if len(files) == 0 {
		return nil
	}
	out := make([]*File, len(files))
	for i, f := range files {
		out[i] = &File{
			Name: f.Name,
			Src:  f.Src,
		}
	}
	return out
}
