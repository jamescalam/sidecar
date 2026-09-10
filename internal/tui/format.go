package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func repeat(s string, n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat(s, n)
}

func splitLines(s string) []string { return strings.Split(s, "\n") }
func joinLines(l []string) string  { return strings.Join(l, "\n") }

// truncate clips s to n display cells with an ellipsis (ANSI-aware).
func truncate(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= n {
		return s
	}
	if n == 1 {
		return "…"
	}
	return ansi.Truncate(s, n, "…")
}

// pad right-pads s with spaces to exactly n cells (clipping when longer).
func pad(s string, n int) string {
	w := lipgloss.Width(s)
	if w > n {
		return truncate(s, n)
	}
	return s + repeat(" ", n-w)
}

// padLeft left-pads s to n cells.
func padLeft(s string, n int) string {
	w := lipgloss.Width(s)
	if w >= n {
		return s
	}
	return repeat(" ", n-w) + s
}

// clipBlock forces a block of text to at most h lines of at most w cells,
// resetting styles at each line end so colours never bleed.
func clipBlock(body string, w, h int) string {
	lines := splitLines(body)
	if len(lines) > h {
		lines = lines[:h]
	}
	for i, l := range lines {
		l = strings.ReplaceAll(l, "\r", "")
		l = strings.ReplaceAll(l, "\t", "    ")
		lines[i] = truncate(l, w)
	}
	return joinLines(lines)
}

// fitLines returns the LAST h lines of the block, clipped to w cells.
func tailLines(lines []string, w, h int) []string {
	if len(lines) > h {
		lines = lines[len(lines)-h:]
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = truncate(l, w)
	}
	return out
}

// humanDur renders a duration compactly: 12s, 4m, 1h12m, 2d3h.
func humanDur(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		h := int(d.Hours())
		m := int(d.Minutes()) % 60
		if m == 0 {
			return fmt.Sprintf("%dh", h)
		}
		return fmt.Sprintf("%dh%02dm", h, m)
	}
	days := int(d.Hours()) / 24
	h := int(d.Hours()) % 24
	return fmt.Sprintf("%dd%dh", days, h)
}

// shortPath replaces $HOME with ~ and keeps the last n components.
func shortPath(p string, n int) string {
	if p == "" {
		return ""
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(p, home) {
		p = "~" + strings.TrimPrefix(p, home)
	}
	if n <= 0 {
		return p
	}
	parts := strings.Split(p, string(filepath.Separator))
	if len(parts) <= n {
		return p
	}
	return "…/" + strings.Join(parts[len(parts)-n:], "/")
}

var csiNonSGR = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-ln-z]`)
var oscSeq = regexp.MustCompile(`\x1b\][^\x07\x1b]*(\x07|\x1b\\)`)
var otherEsc = regexp.MustCompile(`\x1b[()][A-Za-z0-9]|\x1b[=>78]`)
var ctrlChars = regexp.MustCompile("[\x00-\x08\x0b\x0c\x0e-\x1a\x1c-\x1f\x7f]")

// sanitizeANSI keeps SGR colour sequences and strips everything else a
// terminal screen dump might carry (cursor moves, OSC titles, controls).
func sanitizeANSI(s string) string {
	s = oscSeq.ReplaceAllString(s, "")
	s = csiNonSGR.ReplaceAllString(s, "")
	s = otherEsc.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "\r", "")
	s = ctrlChars.ReplaceAllString(s, "")
	return s
}

// resetLines appends an SGR reset to each line so panel clipping never
// leaks a colour into the frame.
func resetLines(lines []string) []string {
	for i, l := range lines {
		if strings.Contains(l, "\x1b[") {
			lines[i] = l + "\x1b[0m"
		}
	}
	return lines
}

// trimTrailingBlank removes trailing empty lines.
func trimTrailingBlank(lines []string) []string {
	for len(lines) > 0 && strings.TrimSpace(ansi.Strip(lines[len(lines)-1])) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// fuzzyMatch reports whether needle appears in hay (case-insensitive); every
// whitespace-separated word of the needle must match somewhere.
func fuzzyMatch(hay, needle string) bool {
	needle = strings.TrimSpace(needle)
	if needle == "" {
		return true
	}
	hay = strings.ToLower(hay)
	for _, word := range strings.Fields(strings.ToLower(needle)) {
		if !strings.Contains(hay, word) {
			return false
		}
	}
	return true
}

// clock formats the wall clock for the header.
func clock(t time.Time) string { return t.Format("15:04:05") }

// hhmm formats a time for log rows.
func hhmm(t time.Time) string { return t.Format("15:04") }
