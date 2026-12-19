package config_test

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/adrg/xdg"
	"github.com/aquaproj/aqua/v2/pkg/config"
	"github.com/suzuki-shunsuke/go-osenv/osenv"
)

func TestGetRootDir(t *testing.T) {
	t.Parallel()
	data := []struct {
		name    string
		env     map[string]string
		setting string
		exp     string
	}{
		{
			name: "AQUA_ROOT_DIR",
			env: map[string]string{
				"AQUA_ROOT_DIR": "/home/foo/.aqua",
			},
			exp: "/home/foo/.aqua",
		},
		{
			name: "AQUA_ROOT_DIR wins over the settings file",
			env: map[string]string{
				"AQUA_ROOT_DIR": "/home/foo/.aqua",
			},
			setting: "/home/foo/.setting",
			exp:     "/home/foo/.aqua",
		},
		{
			name: "the settings file wins over XDG_DATA_HOME",
			env: map[string]string{
				"XDG_DATA_HOME": "/home/foo/.xdg",
			},
			setting: "/home/foo/.setting",
			exp:     "/home/foo/.setting",
		},
		{
			name: "XDG_DATA_HOME",
			env: map[string]string{
				"XDG_DATA_HOME": "/home/foo/.xdg",
			},
			exp: "/home/foo/.xdg/aquaproj-aqua",
		},
		{
			name: "HOME",
			env: map[string]string{
				"HOME": "/home/foo",
			},
			exp: "/home/foo/.local/share/aquaproj-aqua",
		},
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			exp := d.exp
			if runtime.GOOS == "windows" && d.setting == "" && d.env["AQUA_ROOT_DIR"] == "" {
				// On Windows, the default comes from xdg.DataHome, which adrg/xdg
				// computes from the real environment (%LOCALAPPDATA% by default)
				// when the package is initialized, not from the mocked one.
				exp = filepath.Join(xdg.DataHome, "aquaproj-aqua")
			}
			rootDir := config.GetRootDir(osenv.NewMock(d.env), d.setting)
			if rootDir != exp {
				t.Fatalf("wanted %s, got %s", exp, rootDir)
			}
		})
	}
}
