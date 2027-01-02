package expr

import (
	"errors"
	"fmt"

	"github.com/expr-lang/expr"
)

const keyContent = "Content"

var (
	errChecksumMustBeMap    = errors.New("the evaluation result must be a map of file names to checksums")
	errChecksumMustBeString = errors.New("every checksum in the evaluation result must be a string")
)

// EvaluateChecksum evaluates the expression of a JSON checksum file.
//
// The expression is given the parsed file as Content and the package version as
// Version, and returns a map of file names to checksums. An empty map, or nil, means
// the file has no checksum for that version: a file that lists only the latest version
// is told apart from the one asked for by the expression, which knows where the file
// keeps its version.
func EvaluateChecksum(expression string, content any, version string) (map[string]string, error) {
	env := map[string]any{
		keyContent: content,
		keyVersion: version,
	}
	prog, err := expr.Compile(expression, expr.Env(env))
	if err != nil {
		return nil, fmt.Errorf("parse the expression: %w", err)
	}
	a, err := expr.Run(prog, env)
	if err != nil {
		return nil, fmt.Errorf("evaluate the expression: %w", err)
	}
	return checksumMap(a)
}

// checksumMap converts what an expression returned into a map of file names to
// checksums. A map literal evaluates to map[string]any, and fromPairs to map[any]any.
func checksumMap(a any) (map[string]string, error) {
	switch m := a.(type) {
	case nil:
		return map[string]string{}, nil
	case map[string]any:
		ret := make(map[string]string, len(m))
		for k, v := range m {
			s, ok := v.(string)
			if !ok {
				return nil, fmt.Errorf("%w: %s", errChecksumMustBeString, k)
			}
			ret[k] = s
		}
		return ret, nil
	case map[any]any:
		ret := make(map[string]string, len(m))
		for k, v := range m {
			key, ok := k.(string)
			if !ok {
				return nil, fmt.Errorf("%w: a file name is %v", errChecksumMustBeMap, k)
			}
			s, ok := v.(string)
			if !ok {
				return nil, fmt.Errorf("%w: %s", errChecksumMustBeString, key)
			}
			ret[key] = s
		}
		return ret, nil
	case map[string]string:
		return m, nil
	}
	return nil, errChecksumMustBeMap
}
