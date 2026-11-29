package desktop

import "strings"

// WinCommandLine joins args into one Windows command line, every argument
// quoted — the form reg.exe and CreateProcess both accept.
func WinCommandLine(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = quoteWinArg(a)
	}
	return strings.Join(quoted, " ")
}

// quoteWinArg quotes by the rules of CommandLineToArgvW: backslashes only
// count before a quote, where they are doubled.
func quoteWinArg(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	n := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			n++
			continue
		case '"':
			b.WriteString(strings.Repeat(`\`, 2*n+1))
		default:
			b.WriteString(strings.Repeat(`\`, n))
		}
		n = 0
		b.WriteByte(s[i])
	}
	b.WriteString(strings.Repeat(`\`, 2*n))
	b.WriteByte('"')
	return b.String()
}
