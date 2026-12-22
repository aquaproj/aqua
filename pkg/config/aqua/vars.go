package aqua

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

var (
	// errVarDotDot is returned when the value of a package variable contains "..".
	errVarDotDot = errors.New("the package variable must not contain '..'")
	// errVarForbiddenCharacter is returned when the value of a package variable contains a
	// character that would change the URL or the file path the value is joined into.
	errVarForbiddenCharacter = errors.New("the package variable must not contain '?', '#', '%', '\\' or control characters")
	// errVarLeadingHyphen is returned when the value of a package variable starts with '-'.
	errVarLeadingHyphen = errors.New("the package variable must not start with '-'")
)

// ValidateVars validates the variables of the package.
//
// Like the version, they come from aqua.yaml, which aqua may read from a repository it
// doesn't trust, and registry templates join them into download URLs, asset names, file
// paths and command arguments. So they are held to the same rule as the version (see
// ValidateVersion). Variables the registry doesn't declare are checked too, because a
// template can refer to them all the same.
func (p *Package) ValidateVars() error {
	// Sorted so that the same variable is reported every time.
	for _, name := range slices.Sorted(maps.Keys(p.Vars)) {
		if err := ValidateVar(name, p.Vars[name]); err != nil {
			return err
		}
	}
	return nil
}

// ValidateVar validates the value of a variable of a package.
func ValidateVar(name string, value any) error {
	if s, err := validateVarValue(value); err != nil {
		return slogerr.With(err, "var_name", name, "var_value", s) //nolint:wrapcheck
	}
	return nil
}

// validateVarValue validates a value and everything in it, because a template can take an
// element out of a list or a map. It returns the string that is invalid.
func validateVarValue(value any) (string, error) {
	switch v := value.(type) {
	case nil:
		return "", nil
	case string:
		return v, validateTemplateValue(v, errVarDotDot, errVarForbiddenCharacter, errVarLeadingHyphen)
	case []any:
		for _, e := range v {
			if s, err := validateVarValue(e); err != nil {
				return s, err
			}
		}
		return "", nil
	case map[string]any:
		return validateVarMap(v)
	case map[any]any:
		return validateVarMap(v)
	default:
		// Numbers and booleans are checked as templates render them.
		return validateVarValue(fmt.Sprint(v))
	}
}

func validateVarMap[K comparable](m map[K]any) (string, error) {
	for k, e := range m {
		if s, err := validateVarValue(k); err != nil {
			return s, err
		}
		if s, err := validateVarValue(e); err != nil {
			return s, err
		}
	}
	return "", nil
}
