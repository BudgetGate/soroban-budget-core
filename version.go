package main

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
)

// buildInfo is what core knows about how it was built.
type buildInfo struct {
	Version  string // what --version prints after "budget-core "
	Commit   string // full revision, "" when the build has none
	Modified bool   // the build's source differed from Commit
}

// resolveBuild decides the version from the link-time value and the build information Go records
// in every binary. info is nil when ok is false.
//
//   - A release binary has the tag linked in (-X main.version=<tag>) and reports exactly that.
//   - `go install ...@v0.2.7` is built from the module cache: Go records the module version, and
//     there is no VCS information, so that version is reported.
//   - A build from a checkout has the commit (and whether the tree was modified) but its module
//     version is a pseudo-version or "(devel)"; it reports "dev+<short commit>", plus "-dirty"
//     for local changes.
//   - `go run`, a build without Git and a build from a source archive have neither, and report "dev".
func resolveBuild(linked string, info *debug.BuildInfo, ok bool) buildInfo {
	var b buildInfo
	if ok && info != nil {
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				b.Commit = s.Value
			case "vcs.modified":
				b.Modified = s.Value == "true"
			}
		}
	}
	switch {
	case linked != "":
		b.Version = linked
	case b.Commit != "":
		b.Version = "dev+" + shortCommit(b.Commit)
		if b.Modified {
			b.Version += "-dirty"
		}
	case ok && info != nil && info.Main.Version != "" && info.Main.Version != "(devel)":
		b.Version = info.Main.Version
	default:
		b.Version = "dev"
	}
	return b
}

func shortCommit(c string) string {
	if len(c) > 7 {
		return c[:7]
	}
	return c
}

// currentBuild reads the running binary's own build information.
func currentBuild() buildInfo {
	info, ok := debug.ReadBuildInfo()
	return resolveBuild(version, info, ok)
}

// currentVersion returns the version of this binary. Anything that needs it, such as a
// User-Agent or a report header, should call this and not read the version variable.
func currentVersion() string { return currentBuild().Version }

// versionLines is the output of --version --verbose, for bug reports.
func versionLines(b buildInfo, goVersion, goos, goarch string) string {
	commit := "unknown"
	if b.Commit != "" {
		commit = b.Commit
		if b.Modified {
			commit += " (modified)"
		}
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "budget-core %s\n", b.Version)
	fmt.Fprintf(&sb, "go: %s\n", goVersion)
	fmt.Fprintf(&sb, "platform: %s/%s\n", goos, goarch)
	fmt.Fprintf(&sb, "commit: %s\n", commit)
	return sb.String()
}

func verboseVersion() string {
	return versionLines(currentBuild(), runtime.Version(), runtime.GOOS, runtime.GOARCH)
}
