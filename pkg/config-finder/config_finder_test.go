package finder_test

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	finder "github.com/aquaproj/aqua/v2/pkg/config-finder"
	"github.com/aquaproj/aqua/v2/pkg/testutil"
	"github.com/google/go-cmp/cmp"
)

func TestParseGlobalConfigFilePaths(t *testing.T) {
	t.Parallel()
	data := []struct {
		name string
		// env is joined with the path list separator of the host OS.
		env []string
		exp []string
	}{
		{
			name: "empty",
			exp:  []string{},
		},
		{
			name: "normal",
			env:  []string{"", absPath("/foo/bar"), absPath("/yoo"), absPath("/foo/bar")},
			exp:  []string{absPath("/foo/bar"), absPath("/yoo")},
		},
	}
	pwd := absPath("/home/foo")
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			paths := finder.ParseGlobalConfigFilePaths(pwd, strings.Join(d.env, string(os.PathListSeparator)))
			if !reflect.DeepEqual(d.exp, paths) {
				t.Fatalf("wanted %+v, got %+v", d.exp, paths)
			}
		})
	}
}

// absPath converts a slash-separated path starting with "/" to an absolute path
// of the host OS. On Windows a path without a drive letter isn't absolute.
func absPath(p string) string {
	if runtime.GOOS == "windows" {
		return `C:` + filepath.FromSlash(p)
	}
	return p
}

// requireNoConfigFileAbove reports a configuration file in a parent of dir.
// Find and Finds walk up to the root of the filesystem, so a stray aqua.yaml
// anywhere above the temporary directory is found instead of the files of the
// test case, and the test fails with a diff that has nothing to do with the
// code under test.
//
// On a developer machine that is the environment's fault and the test is
// skipped. On CI it is a hole in the test run, so it fails instead: a test that
// silently stops running is worse than one that complains.
func requireNoConfigFileAbove(t *testing.T, dir string) {
	t.Helper()
	for p := filepath.Dir(dir); ; p = filepath.Dir(p) {
		for _, name := range finder.ConfigFileNames() {
			f := filepath.Join(p, name)
			if _, err := os.Stat(f); err == nil {
				msg := "%s exists, so it is found instead of the files of this test case"
				if os.Getenv("CI") != "" {
					t.Fatalf(msg, f)
				}
				t.Skipf(msg, f)
			}
		}
		if parent := filepath.Dir(p); parent == p {
			return
		}
	}
}

// join makes the slash separated paths of a test case absolute.
func join(root string, paths ...string) []string {
	arr := make([]string, len(paths))
	for i, p := range paths {
		arr[i] = filepath.Join(root, filepath.FromSlash(p))
	}
	return arr
}

func Test_configFinderFind(t *testing.T) { //nolint:funlen
	t.Parallel()
	// Every path is relative to a root directory created for each test case,
	// except configFilePath when absConfigFilePath is false.
	data := []struct {
		name                  string
		wd                    string
		configFilePath        string
		absConfigFilePath     bool
		globalConfigFilePaths []string
		exp                   string
		files                 map[string]string
		isErr                 bool
		errMsg                string
	}{
		{
			name:   "not found",
			wd:     "foo",
			isErr:  true,
			errMsg: "configuration file isn't found; run \"aqua init\" to create one",
		},
		{
			name:              "configFilePath",
			wd:                "foo",
			configFilePath:    "foo/aqua.yaml",
			absConfigFilePath: true,
			exp:               "foo/aqua.yaml",
		},
		{
			name: "find",
			wd:   "foo",
			files: map[string]string{
				"foo/.aqua.yaml": "",
			},
			exp: "foo/.aqua.yaml",
		},
		{
			name: "global config",
			wd:   "foo",
			globalConfigFilePaths: []string{
				"config/aqua.yaml",
				"etc/aqua/aqua.yaml",
			},
			files: map[string]string{
				"etc/aqua/aqua.yaml": "",
			},
			exp: "etc/aqua/aqua.yaml",
		},
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			requireNoConfigFileAbove(t, root)
			testutil.WriteFiles(t, root, d.files, d.wd)
			configFilePath := d.configFilePath
			if d.absConfigFilePath {
				configFilePath = join(root, d.configFilePath)[0]
			}
			configFinder := finder.NewConfigFinder()
			p, err := configFinder.Find(join(root, d.wd)[0], configFilePath, join(root, d.globalConfigFilePaths...)...)
			if err != nil {
				if d.isErr {
					if err.Error() != d.errMsg {
						t.Fatalf("wanted error message %q, got %q", d.errMsg, err)
					}
					return
				}
				t.Fatal(err)
			}
			if d.isErr {
				t.Fatal("error must be returned")
			}
			if exp := join(root, d.exp)[0]; p != exp {
				t.Fatalf("wanted %v, got %v", exp, p)
			}
		})
	}
}

func Test_configFinderFinds(t *testing.T) {
	t.Parallel()
	// Every path is relative to a root directory created for each test case,
	// except configFilePath, which is passed to Finds as it is.
	data := []struct {
		name           string
		wd             string
		configFilePath string
		files          map[string]string
		exp            []string
	}{
		{
			name: "not found",
			wd:   "home/foo",
		},
		{
			name: "find",
			wd:   "home/foo",
			files: map[string]string{
				"home/foo/.aqua.yaml": "",
				"home/aqua.yaml":      "",
			},
			exp: []string{
				"home/foo/.aqua.yaml",
				"home/aqua.yaml",
			},
		},
		{
			name:           "find and configFilePath",
			wd:             "home/foo",
			configFilePath: "aqua-2.yaml",
			files: map[string]string{
				"home/.aqua.yaml": "",
			},
			exp: []string{
				"home/foo/aqua-2.yaml",
			},
		},
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			requireNoConfigFileAbove(t, root)
			testutil.WriteFiles(t, root, d.files, d.wd)
			configFinder := finder.NewConfigFinder()
			arr := configFinder.Finds(join(root, d.wd)[0], d.configFilePath)
			var exp []string
			if d.exp != nil {
				exp = join(root, d.exp...)
			}
			if diff := cmp.Diff(exp, arr); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func Test_DuplicateFilePaths(t *testing.T) {
	t.Parallel()
	cfgFilePaths := finder.ConfigFileNames()
	data := []struct {
		name     string
		filePath string
		exp      []string
	}{
		{
			name:     "not file",
			filePath: "yoo.yaml",
			exp:      nil,
		},
		{
			name:     "aqua.yaml",
			filePath: "aqua.yaml",
			exp:      cfgFilePaths,
		},
		{
			name:     "aqua/aqua.yaml",
			filePath: "aqua/aqua.yaml",
			exp:      cfgFilePaths,
		},
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			arr := finder.DuplicateFilePaths(d.filePath)
			m := make(map[string]struct{}, len(arr))
			for _, p := range arr {
				m[p] = struct{}{}
			}
			m2 := make(map[string]struct{}, len(d.exp))
			for _, p := range d.exp {
				m2[p] = struct{}{}
			}
			if diff := cmp.Diff(m2, m); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}
