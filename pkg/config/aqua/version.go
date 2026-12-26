package aqua

import (
	"errors"
	"strings"
)

var (
	// errVersionDotDot is returned when a package version contains "..".
	errVersionDotDot = errors.New("the package version must not contain '..'")
	// errVersionForbiddenCharacter is returned when a package version contains a character
	// that would change the URL or the file path the version is joined into.
	errVersionForbiddenCharacter = errors.New("the package version must not contain '?', '#', '%', '\\' or control characters")
	// errVersionLeadingHyphen is returned when a package version starts with '-'.
	errVersionLeadingHyphen = errors.New("the package version must not start with '-'")
)

// ValidateVersion validates a package version.
//
// The version comes from aqua.yaml, which aqua may read from a repository it doesn't
// trust, and is joined into download URLs, GitHub API paths, install paths and
// command arguments. Registry templates also transform it (trimV, .SemVer), so ".."
// is rejected anywhere rather than only as a path segment: "v.." becomes "..".
// '%' is rejected because servers decode "%2e%2e" into "..". A leading '-' would be
// read as an option by the commands the version is passed to.
// '/' is allowed: tags such as kustomize/v5.8.1 contain it.
func ValidateVersion(version string) error {
	return validateTemplateValue(version, errVersionDotDot, errVersionForbiddenCharacter, errVersionLeadingHyphen)
}

// validateTemplateValue applies the rule described at ValidateVersion to a value from
// aqua.yaml that registry templates render, and returns the error of the part it breaks.
func validateTemplateValue(value string, errDotDot, errForbiddenCharacter, errLeadingHyphen error) error {
	if strings.Contains(value, "..") {
		return errDotDot
	}
	if strings.ContainsFunc(value, isForbiddenVersionRune) {
		return errForbiddenCharacter
	}
	if strings.HasPrefix(value, "-") {
		return errLeadingHyphen
	}
	return nil
}

func isForbiddenVersionRune(c rune) bool {
	return c == '%' || isForbiddenGitHubContentRune(c)
}
