// Package yenc implements yEnc encoding and decoding — the last step
// between the ZIP stream and an NNTP article.
//
// yEnc is binary-transparent only as long as the critical characters are
// reliably escaped: get that wrong and the NNTP transport mangles the
// article, silently.
//
// Testing therefore focuses less on the encoding itself than on its
// completeness: that nothing slips through, across all 256 byte values and
// at every line position, that the protocol could read differently.
package yenc

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"strconv"
	"strings"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// LineLen is the line length in encoded characters. 128 is the common
// value; a line may exceed it when it ends with an escape pair that must
// not be split.
const LineLen = 128

// Critical bytes after the +42 shift. They MUST always be escaped, or the
// article breaks.
func mustEscapeAlways(e byte) bool {
	return e == 0x00 || e == 0x0A || e == 0x0D || e == '='
}

// Also at line start: a dot would be touched by NNTP dot-stuffing; tab and
// space can be stripped by servers.
func mustEscapeAtLineStart(e byte) bool {
	return e == '.' || e == '\t' || e == ' '
}

// Tab and space must not stand at line end — some servers strip them.
func mustEscapeAtLineEnd(e byte) bool {
	return e == '\t' || e == ' '
}

type Part struct {
	Name       string // file name in the yEnc header, deliberately meaningless
	Number     int    // 1-based
	Total      int
	TotalSize  int64 // size of the whole stream
	Begin, End int64 // 1-based and inclusive, as yEnc requires
}

func Encode(w io.Writer, data []byte, p Part) error {
	bw := bufio.NewWriter(w)

	fmt.Fprintf(bw, "=ybegin part=%d total=%d line=%d size=%d name=%s\r\n",
		p.Number, p.Total, LineLen, p.TotalSize, p.Name)
	fmt.Fprintf(bw, "=ypart begin=%d end=%d\r\n", p.Begin, p.End)

	col := 0
	for i, b := range data {
		e := b + 42 // overflow is intentional: mod 256

		escape := mustEscapeAlways(e) ||
			(col == 0 && mustEscapeAtLineStart(e)) ||
			// last byte of the line, or of the data altogether
			((col >= LineLen-1 || i == len(data)-1) && mustEscapeAtLineEnd(e))

		if escape {
			bw.WriteByte('=')
			bw.WriteByte(e + 64)
			col += 2
		} else {
			bw.WriteByte(e)
			col++
		}
		if col >= LineLen {
			bw.WriteString("\r\n")
			col = 0
		}
	}
	if col > 0 {
		bw.WriteString("\r\n")
	}

	fmt.Fprintf(bw, "=yend size=%d part=%d pcrc32=%08x\r\n",
		len(data), p.Number, crc32.ChecksumIEEE(data))
	return bw.Flush()
}

func EncodeToBytes(data []byte, p Part) ([]byte, error) {
	var buf bytes.Buffer
	if err := Encode(&buf, data, p); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Decode reads an article body back and checks its length and checksum. The
// reader depends on this: during streaming, the pcrc32 is the only thing
// that guards a segment's integrity (Spec §4.2).
func Decode(body []byte) ([]byte, Part, error) {
	var p Part
	lines := splitLines(body)

	var out []byte
	var wantSize int64 = -1
	var wantCRC uint32
	haveCRC := false
	started, ended := false, false

	for _, line := range lines {
		switch {
		case bytes.HasPrefix(line, []byte("=ybegin ")):
			f := parseFields(string(line))
			p.Name = f["name"]
			p.Number = atoiDefault(f["part"], 1)
			p.Total = atoiDefault(f["total"], 1)
			p.TotalSize = atoi64Default(f["size"], 0)
			started = true

		case bytes.HasPrefix(line, []byte("=ypart ")):
			f := parseFields(string(line))
			p.Begin = atoi64Default(f["begin"], 0)
			p.End = atoi64Default(f["end"], 0)

		case bytes.HasPrefix(line, []byte("=yend ")):
			f := parseFields(string(line))
			wantSize = atoi64Default(f["size"], -1)
			if v, ok := f["pcrc32"]; ok {
				n, err := strconv.ParseUint(v, 16, 32)
				if err != nil {
					return nil, p, fmt.Errorf("%s: %w", i18n.Tf("pcrc32 %q unreadable", v), err)
				}
				wantCRC, haveCRC = uint32(n), true
			}
			ended = true

		default:
			if !started || ended {
				continue // ignore everything outside the markers
			}
			for i := 0; i < len(line); i++ {
				c := line[i]
				if c == '=' {
					i++
					if i >= len(line) {
						return nil, p, errors.New(i18n.T("escape at end of line with no following character"))
					}
					out = append(out, line[i]-64-42)
					continue
				}
				out = append(out, c-42)
			}
		}
	}

	if !started {
		return nil, p, errors.New(i18n.T("no =ybegin found"))
	}
	if !ended {
		return nil, p, errors.New(i18n.T("no =yend found"))
	}
	if wantSize >= 0 && int64(len(out)) != wantSize {
		return nil, p, errors.New(i18n.Tf("length %d, =yend says %d", len(out), wantSize))
	}
	if haveCRC {
		if got := crc32.ChecksumIEEE(out); got != wantCRC {
			return nil, p, errors.New(i18n.Tf("pcrc32 %08x, =yend says %08x", got, wantCRC))
		}
	}
	return out, p, nil
}

// splitLines also tolerates bare LF — some servers leave it instead of CRLF.
func splitLines(b []byte) [][]byte {
	var out [][]byte
	for _, l := range bytes.Split(b, []byte("\n")) {
		out = append(out, bytes.TrimSuffix(l, []byte("\r")))
	}
	return out
}

// parseFields: unlike the others, name is the last field and may contain spaces.
func parseFields(line string) map[string]string {
	out := map[string]string{}
	if i := strings.Index(line, " "); i >= 0 {
		line = line[i+1:]
	}
	for len(line) > 0 {
		eq := strings.Index(line, "=")
		if eq < 0 {
			break
		}
		key := line[:eq]
		rest := line[eq+1:]
		if key == "name" {
			out[key] = rest
			break
		}
		sp := strings.Index(rest, " ")
		if sp < 0 {
			out[key] = rest
			break
		}
		out[key] = rest[:sp]
		line = rest[sp+1:]
	}
	return out
}

func atoiDefault(s string, def int) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return def
}

func atoi64Default(s string, def int64) int64 {
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n
	}
	return def
}
