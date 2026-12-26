// pmpwrk is the tool for the side that posts and maintains.
//
//	pmpwrk serve               runs the service: queue, resume, API
//	pmpwrk upload file.mkv     hands the file to the service, prints the token
//	pmpwrk check   <token>     reports what's still on Usenet
//	pmpwrk repost  <token>     reposts what's missing, from the source
//	pmpwrk nzb     <token>     writes an NZB for classic downloaders
//	pmpwrk info    <token>     shows the derived metrics
//	pmpwrk fetch   <token>     downloads it back, like a foreign client would
//	pmpwrk cleanup             removes what pmpwrk registered with the system
//	pmpwrk version             prints the version
package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/desktop"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/version"
)

// The desktop shell's tray needs the main thread on macOS, and only an
// init function can still claim it (internal/shared/desktop, Shell.Run).
func init() { runtime.LockOSThread() }

func main() {
	cmd, args := route(os.Args[1:], desktop.Session())
	switch cmd {
	case "serve":
		cmdServe(args)
	case "upload":
		cmdUpload(args)
	case "pause":
		cmdPause(args)
	case "resume":
		cmdResume(args)
	case "check":
		cmdCheck(args)
	case "repost":
		cmdRepost(args)
	case "nzb":
		cmdNZB(args)
	case "info":
		cli.Info(args)
	case "fetch":
		cli.Fetch(args)
	case "cleanup":
		cmdCleanup(args)
	case "version":
		fmt.Println("pmpwrk", version.String())
	default:
		usage()
	}
}

// route picks the subcommand for args (os.Args[1:]) and the arguments it
// gets; an unknown one comes back as itself and ends in the usage.
func route(args []string, session bool) (string, []string) {
	if len(args) == 0 {
		// A bundle and a double click pass no arguments
		// (docs/pumpwerk-tray-design.md §2); a terminal gets the help.
		if session {
			return "serve", nil
		}
		return "usage", nil
	}
	// The macOS login entry starts the bundle through open -a … --args
	// -no-browser, so serve's flags arrive without a subcommand in front
	// (docs/release-design.md §3.4). Outside a desktop session a NAS script
	// keeps getting the help, as before.
	if session && strings.HasPrefix(args[0], "-") {
		return "serve", args
	}
	return args[0], args[1:]
}

func usage() {
	fmt.Fprint(os.Stderr, i18n.Tf(`pmpwrk %s — a media file or folder as an encrypted stream on Usenet

  pmpwrk serve  [-c pmpwrk.conf] [-tray|-no-tray] [-no-browser]
                                         queue, resume and API in one process
  pmpwrk upload [-c pmpwrk.conf] file.mkv|folder
                                         hands the file or folder to the service
  pmpwrk pause  [-c pmpwrk.conf]         holds every upload at its next article
  pmpwrk resume [-c pmpwrk.conf]         lets them go on
  pmpwrk check  <token>                  reports what's still on Usenet
  pmpwrk repost -file source <token>     reposts what's missing, from the source
  pmpwrk nzb    [-group G] [-o file.nzb] <token>
  pmpwrk info   <token>                  metrics and message IDs
  pmpwrk fetch  [-o file.zip] <token>    like a classic downloader
  pmpwrk cleanup                         removes what pmpwrk registered with the system
  pmpwrk version                         prints the version

Credentials come from US3_ACCESS (user:password) or
NNTP_USER/NNTP_PASS, set in the environment, e.g. by a secret manager.

Without -c, both use pmpwrk.conf in the user configuration directory; a
first serve writes it and the web interface sets up the rest.

upload, pause and resume need a running service (pmpwrk serve) — that's the only way
the number of connections to the server stays manageable. check, repost, nzb, info and
fetch work without one.
`, version.String()))
	os.Exit(2)
}
