package main

import (
	"runtime/debug"
	"strings"
)

// version is a release's, set at build time with
// -ldflags "-X main.version=…", as .press.toml's build sets it.
var version string

// versionOf is the version terrace prints: set, where the build set one;
// else the module's version go stamped into the binary, as go install
// stamps a tagged one, without its v; else devel.
func versionOf(set string, buildInfo func() (*debug.BuildInfo, bool)) string {
	if set != "" {
		return set
	}
	info, ok := buildInfo()
	if !ok || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return "devel"
	}
	return strings.TrimPrefix(info.Main.Version, "v")
}
