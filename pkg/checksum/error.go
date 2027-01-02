package checksum

import "errors"

var (
	// errInvalidChecksum indicates that a checksum value is malformed or incorrect.
	errInvalidChecksum = errors.New("checksum is invalid")

	// errUnknownChecksumFileFormat indicates that the checksum file format is not recognized.
	errUnknownChecksumFileFormat = errors.New("checksum file format is unknown")

	// ErrNoChecksumExtracted indicates that no checksum could be extracted from the source.
	ErrNoChecksumExtracted = errors.New("no checksum is extracted")

	// ErrNoChecksumIsFound indicates that no checksum was found for the requested resource.
	ErrNoChecksumIsFound = errors.New("no checksum is found")

	// ErrNoChecksumInJSON indicates that a JSON checksum file lists no checksum of the
	// asset for the version. It isn't a failure: the checksum is calculated from the
	// asset instead.
	ErrNoChecksumInJSON = errors.New("the JSON checksum file lists no checksum of the asset for the version")

	// errChecksumExprIsRequired indicates that file_format is json but expr isn't set.
	errChecksumExprIsRequired = errors.New("checksum.expr is required when checksum.file_format is json")

	// errChecksumIsNotHex indicates that a checksum isn't a hex digest.
	errChecksumIsNotHex = errors.New("the checksum isn't a hex digest")

	// errChecksumLength indicates that a checksum's length doesn't match its algorithm.
	errChecksumLength = errors.New("the checksum's length doesn't match the algorithm")
)
