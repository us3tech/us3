// Command release is the build program behind make icons and make release
// (docs/release-design.md §4, §6).
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"
)

func main() {
	args := os.Args[1:]
	var err error
	switch {
	case len(args) > 0 && args[0] == "icons":
		err = writeIcons(".")
	case len(args) > 0 && args[0] == "manifest":
		err = manifestCommand(args[1:])
	default:
		if len(args) > 0 && args[0] == "release" {
			args = args[1:]
		}
		fs := flag.NewFlagSet("release", flag.ExitOnError)
		ver := fs.String("version", "", "version to build, e.g. v0.1.0 (required)")
		out := fs.String("out", "dist", "output directory")
		date := fs.String("date", time.Now().UTC().Format("2006-01-02"), "release date for release.json")
		only := fs.String("only", "", "limit to platforms: windows, macos, linux, synology (comma-separated)")
		fs.Parse(args)
		platforms, perr := parseOnly(*only)
		if perr != nil {
			fmt.Fprintln(os.Stderr, "release:", perr)
			os.Exit(2)
		}
		if *ver == "" {
			fmt.Fprintln(os.Stderr, "usage: release icons | release manifest -dir <dir> -version <v> [-date YYYY-MM-DD] | release -version <v> [-out dist] [-date YYYY-MM-DD] [-only windows,macos,linux,synology]")
			os.Exit(2)
		}
		err = run(".", *out, *ver, *date, platforms)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

// manifestCommand writes release.json over the files already in -dir; the
// release workflow runs it once after collecting the artifacts of all jobs.
func manifestCommand(args []string) error {
	fs := flag.NewFlagSet("manifest", flag.ContinueOnError)
	dir := fs.String("dir", "dist", "directory holding the release files")
	ver := fs.String("version", "", "release version, with or without leading v (required)")
	date := fs.String("date", time.Now().UTC().Format("2006-01-02"), "release date for release.json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *ver == "" {
		return fmt.Errorf("manifest: -version is required")
	}
	return writeManifest(*dir, strings.TrimPrefix(*ver, "v"), *date)
}
