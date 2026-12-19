package aqua_test

import (
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
)

func TestPackage_ValidateCommandAliases(t *testing.T) {
	t.Parallel()
	data := []struct {
		name    string
		aliases []*aqua.CommandAlias
		isErr   bool
	}{
		{name: "no alias"},
		{
			name:    "valid",
			aliases: []*aqua.CommandAlias{{Command: "gh", Alias: "gh2"}},
		},
		{
			name:    "invalid alias",
			aliases: []*aqua.CommandAlias{{Command: "gh", Alias: "../../../../.bashrc"}},
			isErr:   true,
		},
		{
			name:    "invalid alias with no_link",
			aliases: []*aqua.CommandAlias{{Command: "gh", Alias: "../x", NoLink: true}},
			isErr:   true,
		},
		{
			name:    "invalid command",
			aliases: []*aqua.CommandAlias{{Command: "a/gh", Alias: "gh2"}},
			isErr:   true,
		},
		{
			name:    "empty alias",
			aliases: []*aqua.CommandAlias{{Command: "gh"}},
			isErr:   true,
		},
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			pkg := &aqua.Package{Name: "cli/cli", Version: "v2.40.0", CommandAliases: d.aliases}
			err := pkg.ValidateCommandAliases()
			if d.isErr != (err != nil) {
				t.Fatalf("isErr %v, got %v", d.isErr, err)
			}
		})
	}
}
