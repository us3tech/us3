// Command release is the build program behind make icons and make release
// (docs/release-design.md §4, §6).
package main

import (
	"flag"
	"fmt"
	"os"
	"time"
)

func main() {
	args := os.Args[1:]
	var err error
	switch {
	case len(args) > 0 && args[0] == "icons":
		err = writeIcons(".")
	default:
		if len(args) > 0 && args[0] == "release" {
			args = args[1:]
		}
		fs := flag.NewFlagSet("release", flag.ExitOnError)
		ver := fs.String("version", "", "version to build, e.g. v0.1.0 (required)")
		out := fs.String("out", "dist", "output directory")
		date := fs.String("date", time.Now().UTC().Format("2006-01-02"), "release date for release.json")
		fs.Parse(args)
		if *ver == "" {
			fmt.Fprintln(os.Stderr, "usage: release icons | release -version <v> [-out dist] [-date YYYY-MM-DD]")
			os.Exit(2)
		}
		err = run(".", *out, *ver, *date)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}
