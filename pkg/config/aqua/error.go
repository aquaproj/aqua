package aqua

import "errors"

// Error variables for registry validation
var (
	// errInvalidRegistryType is returned when an unsupported registry type is specified
	errInvalidRegistryType = errors.New("registry type is invalid")
	// errPathIsRequired is returned when a local registry doesn't specify a path
	errPathIsRequired = errors.New("path is required for local registry")
	// errRepoOwnerIsRequired is returned when a GitHub registry lacks repo_owner
	errRepoOwnerIsRequired = errors.New("repo_owner is required")
	// errRepoNameIsRequired is returned when a GitHub registry lacks repo_name
	errRepoNameIsRequired = errors.New("repo_name is required")
	// errRefIsRequired is returned when github_content registry doesn't specify ref
	errRefIsRequired = errors.New("ref is required for github_content registry")
	// errRefCannotBeMainOrMaster is returned when github_content registry uses unstable refs
	errRefCannotBeMainOrMaster = errors.New("ref cannot be 'main' or 'master' for github_content registry")
	// errInvalidCommit is a registry commit in a lock file that isn't a commit SHA.
	errInvalidCommit = errors.New(`the commit of the registry in the lock file isn't a commit SHA. Please run "aqua lock update --force"`)
	// errForbiddenCharacter is returned when a field of a github_content registry contains a character
	// that would change the URL or the file path the field is joined into
	errForbiddenCharacter = errors.New("must not contain '?', '#', '\\' or control characters")
	// errSlashInRepoSegment is returned when repo_owner or repo_name of a github_content registry contains '/'
	errSlashInRepoSegment = errors.New("must not contain '/'")
	// errDotRepoSegment is returned when repo_owner or repo_name of a github_content registry is '.' or '..'
	errDotRepoSegment = errors.New("must not be '.' or '..'")
	// errDotDotSegment is returned when ref or path of a github_content registry has '..' as a segment
	errDotDotSegment = errors.New("must not contain '..' as a path segment")
	// errRegistryFilePathOutside is returned when the file path of a github_content registry
	// is outside the directory of its repository
	errRegistryFilePathOutside = errors.New("the registry file path is outside the registry's directory")
)
