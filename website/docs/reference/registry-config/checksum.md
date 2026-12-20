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
