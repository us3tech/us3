package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"flag"
	"fmt"
	"hash/crc32"
	"os"
	"strings"
	"time"

	"github.com/us3tech/us3/internal/shared/i18n"
	"github.com/us3tech/us3/internal/shared/nntp"
	"github.com/us3tech/us3/internal/shared/token"
)

// The probe answers four questions, in this order:
//
//  1. Does the server accept a self-chosen message ID, or does it replace it?
//  2. Does it accept a made-up domain part (@qfp3gwjv.net doesn't exist)?
//  3. Is the article then fetchable under exactly this ID, and does the
//     content come back unchanged?
//  4. Is a second post under the same ID rejected? The generation logic in
//     Spec §6 rests on that.
//
// Without -post nothing is sent: the run ends after the connection is
// established and shows what it would post. Posting to Usenet is practically
// irreversible — the article propagates to foreign peers.

type result struct {
	name, detail string
	ok           bool
}

func main() {
	var (
		host     = flag.String("host", envOr("NNTP_HOST", ""), i18n.T("NNTP host (or $NNTP_HOST)"))
		port     = flag.Int("port", envInt("NNTP_PORT", 563), i18n.T("port (or $NNTP_PORT)"))
		group    = flag.String("group", "", i18n.T("newsgroup, e.g. alt.test (required)"))
		from     = flag.String("from", "", i18n.T(`From header, e.g. "Test <test@example.invalid>" (required with -post)`))
		plain    = flag.Bool("plain", false, i18n.T("unencrypted instead of TLS"))
		sni      = flag.String("sni", "", i18n.T("certificate name, when -host is an IP"))
		doPost   = flag.Bool("post", false, i18n.T("actually post — otherwise just a connection test"))
		verbose  = flag.Bool("v", false, i18n.T("show protocol traffic"))
		wait     = flag.Duration("wait", 3*time.Second, i18n.T("wait time between posting and fetching"))
		readOnly = flag.Bool("read", false, i18n.T("check only the read side: fetch by message ID alone"))
		readHost = flag.String("readhost", "", i18n.T("host for fetching, if different from -host (e.g. news.example.net)"))
		tries    = flag.Int("tries", 6, i18n.T("fetch attempts, until the article has propagated"))
	)
	flag.Parse()

	if *host == "" || *group == "" {
		fmt.Fprintln(os.Stderr, i18n.T("-host (or $NNTP_HOST) and -group are required."))
		flag.Usage()
		os.Exit(2)
	}

	// Credentials come from the environment: US3_ACCESS (user:password), or
	// NNTP_USER and NNTP_PASS.
	user, pass := splitAccess(os.Getenv("US3_ACCESS"))
	if user == "" {
		user, pass = os.Getenv("NNTP_USER"), os.Getenv("NNTP_PASS")
	}

	logv := func(dir, line string) {}
	if *verbose {
		logv = func(dir, line string) { fmt.Printf("  %s %s\n", dir, line) }
	}
	if *readOnly {
		fmt.Print(i18n.Tf("read probe against %s:%d, group %s\n\n", *host, *port, *group))
		rs := readProbe(*host, *port, !*plain, user, pass, *group, logv)
		reportWith(rs, i18n.T("the read side holds up: fetching by message ID alone works.\n"+
			"The write side is therefore NOT checked — that needs -post."))
		return
	}

	// A fresh token per run: one seed = one upload (Spec §9.1).
	tok, err := freshToken()
	if err != nil {
		die(i18n.T("token: %v"), err)
	}
	msgID := tok.SegmentID(0, 0)
	dupID := tok.SegmentID(1, 0)

	fmt.Print(i18n.Tf("token        %s\n", tok.String()))
	fmt.Print(i18n.Tf("message ID   %s\n", msgID))
	fmt.Print(i18n.Tf("target       %s:%d, group %s, TLS=%v\n\n", *host, *port, *group, !*plain))

	payload := make([]byte, 512)
	if _, err := rand.Read(payload); err != nil {
		die(i18n.T("random: %v"), err)
	}
	sum := sha256.Sum256(payload)
	article := buildArticle(*from, *group, msgID, payload, sum[:])

	if *doPost && *from == "" {
		die(i18n.T("-from is required when posting"))
	}

	c, err := nntp.DialSNI(*host, *sni, *port, !*plain, 30*time.Second, logv)
	if err != nil {
		die(i18n.T("connection: %v"), err)
	}
	defer c.Close()

	if caps, err := c.Capabilities(); err == nil && len(caps) > 0 {
		fmt.Print(i18n.Tf("capabilities: %s\n", strings.Join(caps, ", ")))
	}
	if user != "" {
		if err := c.Auth(user, pass); err != nil {
			die(i18n.T("login: %v"), err)
		}
		fmt.Print(i18n.Tf("login ok (user %s)\n", maskUser(user)))
	}

	// Many servers only allow posting after MODE READER.
	if code, line, err := c.ModeReader(); err != nil {
		fmt.Print(i18n.Tf("MODE READER: %v\n", err))
	} else {
		fmt.Print(i18n.Tf("MODE READER: %d %s\n", code, line))
	}
	if caps, err := c.Capabilities(); err == nil && len(caps) > 0 {
		fmt.Print(i18n.Tf("capabilities afterward: %s\n", strings.Join(caps, ", ")))
	}
	fmt.Print(i18n.Tf("posting according to server: %v\n", c.PostingAllowed))
	if code, line, err := c.Cmd("GROUP %s", *group); err != nil || code != 211 {
		die(i18n.T("GROUP %s: %d %s %v"), *group, code, line, err)
	}

	if !*doPost {
		fmt.Println(i18n.T("\ndry run — nothing will be posted. The article would be:"))
		fmt.Print(strings.ReplaceAll(indentArticle(article), "\r\n", "\n"))
		fmt.Println(i18n.T("\nTo actually post: add -post and -from."))
		fmt.Println(i18n.T("Warning: a posted article propagates to foreign peers"))
		fmt.Println(i18n.T("and is practically impossible to retract."))
		return
	}

	var results []result
	add := func(name string, ok bool, format string, args ...any) {
		results = append(results, result{name, fmt.Sprintf(format, args...), ok})
	}

	// Questions 1 and 2: is the ID, domain and all, accepted as sent?
	serverID, err := c.Post(article)
	if err != nil {
		add(i18n.T("post with our own message ID"), false, "%v", err)
		report(results)
		os.Exit(1)
	}
	switch {
	case serverID == "":
		add(i18n.T("post with our own message ID"), true,
			"%s", i18n.T("accepted; server names no ID in the 240 response (then ours applies)"))
	case serverID == msgID:
		add(i18n.T("post with our own message ID"), true, i18n.T("accepted, server confirms %s"), serverID)
	default:
		add(i18n.T("post with our own message ID"), false,
			i18n.T("server REPLACED the ID: sent %s, got back %s"), msgID, serverID)
	}

	// Question 3: fetchable under exactly this ID — specifically where the
	// reader will later look. With separate post/read servers that's a
	// different host.
	rc := c
	where := *host
	if *readHost != "" {
		where = *readHost
		fmt.Print(i18n.Tf("\nfetching against %s …\n", where))
		rc, err = nntp.DialSNI(*readHost, "", *port, !*plain, 30*time.Second, logv)
		if err != nil {
			die(i18n.T("read connection: %v"), err)
		}
		defer rc.Close()
		if user != "" {
			if err := rc.Auth(user, pass); err != nil {
				die(i18n.T("login on the read server: %v"), err)
			}
		}
	}

	var found bool
	var line string
	waited := time.Duration(0)
	for i := 0; i < *tries; i++ {
		time.Sleep(*wait)
		waited += *wait
		found, line, err = rc.Stat(msgID)
		if err == nil && found {
			break
		}
	}
	if err != nil {
		add(i18n.T("STAT on our own ID"), false, "%v", err)
	} else {
		add(i18n.Tf("STAT on our own ID (%s)", where), found, i18n.T("%s after %s"), line, waited)
	}

	if found {
		hdr, body, err := rc.Article(msgID)
		if err != nil {
			add(i18n.T("ARTICLE on our own ID"), false, "%v", err)
		} else {
			gotID := headerValue(hdr, "Message-ID")
			add(i18n.T("message ID in the fetched article"), gotID == msgID, "%s", gotID)
			ok := bodyMatches(body, payload, sum[:])
			add(i18n.T("payload unchanged"), ok, i18n.T("%d body lines, checksum %s"), len(body),
				map[bool]string{true: i18n.T("matches"), false: i18n.T("differs")}[ok])
		}
	}

	// Question 4: is a duplicate rejected? Basis of the generations (§6).
	if _, err := c.Post(buildArticle(*from, *group, msgID, payload, sum[:])); err != nil {
		add(i18n.T("second post under the same ID"), true, i18n.T("rejected — %v"), err)
	} else {
		add(i18n.T("second post under the same ID"), false,
			"%s", i18n.T("was accepted; the generation logic from §6 doesn't apply here as expected"))
	}

	// Counter-check: an ID that was never posted must not be found.
	if found, _, err := rc.Stat(dupID); err == nil {
		add(i18n.T("a never-posted ID stays unknown"), !found, i18n.T("STAT on %s"), dupID)
	}

	report(results)
}

func buildArticle(from, group, msgID string, payload, sum []byte) string {
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\n", from)
	fmt.Fprintf(&b, "Newsgroups: %s\r\n", group)
	fmt.Fprintf(&b, "Subject: %s\r\n", base64.RawURLEncoding.EncodeToString(sum[:6]))
	fmt.Fprintf(&b, "Message-ID: %s\r\n", msgID)
	fmt.Fprintf(&b, "Date: %s\r\n", time.Now().UTC().Format(time.RFC1123Z))
	b.WriteString("\r\n")
	fmt.Fprintf(&b, "sha256=%x\r\n", sum)
	fmt.Fprintf(&b, "crc32=%08x\r\n", crc32.ChecksumIEEE(payload))
	fmt.Fprintf(&b, "data=%s\r\n", base64.StdEncoding.EncodeToString(payload))
	return b.String()
}

func bodyMatches(body []string, payload, sum []byte) bool {
	for _, l := range body {
		if data, ok := strings.CutPrefix(l, "data="); ok {
			got, err := base64.StdEncoding.DecodeString(strings.TrimSpace(data))
			if err != nil {
				return false
			}
			h := sha256.Sum256(got)
			return string(h[:]) == string(sum)
		}
	}
	return false
}

func headerValue(header []string, name string) string {
	pre := strings.ToLower(name) + ":"
	for _, l := range header {
		if strings.HasPrefix(strings.ToLower(l), pre) {
			return strings.TrimSpace(l[len(pre):])
		}
	}
	return ""
}

func report(rs []result) {
	reportWith(rs, i18n.T("deterministic message IDs work with this provider."))
}

func reportWith(rs []result, success string) {
	fmt.Println(i18n.T("\n─── Result ───"))
	allOK := true
	for _, r := range rs {
		mark := i18n.T("FAIL ")
		if r.ok {
			mark = i18n.T("  ok ")
		} else {
			allOK = false
		}
		fmt.Printf("[%s] %-38s %s\n", mark, r.name, r.detail)
	}
	fmt.Println()
	if allOK {
		fmt.Println(success)
	} else {
		fmt.Println(i18n.T("at least one assumption doesn't hold — see above."))
		os.Exit(1)
	}
}

// freshToken gives each run its own seed and thus its own message IDs.
func freshToken() (token.Token, error) { return token.New(1024, 375, "mkv", 12) }

func indentArticle(a string) string {
	var b strings.Builder
	for _, l := range strings.Split(a, "\r\n") {
		fmt.Fprintf(&b, "  | %s\n", l)
	}
	return b.String()
}

// splitAccess splits "user:password" at the first colon; the password may
// contain further colons.
func splitAccess(s string) (user, pass string) {
	if s == "" {
		return "", ""
	}
	user, pass, _ = strings.Cut(s, ":")
	return user, pass
}

// maskUser keeps the username out of logs and transcripts.
func maskUser(u string) string {
	if len(u) <= 2 {
		return "**"
	}
	return u[:2] + strings.Repeat("*", len(u)-2)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		var n int
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil {
			return n
		}
	}
	return def
}

func die(format string, args ...any) {
	fmt.Fprintf(os.Stderr, i18n.T("error")+": "+format+"\n", args...)
	os.Exit(1)
}
