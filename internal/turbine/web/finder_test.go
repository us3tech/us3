//go:build darwin

package web

import (
	"testing"
)

// Finder's own WebDAV client against our Basic Auth (docs/web-design.md
// §6.3). Neither way of feeding mount_webdav a password without a terminal
// works on this macOS (26.6.2, Tahoe):
//
//	mount_webdav -S "http://plex:pw@127.0.0.1:PORT/dav/" MNT
//	  exit 22; webdavfs_agent logs "IllegalURLComponent" — a UserInfo
//	  component in the URL is rejected outright.
//	printf 'plex\npw\n' | mount_webdav -i "http://127.0.0.1:PORT/dav/" MNT
//	  exit 22, "usage: mount_webdav …" — -i needs a real controlling
//	  terminal (getpass-style) even with input piped or redirected from a
//	  file; it fails the same way with stdin closed entirely.
//
// Finder itself prompts in a dialog and stores the password in the
// keychain, which cannot be driven from a test. Basic Auth on /dav/ is
// covered against curl instead (curl_test.go).
func TestFinderMountsTheLibraryWithThePassword(t *testing.T) {
	t.Skip("mount_webdav takes no password without a real terminal on this macOS (see comment above)")
}
