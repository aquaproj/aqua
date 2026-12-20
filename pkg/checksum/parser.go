package checksum

import (
	"crypto/md5"  //nolint:gosec
	"crypto/sha1" //nolint:gosec
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"regexp"
	"strings"

	"github.com/aquaproj/aqua/v2/pkg/config/aqua"
	"github.com/aquaproj/aqua/v2/pkg/config/registry"
	"github.com/aquaproj/aqua/v2/pkg/expr"
	"github.com/suzuki-shunsuke/slog-error/slogerr"
)

// FileFormatJSON is the checksum file format whose file is JSON, read by the
// checksum configuration's expr.
const FileFormatJSON = "json"

// PackageVersion returns the version of pkg, or an empty string when pkg is nil.
func PackageVersion(pkg *aqua.Package) string {
	if pkg == nil {
		return ""
	}
	return pkg.Version
}

// IsJSON reports whether the checksum configuration reads a JSON checksum file.
//
// Such a file may list only some versions, typically the latest, so an asset it
// doesn't list isn't an error: its checksum is calculated from the asset instead.
func IsJSON(chk *registry.Checksum) bool {
	return chk != nil && chk.FileFormat == FileFormatJSON
}

// showFileContent logs checksum file content for debugging when checksum is not found.
// If content exceeds 10000 characters, it truncates the output.
func showFileContent(logger *slog.Logger, content string) {
	if len(content) > 10000 { //nolint:mnd
		content = content[:10000]
		logger.Error("Checksum isn't found in a checksum file. Checksum file content (10000):\n" + content)
		return
	}
	logger.Error("Checksum isn't found in a checksum file. Checksum file content:\n" + content)
}

// GetChecksum extracts a checksum for the specified asset from checksum file content.
// It parses the checksum file according to the provided configuration and returns
// the checksum value for the given asset name.
func GetChecksum(logger *slog.Logger, assetName, checksumFileContent string, checksumConfig *registry.Checksum) (string, error) {
	return GetChecksumOfVersion(logger, assetName, checksumFileContent, checksumConfig, "")
}

// GetChecksumOfVersion is GetChecksum for a package version, which a JSON checksum
// file's expression is given.
//
// A JSON checksum file that doesn't list the asset returns ErrNoChecksumInJSON
// without logging the file: such a file may list only some versions.
func GetChecksumOfVersion(logger *slog.Logger, assetName, checksumFileContent string, checksumConfig *registry.Checksum, version string) (string, error) {
	if IsJSON(checksumConfig) {
		m, err := parseJSON(checksumFileContent, checksumConfig, version)
		if err != nil {
			return "", err
		}
		a, ok := FindChecksum(m, assetName)
		if !ok {
			return "", ErrNoChecksumInJSON
		}
		return validateFound(a, assetName, checksumConfig)
	}
	m, s, err := ParseChecksumFile(checksumFileContent, checksumConfig)
	logger = logger.With("checksum_file_format", checksumConfig.FileFormat)
	if checksumConfig.Pattern != nil {
		logger = logger.With(
			"checksum_file_format", checksumConfig.FileFormat,
			"checksum_pattern_checksum", checksumConfig.Pattern.Checksum,
			"checksum_pattern_file", checksumConfig.Pattern.File,
		)
	}
	if err != nil {
		if errors.Is(err, ErrNoChecksumExtracted) {
			showFileContent(logger, checksumFileContent)
		}
		return "", fmt.Errorf("parse a checksum file: %w", err)
	}
	if s != "" {
		return validateFound(s, assetName, checksumConfig)
	}
	if a, ok := FindChecksum(m, assetName); ok {
		return validateFound(a, assetName, checksumConfig)
	}
	showFileContent(logger, checksumFileContent)
	return "", ErrNoChecksumIsFound
}

// validateFound returns the checksum a checksum file gives for the asset, once it is a
// hex digest of the algorithm's length. Only the value looked up is checked: a line the
// asset isn't on, such as a heading, can hold anything.
func validateFound(chksum, assetName string, checksumConfig *registry.Checksum) (string, error) {
	if err := ValidateChecksum(chksum, checksumConfig.GetAlgorithm()); err != nil {
		return "", slogerr.With(err, "asset_name", assetName) //nolint:wrapcheck
	}
	return chksum, nil
}

// FindChecksum is the checksum one parsed checksum file gives for one asset.
//
// An asset can be named by a path: a release link on a GitLab instance is created with
// one, and that path is how the instance serves the file. A checksum file names the file
// rather than where it is, so the name as written is tried first -- it is what the file
// holds when the two agree -- and the file name alone after it.
func FindChecksum(m map[string]string, assetName string) (string, bool) {
	if a, ok := m[assetName]; ok {
		return a, true
	}
	if base := path.Base(assetName); base != assetName {
		a, ok := m[base]
		return a, ok
	}
	return "", false
}

// ParseChecksumFile parses checksum file content according to the provided configuration.
// It returns a map of asset names to checksums, a single checksum string (for raw format),
// and any error encountered during parsing.
func ParseChecksumFile(content string, checksumConfig *registry.Checksum) (map[string]string, string, error) {
	return ParseChecksumFileOfVersion(content, checksumConfig, "")
}

// ParseChecksumFileOfVersion is ParseChecksumFile for a package version, which a JSON
// checksum file's expression is given.
//
// A JSON checksum file returns ErrNoChecksumInJSON when it lists nothing for the
// version.
//
// The checksums it returns aren't validated, whatever the format: a line no asset is
// looked up on can hold anything. Each is validated when it is looked up for an asset
// (see ValidateChecksum).
func ParseChecksumFileOfVersion(content string, checksumConfig *registry.Checksum, version string) (map[string]string, string, error) {
	if IsJSON(checksumConfig) {
		m, err := parseJSON(content, checksumConfig, version)
		if err != nil {
			return nil, "", err
		}
		if len(m) == 0 {
			return nil, "", ErrNoChecksumInJSON
		}
		return m, "", nil
	}
	m, s, err := parseChecksumFile(content, checksumConfig)
	if err != nil {
		return nil, "", err
	}
	if len(m) == 0 && s == "" {
		return nil, "", ErrNoChecksumExtracted
	}
	return m, s, nil
}

// parseChecksumFile is the internal implementation for parsing checksum files.
// It handles different file formats: raw, regexp, and default.
func parseChecksumFile(content string, checksumConfig *registry.Checksum) (map[string]string, string, error) {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	switch checksumConfig.FileFormat {
	case "raw":
		return nil, strings.TrimSpace(content), nil
	case "regexp":
		return parseRegex(content, checksumConfig.Pattern)
	case "":
		return parseDefault(content)
	}
	return nil, "", errUnknownChecksumFileFormat
}

// parseJSON reads a JSON checksum file with the configuration's expression.
func parseJSON(content string, checksumConfig *registry.Checksum, version string) (map[string]string, error) {
	if checksumConfig.Expr == "" {
		return nil, errChecksumExprIsRequired
	}
	var c any
	if err := json.Unmarshal([]byte(content), &c); err != nil {
		return nil, fmt.Errorf("parse a checksum file as JSON: %w", err)
	}
	m, err := expr.EvaluateChecksum(checksumConfig.Expr, c, version)
	if err != nil {
		return nil, fmt.Errorf("read a JSON checksum file with the expression: %w", err)
	}
	return m, nil
}

// checksumLengths is the length of a hex digest of each algorithm.
var checksumLengths = map[string]int{ //nolint:gochecknoglobals
	"md5":    hex.EncodedLen(md5.Size),
	"sha1":   hex.EncodedLen(sha1.Size),
	"sha256": hex.EncodedLen(sha256.Size),
	"sha512": hex.EncodedLen(sha512.Size),
}

// ValidateChecksum returns an error unless chksum is a hex digest of the algorithm's
// length. An algorithm this doesn't know is checked for hex alone.
func ValidateChecksum(chksum, algorithm string) error {
	if _, err := hex.DecodeString(chksum); err != nil || chksum == "" {
		return slogerr.With(errChecksumIsNotHex, "checksum", chksum, "algorithm", algorithm) //nolint:wrapcheck
	}
	if n, ok := checksumLengths[algorithm]; ok && len(chksum) != n {
		return slogerr.With(errChecksumLength, "checksum", chksum, "algorithm", algorithm, "expected_length", n) //nolint:wrapcheck
	}
	return nil
}

// parseDefault parses checksum files in the default format where each line contains
// a checksum followed by a filename, separated by space or tab.
// If the content is a single line without separators, it's treated as a raw checksum.
func parseDefault(content string) (map[string]string, string, error) {
	lines := strings.Split(strings.TrimSpace(content), "\n")
	if len(lines) == 1 && !strings.Contains(lines[0], " ") && !strings.Contains(lines[0], "\t") {
		return nil, lines[0], nil
	}
	m := make(map[string]string, len(lines))
	// What each file name alone says, which is nothing once two lines name the same
	// file in two places.
	bases := make(map[string]string, len(lines))
	for _, line := range lines {
		name, chksum, ok := checksumLine(line)
		if !ok {
			continue
		}
		m[name] = chksum
		base := path.Base(name)
		if base == name {
			continue
		}
		if _, seen := bases[base]; seen {
			// An asset named by its path still matches the line that wrote
			// that path, and nothing is published as the name alone.
			bases[base] = ""
			continue
		}
		bases[base] = chksum
	}
	addFileNames(m, bases)
	if len(m) == 0 {
		return nil, "", ErrNoChecksumExtracted
	}
	return m, "", nil
}

// checksumLine is the file and the checksum one line of a checksum file holds.
func checksumLine(line string) (string, string, bool) {
	idx := strings.Index(line, " ")
	if idx == -1 {
		idx = strings.Index(line, "\t")
		if idx == -1 {
			return "", "", false
		}
	}
	// The asterisk is how sha256sum writes a file it read as binary.
	return strings.TrimPrefix(strings.TrimSpace(line[idx:]), "*"), line[:idx], true
}

// addFileNames adds what a file name alone answers for, where it answers for one line.
//
// A checksum file commonly writes where the file was built rather than what the release
// publishes, and the asset is then named by the file alone. A line that named the file
// itself is the answer already, and an ambiguous name is left out.
func addFileNames(m, bases map[string]string) {
	for base, chksum := range bases {
		if chksum == "" {
			continue
		}
		if _, ok := m[base]; ok {
			continue
		}
		m[base] = chksum
	}
}

// parseRegex parses checksum files using regular expressions to extract checksums and filenames.
// If no file pattern is provided, it returns the first checksum found.
// Otherwise, it returns a map of filenames to their corresponding checksums.
func parseRegex(content string, checksumPattern *registry.ChecksumPattern) (map[string]string, string, error) {
	checksumRegexp, err := regexp.Compile(checksumPattern.Checksum)
	if err != nil {
		return nil, "", fmt.Errorf("compile the checksum regular expression: %w", err)
	}

	if checksumPattern.File == "" {
		lines := strings.SplitSeq(content, "\n")
		for line := range lines {
			chksum := extractByRegex(line, checksumRegexp)
			if chksum == "" {
				continue
			}
			return nil, chksum, nil
		}
	}

	fileRegexp, err := regexp.Compile(checksumPattern.File)
	if err != nil {
		return nil, "", fmt.Errorf("compile the checksum file name regular expression: %w", err)
	}
	lines := strings.Split(content, "\n")
	m := make(map[string]string, len(lines))
	for _, line := range lines {
		chksum := extractByRegex(line, checksumRegexp)
		if chksum == "" {
			continue
		}
		file := extractByRegex(line, fileRegexp)
		if file == "" {
			continue
		}
		m[file] = chksum
	}
	return m, "", nil
}

// extractByRegex extracts the first capture group from a line using the provided regular expression.
// If no match is found or no capture groups exist, it returns an empty string.
func extractByRegex(line string, pattern *regexp.Regexp) string {
	if match := pattern.FindStringSubmatch(line); match != nil {
		if len(match) > 1 {
			return match[1]
		}
	}
	return ""
}
