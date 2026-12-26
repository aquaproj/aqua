package g2

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/domain"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

// DefaultRepoOwner and DefaultRepoName are where aqua-registry-g2 lives.
const (
	DefaultRepoOwner = "aquaproj"
	DefaultRepoName  = "aqua-registry-g2"
)

// DefaultBranch holds the registry: the catalogue, the table of names, and every package
// under PackagesDir.
const DefaultBranch = "main"

// Registry is the content of a package version's registry.json.
//
// Nothing in it is a template: every field is already resolved for one environment,
// which is what lets aqua install from it without evaluating anything.
type Registry struct {
	// PublishedAt is when the release this was generated from was published, as
	// RFC 3339. It is what the release says rather than when the file was written: a
	// reader deciding whether a version is old enough to install, or old enough to
	// stop offering, is asking about the release.
	//
	// It is empty for a version that has no release to ask -- a package whose versions
	// are tags -- and for a file generated before this was recorded.
	PublishedAt string `json:"published_at,omitempty"`
	// Prerelease says the version is a prerelease: its release is marked as one, or, for
	// a version that is a tag, the tag is written as one, such as v4.3.0-rc2. It is what
	// the release said when this was generated. A prerelease promoted to a release later
	// keeps it until the version is generated again, which is rare enough to leave to
	// that.
	//
	// A prerelease is generated only for a package whose definition asks for them, or
	// one that has never published anything else. It is recorded rather than left out so
	// that whoever offers versions decides whether to offer it.
	Prerelease bool `json:"prerelease,omitempty"`

	// Pending lists the environments the release had no build for yet when the file was
	// generated, which ar2 keeps checking until Pending.Until and adds to the file once
	// they can be fetched. It is nil when every environment the version is expected to
	// have was there, which is what a file generated before this was recorded says too.
	Pending *Pending `json:"pending,omitempty"`

	Assets []*Asset `json:"assets"`
}

// Pending is the environments of a version the registry is still waiting for.
//
// The file can change while Until hasn't passed: ar2 adds an environment once its build
// can be fetched. After Until it is as final as any other file, and the environments
// left are ones the registry gave up on, so a reader treats a Pending whose Until has
// passed as if there were none.
type Pending struct {
	// Until is the last time ar2 checks the environments again, as RFC 3339. It is
	// set once, when the version is first generated, and never moves.
	Until        string                `json:"until"`
	Environments []*PendingEnvironment `json:"environments"`
}

// PendingEnvironment is one environment the registry is waiting for.
type PendingEnvironment struct {
	OS       string            `json:"os"`
	Arch     string            `json:"arch"`
	Variants map[string]string `json:"variants,omitempty"`
	// From is the latest version that had an entry for the environment. ar2 compares
	// the entry it adds with that version's.
	From string `json:"from,omitempty"`
	// Commands are the names of the commands the entry of From has. They are what lets
	// aqua tell which package a command belongs to before the entry exists, so that
	// running the command says the build isn't there yet rather than that there is no
	// such command. Empty means what an asset without files means: one command, named
	// after the package.
	Commands []string `json:"commands,omitempty"`
}

// UntilTime is Until as a time, and false when it can't be read. A Pending whose Until
// can't be read is treated as having passed: waiting for a time nobody can tell would
// be waiting for good.
func (p *Pending) UntilTime() (time.Time, bool) {
	if p == nil {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, p.Until)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// ActivePending is Pending while its Until hasn't passed at now, and nil otherwise.
func (r *Registry) ActivePending(now time.Time) *Pending {
	until, ok := r.Pending.UntilTime()
	if !ok || !now.Before(until) {
		return nil
	}
	return r.Pending
}

// Asset is everything needed to install the package on one environment.
type Asset struct {
	OS   string `json:"os"`
	Arch string `json:"arch"`
	// Variants tells apart entries that share an os and arch, such as a
	// linux/amd64 build for musl and one for glibc.
	Variants map[string]string `json:"variants,omitempty"`

	// LinkedLibc is the libc the executables in this asset are linked against:
	// "musl", "glibc", or "static" when they need none. It is read from the binary
	// rather than from the asset's name, and is absent when the asset holds nothing
	// that can be read that way, such as a script.
	//
	// Nothing selects on it today; Variants does that. It is recorded because which
	// build a machine should prefer is a choice worth leaving open: a statically
	// linked musl build runs anywhere, while a glibc one depends on the version of
	// glibc it was built against.
	LinkedLibc string `json:"linked_libc,omitempty"`

	// Rosetta2 and WindowsARMEmulation say the entry is an arm64 machine running the
	// amd64 build: on macOS through Rosetta 2, on Windows through its emulation. The
	// asset is the amd64 one already, so nothing installs differently by them. They
	// are recorded so that which entries depend on emulation can be found, for the
	// day it goes away: Apple has said Rosetta 2 will. A file written before the fields
	// existed has neither, so a list made from them is complete only once every version
	// has been written again. Only the emulation a definition declares is recorded: an
	// arm64 entry sent to the amd64 build through replacements alone doesn't say so.
	Rosetta2            bool `json:"rosetta2,omitempty"`
	WindowsARMEmulation bool `json:"windows_arm_emulation,omitempty"`

	Type      string `json:"type"`
	RepoOwner string `json:"repo_owner,omitempty"`
	RepoName  string `json:"repo_name,omitempty"`
	// RepoID is the repository's numeric id on GitHub, for an entry naming a GitHub
	// repository. A repository's name can be taken over -- deleted and created again, or
	// transferred and replaced -- and its id can't, so the id is what says the repository
	// is still the one the entry was generated from.
	RepoID int64 `json:"repo_id,omitempty"`
	// Host is the forge instance the release is on, for a forgejo_release or
	// gitea_release entry. The other types need no such field: their host is
	// github.com, or is part of URL. A repository on a Forgejo instance says
	// nothing about which instance holds it, so the entry has to.
	Host   string `json:"host,omitempty"`
	Asset  string `json:"asset,omitempty"`
	URL    string `json:"url,omitempty"`
	Format string `json:"format,omitempty"`
	// Path is the Go module path of a go_install package. Crate and Cargo describe a
	// cargo one. A release says nothing about either, so ar2 copies them from
	// registry.yaml rather than inferring them.
	Path  string          `json:"path,omitempty"`
	Crate string          `json:"crate,omitempty"`
	Cargo *registry.Cargo `json:"cargo,omitempty"`

	Checksum          string `json:"checksum,omitempty"`
	ChecksumAlgorithm string `json:"checksum_algorithm,omitempty"`

	Files []*File `json:"files,omitempty"`

	// Private says the repository needs a token to download from. It is always
	// false in aqua-registry-g2, which mirrors the public registry, and is here so
	// that an entry and the file it is written from say the same things.
	Private bool `json:"private,omitempty"`

	// The signing configuration is aqua's own, copied through from aqua-registry
	// rather than restated, so that verification at install time reads the same
	// shape whether the package came from a lock file or a registry. The names of
	// the signature files are rendered for this environment like everything else
	// here: an entry that kept the templates would need the replacements kept with
	// it to expand them again.
	Cosign                     *registry.Cosign                     `json:"cosign,omitempty"`
	GitHubArtifactAttestations *registry.GitHubArtifactAttestations `json:"github_artifact_attestations,omitempty"`
	Minisign                   *registry.Minisign                   `json:"minisign,omitempty"`
	Packslip                   *registry.Packslip                   `json:"packslip,omitempty"`
	SLSAProvenance             *registry.SLSAProvenance             `json:"slsa_provenance,omitempty"`
}

// File is an executable inside the asset.
type File struct {
	Name string `json:"name"`
	Src  string `json:"src,omitempty"`
}

// Downloader fetches a file from a GitHub repository.
type Downloader interface {
	DownloadGitHubContentFile(ctx context.Context, logger *slog.Logger, param *domain.GitHubContentFileParam) (*domain.GitHubContentFile, error)
}

// Client reads aqua-registry-g2.
type Client struct {
	dl        Downloader
	cache     *Cache
	repoOwner string
	repoName  string
	// names is the table that resolves a name, read once. It is the registry's current
	// state rather than a fact about a version, so what is cached on disk is read
	// through its own age rather than kept for good the way registry.json is.
	names     *Names
	namesOnce sync.Once
	// namesErr is why the table couldn't be read, when it couldn't. A name the table
	// doesn't know is then not a package the registry doesn't hold: nobody asked.
	namesErr error
	// catalogue is what the registry says it holds, read once, for the same reason.
	catalogue     *Index
	catalogueOnce sync.Once
	// now is the clock Pending.Until is compared with.
	now func() time.Time
}

// New creates a Client. An empty owner or name falls back to aqua-registry-g2, and a
// nil cache means every read goes to the network.
func New(dl Downloader, cache *Cache, repoOwner, repoName string) *Client {
	if repoOwner == "" {
		repoOwner = DefaultRepoOwner
	}
	if repoName == "" {
		repoName = DefaultRepoName
	}
	return &Client{dl: dl, cache: cache, repoOwner: repoOwner, repoName: repoName, now: time.Now}
}

// Get returns the registry.json of one package version.
//
// A version that hasn't been generated yet has no file, so this fails rather than
// returning something empty: the caller decides whether to fall back to another
// registry, and an empty result would look like a package supporting no environment.
func (c *Client) Get(ctx context.Context, logger *slog.Logger, pkgName, version string) (*Registry, error) {
	return c.get(ctx, logger, pkgName, version, readCached)
}

// readMode says which cached registry.json a read takes.
type readMode int

const (
	// readCached takes any cached copy. A registry.json doesn't change once the
	// registry stops waiting for its pending environments, and install and exec
	// find out it changed before that by missing an entry the lock file has.
	readCached readMode = iota
	// readSettled takes a cached copy unless it has pending environments and was
	// fetched before the registry stopped adding them. The lock update command reads
	// this way, since what it records is what the registry says now.
	readSettled
	// readFresh takes no cached copy. Install and exec read this way after the cached
	// copy lacked an entry the lock file has.
	readFresh
)

// pendingSettle is how long after Pending.Until a cached registry.json is still fetched
// again by the lock update command. ar2 opens no pull request after Until, but one it
// opened before can be merged a while later, and a copy fetched before that is missing
// what the pull request adds. A day is long enough for nearly all of them.
const pendingSettle = 24 * time.Hour

// DirOf returns the directory holding the package.
//
// The directory is named after the package's id, so the name has to be resolved before
// anything can be asked for. The cached table answers first, which costs nothing; a name it doesn't
// know is a package that arrived after it was written -- or one this registry doesn't hold --
// and the registry's own table tells those apart and is cached so that the next run knows.
//
// A miss is the signal rather than an age, because a miss is what a stale table looks like
// from here: a name it knows is a name it knows, whenever it was written.
func (c *Client) DirOf(ctx context.Context, logger *slog.Logger, pkgName string) (string, error) {
	if id, ok := c.cachedNames().ID(pkgName); ok {
		return PackageDir(id), nil
	}
	if id, ok := c.fetchNames(ctx, logger).ID(pkgName); ok {
		return PackageDir(id), nil
	}
	if c.namesErr != nil {
		// The registry couldn't be asked, which says nothing about whether it holds
		// the package. A caller that would take "not held" as a reason to look
		// elsewhere must not take this for it.
		return "", fmt.Errorf("resolve the package name: %w", slogerr.With(c.namesErr, "package_name", pkgName))
	}
	return "", fmt.Errorf("%w: %s", ErrNoPackageBranch, pkgName)
}

func (c *Client) get(ctx context.Context, logger *slog.Logger, pkgName, version string, mode readMode) (*Registry, error) {
	cachePath := ""
	if c.cache != nil {
		// Keyed by the name that was asked for, so a file that has been read once is
		// found again without resolving anything.
		cachePath = c.cache.Path(c.repoOwner, c.repoName, pkgName, version)
		if mode != readFresh {
			if registry := c.readCache(logger, cachePath, mode); registry != nil {
				return registry, nil
			}
		}
	}

	b, err := c.download(ctx, logger, pkgName, version)
	if err != nil {
		return nil, err
	}
	registry, err := parseRegistry(b)
	if err != nil {
		return nil, err
	}

	// Only a file that parsed is cached, so a bad response isn't kept.
	if cachePath != "" {
		if err := c.cache.Write(cachePath, b); err != nil {
			// The fetch succeeded, so failing here would throw away a good
			// answer over a copy of it.
			slogerr.WithError(logger, err).Warn("cache registry.json", "cache_path", cachePath)
		}
	}
	return registry, nil
}

// readCache is the cached registry.json at cachePath when mode takes it, or nil.
func (c *Client) readCache(logger *slog.Logger, cachePath string, mode readMode) *Registry {
	b := c.cache.Read(cachePath)
	if b == nil {
		return nil
	}
	registry, err := parseRegistry(b)
	if err != nil {
		// A cached file that doesn't parse is a copy gone wrong, and the
		// original can be fetched again. Fetching replaces it.
		logger.Debug("the cached registry.json is broken", "cache_path", cachePath)
		return nil
	}
	if mode == readSettled && c.unsettled(registry, cachePath) {
		logger.Debug("the cached registry.json was fetched while the registry could still add environments to it", "cache_path", cachePath)
		return nil
	}
	logger.Debug("read registry.json from the cache", "cache_path", cachePath)
	return registry
}

// unsettled says whether the cached registry.json has pending environments and was
// fetched before the registry stopped adding them, a day after Pending.Until.
//
// Whether Until has passed doesn't matter: an environment added just before it, or by a
// pull request merged after it, is missing from a copy fetched before. Once a copy is
// fetched after that day, nothing changes the file any more, and it is kept for good like
// any other.
func (c *Client) unsettled(registry *Registry, cachePath string) bool {
	if registry.Pending == nil {
		return false
	}
	until, ok := registry.Pending.UntilTime()
	if !ok {
		return false
	}
	fetched, ok := c.cache.ModTime(cachePath)
	if !ok {
		return true
	}
	return fetched.Before(until.Add(pendingSettle))
}

func (c *Client) download(ctx context.Context, logger *slog.Logger, pkgName, version string) ([]byte, error) {
	dir, err := c.DirOf(ctx, logger, pkgName)
	if err != nil {
		return nil, err
	}
	file, err := c.dl.DownloadGitHubContentFile(ctx, logger, &domain.GitHubContentFileParam{
		RepoOwner: c.repoOwner,
		RepoName:  c.repoName,
		Ref:       DefaultBranch,
		Path:      dir + "/" + Path(version),
		// A version that has no file is answered by raw.githubusercontent.com alone: a
		// package served as a template has none for any version, and asking the API too
		// would spend a request on every read of it.
		Public: true,
	})
	if err != nil {
		return nil, fmt.Errorf("download registry.json: %w", err)
	}
	defer file.Close()

	// The whole file is read rather than streamed into the decoder, because the
	// same bytes are what gets cached. registry.json describes one version of one
	// package, so it is small.
	b, err := io.ReadAll(file.Reader())
	if err != nil {
		return nil, fmt.Errorf("read registry.json: %w", err)
	}
	return b, nil
}

func parseRegistry(b []byte) (*Registry, error) {
	registry := &Registry{}
	if err := json.Unmarshal(b, registry); err != nil {
		return nil, fmt.Errorf("read registry.json as JSON: %w", err)
	}
	if len(registry.Assets) == 0 {
		return nil, errNoAsset
	}
	return registry, nil
}
