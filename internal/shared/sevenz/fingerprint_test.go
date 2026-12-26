package sevenz

import (
	"encoding/hex"
	"testing"
)

func TestFingerprintFollowsNamesSizesAndKinds(t *testing.T) {
	base := []Entry{{Path: "Extras", Dir: true}, {Path: "a.srt", Size: 20}, {Path: "film.mkv", Size: 900}}
	fp := Fingerprint(base)
	if b, err := hex.DecodeString(fp); err != nil || len(b) != 32 {
		t.Fatalf("fingerprint %q is not a hex SHA-256", fp)
	}
	if Fingerprint(append([]Entry(nil), base...)) != fp {
		t.Error("the same entries give another fingerprint")
	}
	for name, other := range map[string][]Entry{
		"rename of equal length": {{Path: "Extras", Dir: true}, {Path: "b.srt", Size: 20}, {Path: "film.mkv", Size: 900}},
		"other size":             {{Path: "Extras", Dir: true}, {Path: "a.srt", Size: 21}, {Path: "film.mkv", Size: 900}},
		"folder becomes file":    {{Path: "Extras"}, {Path: "a.srt", Size: 20}, {Path: "film.mkv", Size: 900}},
		"one entry fewer":        {{Path: "a.srt", Size: 20}, {Path: "film.mkv", Size: 900}},
		// The NUL keeps a path from running into the next entry.
		"boundary shifted": {{Path: "Extras", Dir: true}, {Path: "a.sr", Size: 20}, {Path: "tfilm.mkv", Size: 900}},
	} {
		if Fingerprint(other) == fp {
			t.Errorf("%s: same fingerprint", name)
		}
	}
}
