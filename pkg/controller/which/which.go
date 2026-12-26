package which

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/aquaproj/aqua/v2/pkg/checksum"
	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/installpackage"
	"github.com/aquaproj/aqua/v2/pkg/lockfile"
	"github.com/aquaproj/aqua/v2/pkg/lockresolve"
	"github.com/aquaproj/aqua/v2/pkg/osfile"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

type FindResult struct {
	Package        *config.Package
	File           *registry.File
	Config         *aqua.Config
	ExePath        string
	ConfigFilePath string
	EnableChecksum bool
	// Locked says the package came from the lock file, and Checksum is what the lock
	// file recorded for it. Installing the package has to verify the download
	// against it, the same as "aqua install" does.
	Locked   bool
	Checksum *checksum.Checksum
}

// Which finds the command.
// Command names are compared case-insensitively, because case-insensitive file systems
// such as NTFS and APFS run a shim even if the command name's case differs from the shim's.
// A command whose name matches exactly is preferred over one whose name matches only case-insensitively.
func (c *Controller) Which(ctx context.Context, logger *slog.Logger, param *config.Param, exeName string) (*FindResult, error) {
	if c.runtime.IsWindows() {
		exeName = trimExeExt(exeName)
	}
	if findResult, err := c.findInAllConfigs(ctx, logger, param, exeName); err != nil {
		return nil, err
	} else if findResult != nil {
		return findResult, nil
	}

	if exePath := c.lookPath(c.osenv.Getenv("PATH"), exeName); exePath != "" {
		return &FindResult{
			ExePath: exePath,
		}, nil
	}
	return nil, slogerr.With(ErrCommandIsNotFound, //nolint:wrapcheck
		"exe_name", exeName,
		"doc", "https://aquaproj.github.io/docs/reference/codes/004",
	)
}

// findInAllConfigs looks the command up in the local configuration files and then the global ones.
// A command whose name matches exactly is preferred over one whose name matches only case-insensitively.
func (c *Controller) findInAllConfigs(ctx context.Context, logger *slog.Logger, param *config.Param, exeName string) (*FindResult, error) {
	var filePaths []string
	if param.ConfigFilePath != "" {
		filePaths = []string{osfile.Abs(param.CWD, param.ConfigFilePath)}
	}
	var fallback *FindResult
	for _, cfgFilePath := range append(filePaths, c.configFinder.Finds(param.CWD, "")...) {
		logger := logger.With("config_file_path", cfgFilePath)
		findResult, exact, err := c.findExecFile(ctx, logger, param, cfgFilePath, exeName)
		if err != nil {
			return nil, err
		}
		if exact {
			return findResult, nil
		}
		if fallback == nil {
			fallback = findResult
		}
	}

	findResult, exact, err := c.findInGlobalConfigs(ctx, logger, param, exeName)
	if err != nil {
		return nil, err
	}
	if exact || fallback == nil {
		return findResult, nil
	}
	return fallback, nil
}

// findInGlobalConfigs looks the command up in each global configuration file
// that exists, returning the first exact match, or the first case-insensitive
// match if there is no exact match. A global path that can't be stat'd is
// an error rather than a skipped file, so a permission problem isn't mistaken
// for an absent configuration.
func (c *Controller) findInGlobalConfigs(ctx context.Context, logger *slog.Logger, param *config.Param, exeName string) (*FindResult, bool, error) {
	var fallback *FindResult
	for _, cfgFilePath := range param.GlobalConfigFilePaths {
		logger := logger.With("config_file_path", cfgFilePath)
		logger.Debug("checking a global configuration file")
		if f, err := osfile.Exists(cfgFilePath); err != nil {
			return nil, false, err //nolint:wrapcheck
		} else if !f {
			continue
		}
		findResult, exact, err := c.findExecFile(ctx, logger, param, cfgFilePath, exeName)
		if err != nil {
			return nil, false, err
		}
		if exact {
			return findResult, true, nil
		}
		if fallback == nil {
			fallback = findResult
		}
	}
	return fallback, false, nil
}

func (c *Controller) getExePath(findResult *FindResult) (string, error) {
	pkg := findResult.Package
	file := findResult.File
	if pkg.Package.Version == "" {
		return "", errVersionIsRequired
	}
	exePath, err := pkg.ExePath(c.rootDir, file, c.runtime)
	if err != nil {
		return exePath, err //nolint:wrapcheck
	}
	if file.Link == "" {
		return exePath, nil
	}
	return filepath.Join(filepath.Dir(exePath), file.Link), nil
}

// findExecFile finds the command in the configuration file.
// It returns true as the second return value if the command name matches exactly.
func (c *Controller) findExecFile(ctx context.Context, logger *slog.Logger, param *config.Param, cfgFilePath, exeName string) (*FindResult, bool, error) {
	cfg := &aqua.Config{}
	if err := c.configReader.Read(logger, cfgFilePath, cfg); err != nil {
		return nil, false, err //nolint:wrapcheck
	}

	checksums, updateChecksum, err := checksum.Open(
		logger, cfgFilePath,
		param.ChecksumEnabled(cfg))
	if err != nil {
		return nil, false, fmt.Errorf("read a checksum JSON: %w", err)
	}
	defer updateChecksum()

	lf, err := lockfile.ReadFile(filepath.Join(filepath.Dir(cfgFilePath), lockfile.FileName))
	if err != nil {
		return nil, false, err //nolint:wrapcheck
	}
	var lk *lockState
	if lf != nil {
		lk = &lockState{
			lf:  lf,
			src: lockresolve.NewSource(c.g2, lockresolve.NewRegistries(c.registryInstaller, cfg, cfgFilePath, lf)),
		}
	}

	logger.Debug("reading registry cache")
	registryCache, err := registry.NewCache(param.RootDir, cfgFilePath)
	if err != nil {
		slogerr.WithError(logger, err).Debug("read a registry cache file", "config_file_path", cfgFilePath)
	}

	rgPaths := map[string]string{}
	registries := map[string]*registry.Config{}

	cacheKeys := map[string]map[string]struct{}{}
	c.setRegistryCacheKeys(logger, cfg, cfgFilePath, rgPaths, cacheKeys)

	defer func() {
		logger.Debug("updating registry cache")
		registryCache.Clean(cacheKeys)
		if err := registryCache.Write(); err != nil {
			slogerr.WithError(logger, err).Warn("write a registry cache file")
		}
	}()

	return c.findExecFileFromPkgs(ctx, logger, cfgFilePath, cfg, lk, registryCache, rgPaths, registries, exeName, checksums)
}

func (c *Controller) findExecFileFromPkgs(ctx context.Context, logger *slog.Logger, cfgFilePath string, cfg *aqua.Config, lk *lockState, rCache *registry.Cache, rgPaths map[string]string, registries map[string]*registry.Config, exeName string, checksums *checksum.Checksums) (*FindResult, bool, error) {
	var fallback *FindResult
	for _, pkg := range cfg.Packages {
		findResult, exact, err := c.findExecFileFromPkg(ctx, logger, cfgFilePath, cfg, lk, rCache, rgPaths, registries, exeName, pkg, checksums)
		if err != nil {
			return nil, false, err
		}
		if findResult == nil {
			continue
		}
		findResult.Config = cfg
		findResult.ConfigFilePath = cfgFilePath
		findResult.Package.Registry = cfg.Registries[pkg.Registry]
		if exact {
			return findResult, true, nil
		}
		if fallback == nil {
			fallback = findResult
		}
	}
	return fallback, false, nil
}

// setRegistryCacheKeys collects the registry cache entries the packages of cfg use, so the others are cleaned.
// A registry whose file path is invalid is skipped rather than stopping the loop:
// a package that uses it fails when it is looked up, and the other packages' entries must be kept.
func (c *Controller) setRegistryCacheKeys(logger *slog.Logger, cfg *aqua.Config, cfgFilePath string, rgPaths map[string]string, cacheKeys map[string]map[string]struct{}) {
	for _, pkg := range cfg.Packages {
		rg, ok := cfg.Registries[pkg.Registry]
		if !ok {
			continue
		}
		if rg.Type != aqua.RegistryTypeGitHubContent {
			continue
		}
		rgPath, ok := rgPaths[pkg.Registry]
		if !ok {
			p, err := rg.FilePath(c.rootDir, cfgFilePath)
			if err != nil {
				slogerr.WithError(logger, err).Debug("skip a registry whose file path is invalid in the registry cache",
					"registry_name", pkg.Registry)
				continue
			}
			rgPath = p
			rgPaths[pkg.Registry] = rgPath
		}
		keys, ok := cacheKeys[rgPath]
		if !ok {
			cacheKeys[rgPath] = map[string]struct{}{
				pkg.Name: {},
			}
			continue
		}
		keys[pkg.Name] = struct{}{}
	}
}

func (c *Controller) findExecFileFromPkg(ctx context.Context, logger *slog.Logger, cfgFilePath string, cfg *aqua.Config, lk *lockState, rCache *registry.Cache, rgPaths map[string]string, registries map[string]*registry.Config, exeName string, pkg *aqua.Package, checksums *checksum.Checksums) (*FindResult, bool, error) { //nolint:cyclop
	if pkg.Registry == "" || pkg.Name == "" {
		logger.Debug("ignore a package because the package name or package registry name is empty")
		return nil, false, nil
	}
	logger = logger.With(
		"registry_name", pkg.Registry,
		"package_name", pkg.Name,
	)
	pkgInfo, def, err := c.packageInfo(ctx, logger, cfgFilePath, cfg, lk, rCache, rgPaths, registries, exeName, pkg, checksums)
	if err != nil {
		return nil, false, err
	}

	// Nothing to look at: the registry doesn't have the package, which findPkgInfo
	// has already said; or it has no build for this machine; or the lock file says it
	// doesn't have the command. The last two are not worth saying.
	if pkgInfo == nil {
		logger.Debug("the package doesn't provide the command")
		return nil, false, nil
	}

	locked, err := c.lockedTarget(pkg, def, cfg)
	if err != nil {
		// Passed over like an entry whose commands can't be used: one entry that
		// can't be installed mustn't stop the commands of the other packages.
		slogerr.WithError(logger, err).Warn("skip a package whose lock file entry can't be used")
		return nil, false, nil
	}

	if !pkgInfo.MaybeHasCommand(exeName) && !pkg.HasCommandAlias(exeName) {
		return nil, false, nil
	}

	pkgInfo, err = pkgInfo.Override(logger, pkg.Version, c.runtime)
	if err != nil {
		slogerr.WithError(logger, err).Warn("version constraint is invalid")
		return nil, false, nil
	}

	supported, err := pkgInfo.CheckSupported(c.runtime, c.runtime.GOOS+"/"+c.runtime.GOARCH)
	if err != nil {
		slogerr.WithError(logger, err).Error("check if the package is supported")
		return nil, false, nil
	}
	if !supported {
		logger.Debug("the package isn't supported on this environment")
		return nil, false, nil
	}

	var fallback *FindResult
	for _, file := range pkgInfo.GetFiles() {
		findResult, exact, err := c.findExecFileFromFile(logger, exeName, pkg, pkgInfo, file, locked)
		if err != nil {
			return nil, false, err
		}
		if exact {
			return findResult, true, nil
		}
		if fallback == nil {
			fallback = findResult
		}
	}
	return fallback, false, nil
}

// lockedTarget is what installing a package from the lock file takes, with the checksum
// the download has to match, or nil for a package that didn't come from the lock file.
func (c *Controller) lockedTarget(pkg *aqua.Package, def *lockfile.Package, cfg *aqua.Config) (*installpackage.Target, error) {
	if def == nil {
		return nil, nil //nolint:nilnil
	}
	return installpackage.NewTarget(pkg, def, cfg.Registries[pkg.Registry], c.runtime) //nolint:wrapcheck
}

// lockState is the lock file of the configuration being searched, and where the
// definitions of its packages are read from.
type lockState struct {
	lf  *lockfile.LockFile
	src *lockresolve.Source
}

// packageInfo returns the package definition, and with a lock file also the definition
// it was read as.
//
// With a lock file, which package a command belongs to is the lock file's answer: an
// entry records the commands of its package, so a package that doesn't have the command
// is passed over without reading its registry. That is what keeps a private registry
// from being read to run a command from a public one. Where the package is downloaded
// from is never the lock file's answer, so the package that has the command is read from
// its registry, with the checksum the lock file recorded.
//
// Where a lock file exists, it is the only source of which packages there are: a package
// missing from it is an error rather than something to look up in a registry, the same
// as when installing.
//
// A package the lock file describes but not for this machine returns nothing, so the
// search carries on to the next package. One whose entry for this machine the registry has
// no build for yet fails the search when it has the command.
func (c *Controller) packageInfo(ctx context.Context, logger *slog.Logger, cfgFilePath string, cfg *aqua.Config, lk *lockState, rCache *registry.Cache, rgPaths map[string]string, registries map[string]*registry.Config, exeName string, pkg *aqua.Package, checksums *checksum.Checksums) (*registry.PackageInfo, *lockfile.Package, error) {
	if lk == nil {
		pkgInfo, err := c.findPkgInfo(ctx, logger, cfgFilePath, cfg, rCache, rgPaths, registries, pkg, checksums)
		return pkgInfo, nil, err
	}
	// A package whose key can't be made can't be in the lock file, and stops the search as
	// one missing from it does.
	key, err := lockfile.NewKey(pkg)
	if err != nil {
		return nil, nil, err //nolint:wrapcheck
	}
	entry := lk.lf.Find(key, c.runtime)
	if entry == nil {
		// Entries for the package but none for this machine means it has no build
		// here, which is what supported_envs says and what aqua passes over: the
		// command simply isn't provided, and the search moves on. No entries at all
		// means the lock file doesn't know the package, which is a file to bring up
		// to date.
		if lk.lf.Has(key) {
			logger.Debug("the package isn't supported on this environment")
			return nil, nil, nil
		}
		return nil, nil, slogerr.With(errNotInLockFile, //nolint:wrapcheck
			"package_name", pkg.Name,
			"package_version", pkg.Version,
			"vars", key.Vars(),
		)
	}
	if err := entry.CheckCommands(); err != nil {
		// The package is passed over rather than failing the search: every command
		// run through aqua-proxy searches every package, and one entry that can't be
		// used mustn't stop the commands of the others.
		slogerr.WithError(logger, err).Warn("skip a package whose lock file entry can't be used")
		return nil, nil, nil
	}
	if !installpackage.CommandsPackageInfo(pkg.Name, entry).MaybeHasCommand(exeName) && !pkg.HasCommandAlias(exeName) {
		// The registry isn't read for a package that doesn't have the command.
		// Nothing is returned rather than a definition without files: one without
		// files has a command after all, the one named after the package.
		return nil, nil, nil
	}
	if entry.IsPending() {
		// The command is the package's, and the registry has no build of it for this
		// machine yet. Moving on would run the system's command of the same name, or
		// say there is no such command, and neither says what is going on.
		return nil, nil, entry.PendingError() //nolint:wrapcheck
	}
	logger.Debug("getting a package from its registry with the checksum in the lock file")
	def, err := lk.src.Locked(ctx, logger, pkg, entry)
	if err != nil {
		return nil, nil, err //nolint:wrapcheck
	}
	return def.PackageInfo(), def, nil
}

func (c *Controller) findPkgInfo(ctx context.Context, logger *slog.Logger, cfgFilePath string, cfg *aqua.Config, rCache *registry.Cache, rgPaths map[string]string, registries map[string]*registry.Config, pkg *aqua.Package, checksums *checksum.Checksums) (*registry.PackageInfo, error) { //nolint:cyclop,funlen
	rg, ok := cfg.Registries[pkg.Registry]
	if !ok {
		logger.Debug("ignore a package because the registry isn't found")
		return nil, nil //nolint:nilnil
	}
	if err := rg.Validate(); err != nil {
		return nil, fmt.Errorf("validate the registry: %w", err)
	}
	if rg.Type != aqua.RegistryTypeGitHubContent {
		logger.Debug("getting a package from a registry")
		rc, ok := registries[pkg.Registry]
		if !ok {
			a, err := c.registryInstaller.InstallRegistry(ctx, logger, rg, cfgFilePath, checksums)
			if err != nil {
				return nil, fmt.Errorf("install a registry: %w", err)
			}
			rc = a
			registries[pkg.Registry] = rc
		}
		pkgInfo := rc.Package(logger, pkg.Name)
		if pkgInfo == nil {
			logger.Warn("package isn't found")
		}
		return pkgInfo, nil
	}
	rgPath, ok := rgPaths[pkg.Registry]
	if !ok {
		p, err := rg.FilePath(c.rootDir, cfgFilePath)
		if err != nil {
			return nil, fmt.Errorf("get a registry file path: %w", err)
		}
		rgPath = p
		rgPaths[pkg.Registry] = rgPath
	}
	logger.Debug("getting a package from a registry cache",
		"registry_file_path", rgPath,
		"package_name", pkg.Name)
	if pkgInfo := rCache.Get(rgPath, pkg.Name); pkgInfo != nil {
		return pkgInfo, nil
	}
	logger.Debug("a package isn't found in a registry cache. Getting it from a registry")
	rc, ok := registries[pkg.Registry]
	if !ok {
		a, err := c.registryInstaller.InstallRegistry(ctx, logger, rg, cfgFilePath, checksums)
		if err != nil {
			return nil, fmt.Errorf("install a registry: %w", err)
		}
		rc = a
		registries[pkg.Registry] = rc
	}
	pkgInfo := rc.Package(logger, pkg.Name)
	if pkgInfo == nil {
		logger.Warn("package isn't found")
		return nil, nil //nolint:nilnil
	}
	logger.Debug("adding a package to the registry cache")
	rCache.Add(rgPath, pkgInfo)
	return pkgInfo, nil
}

// findExecFileFromFile matches the command against one file of the package. locked is the
// package as the lock file has it, or nil.
func (c *Controller) findExecFileFromFile(logger *slog.Logger, exeName string, pkg *aqua.Package, pkgInfo *registry.PackageInfo, file *registry.File, locked *installpackage.Target) (*FindResult, bool, error) { //nolint:cyclop
	m := matchCommand(file.Name, exeName)
	for _, alias := range pkg.CommandAliases {
		if file.Name != alias.Command {
			continue
		}
		m = max(m, matchCommand(alias.Alias, exeName))
	}
	if m == matchNone {
		return nil, false, nil
	}
	// The version comes from aqua.yaml, which may not be trusted, and is joined
	// into the path of the command to run.
	if err := aqua.ValidateVersion(pkg.Version); err != nil {
		return nil, false, slogerr.With(err, //nolint:wrapcheck
			"package_name", pkg.Name,
			"package_version", pkg.Version)
	}
	// The aliases come from aqua.yaml and the file names from a registry it names,
	// neither of which may be trusted, and they are joined into the paths of links and
	// of the files aqua cp writes.
	if err := pkg.ValidateCommandAliases(); err != nil {
		return nil, false, slogerr.With(err, "package_name", pkg.Name) //nolint:wrapcheck
	}
	if err := pkgInfo.ValidateFileNames(); err != nil {
		return nil, false, slogerr.With(err, "package_name", pkg.Name) //nolint:wrapcheck
	}
	findResult := &FindResult{
		Package: &config.Package{
			Package:     pkg,
			PackageInfo: pkgInfo,
		},
		File: file,
	}
	if locked != nil {
		// The package came from the lock file, so the download has to match the
		// checksum it recorded.
		findResult.Locked = true
		findResult.Checksum = locked.Checksum
	}
	// The variables come from aqua.yaml too, and are rendered into the same path.
	if err := findResult.Package.ValidateVars(); err != nil {
		return nil, false, slogerr.With(err, //nolint:wrapcheck
			"package_name", pkg.Name,
			"package_version", pkg.Version)
	}
	if err := findResult.Package.ApplyVars(); err != nil {
		return nil, false, fmt.Errorf("apply package variables: %w", err)
	}
	exePath, err := c.getExePath(findResult)
	if err != nil {
		slogerr.WithError(logger, err).Error("get the execution file path")
		return nil, false, nil
	}
	findResult.ExePath = exePath
	return findResult, m == matchExact, nil
}
