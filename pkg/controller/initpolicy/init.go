package initpolicy

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/aquaproj/aqua/v2/pkg/osfile"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

const configTemplate = `---
# yaml-language-server: $schema=https://raw.githubusercontent.com/aquaproj/aqua/main/json-schema/policy.json
# aqua Policy
# https://aquaproj.github.io/
registries:
# Example
# - name: local
#   type: local
#   path: registry.yaml
# - name: aqua-registry
#   type: github_content
#   repo_owner: aquaproj
#   repo_name: aqua-registry
#   ref: semver(">= 3.0.0") # ref is optional
#   path: registry.yaml
  - type: standard
    ref: semver(">= 3.0.0")
packages:
# Example
# - registry: local # allow all packages in the Registry
# - name: cli/cli # allow only a specific package. The default value of registry is "standard"
# - name: cli/cli
#   version: semver(">= 2.0.0") # version is optional
  - registry: standard
`

type Controller struct{}

func New() *Controller {
	return &Controller{}
}

func (c *Controller) Init(logger *slog.Logger, cfgFilePath string) error {
	if cfgFilePath == "" {
		cfgFilePath = "aqua-policy.yaml"
	}
	if _, err := os.Stat(cfgFilePath); err == nil {
		// configuration file already exists, then do nothing.
		logger.Info("policy file already exists",
			"policy_file_path", cfgFilePath)
		return nil
	}

	if err := os.WriteFile(cfgFilePath, []byte(configTemplate), osfile.FilePermission); err != nil { //nolint:gosec // a configuration file people edit and commit, so it is readable
		return fmt.Errorf("write a policy file: %w", slogerr.With(err,
			"policy_file_path", cfgFilePath,
		))
	}
	return nil
}
