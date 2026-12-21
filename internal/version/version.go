package version

import "runtime/debug"

// Version is the release version. Release builds set it at link time with
//
//	-ldflags "-X github.com/flarexes/gitback/internal/version.Version=1.2.3"
//
// (the Makefile does). It is a variable and not a constant because -X can only
// set variables. It stays "dev" for a plain `go build`; code should call Get,
// which handles that case, and not read Version.
var Version = "dev"

// Get returns the version to show a person, in this order:
//  1. Version, when a release build set it.
//  2. The module version Go recorded in the binary, for a build made with
//     `go install github.com/flarexes/gitback/...@v1.2.3`, where no ldflags are
//     involved.
//  3. "dev", for a build from a checkout, where Go records "(devel)".
func Get() string {

	if Version != "dev" {
		return Version
	}

	info, ok := debug.ReadBuildInfo()
	if !ok {
		return Version
	}

	if info.Main.Version != "" &&
		info.Main.Version != "(devel)" {

		return info.Main.Version
	}

	return Version
}
