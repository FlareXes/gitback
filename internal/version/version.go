package version

import "runtime/debug"

// Version is the release version. Release builds set it with
//
//	-ldflags "-X github.com/flarexes/gitback/internal/version.Version=1.2.3"
//
// (the Makefile does). It stays "dev" for a plain `go build`, in which case
// Get falls back to the module version Go recorded, if any.
var Version = "dev"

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
