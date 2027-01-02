package g2

import "errors"

var errNoAsset = errors.New("registry.json has no asset")

var errTreeTruncated = errors.New("the versions of the package are too many to list at once")

// ErrNoPackageBranch is what a package aqua-registry-g2 doesn't hold gets.
//
// It is told apart from any other failure because it means something different: the
// registry has nothing to say about the package, rather than having failed to say
// it. A caller choosing a version can ask upstream instead, since a package the registry
// doesn't hold can't be locked at any version and narrowing the choice protects nothing.
var ErrNoPackageBranch = errors.New("aqua-registry-g2 doesn't hold the package")

// ErrNoVars is a package whose variables in aqua.yaml choose a build the registry doesn't
// have. The default build isn't used in its place: it isn't what aqua.yaml asks for. The
// default value written out is refused too when the registry has no entry saying it, since
// nothing in a generated registry.json says what the default is.
var ErrNoVars = errors.New("aqua-registry-g2 has no build of the package with exactly the variables in aqua.yaml. If the default build is what you want, please remove the variables")
