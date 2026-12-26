// turbine is the tool for the side that watches.
//
//	turbine [serve]          web interface, WebDAV and mount in one
//	turbine stream <token>   serves the video over HTTP (VLC, Infuse)
//	turbine fetch  <token>   downloads the whole file
//	turbine info   <token>   shows the derived metrics
//	turbine dav              serves the library as a WebDAV share
//	turbine mount <dir>      mounts the library as a folder (Linux)
//	turbine login            stores the news server access
//	turbine open <link>      adds a clicked nzblnk: link to the library
//	turbine register         makes turbine the nzblnk: handler
//	turbine cleanup          removes what turbine registered with the system
//	turbine version          prints the version
//	turbine help             shows this text
package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/us3tech/us3/internal/shared/cli"
	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/version"
)

// AppKit runs only on the main thread, and the tray's loop is AppKit on
// macOS (docs/desktop-design.md §2.2). Locking in init keeps main on it;
// the CLI commands do not notice.
func init() { runtime.LockOSThread() }

func main() {
	if len(os.Args) < 2 {
		cmdServe(nil)
		return
	}
	switch arg := os.Args[1]; {
	case arg == "serve":
		cmdServe(os.Args[2:])
	case isHelp(arg):
		fmt.Fprint(os.Stdout, usageText())
	case arg == "version":
		fmt.Println("turbine", version.String())
	case arg == "stream":
		cmdStream(os.Args[2:])
	case arg == "fetch":
		cli.Fetch(os.Args[2:])
	case arg == "info":
		cli.Info(os.Args[2:])
	case arg == "dav":
		cmdDav(os.Args[2:])
	case arg == "mount":
		cmdMount(os.Args[2:])
	case arg == "login":
		cmdLogin(os.Args[2:])
	case arg == "open":
		cmdOpen(os.Args[2:])
	case arg == "register":
		cmdRegister(os.Args[2:])
	case arg == "cleanup":
		cmdCleanup(os.Args[2:])
	case strings.HasPrefix(arg, "-"):
		// "turbine [serve]": serve is the default, so its own flags need no
		// subcommand in front of them (docs/web-design.md §2.2).
		cmdServe(os.Args[1:])
	default:
		usage()
	}
}

// isHelp: -? needs quotes in zsh, which reads it as a pattern.
func isHelp(arg string) bool {
	switch arg {
	case "help", "-h", "--help", "-help", "-?":
		return true
	}
	return false
}

func usageText() string {
	return i18n.Tf(`turbine %s — watch a US3 file from Usenet

  turbine [serve] [-tray|-no-tray] [-no-browser] [-web-port N]
                                         web interface and WebDAV share in one;
                                         on Linux also the folder, if set
  turbine stream [-addr localhost:8080] <token>
                                         one file over HTTP, with seeking
  turbine fetch  [-o file.zip] <token>   download the whole file
  turbine info   <token>                 metrics and message IDs
  turbine dav    [-addr localhost:8080]  the WebDAV share alone
  turbine mount  <folder>                the library as a folder (Linux)
  turbine login                          store the news server access
  turbine open   <nzblnk:…>              add a link to the library
  turbine register                       let turbine open nzblnk: links
  turbine cleanup                        remove what turbine registered with the system
  turbine version                        prints the version
  turbine help                           this text

The library is a file of nzblnk: links, one per line, in the user
configuration directory (us3/library); the web interface keeps it.

The news server access comes from the flags (-host, -port, -connections)
first, then from US3_ACCESS (user:password) or NNTP_USER/NNTP_PASS, then
from the access file turbine login writes.
`, version.String())
}

func usage() {
	fmt.Fprint(os.Stderr, usageText())
	os.Exit(2)
}
