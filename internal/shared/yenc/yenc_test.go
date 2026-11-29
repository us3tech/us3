package yenc

import (
	"bytes"
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

func part(n int, data []byte) Part {
	return Part{Name: "a7f3k2", Number: n, Total: 3,
		TotalSize: int64(len(data)) * 3, Begin: 1, End: int64(len(data))}
}

func roundtrip(t testing.TB, data []byte) []byte {
	t.Helper()
	body, err := EncodeToBytes(data, part(1, data))
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := Decode(body)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("roundtrip differs: %d bytes instead of %d", len(got), len(data))
	}
	return body
}

// First things first: encoding must be lossless across all 256 byte
// values.
func TestAllByteValues(t *testing.T) {
	data := make([]byte, 256)
	for i := range data {
		data[i] = byte(i)
	}
	roundtrip(t, data)

	// Also every value alone, and every value as the first or last byte of a
	// line — extra escaping rules apply there.
	for v := 0; v < 256; v++ {
		roundtrip(t, []byte{byte(v)})
		roundtrip(t, bytes.Repeat([]byte{byte(v)}, LineLen))
		roundtrip(t, bytes.Repeat([]byte{byte(v)}, LineLen+1))
		roundtrip(t, bytes.Repeat([]byte{byte(v)}, 2*LineLen-1))
	}
}

// The actual point of escaping: nothing in the article may read differently
// to the NNTP transport. A single dot slipping through at line start is
// enough to destroy the article.
func TestNoDangerousCharacters(t *testing.T) {
	// A stream producing every byte at every line position.
	var data []byte
	for v := 0; v < 256; v++ {
		for pad := 0; pad < 3; pad++ {
			data = append(data, bytes.Repeat([]byte{0x00}, pad)...)
			data = append(data, byte(v))
		}
	}
	body := roundtrip(t, data)

	for i, line := range splitLines(body) {
		if len(line) == 0 {
			continue
		}
		if line[0] == '.' {
			t.Errorf("line %d starts with a dot — dot-stuffing would corrupt it", i)
		}
		if line[0] == ' ' || line[0] == '\t' {
			t.Errorf("line %d starts with whitespace", i)
		}
		if c := line[len(line)-1]; c == ' ' || c == '\t' {
			t.Errorf("line %d ends in whitespace — servers strip it", i)
		}
		if bytes.ContainsRune(line, 0x00) {
			t.Errorf("line %d contains a NUL byte", i)
		}
	}
	// CR and LF may only occur as line separators.
	for _, line := range splitLines(body) {
		if bytes.ContainsAny(line, "\r\n") {
			t.Error("CR or LF inside a line")
		}
	}
}

// Lines may only exceed the agreed length when they end with an escape
// pair that must not be split.
func TestLineLength(t *testing.T) {
	data := deterministic(50_000, 1)
	body := roundtrip(t, data)
	for i, line := range splitLines(body) {
		s := string(line)
		if strings.HasPrefix(s, "=y") || s == "" {
			continue
		}
		if len(line) > LineLen+1 {
			t.Errorf("line %d is %d characters, allowed is %d (+1 for an escape pair)",
				i, len(line), LineLen)
		}
	}
}

// The markers must carry the values a foreign decoder expects.
func TestMarkers(t *testing.T) {
	data := deterministic(1000, 2)
	p := Part{Name: "x1y2z3", Number: 7, Total: 42,
		TotalSize: 123_456_789, Begin: 2_305, End: 3_304}
	body, err := EncodeToBytes(data, p)
	if err != nil {
		t.Fatal(err)
	}
	head := string(splitLines(body)[0])
	want := fmt.Sprintf("=ybegin part=7 total=42 line=%d size=123456789 name=x1y2z3", LineLen)
	if head != want {
		t.Errorf("=ybegin reads\n  %s\nwant\n  %s", head, want)
	}
	if second := string(splitLines(body)[1]); second != "=ypart begin=2305 end=3304" {
		t.Errorf("=ypart reads %q", second)
	}

	_, got, err := Decode(body)
	if err != nil {
		t.Fatal(err)
	}
	if got.Number != 7 || got.Total != 42 || got.TotalSize != 123_456_789 ||
		got.Begin != 2305 || got.End != 3304 || got.Name != "x1y2z3" {
		t.Errorf("markers read back: %+v", got)
	}
}

// Corruption MUST be caught — during streaming, the pcrc32 is the only
// safeguard on a segment (Spec §4.2).
func TestCorruptionIsCaught(t *testing.T) {
	data := deterministic(5000, 3)
	body, err := EncodeToBytes(data, part(1, data))
	if err != nil {
		t.Fatal(err)
	}

	t.Run("altered byte", func(t *testing.T) {
		bad := append([]byte(nil), body...)
		// Flip a data byte well past the markers.
		for i := len(bad) / 2; i < len(bad); i++ {
			if bad[i] != '\r' && bad[i] != '\n' && bad[i] != '=' {
				bad[i] ^= 0x01
				break
			}
		}
		if _, _, err := Decode(bad); err == nil {
			t.Error("altered byte went unnoticed")
		}
	})

	t.Run("missing line", func(t *testing.T) {
		lines := splitLines(body)
		var bad bytes.Buffer
		for i, l := range lines {
			if i == 5 {
				continue
			}
			bad.Write(l)
			bad.WriteString("\r\n")
		}
		if _, _, err := Decode(bad.Bytes()); err == nil {
			t.Error("missing line went unnoticed")
		}
	})

	t.Run("truncated", func(t *testing.T) {
		if _, _, err := Decode(body[:len(body)/2]); err == nil {
			t.Error("missing =yend went unnoticed")
		}
	})
}

// A segment from the realistic size range, plus the question of overhead.
func TestRealisticOverhead(t *testing.T) {
	const blockLen = 384_000 // Spec §10
	for _, c := range []struct {
		name string
		data []byte
	}{
		{"random data (like ciphertext)", deterministic(blockLen, 4)},
		{"all zero bytes", make([]byte, blockLen)},
		{"worst case: all critical values", bytes.Repeat([]byte{0xD6}, blockLen)},
	} {
		body, err := EncodeToBytes(c.data, part(1, c.data))
		if err != nil {
			t.Fatal(err)
		}
		got, _, err := Decode(body)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !bytes.Equal(got, c.data) {
			t.Errorf("%s: roundtrip differs", c.name)
		}
		pct := 100 * float64(len(body)-len(c.data)) / float64(len(c.data))
		t.Logf("%-36s %d -> %d bytes (+%.1f %%)", c.name, len(c.data), len(body), pct)
	}
}

// Random sizes and content, so no cherry-picked selection flatters the
// test.
func TestRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(99))
	for i := 0; i < 300; i++ {
		n := rng.Intn(3000)
		data := make([]byte, n)
		rng.Read(data)
		roundtrip(t, data)
	}
	// Empty payloads must not crash either.
	roundtrip(t, nil)
}

// The decoder must tolerate what servers do along the way: bare LF line
// endings and header lines before the first marker.
func TestTolerance(t *testing.T) {
	data := deterministic(2000, 5)
	body, err := EncodeToBytes(data, part(1, data))
	if err != nil {
		t.Fatal(err)
	}

	t.Run("LF only instead of CRLF", func(t *testing.T) {
		lf := bytes.ReplaceAll(body, []byte("\r\n"), []byte("\n"))
		got, _, err := Decode(lf)
		if err != nil {
			t.Fatalf("%v", err)
		}
		if !bytes.Equal(got, data) {
			t.Error("content differs")
		}
	})

	t.Run("preamble before =ybegin", func(t *testing.T) {
		withHead := append([]byte("A comment from the poster\r\n\r\n"), body...)
		got, _, err := Decode(withHead)
		if err != nil {
			t.Fatalf("%v", err)
		}
		if !bytes.Equal(got, data) {
			t.Error("content differs")
		}
	})
}

func deterministic(n int, seed int64) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(seed)).Read(b)
	return b
}
