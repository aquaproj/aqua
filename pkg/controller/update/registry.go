package update

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/controller/update/ast"
	"github.com/goccy/go-yaml/parser"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

func (c *Controller) newRegistryVersion(ctx context.Context, logger *slog.Logger, rgst *aqua.Registry) (string, error) {
	if rgst.Type == "local" {
		return "", nil
	}

	// Validate the values before passing them to GitHub API.
	// The registry isn't validated when it isn't installed, e.g. with -only-registry or without the registry name.
	if err := rgst.ValidateRepo(); err != nil {
		return "", fmt.Errorf("validate the registry: %w", slogerr.With(err, "registry_name", rgst.Name))
	}

	logger.Debug("getting the latest release of a registry")
	release, _, err := c.gh.GetLatestRelease(ctx, rgst.RepoOwner, rgst.RepoName)
	if err != nil {
		return "", fmt.Errorf("get the latest release by GitHub API: %w", err)
	}
	// TODO Get the latest tag if the latest release can't be got.
	return release.GetTagName(), nil
}

func (c *Controller) updateRegistries(ctx context.Context, logger *slog.Logger, cfgFilePath string, cfg *aqua.Config) error { //nolint:cyclop
	newVersions := map[string]string{}
	for _, rgst := range cfg.Registries {
		logger := logger.With("registry_name", rgst.Name)
		if commitHashPattern.MatchString(rgst.Ref) {
			logger.Debug("skip a registry whose version is a commit hash")
			continue
		}
		newVersion, err := c.newRegistryVersion(ctx, logger, rgst)
		if err != nil {
			return err
		}
		if newVersion == "" {
			continue
		}
		newVersions[rgst.Name] = newVersion
	}

	b, err := os.ReadFile(cfgFilePath)
	if err != nil {
		return fmt.Errorf("read a configuration file: %w", err)
	}

	file, err := parser.ParseBytes(b, parser.ParseComments)
	if err != nil {
		return fmt.Errorf("parse configuration file as YAML: %w", err)
	}

	// TODO consider how to update commit hashes
	updated, err := ast.UpdateRegistries(logger, file, newVersions)
	if err != nil {
		return fmt.Errorf("parse a configuration as YAML to update registries: %w", err)
	}

	if updated {
		stat, err := os.Stat(cfgFilePath)
		if err != nil {
			return fmt.Errorf("get configuration file stat: %w", err)
		}
		if err := os.WriteFile(cfgFilePath, []byte(file.String()), stat.Mode()); err != nil { //nolint:gosec // the path is the configuration file aqua was pointed at
			return fmt.Errorf("write the configuration file: %w", err)
		}
	}
	return nil
}
