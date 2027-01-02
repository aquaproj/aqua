package reader

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/expr"
	"github.com/aquaproj/aqua/v2/pkg/osfile"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
	"go.yaml.in/yaml/v2"
)

var errHomeDirEmpty = errors.New("failed to get a user home directory")

type ConfigReader struct {
	homeDir string
}

func New(param *config.Param) *ConfigReader {
	return &ConfigReader{
		homeDir: param.HomeDir,
	}
}

const homePrefix = "$HOME" + string(os.PathSeparator)

func (r *ConfigReader) Read(logger *slog.Logger, configFilePath string, cfg *aqua.Config) error {
	logger = logger.With("config_file_path", configFilePath)
	file, err := os.Open(configFilePath)
	if err != nil {
		return fmt.Errorf("open a file: %w", err)
	}
	defer file.Close()
	if err := yaml.NewDecoder(file).Decode(cfg); err != nil {
		return fmt.Errorf("parse a configuration file as YAML: %w", err)
	}
	configFileDir := filepath.Dir(configFilePath)
	if err := r.readRegistries(configFileDir, cfg); err != nil {
		return err
	}
	r.readPackages(logger, configFilePath, cfg)
	return nil
}

func (r *ConfigReader) readRegistries(configFileDir string, cfg *aqua.Config) error {
	for _, rgst := range cfg.Registries {
		if rgst.Type == "local" {
			if strings.HasPrefix(rgst.Path, homePrefix) {
				if r.homeDir == "" {
					return errHomeDirEmpty
				}
				rgst.Path = filepath.Join(r.homeDir, rgst.Path[6:])
			}
			rgst.Path = osfile.Abs(configFileDir, rgst.Path)
		}
	}
	return nil
}

func (r *ConfigReader) readPackages(logger *slog.Logger, configFilePath string, cfg *aqua.Config) {
	pkgs := []*aqua.Package{}
	for _, pkg := range cfg.Packages {
		if pkg == nil {
			continue
		}
		subPkgs, err := r.readPackage(logger, configFilePath, cfg, pkg)
		if err != nil {
			slogerr.WithError(logger, err).Error("read a package")
			cfg.PackageReadFailed = true
			continue
		}
		if subPkgs == nil {
			pkg.FilePath = configFilePath
			pkgs = append(pkgs, pkg)
			continue
		}
		pkgs = append(pkgs, subPkgs...)
	}
	cfg.Packages = pkgs
	if cfg.ImportDir != "" {
		cfg.Packages = append(cfg.Packages, r.readImportDir(logger, configFilePath, cfg)...)
	}
}

func (r *ConfigReader) readImportDir(logger *slog.Logger, configFilePath string, cfg *aqua.Config) []*aqua.Package {
	if cfg.ImportDir == "" {
		return nil
	}
	pkgs1, err := r.importFiles(logger, configFilePath, cfg, filepath.Join(cfg.ImportDir, "*.yml"))
	if err != nil {
		slogerr.WithError(logger, err).Error("read import files")
		cfg.PackageReadFailed = true
	}
	pkgs2, err := r.importFiles(logger, configFilePath, cfg, filepath.Join(cfg.ImportDir, "*.yaml"))
	if err != nil {
		slogerr.WithError(logger, err).Error("read import files")
		cfg.PackageReadFailed = true
	}
	return append(pkgs1, pkgs2...)
}

func (r *ConfigReader) readPackage(logger *slog.Logger, configFilePath string, cfg *aqua.Config, pkg *aqua.Package) ([]*aqua.Package, error) {
	if pkg.GoVersionFile != "" {
		// go_version_file
		if err := readGoVersionFile(configFilePath, pkg); err != nil {
			return nil, fmt.Errorf("read a go version file: %w", slogerr.With(err,
				"go_version_file", pkg.GoVersionFile,
			))
		}
		return nil, nil
	}
	if pkg.VersionExpr != "" {
		// version_expr
		dir := filepath.Dir(configFilePath)
		s, err := expr.EvalVersionExpr(dir, pkg.VersionExpr)
		if err != nil {
			return nil, fmt.Errorf("evaluate a version_expr: %w", slogerr.With(err,
				"version_expr", pkg.VersionExpr,
			))
		}
		pkg.Version = pkg.VersionExprPrefix + s
		return nil, nil
	}
	if pkg.Import == "" {
		// version
		return nil, nil
	}
	// import
	logger = logger.With("import", pkg.Import)
	return r.importFiles(logger, configFilePath, cfg, pkg.Import)
}

// importFiles reads the files matching importGlob and returns their packages.
// A file that can't be read is logged and skipped, and recorded in cfg, the
// configuration importing the files.
func (r *ConfigReader) importFiles(logger *slog.Logger, configFilePath string, cfg *aqua.Config, importGlob string) ([]*aqua.Package, error) {
	p := filepath.Join(filepath.Dir(configFilePath), importGlob)
	filePaths, err := filepath.Glob(p)
	if err != nil {
		return nil, fmt.Errorf("find files with a glob pattern: %w", err)
	}
	sort.Strings(filePaths)
	pkgs := []*aqua.Package{}
	for _, filePath := range filePaths {
		logger := logger.With("imported_file", filePath)
		subCfg := &aqua.Config{}
		if err := r.Read(logger, filePath, subCfg); err != nil {
			slogerr.WithError(logger, err).Error("read an import file")
			cfg.PackageReadFailed = true
			continue
		}
		if subCfg.PackageReadFailed {
			cfg.PackageReadFailed = true
		}
		pkgs = append(pkgs, subCfg.Packages...)
	}
	return pkgs, nil
}
