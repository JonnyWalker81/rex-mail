package render

import (
	"strings"

	"rex-mail/internal/term"
)

func plainBlocks(m Mail) []block {
	text := strings.Trim(m.Plain, "\n")
	if strings.TrimSpace(text) == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	if m.flowed {
		lines = unflow(lines, m.delSp)
	}
	p := &paragraph{}
	for _, line := range lines {
		p.lines = append(p.lines, autolink(clean(expandTabs(line)), term.Style{}))
	}
	return []block{p}
}

// unflow joins the lines that format=flowed (RFC 3676) split: each line that
// ends in a space continues on the next.
func unflow(lines []string, delSp bool) []string {
	var out []string
	open := false
	for _, line := range lines {
		line = strings.TrimPrefix(line, " ") // space-stuffing
		flowed := strings.HasSuffix(line, " ") && line != "-- "
		if flowed && delSp {
			line = strings.TrimSuffix(line, " ")
		}
		if open && line != "-- " {
			out[len(out)-1] += line
		} else {
			out = append(out, line)
		}
		open = flowed
	}
	return out
}

// expandTabs puts spaces up to the next multiple of eight columns for each tab.
func expandTabs(line string) string {
	if !strings.Contains(line, "\t") {
		return line
	}
	var b strings.Builder
	for i, part := range strings.Split(line, "\t") {
		if i > 0 {
			b.WriteString(strings.Repeat(" ", 8-term.Width(b.String())%8))
		}
		b.WriteString(part)
	}
	return b.String()
}
