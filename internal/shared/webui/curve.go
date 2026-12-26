package webui

import (
	"fmt"
	"strings"
)

// CurveView is a throughput curve as the page draws it before its script
// takes over, or without one (docs/pumpwerk-header-design.md §3).
type CurveView struct {
	Samples    string // bytes per second, comma-separated, for the script
	Line, Area string // straight segments
	Tick       int    // ms between samples; 0 is a second
}

const (
	curveW = 300
	curveH = 56
)

// CurveScale is the top of the curve's box, and of turbine's bars: a
// little above the peak, and never below 1 MB/s so an idle stretch does
// not magnify noise. ui.js uses the same rule.
func CurveScale(values []int64) float64 {
	peak := int64(0)
	for _, v := range values {
		peak = max(peak, v)
	}
	return max(float64(peak)*1.15, 1e6)
}

// curvePath draws values as straight segments: what the page shows before
// the script takes over, or without one.
func curvePath(values []int64) (line, area string) {
	if len(values) < 2 {
		return "", ""
	}
	scale := CurveScale(values)
	step := float64(curveW) / float64(len(values)-1)
	var b strings.Builder
	for i, v := range values {
		y := curveH - 2 - float64(v)/scale*(curveH-8)
		cmd := "L"
		if i == 0 {
			cmd = "M"
		}
		fmt.Fprintf(&b, "%s%.1f %.1f", cmd, float64(i)*step, y)
	}
	line = b.String()
	return line, fmt.Sprintf("%sL%d %dL0 %dZ", line, curveW, curveH, curveH)
}

func Curve(values []int64, tickMS int) CurveView {
	s := make([]string, len(values))
	for i, v := range values {
		s[i] = fmt.Sprint(v)
	}
	line, area := curvePath(values)
	return CurveView{Samples: strings.Join(s, ","), Line: line, Area: area, Tick: tickMS}
}
