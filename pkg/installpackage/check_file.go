package installpackage

import (
	"context"
	"errors"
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

const exeExt = ".exe"

func (is *Installer) checkFilesWrap(ctx context.Context, logger *slog.Logger, param *ParamInstallPackage, pkgPath string) error {
	pkg := param.Pkg
	pkgInfo := pkg.PackageInfo

	failed := false
	notFound := false
	for _, file := range pkgInfo.GetFiles() {
		logger := logger.With("file_name", file.Name)
		if err := is.checkAndCopyFile(ctx, logger, pkg, file); err != nil {
			if _, ok := errors.AsType[*config.FileNotFoundError](err); ok {
				notFound = true
			}
			failed = true
			slogerr.WithError(logger, err).Error("check file_src is correct")
		}
	}
	if notFound { //nolint:nestif
		paths, err := is.walk(pkgPath)
		if err != nil {
			slogerr.WithError(logger, err).Warn("traverse the content of unarchived package")
		} else {
			if len(paths) > 30 { //nolint:mnd
				logger.Error(fmt.Sprintf("executable files aren't found\nFiles in the unarchived package (Only 30 files are shown):\n%s\n ", strings.Join(paths[:30], "\n")))
			} else {
				logger.Error(fmt.Sprintf("executable files aren't found\nFiles in the unarchived package:\n%s\n ", strings.Join(paths, "\n")))
			}
		}
	}
	if failed {
		return errors.New("check file_src is correct")
	}

	return nil
}

func (is *Installer) checkAndCopyFile(ctx context.Context, logger *slog.Logger, pkg *config.Package, file *registry.File) error {
	exePath, err := is.checkFileSrc(ctx, logger, pkg, file)
	if err != nil {
		return fmt.Errorf("check file_src is correct: %w", err)
	}
	if is.copyDir == "" {
		return nil
	}
	logger.Info("copying an executable file")
	exeNames := map[string]struct{}{
		file.Name: {},
	}
	for _, alias := range pkg.Package.CommandAliases {
		if alias.Command == file.Name {
			exeNames[alias.Alias] = struct{}{}
		}
	}

	for exeName := range exeNames {
		p := filepath.Join(is.copyDir, exeName)
		if is.runtime.IsWindows() && filepath.Ext(exeName) == "" {
			p += exeExt
		}
		if err := config.CheckDirectChild(is.copyDir, p); err != nil {
			return fmt.Errorf("check the path to copy a file to: %w", err)
		}
		if err := is.Copy(p, exePath); err != nil {
			return err
		}
	}
	return nil
}

func (is *Installer) checkFileSrcGo(ctx context.Context, logger *slog.Logger, pkg *config.Package, file *registry.File) (string, error) {
	exePath, err := pkg.GoBuildPath(is.rootDir, "bin", file.Name)
	if err != nil {
		return "", fmt.Errorf("get the path of the executable file: %w", err)
	}
	if is.runtime.IsWindows() {
		exePath += exeExt
	}
	dir, err := pkg.RenderDir(file, is.runtime)
	if err != nil {
		return "", fmt.Errorf("render file dir: %w", err)
	}
	exeDir, err := pkg.GoBuildPath(is.rootDir, "src", dir)
	if err != nil {
		return "", fmt.Errorf("get the directory to build: %w", err)
	}
	if _, err := os.Stat(exePath); err == nil {
		return exePath, nil
	}
	src := file.Src
	if src == "" {
		src = "."
	}
	logger.Info("building Go tool",
		"exe_path", exePath,
		"go_src", src,
		"go_build_dir", exeDir,
		"go_build_tags", file.BuildTags)
	if err := is.goBuildInstaller.Install(ctx, exePath, exeDir, src, file.BuildTags); err != nil {
		return "", fmt.Errorf("build Go tool: %w", err)
	}
	return exePath, nil
}

func (is *Installer) checkFileSrc(ctx context.Context, logger *slog.Logger, pkg *config.Package, file *registry.File) (string, error) {
	if pkg.PackageInfo.Type == "go_build" {
		return is.checkFileSrcGo(ctx, logger, pkg, file)
	}

	pkgPath, err := pkg.AbsPkgPath(is.rootDir, is.runtime)
	if err != nil {
		return "", fmt.Errorf("get the package install path: %w", err)
	}

	fileSrc, err := pkg.RenameFile(logger, pkgPath, file, is.runtime)
	if err != nil {
		return "", fmt.Errorf("get file_src: %w", err)
	}

	exePath := filepath.Join(pkgPath, fileSrc)
	finfo, err := os.Stat(exePath)
	if err != nil {
		return "", fmt.Errorf("exe_path isn't found: %w", slogerr.With(&config.FileNotFoundError{
			Err: err,
		}, "exe_path", exePath))
	}
	if finfo.IsDir() {
		return "", slogerr.With(errExePathIsDirectory, "exe_path", exePath) //nolint:wrapcheck
	}

	logger.Debug("check the permission")
	if mode := finfo.Mode(); !osfile.IsExecutable(is.realRuntime.GOOS, mode) {
		logger.Debug("add the permission to execute the command")
		if err := os.Chmod(exePath, osfile.AllowOwnerExec(mode.Perm())); err != nil {
			return "", fmt.Errorf("%w: %w", errChmod, err)
		}
	}

	if err := is.createFileLink(logger, file, exePath); err != nil {
		return "", err
	}

	return exePath, nil
}

func (is *Installer) createFileHardLink(logger *slog.Logger, file *registry.File, exePath string) error {
	link := filepath.Join(filepath.Dir(exePath), file.Link)
	if is.runtime.IsWindows() && filepath.Ext(link) == "" {
		link += exeExt
	}
	if f, err := osfile.Exists(link); err != nil {
		return err //nolint:wrapcheck
	} else if f {
		// do nothing
		return nil
	}
	logger.Info("creating a hard link")
	if err := is.linker.Hardlink(exePath, link); err != nil {
		return fmt.Errorf("create a hard link: %w", err)
	}
	return nil
}

func (is *Installer) createFileLink(logger *slog.Logger, file *registry.File, exePath string) error {
	if file.Link == "" {
		return nil
	}
	if file.Hard || is.runtime.IsWindows() {
		return is.createFileHardLink(logger, file, exePath)
	}
	// file.Link is the relative path from exePath to the link
	link := filepath.Join(filepath.Dir(exePath), file.Link)
	dest, err := filepath.Rel(filepath.Dir(link), exePath)
	if err != nil {
		return fmt.Errorf("get a dest of file.Link: %w", err)
	}

	if err := is.createLink(logger, link, dest); err != nil {
		return fmt.Errorf("create the symbolic link: %w", err)
	}
	return nil
}
