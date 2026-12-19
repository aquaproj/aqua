package aqua_test

import (
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
)

func TestValidateVersion(t *testing.T) {
	t.Parallel()
	invalid := []string{
		"..",
		"a/../b",
		"../../../../../attacker/evil/releases/download/v1/pwn.tar.gz?x=",
		"v..",
		"a/v..",
		"mountpoint-s3-..",
		"x..y",
		"v1?x=",
		"v1#x",
		"%2e%2e/%2e%2e/x",
		"v1%20",
		`a\b`,
		"v1\x00",
		"v1\n",
		"v1\x7f",
		"-",
		"--git=https://example.com",
	}
	for _, v := range invalid {
		t.Run("invalid "+v, func(t *testing.T) {
			t.Parallel()
			if err := aqua.ValidateVersion(v); err == nil {
				t.Fatalf("version %q should be rejected", v)
			}
		})
	}
	valid := []string{
		"v1.0.0",
		"1.0.0",
		"kustomize/v5.8.1",
		"cmd/protoc-gen-go-grpc/v1.5.1",
		"@biomejs/biome@1.9.4",
		"v1.0.0+incompatible",
		"v1.0.0-rc.1",
		"./v1",
		"a//b",
		"latest",
	}
	for _, v := range valid {
		t.Run("valid "+v, func(t *testing.T) {
			t.Parallel()
			if err := aqua.ValidateVersion(v); err != nil {
				t.Fatalf("version %q should be accepted: %v", v, err)
			}
		})
	}
}
