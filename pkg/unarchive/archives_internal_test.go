package unarchive

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

// TestHandler_escapesDestOn runs the escape guard of each OS family on any OS.
// The Windows guard can otherwise only be tested on Windows, and the paths below
// are resolved differently by Unix and Windows: Windows cleans a link target as
// text together with the rest of the path, so a ".." after a symlink cancels the
// symlink.
// See https://github.com/aquaproj/aqua/security/advisories/GHSA-3pmf-2pq6-v4mp
func TestHandler_escapesDestOn(t *testing.T) { //nolint:funlen
	t.Parallel()
	tests := []struct {
		name        string
		nodes       []node
		path        string
		wantUnix    bool
		wantWindows bool
	}{
		{
			name: "dotdot after a symlink",
			nodes: []node{
				{path: "a/b", dir: true},
				{path: "s", link: "a/b"},
				{path: "l", link: "s/../../y"},
			},
			path:        "l",
			wantWindows: true,
		},
		{
			name: "dotdot after a symlink under a symlinked parent",
			nodes: []node{
				{path: "a/b/c", dir: true},
				{path: "p/q/r", dir: true},
				{path: "a/b/c/d", link: "../../.."},
				{path: "s", link: "p/q/r"},
				{path: "l", link: "s/../../X"},
			},
			path:        "a/b/c/d/l",
			wantWindows: true,
		},
		{
			// The path resolved the Unix way exists, which must not skip the
			// Windows resolution.
			name: "dotdot after a symlink to an existing file",
			nodes: []node{
				{path: "a/b", dir: true},
				{path: "y"},
				{path: "s", link: "a/b"},
				{path: "l", link: "s/../../y"},
			},
			path:        "l",
			wantWindows: true,
		},
		{
			name: "dotdot after a symlink escaping the Unix way",
			nodes: []node{
				{path: "s", link: "../.."},
				{path: "l", link: "s/../x"},
			},
			path:        "l",
			wantUnix:    true,
			wantWindows: true,
		},
		{
			name: "existing file",
			nodes: []node{
				{path: "bin/x"},
			},
			path: "bin/x",
		},
		{
			// No OS accepts NUL in a path, so creating it fails with a warning
			// and nothing is written. filepath.Abs fails on it on Windows.
			name: "name containing NUL",
			path: "a\x00b",
		},
		{
			name: "dangling symlink inside",
			nodes: []node{
				{path: "sub", dir: true},
				{path: "l", link: "sub/y"},
			},
			path: "l",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// Nest dest so that a path escaping it by a few levels stays in the
			// test's temporary directory.
			dest := filepath.Join(t.TempDir(), "a", "b", "dest")
			if err := os.MkdirAll(dest, 0o755); err != nil {
				t.Fatal(err)
			}
			createNodes(t, dest, tt.nodes)
			h := &handler{dest: dest, logger: slog.New(slog.DiscardHandler)}
			p := filepath.Join(dest, filepath.FromSlash(tt.path))
			if got := h.escapesDestOn(p, false); got != tt.wantUnix {
				t.Errorf("the Unix guard returned %v, want %v", got, tt.wantUnix)
			}
			if got := h.escapesDestOn(p, true); got != tt.wantWindows {
				t.Errorf("the Windows guard returned %v, want %v", got, tt.wantWindows)
			}
		})
	}
}

// node is a file, directory, or symlink created by createNodes.
type node struct {
	path string
	// link is the target of a symlink. A node without link is a directory if
	// dir is set and an empty file otherwise.
	link string
	dir  bool
}

func createNodes(t *testing.T, dest string, nodes []node) {
	t.Helper()
	for _, n := range nodes {
		p := filepath.Join(dest, filepath.FromSlash(n.path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		var err error
		switch {
		case n.link != "":
			err = os.Symlink(filepath.FromSlash(n.link), p)
		case n.dir:
			err = os.MkdirAll(p, 0o755)
		default:
			err = os.WriteFile(p, nil, 0o644) //nolint:gosec
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}
