---
sidebar_position: 1950
---

# checksum

Each registry's package configuration has the configuration about checksum.

e.g. [GitHub CLI](https://github.com/aquaproj/aqua-registry/blob/109811850abf8ec34f8715f3384ba8218f05ec1d/pkgs/cli/cli/registry.yaml)

```yaml
packages:
  - type: github_release
    repo_owner: cli
    repo_name: cli
    # ...
    checksum:
      type: github_release
      asset: gh_{{trimV .Version}}_checksums.txt
      file_format: regexp
      algorithm: sha256
      pattern:
        checksum: ^(\b[A-Fa-f0-9]{64}\b)
        file: "^\\b[A-Fa-f0-9]{64}\\b\\s+(\\S+)$"
```

e.g. [ArgoCD CLI](https://github.com/aquaproj/aqua-registry/blob/109811850abf8ec34f8715f3384ba8218f05ec1d/pkgs/argoproj/argo-cd/registry.yaml)

```yaml
packages:
  - type: github_release
    repo_owner: argoproj
    repo_name: argo-cd
    # ...
    asset: argocd-{{.OS}}-{{.Arch}}
    checksum:
      type: github_release
      asset: "{{.Asset}}.sha256"
      file_format: raw
      algorithm: sha256
```

## `enabled`

You can enable or disable the checksum download by `enabled` attribute.

```yaml
packages:
  - type: github_release
    repo_owner: argoproj
    repo_name: argo-cd
    # ...
    checksum:
      enabled: false
```

By default, checksum download is disabled.

## checksum `algorithm`

The following `algorithm` are supported.

* `sha1` (aqua >= [v1.29.0](https://github.com/aquaproj/aqua/releases/tag/v1.29.0))
* `sha256`
* `sha512`
* `md5`

## checksum `type`

The following `type` are supported.

- `github_release`
- `http`
- `forgejo_release`
- `gitea_release`
- `gitlab_release`

The three instance types read the checksum file from the release the asset is in, the same way `github_release` does, and belong to a package of that same type.

`github_release` requires the following attributes.

- `asset`: GitHub Release Asset name. The format is a Go's `text/template` string

`http` requires the following attributes.

- `url`: Checksum file's download URL. The format is a Go's `text/template` string

## checksum `file_format`

The following `file_format` are supported.

- `regexp`
- `raw`
- `json`

Whatever the format, the checksum aqua takes for an asset must be a hex digest of the length of `algorithm`:
32 characters for `md5`, 40 for `sha1`, 64 for `sha256`, and 128 for `sha512`, in either case.
Otherwise aqua fails without recording it, so a broken value, such as what a too broad regular expression captures, doesn't end up in a lock file or `aqua-checksums.json`.
Only the checksums of the assets aqua looks up are checked: other lines of the file, such as a heading, can hold anything.

Whatever the format, the checksum aqua takes for an asset must be a hex digest of the length of `algorithm`:
32 characters for `md5`, 40 for `sha1`, 64 for `sha256`, and 128 for `sha512`, in either case.
Otherwise aqua fails without recording it, so a broken value, such as what a too broad regular expression captures, doesn't end up in `aqua-checksums.json`.
Only the checksums of the assets aqua looks up are checked: other lines of the file, such as a heading, can hold anything.

`regexp` requires the following attributes.

- `pattern.checksum`:
- `pattern.file`:

```yaml
pattern:
  checksum: ^(\b[A-Fa-f0-9]{64}\b)
  file: "^\\b[A-Fa-f0-9]{64}\\b\\s+(\\S+)$"
```

aqua extracts pairs of checksum and asset name using regular expressions.
Extracted values are contents of the first capturing groups.
If the checksum file includes only one checksum, you can omit `pattern.file`.

### `json`

`json` reads a checksum file in JSON with an [expr-lang](https://expr-lang.org/) expression `expr`.
Use it when a package publishes its checksums in a JSON file, such as a manifest of a release.

e.g. kiro.dev/kiro-cli, whose manifest lists the latest version only:

```yaml
checksum:
  type: http
  url: https://prod.download.cli.kiro.dev/stable/latest/manifest.json
  file_format: json
  algorithm: sha256
  expr: |
    Content.version != Version ? {} : fromPairs(map(Content.packages, {[split(.download, "/")[-1], .sha256]}))
```

The expression is given the following values.

- `Content`: the checksum file parsed as JSON
- `Version`: the package version

It must return a map of file names to checksums.
The asset is looked up by its name, and then by the base name of it.

An empty map, or `nil`, means the file has no checksum for the version.
A file that lists only some versions, like the one above, should return an empty map for a version it doesn't list:
an asset's name is often the same across versions, and returning the checksums of another version would record a wrong checksum.

When the map doesn't have the asset, aqua calculates the checksum from the asset instead, as it does with no checksum file:
`aqua lock update` and `aqua update-checksum` download the asset to calculate its checksum, and `aqua install` records the checksum of the downloaded asset.
With the other formats, `aqua install` fails when the checksum file doesn't list the asset.

aqua fails when the file isn't JSON, when the expression fails, or when it returns something other than a map of strings.

An older aqua doesn't know `json` and fails to read the checksum file.
