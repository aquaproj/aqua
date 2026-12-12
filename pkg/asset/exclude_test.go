package asset_test

import (
	"testing"

	"github.com/aquaproj/aqua/v2/pkg/asset"
)

func Test_Exclude(t *testing.T) { //nolint:funlen
	t.Parallel()
	data := []struct {
		name      string
		pkgName   string
		assetName string
		version   string
		exp       bool
	}{
		{
			name:      "not exclude",
			pkgName:   "suzuki-shunsuke/tfcmt",
			assetName: "tfcmt_linux_amd64.tar.gz",
		},
		{
			name:      "cyclonedx sbom",
			pkgName:   "regclient/regclient/regctl",
			assetName: "regctl-windows-amd64.cyclonedx.json",
			exp:       true,
		},
		{
			name:      "spdx sbom",
			pkgName:   "regclient/regclient/regctl",
			assetName: "regctl-windows-amd64.spdx.json",
			exp:       true,
		},
		{
			name:      "bom.json sbom",
			pkgName:   "foo/foo",
			assetName: "foo-windows-amd64.bom.json",
			exp:       true,
		},
		{
			name:      "cdx.xml sbom",
			pkgName:   "foo/foo",
			assetName: "foo-linux-amd64.cdx.xml",
			exp:       true,
		},
		{
			name:      "syft sbom",
			pkgName:   "foo/foo",
			assetName: "foo_linux_amd64.syft.json",
			exp:       true,
		},
		{
			name:      "slsa provenance",
			pkgName:   "kubernetes-sigs/zeitgeist",
			assetName: "zeitgeist.intoto.json",
			exp:       true,
		},
		{
			name:      "an sbom ending in sbom.json",
			pkgName:   "kubernetes-sigs/kubebuilder",
			assetName: "kubebuilder_4.16.0_linux_amd64.cyclonedx.sbom.json",
			exp:       true,
		},
		{
			name:      "a yaml manifest",
			pkgName:   "foo/foo",
			assetName: "foo-install.yaml",
			exp:       true,
		},
		{
			name:      "a sigstore bundle stays for the cosign inference",
			pkgName:   "foo/foo",
			assetName: "foo_linux_amd64.tar.gz.sigstore.json",
		},
		{
			name:      "a vs code extension",
			pkgName:   "ubugeeei-prod/vize",
			assetName: "vize-linux-x64.vsix",
			exp:       true,
		},
		{
			name:      "the binary beside an sbom",
			pkgName:   "regclient/regclient/regctl",
			assetName: "regctl-windows-amd64.exe",
		},
		{
			name:      "gnueabi",
			pkgName:   "ekzhang/bore",
			assetName: "bore-v0.5.1-arm-unknown-linux-gnueabi.tar.gz",
			exp:       true,
		},
		{
			name:      "arm32",
			pkgName:   "XTLS/Xray-core",
			assetName: "Xray-linux-arm32-v5.zip",
			exp:       true,
		},
		{
			// Spelled powerpc64le rather than ppc64le, it was taken for linux/amd64.
			name:      "powerpc64le",
			pkgName:   "microsoft/ripgrep-prebuilt",
			assetName: "ripgrep-v13.0.0-4-powerpc64le-unknown-linux-gnu.tar.gz",
			exp:       true,
		},
		{
			// A 32-bit macOS build, which Rosetta 2 can't run.
			name:      "i686",
			pkgName:   "XAMPPRocky/tokei",
			assetName: "tokei-i686-apple-darwin.tar.gz",
			exp:       true,
		},
		{
			name:      "armhf",
			pkgName:   "ahmetb/kubectx",
			assetName: "kubectx_v0.9.4_windows_armhf.zip",
			exp:       true,
		},
		{
			name:      "armel",
			pkgName:   "foo/foo",
			assetName: "foo_linux_armel.tar.gz",
			exp:       true,
		},
		{
			name:      "armv5",
			pkgName:   "ginuerzh/gost",
			assetName: "ghost-linux-armv5-2.11.3.gz",
			exp:       true,
		},
		{
			name:      "musleabi",
			pkgName:   "foo/foo",
			assetName: "foo-arm-unknown-linux-musleabi.tar.gz",
			exp:       true,
		},
		{
			name:      "uclibceabi",
			pkgName:   "foo/foo",
			assetName: "foo-arm-unknown-linux-uclibceabi.tar.gz",
			exp:       true,
		},
		{
			name:      "arm6",
			pkgName:   "foo/foo",
			assetName: "foo_linux_arm6.tar.gz",
			exp:       true,
		},
		{
			name:      "armv7 inside a word",
			pkgName:   "foo/foo",
			assetName: "foo-linuxarmv7.tar.gz",
			exp:       true,
		},
		{
			name:      "arm_64 is 64-bit",
			pkgName:   "foo/foo",
			assetName: "foo_linux_arm_64.zip",
		},
		{
			name:      "arm-64 is 64-bit",
			pkgName:   "foo/foo",
			assetName: "foo-macos-arm-64.tar.gz",
		},
		{
			name:      "a version after arm",
			pkgName:   "foo/foo",
			assetName: "foo-arm-5.0.tar.gz",
		},
		{
			name:      "seabird isn't an ABI",
			pkgName:   "owner/tools",
			assetName: "seabird_linux_amd64.tar.gz",
		},
		{
			name:      "armello isn't armel",
			pkgName:   "owner/cli-suite",
			assetName: "armello_linux_amd64.tar.gz",
		},
		{
			name:      "each spelling found is checked against the package name",
			pkgName:   "foo/armel-x",
			assetName: "armel-x_linux_armhf.tar.gz",
			exp:       true,
		},
		{
			name:      "arm32v7",
			pkgName:   "foo/foo",
			assetName: "foo_linux_arm32v7.tar.gz",
			exp:       true,
		},
		{
			name:      "armv5tel",
			pkgName:   "foo/foo",
			assetName: "foo-armv5tel-linux.tar.gz",
			exp:       true,
		},
		{
			name:      "armv4t",
			pkgName:   "foo/foo",
			assetName: "foo-armv4t-linux.tar.gz",
			exp:       true,
		},
		{
			name:      "mips64 beside a package named mips",
			pkgName:   "foo/mips-tools",
			assetName: "mips-tools_linux_mips64.tar.gz",
			exp:       true,
		},
		{
			name:      "the package name is compared as written",
			pkgName:   "foo/FreeBSD-tool",
			assetName: "freebsd-tool_freebsd_amd64.tar.gz",
			exp:       true,
		},
		{
			name:      "the package name excuses only its own spelling",
			pkgName:   "foo/armhf-tools",
			assetName: "ArmHF-tools_linux_armv7.tar.gz",
			exp:       true,
		},
		{
			name:      "arm-v7",
			pkgName:   "foo/foo",
			assetName: "foo-linux-arm-v7.tar.gz",
			exp:       true,
		},
		{
			name:      "armv8l",
			pkgName:   "foo/foo",
			assetName: "foo-armv8l-linux.tar.gz",
			exp:       true,
		},
		{
			name:      "carmel isn't armel",
			pkgName:   "org/carmel-cli",
			assetName: "carmel-cli_linux_amd64.tar.gz",
		},
		{
			name:      "arm itself is kept",
			pkgName:   "volta-cli/volta",
			assetName: "volta-2.0.2-linux-arm.tar.gz",
		},
		{
			name:      "a package named after the spelling",
			pkgName:   "foo/armhf-tools",
			assetName: "ArmHF-tools_linux_armhf.tar.gz",
		},
		{
			name:      "arm64 is kept",
			pkgName:   "XTLS/Xray-core",
			assetName: "Xray-linux-arm64-v8a.zip",
		},
		{
			name:      "32bit",
			pkgName:   "suzuki-shunsuke/tfcmt",
			assetName: "tfcmt-linux-32bit.tar.gz",
			exp:       true,
		},
	}
	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			f := asset.Exclude(d.pkgName, d.assetName)
			if f != d.exp {
				t.Fatalf("wanted %v, got %v", d.exp, f)
			}
		})
	}
}
