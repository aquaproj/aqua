package aqua

import (
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

// ValidateCommandAliases checks that the alias and the command of every command alias of
// the package are single file names.
//
// The alias is joined into the paths of the links in $AQUA_ROOT_DIR/bin and of the files
// aqua cp writes, and aqua.yaml may come from a repository aqua doesn't trust. The command
// is only compared with the file names of the package, but is held to the same rule. An
// alias with no_link is checked too, because aqua cp copies it all the same.
func (p *Package) ValidateCommandAliases() error {
	for _, alias := range p.CommandAliases {
		if err := registry.ValidateCommandName(alias.Alias); err != nil {
			return slogerr.With(err, "command_alias", alias.Alias) //nolint:wrapcheck
		}
		if err := registry.ValidateCommandName(alias.Command); err != nil {
			return slogerr.With(err, "command_alias_command", alias.Command) //nolint:wrapcheck
		}
	}
	return nil
}
