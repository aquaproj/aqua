package registry

import (
	"errors"
	"strings"

	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

// errInvalidCommandName is returned when a command name isn't a single file name.
var errInvalidCommandName = errors.New(`the command name must be a file name: it must not be empty, '.' or '..', and must not contain '/', '\', ':' or control characters`)

// ValidateCommandName checks that name is a single file name.
//
// A command name -- a file name of a package, or an alias or a command of a command
// alias in aqua.yaml -- is joined into the paths of the links in $AQUA_ROOT_DIR/bin and
// of the files aqua cp writes. aqua.yaml and the registries it names may come from a
// repository aqua doesn't trust, and the links are created before the policy is checked,
// so a name such as "../../.bashrc" would replace a file outside those directories.
// '\' and ':' are rejected on every OS, because aqua.yaml is shared across OSes and on
// Windows they name another directory, a drive or a data stream.
func ValidateCommandName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsFunc(name, isForbiddenCommandNameRune) {
		return errInvalidCommandName
	}
	return nil
}

func isForbiddenCommandNameRune(c rune) bool {
	return c == '/' || c == '\\' || c == ':' || c < 0x20 || c == 0x7f
}

// ValidateFileNames checks that the name of every file of the package is a single file
// name. When the package has no files, the command name aqua derives from the package
// is checked, because it is used the same way.
func (p *PackageInfo) ValidateFileNames() error {
	for _, file := range p.GetFiles() {
		if err := ValidateCommandName(file.Name); err != nil {
			return slogerr.With(err, "file_name", file.Name) //nolint:wrapcheck
		}
	}
	return nil
}

// validateNames checks that the package has a name, and that the names of its files are
// single file names.
func (p *PackageInfo) validateNames() error {
	if p.GetName() == "" {
		return errPkgNameIsRequired
	}
	return p.ValidateFileNames()
}
