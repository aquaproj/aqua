package genrgst

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/aquaproj/aqua/v2/pkg/osfile"
)

const template = `---
# yaml-language-server: $schema=https://raw.githubusercontent.com/aquaproj/aqua/main/json-schema/aqua-generate-registry.json
# aqua - Declarative CLI Version Manager
# https://aquaproj.github.io/
# Other than name is optional. All initial values are just examples.
name: %%PACKAGE%%
# version_filter: not (Version matches "-rc$")
# version_prefix: cli-
# all_assets_filter: not (Asset matches "-cli")
`

func (c *Controller) initConfig(args ...string) error {
	if len(args) == 0 {
		return errors.New("package name is required")
	}
	if err := os.WriteFile("aqua-generate-registry.yaml", []byte(strings.Replace(template, "%%PACKAGE%%", args[0], 1)), osfile.FilePermission); err != nil { //nolint:gosec // a configuration file people edit and commit, so it is readable
		return fmt.Errorf("write aqua-generate-registry.yaml: %w", err)
	}
	return nil
}
