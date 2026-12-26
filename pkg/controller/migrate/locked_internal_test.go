package migrate

import (
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/lockfile"
	"github.com/google/go-cmp/cmp"
)

// A package is in the lock file only when an entry has the variables aqua.yaml gives it.
func TestNotLocked_vars(t *testing.T) {
	t.Parallel()
	lf := &lockfile.LockFile{Packages: []*lockfile.Entry{
		{Name: "foo/foo", Version: "v1.0.0"},
		{Name: "foo/bar", Version: "v1.0.0", Variants: map[string]string{"vars.channel": "beta"}},
	}}
	beta := map[string]any{"channel": "beta"}
	got, err := notLocked(&target{cfg: &aqua.Config{Packages: []*aqua.Package{
		{Name: "foo/foo", Version: "v1.0.0", Vars: beta},
		{Name: "foo/bar@v1.0.0", Vars: beta},
	}}}, lf)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"foo/foo@v1.0.0"}, got); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}

	if _, err := notLocked(&target{cfg: &aqua.Config{Packages: []*aqua.Package{
		{Name: "foo/foo", Version: "v1.0.0", Vars: map[string]any{"channel": nil}},
	}}}, lf); err == nil {
		t.Error("a variable the lock file can't record must be an error")
	}
}
