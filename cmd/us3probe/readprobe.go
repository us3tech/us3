package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nntp"
)

// readProbe checks the read side from Spec §8: can an article be fetched by
// its message ID alone — without an NZB, without an indexer, and above all
// without knowing the newsgroup beforehand? That's the assumption the whole
// reader stands on.
//
// Approach: a first session gets a real message ID from the group. A second,
// fresh session then fetches it blind — without GROUP.
func readProbe(host string, port int, useTLS bool, user, pass, group string, log func(string, string)) []result {
	var rs []result
	add := func(name string, ok bool, format string, args ...any) {
		rs = append(rs, result{name, fmt.Sprintf(format, args...), ok})
	}

	connect := func() (*nntp.Conn, error) {
		c, err := nntp.Dial(host, port, useTLS, 30*time.Second, log)
		if err != nil {
			return nil, err
		}
		if user != "" {
			if err := c.Auth(user, pass); err != nil {
				c.Close()
				return nil, err
			}
		}
		return c, nil
	}

	// Session 1: get a real message ID from the group.
	c1, err := connect()
	if err != nil {
		add(i18n.T("connection"), false, "%v", err)
		return rs
	}
	code, line, err := c1.Cmd("GROUP %s", group)
	if err != nil || code != 211 {
		c1.Close()
		add("GROUP "+group, false, "%d %s %v", code, line, err)
		return rs
	}
	// 211 <count> <first> <last> <group>
	fields := strings.Fields(line)
	if len(fields) < 3 {
		c1.Close()
		add(i18n.T("GROUP response readable"), false, "%q", line)
		return rs
	}
	last, _ := strconv.Atoi(fields[2])

	var msgID string
	for n := last; n > last-40 && n > 0; n-- {
		code, line, err := c1.Cmd("STAT %d", n)
		if err != nil {
			break
		}
		if code == 223 {
			if i := strings.Index(line, "<"); i >= 0 {
				if j := strings.Index(line[i:], ">"); j > 0 {
					msgID = line[i : i+j+1]
					break
				}
			}
		}
	}
	c1.Close()
	if msgID == "" {
		add(i18n.T("get a message ID from the group"), false, "%s", i18n.T("none found"))
		return rs
	}
	add(i18n.T("get a message ID from the group"), true, "%s", msgID)

	// Session 2: fresh connection, NO GROUP — blind fetch.
	c2, err := connect()
	if err != nil {
		add(i18n.T("second connection"), false, "%v", err)
		return rs
	}
	defer c2.Close()

	start := time.Now()
	found, line, err := c2.Stat(msgID)
	if err != nil {
		add(i18n.T("STAT without a prior GROUP"), false, "%v", err)
	} else {
		add(i18n.T("STAT without a prior GROUP"), found, i18n.T("%s (%s)"), line, time.Since(start).Round(time.Millisecond))
	}

	start = time.Now()
	hdr, body, err := c2.Article(msgID)
	if err != nil {
		add(i18n.T("ARTICLE without a prior GROUP"), false, "%v", err)
		return rs
	}
	got := headerValue(hdr, "Message-ID")
	add(i18n.T("ARTICLE without a prior GROUP"), true,
		i18n.T("%d header, %d body lines in %s"), len(hdr), len(body), time.Since(start).Round(time.Millisecond))
	add(i18n.T("returned ID matches"), got == msgID, "%s", got)

	// A made-up ID in US3 format must not be found.
	tok, err := freshToken()
	if err == nil {
		fake := tok.SegmentID(0, 0)
		found, _, err := c2.Stat(fake)
		if err != nil {
			add(i18n.T("unknown ID cleanly rejected"), false, "%v", err)
		} else {
			add(i18n.T("unknown ID cleanly rejected"), !found, i18n.T("STAT %s → 430"), fake)
		}
	}
	return rs
}
