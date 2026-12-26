package installpackage

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/osfile"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

func (is *Installer) createLinks(logger *slog.Logger, pkgs []*config.Package) bool {
	failed := false

	var aquaProxyPathOnWindows string
	if is.runtime.IsWindows() {
		pkg := proxyPkg()
		pkgPath, err := pkg.AbsPkgPath(is.rootDir, is.runtime)
		if err != nil {
			slogerr.WithError(logger, err).Error("get a path to aqua-proxy")
			failed = true
		}
		aquaProxyPathOnWindows = filepath.Join(pkgPath, "aqua-proxy.exe")
	}

	for _, pkg := range pkgs {
		logger := logger.With(
			"package_name", pkg.Package.Name,
			"package_version", pkg.Package.Version,
		)
		if is.createPackageLinks(logger, pkg, aquaProxyPathOnWindows) {
			failed = true
		}
	}
	return failed
}

func (is *Installer) createPackageLinks(logger *slog.Logger, pkg *config.Package, aquaProxyPathOnWindows string) bool {
	failed := false
	pkgInfo := pkg.PackageInfo
	for _, file := range pkgInfo.GetFiles() {
		logger := logger.With("command", file.Name)
		if is.createFileLinks(logger, pkg, file, aquaProxyPathOnWindows) {
			failed = true
		}
	}
	return failed
}

func (is *Installer) createFileLinks(logger *slog.Logger, pkg *config.Package, file *registry.File, aquaProxyPathOnWindows string) bool {
	failed := false
	cmds := map[string]struct{}{
		file.Name: {},
	}
	for _, alias := range pkg.Package.CommandAliases {
		if file.Name != alias.Command {
			continue
		}
		if alias.NoLink {
			continue
		}
		cmds[alias.Alias] = struct{}{}
	}
	for cmd := range cmds {
		if err := is.createCmdLink(logger, file, cmd, aquaProxyPathOnWindows); err != nil {
			slogerr.WithError(logger, err).Error("create a link to aqua-proxy")
			failed = true
		}
	}
	return failed
}

func (is *Installer) createCmdLink(logger *slog.Logger, file *registry.File, cmd string, aquaProxyPathOnWindows string) error {
	if cmd != file.Name {
		logger = logger.With("command_alias", cmd)
	}
	if isReservedCommand(cmd) {
		// $(aqua root-dir)/bin/aqua is aqua itself, and aqua-proxy runs it. A link
		// there would replace the binary with a link to aqua-proxy, which refuses to
		// run aqua to avoid calling itself forever, so aqua would stop working.
		// aqua can't manage aqua, so the command is skipped rather than failing the
		// install over it.
		logger.Warn("skip creating a link: aqua can't manage aqua",
			"doc", "https://aquaproj.github.io/docs/reference/aqua-cant-manage-aqua")
		return nil
	}
	if is.realRuntime.IsWindows() {
		if err := is.createHardLinkToProxy(logger, cmd, aquaProxyPathOnWindows); err != nil {
			return fmt.Errorf("create a hard link to aqua-proxy: %w", err)
		}
		return nil
	}
	binDir := filepath.Join(is.rootDir, "bin")
	linkPath := filepath.Join(binDir, cmd)
	if err := config.CheckDirectChild(binDir, linkPath); err != nil {
		return fmt.Errorf("check the path of a link: %w", err)
	}
	if err := is.createLink(logger, linkPath, filepath.Join("..", proxyName)); err != nil {
		return fmt.Errorf("create a symbolic link: %w", err)
	}
	return nil
}

// isReservedCommand says whether a command name is one of aqua's own, which a link in
// $(aqua root-dir)/bin must not replace. Case is ignored, since the file systems of macOS
// and Windows ignore it too.
func isReservedCommand(cmd string) bool {
	return strings.EqualFold(cmd, "aqua") || strings.EqualFold(cmd, proxyName)
}

func (is *Installer) createHardLinkToProxy(logger *slog.Logger, cmd, aquaProxyPathOnWindows string) error {
	binDir := filepath.Join(is.rootDir, "bin")
	hardLink := filepath.Join(binDir, cmd+exeExt)
	if err := config.CheckDirectChild(binDir, hardLink); err != nil {
		return fmt.Errorf("check the path of a link: %w", err)
	}
	if f, err := osfile.Exists(hardLink); err != nil {
		return err //nolint:wrapcheck
	} else if f {
		return nil
	}
	logger.Info("creating a hard link to aqua-proxy")
	if err := is.linker.Hardlink(aquaProxyPathOnWindows, hardLink); err != nil {
		return fmt.Errorf("create a hard link to aqua-proxy: %w", err)
	}
	return nil
}

func (is *Installer) recreateHardLinks() error {
	binDir := filepath.Join(is.rootDir, "bin")
	infos, err := os.ReadDir(binDir)
	if err != nil {
		return fmt.Errorf("read a bin dir: %w", err)
	}

	pkg := proxyPkg()
	pkgPath, err := pkg.AbsPkgPath(is.rootDir, is.runtime)
	if err != nil {
		return err //nolint:wrapcheck
	}
	a := filepath.Join(pkgPath, "aqua-proxy.exe")

	for _, info := range infos {
		if info.Name() == "aqua.exe" {
			continue
		}
		p := filepath.Join(binDir, info.Name())
		if err := os.Remove(p); err != nil {
			return fmt.Errorf("remove a file to replace it with a hard link: %w", err)
		}
		if strings.HasSuffix(info.Name(), exeExt) {
			if err := is.linker.Hardlink(a, p); err != nil {
				return fmt.Errorf("create a hard link: %w", err)
			}
		}
	}
	return nil
}

func (is *Installer) createLink(logger *slog.Logger, linkPath, linkDest string) error {
	if fileInfo, err := is.linker.Lstat(linkPath); err == nil {
		switch mode := fileInfo.Mode(); {
		case mode.IsDir():
			// if file is a directory, raise error
			return fmt.Errorf("%s has already existed and is a directory", linkPath)
		case mode&os.ModeNamedPipe != 0:
			// if file is a pipe, raise error
			return fmt.Errorf("%s has already existed and is a named pipe", linkPath)
		case mode.IsRegular():
			// if file is a regular file, remove it and create a symlink.
			if err := os.Remove(linkPath); err != nil {
				return fmt.Errorf("remove a file to create a symbolic link (%s): %w", linkPath, err)
			}
			if err := is.linker.Symlink(linkDest, linkPath); err != nil {
				return fmt.Errorf("create a symbolic link: %w", err)
			}
			return nil
		case mode&os.ModeSymlink != 0:
			return is.recreateLink(logger, linkPath, linkDest)
		default:
			return fmt.Errorf("unexpected file mode %s: %s", linkPath, mode.String())
		}
	}
	logger.Info("create a symbolic link")
	if err := is.linker.Symlink(linkDest, linkPath); err != nil {
		return fmt.Errorf("create a symbolic link: %w", err)
	}
	return nil
}

func (is *Installer) recreateLink(logger *slog.Logger, linkPath, linkDest string) error {
	lnDest, err := is.linker.Readlink(linkPath)
	if err != nil {
		return fmt.Errorf("read a symbolic link (%s): %w", linkPath, err)
	}
	if linkDest == lnDest {
		return nil
	}
	// recreate link
	logger.Debug("recreate a symbolic link",
		// TODO add version
		"link_file", linkPath,
		"old", lnDest,
		"new", linkDest)
	if err := os.Remove(linkPath); err != nil {
		return fmt.Errorf("remove a symbolic link (%s): %w", linkPath, err)
	}
	if err := is.linker.Symlink(linkDest, linkPath); err != nil {
		return fmt.Errorf("create a symbolic link: %w", err)
	}
	return nil
}
