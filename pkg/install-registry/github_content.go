package registry

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/aquaproj/aqua/v2/pkg/checksum"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/domain"
)

const registryFilePermission = 0o600

func (is *Installer) getGitHubContentRegistry(ctx context.Context, logger *slog.Logger, regist *aqua.Registry, registryFilePath string, checksums *checksum.Checksums) (*registry.Config, error) {
	ghContentFile, err := is.registryDownloader.DownloadGitHubContentFile(ctx, logger, &domain.GitHubContentFileParam{
		RepoOwner: regist.RepoOwner,
		RepoName:  regist.RepoName,
		Ref:       regist.Ref,
		Path:      regist.Path,
	})
	if err != nil {
		return nil, err //nolint:wrapcheck
	}
	defer ghContentFile.Close()

	content, err := ghContentFile.Byte()
	if err != nil {
		return nil, err //nolint:wrapcheck
	}

	if checksums != nil {
		if err := checksum.CheckRegistry(regist, checksums, content); err != nil {
			return nil, fmt.Errorf("check a registry's checksum: %w", err)
		}
	}

	// Parse the content before writing it, so content that isn't a registry is never left on disk.
	registryContent, err := parseRegistry(registryFilePath, content)
	if err != nil {
		return nil, err
	}

	// The file is written to a temporary file and renamed into place, so another aqua
	// reading the registry never sees it half written.
	if err := writeFileAtomically(registryFilePath, content); err != nil {
		return nil, fmt.Errorf("write the configuration file: %w", err)
	}
	return registryContent, nil
}
