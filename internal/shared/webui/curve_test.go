package webui

import (
	"bytes"
	"strings"
	"testing"
)

func TestCurveStaysInsideTheBox(t *testing.T) {
	v := Curve([]int64{0, 5_000_000, 0, 1_000_000}, 0)
	if !strings.HasPrefix(v.Line, "M") || !strings.HasSuffix(v.Area, "Z") {
		t.Fatalf("line %q, area %q", v.Line, v.Area)
	}
	if strings.Contains(v.Line, "-") {
		t.Errorf("a negative coordinate in %q", v.Line)
	}
	if v.Samples != "0,5000000,0,1000000" {
		t.Errorf("Samples = %q", v.Samples)
	}
}

func TestTheCurveNamesItsTickOnlyWhenItIsNotASecond(t *testing.T) {
	u := testUI(t, state{})
	for _, c := range []struct {
		tick int
		want bool
	}{{0, false}, {5000, true}} {
		var b bytes.Buffer
		if err := u.pages.ExecuteTemplate(&b, "ui-curve", Curve([]int64{1, 2}, c.tick)); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(b.String(), `data-tick="5000"`); got != c.want {
			t.Errorf("tick %d: data-tick present %v, want %v\n%s", c.tick, got, c.want, b.String())
		}
	}
}
