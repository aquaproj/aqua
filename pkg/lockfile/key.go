package lockfile

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

// varVariantPrefix is what the key of a variant holding a package variable starts with.
// It keeps a variable named libc apart from the libc variant.
const varVariantPrefix = "vars."

var (
	errVarType      = errors.New("with a lock file, the package variable must be a string, a number, or a boolean")
	errVarBrace     = errors.New("with a lock file, the package variable must not contain '{'")
	errVersionBrace = errors.New("with a lock file, the package version must not contain '{'")
)

// Key identifies a package of aqua.yaml in a lock file: its name, its version, and the
// variables aqua.yaml gives it.
//
// The variables are part of it because they choose the build, as the version does. Only
// what aqua.yaml says counts, and not the defaults of the registry: exec finds the package
// of a command before it reads any registry.
type Key struct {
	name    string
	version string
	// vars are the variables as variants. See VarVariants.
	vars map[string]string
}

// NewKey returns the key of a package of aqua.yaml.
//
// The version and the variables are validated here, so that nothing looks a package up by an
// invalid one and takes it for a package the lock file doesn't have. A value containing '{'
// is refused too. What a lock file entry is installed from is rendered
// already, and rendering it again must leave it as it is.
func NewKey(pkg *aqua.Package) (*Key, error) {
	vars, err := validVars(pkg)
	if err != nil {
		return nil, slogerr.With(err, "package_name", pkg.Name, "package_version", pkg.Version) //nolint:wrapcheck
	}
	return &Key{name: pkg.Name, version: pkg.Version, vars: vars}, nil
}

// validVars validates the version and the variables, and returns the variables as variants.
func validVars(pkg *aqua.Package) (map[string]string, error) {
	if err := aqua.ValidateVersion(pkg.Version); err != nil {
		return nil, err //nolint:wrapcheck
	}
	if strings.Contains(pkg.Version, "{") {
		return nil, errVersionBrace
	}
	if err := pkg.ValidateVars(); err != nil {
		return nil, err //nolint:wrapcheck
	}
	return VarVariants(pkg.Vars)
}

// VarVariants returns package variables as the variants of an entry. A number and a boolean
// are written the way a template renders them.
//
// They are variants rather than a field of their own because a version of aqua that doesn't
// know a variant's key never selects its entry, while it would drop an unknown field and
// take the entry for the default build.
func VarVariants(vars map[string]any) (map[string]string, error) {
	if len(vars) == 0 {
		return nil, nil //nolint:nilnil
	}
	variants := make(map[string]string, len(vars))
	// Sorted so that the same variable is reported every time.
	for _, name := range slices.Sorted(maps.Keys(vars)) {
		value, err := varString(vars[name])
		if err != nil {
			return nil, slogerr.With(err, "var_name", name) //nolint:wrapcheck
		}
		variants[varVariantPrefix+name] = value
	}
	return variants, nil
}

func varString(value any) (string, error) {
	switch value.(type) {
	case string, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
	default:
		return "", errVarType
	}
	s := fmt.Sprint(value)
	if strings.Contains(s, "{") {
		return "", errVarBrace
	}
	return s, nil
}

// Vars describes the variables, for a message.
func (k *Key) Vars() string {
	return DescribeVars(k.vars)
}

// DescribeVars describes the package variables among variants, for a message.
func DescribeVars(variants map[string]string) string {
	var vars []string
	for _, key := range slices.Sorted(maps.Keys(variants)) {
		if name, ok := strings.CutPrefix(key, varVariantPrefix); ok {
			vars = append(vars, name+"="+variants[key])
		}
	}
	if len(vars) == 0 {
		return "(none)"
	}
	return strings.Join(vars, ",")
}

// MatchVars says whether the package variables among variants are exactly the key's. The
// other variants aren't looked at.
func (k *Key) MatchVars(variants map[string]string) bool {
	num := 0
	for key, value := range variants {
		if !isVarVariant(key) {
			continue
		}
		if v, ok := k.vars[key]; !ok || v != value {
			return false
		}
		num++
	}
	return num == len(k.vars)
}

// Match says whether the entry is of the package, whatever environment it is for.
func (k *Key) Match(e *Entry) bool {
	return e.Name == k.name && e.Version == k.version && k.MatchVars(e.Variants)
}

func isVarVariant(key string) bool {
	return strings.HasPrefix(key, varVariantPrefix)
}
