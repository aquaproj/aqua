package aqua

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/aquaproj/aqua/v2/pkg/osfile"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

// Registry represents a package registry configuration.
// It defines how to access and download package definitions from various sources.
type Registry struct {
	Name      string `json:"name,omitempty"`                                                                 // Registry name identifier
	Type      string `json:"type,omitempty"       jsonschema:"enum=standard,enum=local,enum=github_content"` // Registry type (standard, local, github_content)
	RepoOwner string `yaml:"repo_owner" json:"repo_owner,omitempty"`                                         // GitHub repository owner
	RepoName  string `yaml:"repo_name" json:"repo_name,omitempty"`                                           // GitHub repository name
	Ref       string `json:"ref,omitempty"`                                                                  // Git reference (tag, branch, commit)
	Path      string `json:"path,omitempty"`                                                                 // Path to registry file or directory
	Private   bool   `json:"private,omitempty"`                                                              // Whether the registry is private
}

// Registry type constants
const (
	// RegistryTypeGitHubContent indicates a registry hosted on GitHub
	RegistryTypeGitHubContent = "github_content"
	// RegistryTypeLocal indicates a registry stored locally on the filesystem
	RegistryTypeLocal = "local"
	// RegistryTypeStandard indicates the default aqua registry
	RegistryTypeStandard = "standard"
)

// Validate validates the registry configuration based on its type.
// It ensures all required fields are present and valid for the registry type.
func (r *Registry) Validate() error {
	switch r.Type {
	case RegistryTypeLocal:
		return r.validateLocal()
	case RegistryTypeGitHubContent:
		return r.validateGitHubContent()
	default:
		return slogerr.With(errInvalidRegistryType, "registry_type", r.Type) //nolint:wrapcheck
	}
}

// ValidateRepo validates repo_owner and repo_name of the registry with the same rules as Validate.
// It is for the commands that pass only them to GitHub API, such as getting the latest release of the registry.
// Unlike Validate, it doesn't check ref and path, so the commands can replace an invalid ref.
func (r *Registry) ValidateRepo() error {
	if r.RepoOwner == "" {
		return errRepoOwnerIsRequired
	}
	if r.RepoName == "" {
		return errRepoNameIsRequired
	}
	if err := validateNamedGitHubContentField("repo_owner", r.RepoOwner, true); err != nil {
		return err
	}
	return validateNamedGitHubContentField("repo_name", r.RepoName, true)
}

// UnmarshalYAML implements custom YAML unmarshaling for Registry.
// It handles the special case of 'standard' registry type with default values.
func (r *Registry) UnmarshalYAML(unmarshal func(any) error) error {
	type alias Registry
	a := alias(*r)
	if err := unmarshal(&a); err != nil {
		return err
	}
	if a.Type == RegistryTypeStandard {
		a.Type = RegistryTypeGitHubContent
		if a.Name == "" {
			a.Name = RegistryTypeStandard
		}
		if a.RepoOwner == "" {
			a.RepoOwner = "aquaproj"
		}
		if a.RepoName == "" {
			a.RepoName = "aqua-registry"
		}
		if a.Path == "" {
			a.Path = "registry.yaml"
		}
	}
	*r = Registry(a)
	return nil
}

// FilePath returns the file system path where the registry file is located.
// The path format depends on the registry type (local vs GitHub content).
func (r *Registry) FilePath(rootDir, cfgFilePath string) (string, error) {
	switch r.Type {
	case RegistryTypeLocal:
		return osfile.Abs(filepath.Dir(cfgFilePath), r.Path), nil
	case RegistryTypeGitHubContent:
		base := filepath.Join(rootDir, "registries", r.Type, "github.com")
		p := filepath.Join(base, r.RepoOwner, r.RepoName, r.Ref, r.Path)
		if err := checkRegistryFilePath(base, p, r.RepoOwner, r.RepoName); err != nil {
			return "", err
		}
		return p, nil
	}
	return "", errInvalidRegistryType
}

// The number of hex digits of a commit SHA: SHA-1, and SHA-256 for a repository using it.
const (
	sha1HexLen   = 40
	sha256HexLen = 64
)

// CommitFilePath returns where a github_content registry file at a commit the lock file
// recorded is kept.
//
// The file at FilePath is named by the ref, which moves on, and is shared with every
// configuration: another one's lock update rewrites it with whatever the ref points at now.
// A commit doesn't move, so a file kept under it always holds the content of that commit.
// It sits apart from FilePath's tree, where a ref that looks like a commit SHA could
// otherwise collide with it.
//
// The commit comes from the lock file, which nothing validates, so it is checked to be a
// commit SHA before it becomes part of a path.
func (r *Registry) CommitFilePath(rootDir, commit string) (string, error) {
	if r.Type != RegistryTypeGitHubContent {
		return "", slogerr.With(errInvalidRegistryType, "registry_type", r.Type) //nolint:wrapcheck
	}
	commit = strings.ToLower(commit)
	if (len(commit) != sha1HexLen && len(commit) != sha256HexLen) || !isHex(commit) {
		return "", errInvalidCommit
	}
	base := filepath.Join(rootDir, "registries", "github_content_commit", "github.com")
	p := filepath.Join(base, r.RepoOwner, r.RepoName, commit, r.Path)
	if err := checkRegistryFilePath(base, p, r.RepoOwner, r.RepoName); err != nil {
		return "", err
	}
	return p, nil
}

func isHex(s string) bool {
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// checkRegistryFilePath checks that p, the path a github_content registry is stored at,
// is under base/owner/repo.
// base must not be built from the registry's fields, because a field that escapes
// would move base along with p.
// It is the last line of defence: validateGitHubContent rejects the values that would
// make p escape, but not every caller validates the registry before getting its path.
func checkRegistryFilePath(base, p, owner, repo string) error {
	rel, err := filepath.Rel(base, p)
	if err != nil {
		return slogerr.With(errRegistryFilePathOutside, "registry_file_path", p) //nolint:wrapcheck
	}
	elems := strings.Split(filepath.ToSlash(rel), "/")
	if len(elems) < 3 || elems[0] != owner || elems[1] != repo {
		return slogerr.With(errRegistryFilePathOutside, "registry_file_path", p) //nolint:wrapcheck
	}
	return nil
}

// validateLocal validates a local registry configuration.
// It ensures the required path field is present.
func (r *Registry) validateLocal() error {
	if r.Path == "" {
		return errPathIsRequired
	}
	return nil
}

// validateGitHubContent validates a GitHub content registry configuration.
// It ensures all required GitHub fields are present and valid.
func (r *Registry) validateGitHubContent() error {
	if r.RepoOwner == "" {
		return errRepoOwnerIsRequired
	}
	if r.RepoName == "" {
		return errRepoNameIsRequired
	}
	if r.Ref == "" {
		return errRefIsRequired
	}
	if r.Ref == "main" || r.Ref == "master" {
		return errRefCannotBeMainOrMaster
	}
	// The fields are joined into both a URL and a file path.
	// Reject the values that would make the two point at different files,
	// or make the file path escape the registry's directory.
	for _, f := range []struct {
		name    string
		value   string
		segment bool
	}{
		{name: "repo_owner", value: r.RepoOwner, segment: true},
		{name: "repo_name", value: r.RepoName, segment: true},
		{name: "ref", value: r.Ref},
		{name: "path", value: r.Path},
	} {
		if err := validateNamedGitHubContentField(f.name, f.value, f.segment); err != nil {
			return err
		}
	}
	return nil
}

// validateNamedGitHubContentField validates a field of a github_content registry
// and returns an error that tells the field and its value.
func validateNamedGitHubContentField(name, value string, segment bool) error {
	if err := validateGitHubContentField(value, segment); err != nil {
		return slogerr.With(fmt.Errorf("invalid %s of github_content registry: %w", name, err), //nolint:wrapcheck
			"field", name, "value", value)
	}
	return nil
}

// validateGitHubContentField validates a field of a github_content registry.
// A segment field (repo_owner and repo_name) must be a single path segment.
// Other fields (ref and path) may contain '/', but not '..' as a segment.
func validateGitHubContentField(value string, segment bool) error {
	if strings.ContainsFunc(value, isForbiddenGitHubContentRune) {
		return errForbiddenCharacter
	}
	if segment {
		if strings.Contains(value, "/") {
			return errSlashInRepoSegment
		}
		if value == "." || value == ".." {
			return errDotRepoSegment
		}
		return nil
	}
	for elem := range strings.SplitSeq(value, "/") {
		if elem == ".." {
			return errDotDotSegment
		}
	}
	return nil
}

// isForbiddenGitHubContentRune reports whether c must not appear in a field of a github_content registry.
// '?' and '#' end the path of a URL, and '\' is a path separator on Windows.
func isForbiddenGitHubContentRune(c rune) bool {
	switch c {
	case '?', '#', '\\':
		return true
	}
	return c < 0x20 || c == 0x7f
}
