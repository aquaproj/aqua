package install

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"

	"github.com/aquaproj/aqua/v2/pkg/checksum"
	"github.com/aquaproj/aqua/v2/pkg/config"
	finder "github.com/aquaproj/aqua/v2/pkg/config-finder"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/installpackage"
	"github.com/aquaproj/aqua/v2/pkg/lockfile"
	"github.com/aquaproj/aqua/v2/pkg/lockresolve"
	"github.com/aquaproj/aqua/v2/pkg/osfile"
	"github.com/aquaproj/aqua/v2/pkg/policy"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

// Install is a main method of "install" command.
// This method is also called by "cp" command.
func (c *Controller) Install(ctx context.Context, logger *slog.Logger, param *config.Param) error {
	if param.Dest == "" {
		// Create a "bin" directory and install aqua-proxy in advance.
		// If param.Dest isn't empty, this means this method is called by "copy" command.
		// If the command is "copy", this block is skipped.
		if err := c.mkBinDir(); err != nil {
			return err
		}
		if err := c.packageInstaller.InstallProxy(ctx, logger); err != nil {
			return fmt.Errorf("install aqua-proxy: %w", err)
		}
	}

	policyCfgs, err := c.policyReader.Read(param.PolicyConfigFilePaths)
	if err != nil {
		return fmt.Errorf("read policy files: %w", err)
	}

	globalPolicyPaths := make(map[string]struct{}, len(param.PolicyConfigFilePaths))
	for _, p := range param.PolicyConfigFilePaths {
		globalPolicyPaths[p] = struct{}{}
	}

	names := newNameFilter(param.Args)
	// The configuration files where some packages failed to be resolved or linked.
	// They don't stop the other configuration files, but fail the run at the end.
	var failedCfgFilePaths []string

	for _, cfgFilePath := range c.configFinder.Finds(param.CWD, param.ConfigFilePath) {
		prepareFailed, err := c.installConfigFile(ctx, logger, cfgFilePath, policyCfgs, globalPolicyPaths, param, names)
		if err != nil {
			return err
		}
		if prepareFailed {
			failedCfgFilePaths = append(failedCfgFilePaths, cfgFilePath)
		}
	}

	failedGlobal, err := c.installAll(ctx, logger, param, policyCfgs, globalPolicyPaths, names)
	if err != nil {
		return err
	}

	return validateResult(logger, names, slices.Concat(failedCfgFilePaths, failedGlobal))
}

// validateResult returns an error if some names aren't found in configuration files, or
// if some packages failed to be resolved or linked in the given configuration files.
// When both happen, the names not found are logged and the failure is returned.
func validateResult(logger *slog.Logger, names *nameFilter, failedCfgFilePaths []string) error {
	if err := names.validate(); err != nil {
		if len(failedCfgFilePaths) == 0 {
			return err
		}
		slogerr.WithError(logger, err).Error("some names aren't found")
	}
	if len(failedCfgFilePaths) == 0 {
		return nil
	}
	return fmt.Errorf("install packages: %w", slogerr.With(installpackage.ErrPrepareFailure,
		"config_file_paths", failedCfgFilePaths,
	))
}

// installConfigFile installs the packages of a configuration file. It returns true if
// some packages failed to be resolved or linked: that doesn't stop the other
// configuration files, so it isn't returned as an error.
func (c *Controller) installConfigFile(ctx context.Context, logger *slog.Logger, cfgFilePath string, policyCfgs []*policy.Config, globalPolicyPaths map[string]struct{}, param *config.Param, names *nameFilter) (bool, error) {
	policyCfgs, err := c.policyReader.Append(logger, cfgFilePath, policyCfgs, globalPolicyPaths)
	if err != nil {
		return false, fmt.Errorf("append policy configs: %w", slogerr.With(err,
			"config_file_path", cfgFilePath,
		))
	}
	if err := c.install(ctx, logger, cfgFilePath, policyCfgs, param, names); err != nil {
		if errors.Is(err, installpackage.ErrPrepareFailure) {
			return true, nil
		}
		return false, fmt.Errorf("install packages: %w", slogerr.With(err,
			"config_file_path", cfgFilePath,
		))
	}
	return false, nil
}

// nameFilter holds command names and package names specified as positional arguments
// and names found in configuration files.
type nameFilter struct {
	names map[string]struct{}
	found map[string]struct{}
}

func newNameFilter(args []string) *nameFilter {
	f := &nameFilter{
		names: make(map[string]struct{}, len(args)),
		found: make(map[string]struct{}, len(args)),
	}
	for _, name := range args {
		f.names[name] = struct{}{}
	}
	return f
}

// validate returns an error if some names aren't found in configuration files.
func (f *nameFilter) validate() error {
	var notFound []string
	for name := range f.names {
		if _, ok := f.found[name]; !ok {
			notFound = append(notFound, name)
		}
	}
	if len(notFound) == 0 {
		return nil
	}
	slices.Sort(notFound)
	return slogerr.With(errors.New("packages or commands aren't found in configuration files"), //nolint:wrapcheck
		"not_found", notFound,
	)
}

func (c *Controller) mkBinDir() error {
	if err := osfile.MkdirAll(filepath.Join(c.rootDir, "bin")); err != nil {
		return fmt.Errorf("create the directory: %w", err)
	}
	if c.runtime.IsWindows() {
		if err := os.RemoveAll(filepath.Join(c.rootDir, "bat")); err != nil {
			return fmt.Errorf("remove the bat directory: %w", err)
		}
	}
	return nil
}

// installAll installs the packages of the global configuration files when -a is given.
// It returns the global configuration files where some packages failed to be resolved or
// linked: they don't stop the other files.
func (c *Controller) installAll(ctx context.Context, logger *slog.Logger, param *config.Param, policyConfigs []*policy.Config, globalPolicyPaths map[string]struct{}, names *nameFilter) ([]string, error) {
	if !param.All {
		return nil, nil
	}
	var failed []string
	for _, cfgFilePath := range param.GlobalConfigFilePaths {
		if _, err := os.Stat(cfgFilePath); err != nil {
			continue
		}
		prepareFailed, err := c.installConfigFile(ctx, logger, cfgFilePath, policyConfigs, globalPolicyPaths, param, names)
		if err != nil {
			return nil, err
		}
		if prepareFailed {
			failed = append(failed, cfgFilePath)
		}
	}
	return failed, nil
}

func (c *Controller) install(ctx context.Context, logger *slog.Logger, cfgFilePath string, policyConfigs []*policy.Config, param *config.Param, names *nameFilter) error {
	cfg := &aqua.Config{}
	if cfgFilePath == "" {
		return finder.ErrConfigFileNotFound
	}
	if err := c.configReader.Read(logger, cfgFilePath, cfg); err != nil {
		return err //nolint:wrapcheck
	}
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("validate the configuration: %w", err)
	}

	lf, err := lockfile.ReadFile(filepath.Join(filepath.Dir(cfgFilePath), lockfile.FileName))
	if err != nil {
		return err //nolint:wrapcheck
	}
	locked, rest, err := installpackage.SplitByLockFile(logger, lf, cfg, c.runtime)
	if err != nil {
		return err //nolint:wrapcheck
	}

	// A package the lock file describes is read from its own registry by the installer,
	// so a configuration with a lock file installs only the registries its packages
	// come from. rest is everything when there is no lock file, which is what
	// keeps a repository that hasn't adopted one working as before.
	cfgRest := *cfg
	cfgRest.Packages = rest

	checksums, updateChecksum, err := checksum.Open(
		logger, cfgFilePath, param.ChecksumEnabled(cfg))
	if err != nil {
		return fmt.Errorf("read a checksum JSON: %w", err)
	}
	defer updateChecksum()

	var registryContents map[string]*registry.Config
	if len(rest) > 0 {
		registryContents, err = c.registryInstaller.InstallRegistries(ctx, logger, &cfgRest, cfgFilePath, checksums)
		if err != nil {
			return err //nolint:wrapcheck
		}
	}

	return c.packageInstaller.InstallPackages(ctx, logger, &installpackage.ParamInstallPackages{ //nolint:wrapcheck
		Config:          &cfgRest,
		Registries:      registryContents,
		LockedPackages:  locked,
		LockSource:      lockresolve.NewSource(c.g2, lockresolve.NewRegistries(c.registryInstaller, cfg, cfgFilePath, lf)),
		ConfigFilePath:  cfgFilePath,
		SkipLink:        c.skipLink,
		Tags:            c.tags,
		ExcludedTags:    c.excludedTags,
		Names:           names.names,
		FoundNames:      names.found,
		PolicyConfigs:   policyConfigs,
		Checksums:       checksums,
		RequireChecksum: cfg.RequireChecksum(param.EnforceRequireChecksum, param.RequireChecksum),
		DisablePolicy:   param.DisablePolicy,
	})
}
