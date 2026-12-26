package remove

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/aquaproj/aqua/v2/pkg/checksum"
	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/controller/which"
	"github.com/aquaproj/aqua/v2/pkg/fuzzyfinder"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

func (c *Controller) Remove(ctx context.Context, logger *slog.Logger, param *config.Param) error {
	if param.All {
		logger.Info("removing all packages")
		return c.removeAll(param.RootDir)
	}

	if len(param.Args) == 0 && !param.SelectVersion {
		return nil
	}

	cmds := make([]string, 0, len(param.Args))
	pkgs := make([]string, 0, len(param.Args))
	for _, arg := range param.Args {
		if strings.Contains(arg, "/") {
			pkgs = append(pkgs, arg)
			continue
		}
		cmds = append(cmds, arg)
	}

	if err := c.removeCommands(ctx, logger, param, cmds); err != nil {
		return err
	}

	// A command was found and removed through which, which reads only the registry of the
	// package it found. Registries are installed for package names and for choosing
	// packages interactively alone, so nothing else is read here: an unreadable registry
	// mustn't fail removing a command.
	if len(pkgs) == 0 && !param.SelectVersion {
		return nil
	}

	return c.removeNamedPackages(ctx, logger, param, pkgs)
}

// removeNamedPackages removes the packages named on the command line, or chosen
// interactively.
func (c *Controller) removeNamedPackages(ctx context.Context, logger *slog.Logger, param *config.Param, pkgs []string) error {
	param.Args = pkgs

	cfgFilePath, err := c.configFinder.Find(param.CWD, param.ConfigFilePath, param.GlobalConfigFilePaths...)
	if err != nil {
		return fmt.Errorf("find a configuration file: %w", err)
	}

	cfg := &aqua.Config{}
	if err := c.configReader.Read(logger, cfgFilePath, cfg); err != nil {
		return fmt.Errorf("read a configuration file: %w", err)
	}

	if !param.SelectVersion {
		rest, err := c.removeLockedPackages(ctx, logger, cfg, cfgFilePath, pkgs)
		if err != nil {
			return err
		}
		if len(rest) == 0 {
			return nil
		}
		param.Args = rest
	}

	checksums, updateChecksum, err := checksum.Open(
		logger, cfgFilePath,
		param.ChecksumEnabled(cfg))
	if err != nil {
		return fmt.Errorf("read a checksum JSON: %w", err)
	}
	defer updateChecksum()

	registryContents, err := c.registryInstaller.InstallRegistries(ctx, logger, cfg, cfgFilePath, checksums)
	if err != nil {
		return fmt.Errorf("install registries: %w", err)
	}

	return c.removePackages(logger, param, registryContents)
}

func (c *Controller) removePackagesInteractively(logger *slog.Logger, param *config.Param, registryContents map[string]*registry.Config) error {
	var sizePkgs int
	for _, registryContent := range registryContents {
		sizePkgs += len(registryContent.PackageInfos)
	}
	pkgs := make([]*fuzzyfinder.Package, 0, sizePkgs)
	items := make([]*fuzzyfinder.Item, 0, sizePkgs)
	for registryName, registryContent := range registryContents {
		for _, pkg := range registryContent.PackageInfos {
			fp := &fuzzyfinder.Package{
				PackageInfo:  pkg,
				RegistryName: registryName,
			}
			pkgs = append(pkgs, fp)
			items = append(items, &fuzzyfinder.Item{
				Item:    fp.Item(),
				Preview: fuzzyfinder.PreviewPackage(fp),
			})
		}
	}

	// Launch the fuzzy finder
	idxes, err := c.fuzzyFinder.FindMulti(items, true)
	if err != nil {
		if errors.Is(err, fuzzyfinder.ErrAbort) {
			return nil
		}
		return fmt.Errorf("find the package: %w", err)
	}
	for _, idx := range idxes {
		pkg := pkgs[idx]
		pkgName := pkg.PackageInfo.GetName()
		logger := logger.With("package_name", pkgName)
		if err := c.removePackage(logger, param.RootDir, pkg.PackageInfo); err != nil {
			return fmt.Errorf("remove a package: %w", slogerr.With(err,
				"package_name", pkgName,
			))
		}
	}
	return nil
}

func (c *Controller) removePackages(logger *slog.Logger, param *config.Param, registryContents map[string]*registry.Config) error {
	if param.SelectVersion {
		return c.removePackagesInteractively(logger, param, registryContents)
	}

	for _, pkgName := range param.Args {
		logger := logger.With("package_name", pkgName)
		pkg, err := findPkg(pkgName, registryContents)
		if err != nil {
			return fmt.Errorf("find a package from registries: %w", slogerr.With(err,
				"package_name", pkgName,
			))
		}
		if err := c.removePackage(logger, param.RootDir, pkg); err != nil {
			return fmt.Errorf("remove a package: %w", slogerr.With(err,
				"package_name", pkgName,
			))
		}
	}
	return nil
}

func (c *Controller) removeCommands(ctx context.Context, logger *slog.Logger, param *config.Param, cmds []string) error {
	var gErr error
	if c.mode.Link {
		for _, cmd := range cmds {
			logger := logger.With("exe_name", cmd)
			logger.Info("removing a link")
			binDir := filepath.Join(c.rootDir, "bin")
			linkPath := filepath.Join(binDir, cmd)
			if err := config.CheckDirectChild(binDir, linkPath); err != nil {
				slogerr.WithError(logger, err).Error("remove a link")
				gErr = errors.New("remove links")
				continue
			}
			if err := os.Remove(linkPath); err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}
				slogerr.WithError(logger, err).Error("remove a link")
				gErr = errors.New("remove links")
			}
		}
	}
	if !c.mode.Package {
		return gErr
	}
	for _, cmd := range cmds {
		logger := logger.With("exe_name", cmd)
		if err := c.removeCommand(ctx, logger, param, cmd); err != nil {
			return fmt.Errorf("remove a command: %w", slogerr.With(err,
				"exe_name", cmd,
			))
		}
	}
	return gErr
}

func (c *Controller) removeCommand(ctx context.Context, logger *slog.Logger, param *config.Param, cmd string) error {
	findResult, err := c.which.Which(ctx, logger, param, cmd)
	if err != nil {
		if errors.Is(err, which.ErrCommandIsNotFound) {
			logger.Debug("the command isn't found")
			return nil
		}
		return fmt.Errorf("find a command: %w", err)
	}
	if findResult.Package == nil {
		logger.Debug("no package is found")
		return nil
	}
	logger = logger.With("package_name", findResult.Package.Package.Name)
	if err := c.removePackage(logger, param.RootDir, findResult.Package.PackageInfo); err != nil {
		return fmt.Errorf("remove a package: %w", slogerr.With(err,
			"package_name", findResult.Package.Package.Name,
		))
	}
	return nil
}

func (c *Controller) removePackage(logger *slog.Logger, rootDir string, pkg *registry.PackageInfo) error {
	var gErr error
	logger.Info("removing a package")
	// The paths are built from a registry, which aqua.yaml may name without the policy
	// allowing it. They are checked before anything of the package is removed, links
	// included, so that a package with an invalid path is left as it is.
	var paths map[string]struct{}
	if c.mode.Package {
		p, err := pkg.PkgPaths()
		if err != nil {
			return fmt.Errorf("get the paths of the package: %w", err)
		}
		paths = p
	}
	if c.mode.Link {
		failed, err := removeLinks(logger, rootDir, pkg)
		if err != nil {
			return err
		}
		if failed {
			gErr = errors.New("remove links")
		}
	}
	if !c.mode.Package {
		return gErr
	}

	if len(paths) == 0 {
		logger.Warn("this package can't be removed", "package_type", pkg.Type)
		return gErr
	}
	if err := removePkgPaths(logger, rootDir, paths); err != nil {
		return err
	}
	return gErr
}

// removePkgPaths removes the paths of a package from the packages directory and from the
// metadata directory.
func removePkgPaths(logger *slog.Logger, rootDir string, paths map[string]struct{}) error {
	pkgsDir := filepath.Join(rootDir, "pkgs")
	metadataDir := filepath.Join(rootDir, "metadata", "pkgs")
	for path := range paths {
		if err := removePaths(logger, pkgsDir, path); err != nil {
			return err
		}
		if err := removePaths(logger, metadataDir, path); err != nil {
			return err
		}
	}
	return nil
}

// removeLinks removes the links of the package's files from the bin directory. It
// returns true if a link couldn't be removed.
//
// The file names come from a registry, which aqua.yaml may name without the policy
// allowing it, and are joined into the paths of the links to remove. Nothing of a
// package with an invalid name is removed: an error is returned before any link is.
func removeLinks(logger *slog.Logger, rootDir string, pkg *registry.PackageInfo) (bool, error) {
	if err := pkg.ValidateFileNames(); err != nil {
		return false, fmt.Errorf("validate the file names of the package: %w", err)
	}
	failed := false
	binDir := filepath.Join(rootDir, "bin")
	for _, file := range pkg.GetFiles() {
		linkPath := filepath.Join(binDir, file.Name)
		if err := config.CheckDirectChild(binDir, linkPath); err != nil {
			return failed, fmt.Errorf("check the path of a link: %w", err)
		}
		if err := os.Remove(linkPath); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			slogerr.WithError(logger, err).Error("remove a link", "link", file.Name)
			failed = true
		}
	}
	return failed, nil
}

// removePaths removes what the pattern path, relative to base, matches.
//
// It is the last line of defence against a path out of base: registry.PackageInfo.PkgPaths
// rejects the values that would build one. Every match is checked before any is removed.
// A match must be under base, and every directory between base and the match must be a
// directory and not a link: an installed archive may hold a link to outside the root
// directory, and a path through it would be removed outside. The match itself may be a
// link, which RemoveAll removes without following.
func removePaths(logger *slog.Logger, base, path string) error {
	pattern := filepath.Join(base, path)
	if err := config.CheckPathUnder(base, pattern); err != nil {
		return fmt.Errorf("check the path to remove: %w", err)
	}
	arr, err := filepath.Glob(pattern)
	if err != nil {
		return fmt.Errorf("find directories: %w", err)
	}
	for _, p := range arr {
		if err := config.CheckPathUnder(base, p); err != nil {
			return fmt.Errorf("check the path to remove: %w", err)
		}
		if err := checkNoLinkBetween(base, p); err != nil {
			return fmt.Errorf("check the path to remove: %w", err)
		}
	}
	for _, p := range arr {
		logger.Debug("removing a directory", "removed_path", p)
		if err := os.RemoveAll(p); err != nil {
			return fmt.Errorf("remove directories: %w", err)
		}
	}
	return nil
}

var errPathThroughLink = errors.New("the path to remove goes through something that isn't a directory, such as a symbolic link")

// checkNoLinkBetween checks that every element between base and p, p itself excluded, is
// a directory. A symbolic link, or a junction on Windows, isn't one for os.Lstat. An
// element that no longer exists ends the check: there is nothing under it to remove.
func checkNoLinkBetween(base, p string) error {
	rel, err := filepath.Rel(base, p)
	if err != nil {
		return fmt.Errorf("get the relative path: %w", err)
	}
	elems := strings.Split(rel, string(filepath.Separator))
	cur := base
	for _, elem := range elems[:len(elems)-1] {
		cur = filepath.Join(cur, elem)
		fi, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("get the file info: %w", err)
		}
		if !fi.IsDir() {
			return slogerr.With(errPathThroughLink, "path", p, "element", cur) //nolint:wrapcheck
		}
	}
	return nil
}

func parsePkgName(pkgName string) (string, string) {
	registryName, pkgName, ok := strings.Cut(pkgName, ",")
	if ok {
		return registryName, pkgName
	}
	return "standard", registryName
}

func findPkg(pkgName string, registryContents map[string]*registry.Config) (*registry.PackageInfo, error) {
	registryName, pkgName := parsePkgName(pkgName)
	rgCfg, ok := registryContents[registryName]
	if !ok {
		return nil, errors.New("unknown registry")
	}
	for _, pkg := range rgCfg.PackageInfos {
		if pkgName != pkg.GetName() {
			continue
		}
		return pkg, nil
	}
	return nil, errors.New("unknown package")
}

func (c *Controller) removeAll(rootDir string) error {
	var gErr error
	if c.mode.Link {
		if err := os.RemoveAll(filepath.Join(rootDir, "bin")); err != nil {
			gErr = fmt.Errorf("remove the bin directory: %w", err)
		}
	}
	if !c.mode.Package {
		return gErr
	}
	if err := os.RemoveAll(filepath.Join(rootDir, "pkgs")); err != nil {
		return fmt.Errorf("remove all packages: %w", err)
	}
	if err := os.RemoveAll(filepath.Join(rootDir, "metadata")); err != nil {
		return fmt.Errorf("remove all package metadata: %w", err)
	}
	return gErr
}
