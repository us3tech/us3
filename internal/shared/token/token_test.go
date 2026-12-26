package token

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"hash/crc32"
	"os"
	"strings"
	"testing"

	"github.com/us3tech/us3/internal/shared/i18n"
)

// Assertions in this package check error text verbatim; force English so
// they don't depend on the operator's locale.
func TestMain(m *testing.M) {
	i18n.SetLang("en")
	os.Exit(m.Run())
}

// The token from Spec §10. Every value below is a golden vector given there;
// it is the reference for any US3 implementation.
const specToken = "us3AdSwMr68w8mItcl_ujBrnYD7j4N1uqf_Pks3C5-VHAW6AAAkGAEAAAAYPXxqdwFta3YMJoGPIQ"

func TestGoldenVectors(t *testing.T) {
	tok, err := ParseToken(specToken)
	if err != nil {
		t.Fatalf("token did not parse: %v", err)
	}

	t.Run("Blob", func(t *testing.T) {
		want := "01d4b032bebcc3c988b5c97fba306b9d80fb8f8375baa7ff3e4b370b9f951c05" +
			"ba0000241801000000183d7c6a77016d6b760c26818f21"
		if got := hex.EncodeToString(tok.Blob); got != want {
			t.Errorf("Blob = %s", got)
		}
	})

	t.Run("Fields", func(t *testing.T) {
		for _, c := range []struct {
			name      string
			got, want any
		}{
			{"version", tok.Version, uint8(1)},
			{"fileSize", tok.FileSize, uint64(4_699_979_776)},
			{"created", tok.Created, uint32(1786527000)},
			{"blockSize", tok.BlockSize, uint16(375)},
			{"extension", tok.Extension, "mkv"},
			{"recovery", tok.Recovery, uint8(12)},
			{"blockLen", tok.BlockLen(), 384_000},
			{"zipSize", tok.StreamSize(), int64(4_699_980_060)},
			{"nSeg", tok.NSeg(), int64(12_240)},
		} {
			if c.got != c.want {
				t.Errorf("%s = %v, spec says %v", c.name, c.got, c.want)
			}
		}
	})

	t.Run("Derivations", func(t *testing.T) {
		if got, want := tok.Password(), "ozQ3csNcX6wgO1Mc37pkcWSRwUo75dkZVmHyoMwqQpE"; got != want {
			t.Errorf("password = %s, spec says %s", got, want)
		}
		if got, want := strings.ToUpper(hex.EncodeToString(tok.Salt())), "BD5623602F144FB72A0FF89D978AE194"; got != want {
			t.Errorf("salt = %s, spec says %s", got, want)
		}
	})

	t.Run("MessageIDs", func(t *testing.T) {
		for _, c := range []struct {
			name, got, want string
		}{
			{"Segment 0 gen 0", tok.SegmentID(0, 0), "<tenerflxp2jcdw3sst47ehsm@qfp3gwjv.net>"},
			{"Segment 1 gen 0", tok.SegmentID(1, 0), "<h6gz6lanzkx5kcqcksektijr@tnxa4k6u.org>"},
			{"Segment 2 gen 0", tok.SegmentID(2, 0), "<ejyx27oabacvm6w33fqflkqi@d2bpzdct.net>"},
			{"Segment 1 gen 1", tok.SegmentID(1, 1), "<q2yzzia57qsfpckefqtkamzk@mkltmetf.org>"},
			{"PAR2 0 gen 0", tok.PAR2ID(0, 0), "<hdtxxuz3eel6v64zcjxexfro@qrr5y5ix.org>"},
		} {
			if c.got != c.want {
				t.Errorf("%s = %s, spec says %s", c.name, c.got, c.want)
			}
		}
	})
}

// The message ID must fit RFC 5536's bounds: at most 250 characters overall,
// and the local part must not contain anything a server might reject.
func TestMessageIDFormat(t *testing.T) {
	tok, err := ParseToken(specToken)
	if err != nil {
		t.Fatal(err)
	}
	id := tok.SegmentID(0, 0)
	if len(id) != 39 {
		t.Errorf("length %d, want 39 (1+24+1+8+1+3+1)", len(id))
	}
	if len(id) > 250 {
		t.Errorf("over the RFC 5536 limit of 250 characters")
	}
	body := strings.TrimSuffix(strings.TrimPrefix(id, "<"), ">")
	local, domain, ok := strings.Cut(body, "@")
	if !ok {
		t.Fatalf("no @ in %s", id)
	}
	const allowed = "abcdefghijklmnopqrstuvwxyz234567"
	for _, r := range local {
		if !strings.ContainsRune(allowed, r) {
			t.Errorf("local part contains %q — not in the base32 alphabet", r)
		}
	}
	if !strings.Contains(domain, ".") {
		t.Errorf("domain %q has no dot — some servers require one", domain)
	}
	t.Logf("form ok: %s (local %d, domain %q)", id, len(local), domain)
}

// Collision-freedom over a realistic range: 12,240 segments plus the PAR2
// stream, all in generation 0.
func TestNoCollisions(t *testing.T) {
	tok, err := ParseToken(specToken)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]string, 14000)
	add := func(id, what string) {
		if prev, dup := seen[id]; dup {
			t.Fatalf("collision: %s and %s both give %s", prev, what, id)
		}
		seen[id] = what
	}
	for i := uint64(0); i < uint64(tok.NSeg()); i++ {
		add(tok.SegmentID(i, 0), "seg")
	}
	for j := uint64(0); j < 1473; j++ {
		add(tok.PAR2ID(j, 0), "par")
	}
	t.Logf("%d message IDs, no collision", len(seen))
}

func TestTokenRejections(t *testing.T) {
	cases := []struct {
		name, token, wantErr string
	}{
		{"no prefix", "xyzAAAA", "prefix"},
		{"typo in last character", "us3AdSwMr68w8mItcl_ujBrnYD7j4N1uqf_Pks3C5-VHAW6AAAkGAEAAAAYPXxqdwFta3YMJoGPIR", "canonical"},
		{"flipped CRC byte", "us3AdSwMr68w8mItcl_ujBrnYD7j4N1uqf_Pks3C5-VHAW6AAAkGAEAAAAYPXxqdwFta3YMJoGQIQ", "CRC"},
		{"too short", "us3AAAA", "blob"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := ParseToken(c.token)
			if err == nil {
				t.Fatal("was not rejected")
			}
			if !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("error %q does not contain %q", err, c.wantErr)
			}
		})
	}
}

// Spec §1.1: the extension becomes part of a file name (stream.<ext> in the
// ZIP, the entry's path in turbine), so anything but [a-z0-9]{3} is refused.
func TestNewChecksTheExtension(t *testing.T) {
	for _, ext := range []string{"/..", "a.b", "\x00ab", "mk", "mkvv", "m v", "äb"} {
		if _, err := New(1000, 128, ext, 0); err == nil {
			t.Errorf("extension %q was accepted", ext)
		}
	}
	for ext, want := range map[string]string{"mkv": "mkv", "mp4": "mp4", "MKV": "mkv", "m2t": "m2t"} {
		tok, err := New(1000, 128, ext, 0)
		if err != nil {
			t.Errorf("extension %q: %v", ext, err)
			continue
		}
		if tok.Extension != want {
			t.Errorf("extension %q stored as %q, want %q", ext, tok.Extension, want)
		}
	}
}

// handBuilt forges a token whose extension New would refuse, with a valid
// CRC, so only the extension check can reject it.
func handBuilt(ext string) string {
	blob := make([]byte, 55)
	blob[0] = 1
	binary.LittleEndian.PutUint16(blob[45:47], 128)
	copy(blob[47:50], ext)
	binary.LittleEndian.PutUint32(blob[51:55], crc32.ChecksumIEEE(blob[0:51]))
	return "us3" + base64.RawURLEncoding.EncodeToString(blob)
}

func TestParseTokenChecksTheExtension(t *testing.T) {
	for _, ext := range []string{"/..", "MKV", "a.b", "\x00ab"} {
		if _, err := ParseToken(handBuilt(ext)); err == nil {
			t.Errorf("extension %q was accepted", ext)
		}
	}
	for _, ext := range []string{"mkv", "mp4"} {
		tok, err := ParseToken(handBuilt(ext))
		if err != nil {
			t.Errorf("extension %q: %v", ext, err)
		} else if tok.Extension != ext {
			t.Errorf("extension %q parsed as %q", ext, tok.Extension)
		}
	}
}

// A writer may map a longer extension onto a three-character one naming the
// same format (Spec §1.2); everything else stays refused.
func TestExtensionOf(t *testing.T) {
	for name, want := range map[string]string{
		"film.mkv":      "mkv",
		"Film.MKV":      "mkv",
		"a.b/film.mp4":  "mp4",
		"film.mpeg":     "mpg",
		"film.m2ts":     "mts",
		"film.WEBM":     "mkv",
		"film.mk3d":     "mkv",
		"film.qt":       "mov",
		"film.2024.m4v": "m4v",
	} {
		got, err := ExtensionOf(name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		} else if got != want {
			t.Errorf("%s: extension %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"film", "film.", "film.ts", "film.divx", "film.m-v", "film.äb", "a.mkv/film"} {
		if got, err := ExtensionOf(name); err == nil {
			t.Errorf("%s was accepted as %q", name, got)
		}
	}
}

func TestV2RoundTrip(t *testing.T) {
	tok, err := NewV2(32500861, 375, 10)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseToken(tok.String())
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != 2 || got.StreamSize() != 32500861 || got.NSeg() != 85 {
		t.Errorf("version %d, stream size %d, nseg %d", got.Version, got.StreamSize(), got.NSeg())
	}
	if got.Extension != "" || got.FileSize != 0 {
		t.Errorf("extension %q, file size %d", got.Extension, got.FileSize)
	}
	if !strings.HasSuffix(got.ArticleName(), ".7z") {
		t.Errorf("article name %q", got.ArticleName())
	}
}

func v2Blob(t *testing.T, mutate func(b []byte)) string {
	t.Helper()
	tok, err := NewV2(1000, 375, 10)
	if err != nil {
		t.Fatal(err)
	}
	b := append([]byte(nil), tok.Blob...)
	mutate(b)
	binary.LittleEndian.PutUint32(b[51:55], crc32.ChecksumIEEE(b[0:51]))
	return "us3" + base64.RawURLEncoding.EncodeToString(b)
}

func TestV2RejectsReservedBytes(t *testing.T) {
	s := v2Blob(t, func(b []byte) { copy(b[47:50], "mkv") })
	if _, err := ParseToken(s); err == nil {
		t.Error("reserved bytes mkv were accepted")
	}
}

func TestUnknownVersionIsRejected(t *testing.T) {
	s := v2Blob(t, func(b []byte) { b[0] = 3 })
	if _, err := ParseToken(s); err == nil {
		t.Error("version 3 was accepted")
	}
}

func TestV2DerivationsDifferFromV1(t *testing.T) {
	v2, err := NewV2(1000, 375, 10)
	if err != nil {
		t.Fatal(err)
	}
	b := append([]byte(nil), v2.Blob...)
	b[0] = 1
	binary.LittleEndian.PutUint32(b[51:55], crc32.ChecksumIEEE(b[0:51]))
	// v1 needs a valid extension in the reserved bytes
	copy(b[47:50], "mkv")
	binary.LittleEndian.PutUint32(b[51:55], crc32.ChecksumIEEE(b[0:51]))
	v1, err := ParseToken("us3" + base64.RawURLEncoding.EncodeToString(b))
	if err != nil {
		t.Fatal(err)
	}
	if v1.Password() == v2.Password() {
		t.Error("password equal")
	}
	if string(v1.Salt()) == string(v2.Salt()) {
		t.Error("salt equal")
	}
	if v1.SegmentID(0, 0) == v2.SegmentID(0, 0) {
		t.Error("segment ID equal")
	}
}

func TestFileIVDependsOnIndex(t *testing.T) {
	tok, err := NewV2(1000, 375, 10)
	if err != nil {
		t.Fatal(err)
	}
	a, b, h := tok.FileIV(0), tok.FileIV(1), tok.HeaderIV()
	if len(a) != 16 || len(b) != 16 || len(h) != 16 {
		t.Fatalf("lengths %d %d %d", len(a), len(b), len(h))
	}
	if string(a) == string(b) || string(a) == string(h) || string(b) == string(h) {
		t.Error("IVs are not distinct")
	}
}
