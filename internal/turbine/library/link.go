package library

import "github.com/us3tech/us3/internal/shared/nzblnk"

// Link moved to internal/shared/nzblnk so pmpwrk can hand links out too
// (docs/pumpwerk-ui-design.md §2); the library keeps calling it by its
// old names.
type Link = nzblnk.Link

func ParseLink(s string) (Link, error) { return nzblnk.ParseLink(s) }

func IsForeign(err error) bool { return nzblnk.IsForeign(err) }
