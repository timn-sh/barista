package main

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// A coffee-house palette.
var (
	cCrema    = lipgloss.AdaptiveColor{Light: "#8A5A2B", Dark: "#F2D0A4"}
	cCaramel  = lipgloss.Color("#E0A458")
	cMocha    = lipgloss.Color("#A47148")
	cEspresso = lipgloss.Color("#2B1D14")
	cFoam     = lipgloss.AdaptiveColor{Light: "#2B1D14", Dark: "#FFF3E0"}
	cMuted    = lipgloss.AdaptiveColor{Light: "#8C8C8C", Dark: "#7A7068"}
	cFaint    = lipgloss.AdaptiveColor{Light: "#B5B5B5", Dark: "#4A423C"}
	cGreen    = lipgloss.Color("#9CCC65")
	cRed      = lipgloss.Color("#EF7A6F")
	cSel      = lipgloss.AdaptiveColor{Light: "#F5E6D3", Dark: "#3A2A1F"}
)

var (
	sTitle    = lipgloss.NewStyle().Foreground(cCaramel).Bold(true)
	sTagline  = lipgloss.NewStyle().Foreground(cMuted).Italic(true)
	sHeading  = lipgloss.NewStyle().Foreground(cMocha).Bold(true)
	sText     = lipgloss.NewStyle().Foreground(cFoam)
	sMuted    = lipgloss.NewStyle().Foreground(cMuted)
	sFaint    = lipgloss.NewStyle().Foreground(cFaint)
	sAccent   = lipgloss.NewStyle().Foreground(cCrema)
	sGood     = lipgloss.NewStyle().Foreground(cGreen)
	sBad      = lipgloss.NewStyle().Foreground(cRed)
	sKey      = lipgloss.NewStyle().Foreground(cCaramel).Bold(true)
	sSelRow   = lipgloss.NewStyle().Background(cSel)
	sFrame    = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cMocha).Padding(1, 2)
	sPillLTS  = lipgloss.NewStyle().Foreground(cEspresso).Background(cCaramel).Bold(true)
	sPillSTS  = lipgloss.NewStyle().Foreground(cFoam).Background(lipgloss.AdaptiveColor{Light: "#D9CFC6", Dark: "#4E4038"}).Bold(true)
	sPillUsed = lipgloss.NewStyle().Foreground(cEspresso).Background(cGreen).Bold(true)
)

var ltsMajors = map[int]bool{8: true, 11: true, 17: true, 21: true, 25: true}

func isLTS(major int) bool { return ltsMajors[major] || (major > 25 && (major-25)%4 == 0) }

// majorPill renders the version number as a coloured badge.
func majorPill(major int) string {
	s := sPillSTS
	if isLTS(major) {
		s = sPillLTS
	}
	return s.Render(fmt.Sprintf(" %2d ", major))
}

func helpBar(pairs ...string) string {
	var parts []string
	for i := 0; i+1 < len(pairs); i += 2 {
		parts = append(parts, sKey.Render(pairs[i])+" "+sMuted.Render(pairs[i+1]))
	}
	return strings.Join(parts, sFaint.Render("  ·  "))
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

func pad(s string, w int) string {
	if gap := w - lipgloss.Width(s); gap > 0 {
		return s + strings.Repeat(" ", gap)
	}
	return s
}

func truncate(s string, w int) string {
	if lipgloss.Width(s) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && lipgloss.Width(string(r))+1 > w {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}
