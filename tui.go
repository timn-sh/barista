package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/progress"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type screen int

const (
	scrList screen = iota
	scrDistro
	scrVersions
	scrInstall
)

type (
	jdksMsg struct {
		jdks []JDK
		err  error
	}
	packagesMsg struct {
		dist string
		pkgs []Package
		err  error
	}
	progressMsg struct {
		p  Progress
		ch chan any
	}
	installDoneMsg struct {
		name string
		err  error
	}
	setupDoneMsg struct {
		lines []string
		err   error
	}
)

type model struct {
	w, h   int
	screen screen

	jdks     []JDK
	cursor   int
	confirm  string // name pending removal
	status   string
	statusOK bool
	shellOK  bool

	distCursor int
	dist       Distribution

	pkgs     []Package
	pkgCur   int
	loading  bool
	digitBuf string

	pkg        Package
	prog       Progress
	cancel     context.CancelFunc
	startedAt  time.Time
	speed      float64
	lastBytes  int64
	lastSample time.Time

	spin spinner.Model
	bar  progress.Model
}

func newModel() model {
	sp := spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(lipgloss.NewStyle().Foreground(cCaramel)))
	bar := progress.New(progress.WithGradient(string(cMocha), string(cCaramel)), progress.WithoutPercentage())
	return model{spin: sp, bar: bar, shellOK: ShellReady()}
}

func loadJDKs() tea.Msg {
	j, err := ScanJDKs()
	return jdksMsg{j, err}
}

func (m model) Init() tea.Cmd { return tea.Batch(loadJDKs, m.spin.Tick) }

func (m *model) setStatus(ok bool, format string, a ...any) {
	m.statusOK = ok
	m.status = fmt.Sprintf(format, a...)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd

	case jdksMsg:
		if msg.err != nil {
			m.setStatus(false, "%v", msg.err)
		}
		prev := ""
		if m.cursor < len(m.jdks) {
			prev = m.jdks[m.cursor].Name
		}
		m.jdks = msg.jdks
		m.cursor = 0
		for i, j := range m.jdks {
			if (prev == "" && j.Active) || j.Name == prev {
				m.cursor = i
			}
		}
		return m, nil

	case packagesMsg:
		if msg.dist != m.dist.ID {
			return m, nil
		}
		m.loading = false
		if msg.err != nil {
			m.screen = scrDistro
			m.setStatus(false, "Could not reach Foojay: %v", msg.err)
			return m, nil
		}
		m.pkgs, m.pkgCur = msg.pkgs, 0
		for i, p := range m.pkgs { // start on the newest LTS
			if p.LTS() || isLTS(p.Major) {
				m.pkgCur = i
				break
			}
		}
		return m, nil

	case progressMsg:
		now := time.Now()
		if msg.p.Phase == PhaseDownload && !m.lastSample.IsZero() {
			if dt := now.Sub(m.lastSample).Seconds(); dt > 0.2 {
				inst := float64(msg.p.Done-m.lastBytes) / dt
				if m.speed == 0 {
					m.speed = inst
				} else {
					m.speed = 0.7*m.speed + 0.3*inst
				}
				m.lastBytes, m.lastSample = msg.p.Done, now
			}
		} else if msg.p.Phase == PhaseDownload {
			m.lastBytes, m.lastSample = msg.p.Done, now
		}
		m.prog = msg.p
		return m, waitFor(msg.ch)

	case installDoneMsg:
		m.cancel = nil
		m.screen = scrList
		if msg.err != nil {
			if msg.err == context.Canceled {
				m.setStatus(false, "Download cancelled")
			} else {
				m.setStatus(false, "Install failed: %v", msg.err)
			}
			return m, loadJDKs
		}
		autoUse := true
		for _, j := range m.jdks {
			if j.Active {
				autoUse = false
			}
		}
		if autoUse {
			if err := Use(msg.name); err == nil {
				m.setStatus(true, "Installed and activated %s", msg.name)
			}
		} else {
			m.setStatus(true, "Installed %s  ·  press ⏎ to use it", msg.name)
		}
		m.jdks = append(m.jdks, JDK{Name: msg.name}) // so the cursor lands on it after reload
		m.cursor = len(m.jdks) - 1
		return m, loadJDKs

	case setupDoneMsg:
		if msg.err != nil {
			m.setStatus(false, "Setup failed: %v", msg.err)
		} else {
			m.shellOK = true
			m.setStatus(true, "Shell integration installed (%s) · open a new terminal once", strings.Join(labels(msg.lines), ", "))
		}
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func labels(lines []string) []string {
	var out []string
	for _, l := range lines {
		out = append(out, strings.TrimSpace(strings.SplitN(l, "  ", 2)[0]))
	}
	return out
}

func (m model) handleKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := k.String()
	if key == "ctrl+c" {
		if m.cancel != nil {
			m.cancel()
		}
		return m, tea.Quit
	}
	switch m.screen {
	case scrList:
		return m.keyList(key)
	case scrDistro:
		return m.keyDistro(key)
	case scrVersions:
		return m.keyVersions(key)
	case scrInstall:
		if key == "esc" || key == "q" {
			if m.cancel != nil {
				m.cancel()
			}
		}
	}
	return m, nil
}

func (m model) keyList(key string) (tea.Model, tea.Cmd) {
	if m.confirm != "" {
		name := m.confirm
		m.confirm = ""
		if key == "y" || key == "Y" {
			if err := Remove(name); err != nil {
				m.setStatus(false, "%v", err)
			} else {
				m.setStatus(true, "Removed %s", name)
			}
			return m, loadJDKs
		}
		m.setStatus(true, "Kept %s", name)
		return m, nil
	}
	switch key {
	case "q", "esc":
		return m, tea.Quit
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(m.jdks)-1 {
			m.cursor++
		}
	case "home", "g":
		m.cursor = 0
	case "end", "G":
		m.cursor = max(0, len(m.jdks)-1)
	case "enter", " ":
		if len(m.jdks) == 0 {
			m.screen = scrDistro
			return m, nil
		}
		j := m.jdks[m.cursor]
		if err := Use(j.Name); err != nil {
			m.setStatus(false, "%v", err)
			return m, nil
		}
		hint := "active in every terminal"
		if !m.shellOK {
			hint = "press s to wire it into your shell"
		}
		m.setStatus(true, "Now brewing Java %d · %s %s  —  %s", j.Major, j.Vendor, j.Version, hint)
		return m, loadJDKs
	case "i", "a", "d", "+":
		m.screen = scrDistro
		m.status = ""
	case "x", "delete", "backspace", "-":
		if len(m.jdks) > 0 {
			j := m.jdks[m.cursor]
			if j.Active {
				m.setStatus(false, "%s is in use — switch to another JDK before removing it", j.Name)
			} else {
				m.confirm = j.Name
			}
		}
	case "s":
		return m, func() tea.Msg { l, err := SetupShell(); return setupDoneMsg{l, err} }
	case "r":
		m.status = ""
		return m, loadJDKs
	}
	return m, nil
}

func (m model) keyDistro(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "q", "esc":
		m.screen = scrList
		m.status = ""
	case "up", "k":
		if m.distCursor > 0 {
			m.distCursor--
		}
	case "down", "j":
		if m.distCursor < len(distributions)-1 {
			m.distCursor++
		}
	case "enter", " ", "right", "l":
		m.dist = distributions[m.distCursor]
		m.screen = scrVersions
		m.loading = true
		m.pkgs = nil
		m.digitBuf = ""
		m.status = ""
		d := m.dist.ID
		return m, tea.Batch(m.spin.Tick, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			p, err := FetchPackages(ctx, d)
			return packagesMsg{d, p, err}
		})
	}
	return m, nil
}

func (m model) keyVersions(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "q", "esc", "left", "h":
		m.screen = scrDistro
		return m, nil
	}
	if m.loading || len(m.pkgs) == 0 {
		return m, nil
	}
	switch key {
	case "up", "k":
		if m.pkgCur > 0 {
			m.pkgCur--
		}
		m.digitBuf = ""
	case "down", "j":
		if m.pkgCur < len(m.pkgs)-1 {
			m.pkgCur++
		}
		m.digitBuf = ""
	case "enter", " ":
		p := m.pkgs[m.pkgCur]
		if m.installed(p.DirName()) {
			m.setStatus(false, "%s is already installed", p.DirName())
			return m, nil
		}
		return m.startInstall(p)
	default:
		if len(key) == 1 && key[0] >= '0' && key[0] <= '9' {
			m.jumpToMajor(key)
		}
	}
	return m, nil
}

// jumpToMajor lets you type "8", "17", "21"… to jump straight to a version.
func (m *model) jumpToMajor(d string) {
	try := func(buf string) bool {
		n, _ := strconv.Atoi(buf)
		prefix := false
		for i, p := range m.pkgs {
			if p.Major == n {
				m.pkgCur = i
			}
			if strings.HasPrefix(strconv.Itoa(p.Major), buf) {
				prefix = true
			}
		}
		return prefix
	}
	if !try(m.digitBuf + d) {
		m.digitBuf = d
		if !try(d) {
			m.digitBuf = ""
		}
		return
	}
	m.digitBuf += d
}

func (m model) installed(name string) bool {
	for _, j := range m.jdks {
		if j.Name == name {
			return true
		}
	}
	return false
}

func (m model) startInstall(p Package) (tea.Model, tea.Cmd) {
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.pkg = p
	m.prog = Progress{Phase: PhaseResolve}
	m.screen = scrInstall
	m.startedAt = time.Now()
	m.speed, m.lastBytes, m.lastSample = 0, 0, time.Time{}
	m.status = ""
	ch := make(chan any, 64)
	go func() {
		name, err := Install(ctx, p, func(pr Progress) {
			select {
			case ch <- pr:
			default: // UI is behind; drop intermediate updates
			}
		})
		if ctx.Err() != nil {
			err = context.Canceled
		}
		ch <- installDoneMsg{name, err}
	}()
	return m, tea.Batch(m.spin.Tick, waitFor(ch))
}

func waitFor(ch chan any) tea.Cmd {
	return func() tea.Msg {
		v := <-ch
		if p, ok := v.(Progress); ok {
			return progressMsg{p, ch}
		}
		return v
	}
}

// ───────────────────────────── views ─────────────────────────────

func (m model) innerWidth() int {
	w := m.w - 6 // frame border + padding
	if w > 74 {
		w = 74
	}
	if w < 40 {
		w = 40
	}
	return w
}

func (m model) listHeight(chrome int) int {
	h := m.h - chrome
	if h < 3 {
		h = 3
	}
	return h
}

func window(cursor, n, h int) (int, int) {
	if n <= h {
		return 0, n
	}
	start := cursor - h/2
	if start < 0 {
		start = 0
	}
	if start+h > n {
		start = n - h
	}
	return start, start + h
}

func (m model) header(sub string) string {
	w := m.innerWidth()
	left := sTitle.Render("☕ barista")
	if sub != "" {
		left += sFaint.Render("  ›  ") + sHeading.Render(sub)
	}
	right := sTagline.Render("your JDK, freshly brewed")
	gap := w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 2 {
		return left
	}
	return left + strings.Repeat(" ", gap) + right
}

func (m model) statusLine() string {
	if m.status == "" {
		return ""
	}
	if m.statusOK {
		return sGood.Render("✓ ") + sText.Render(truncate(m.status, m.innerWidth()-2))
	}
	return sBad.Render("✗ ") + sText.Render(truncate(m.status, m.innerWidth()-2))
}

func (m model) View() string {
	if m.w == 0 {
		return ""
	}
	var body, help string
	switch m.screen {
	case scrList:
		body, help = m.viewList()
	case scrDistro:
		body, help = m.viewDistro()
	case scrVersions:
		body, help = m.viewVersions()
	case scrInstall:
		body, help = m.viewInstall()
	}
	box := sFrame.Width(m.innerWidth() + 4).Render(body)
	return lipgloss.JoinVertical(lipgloss.Left, box, "  "+help) + "\n"
}

func (m model) viewList() (string, string) {
	w := m.innerWidth()
	var b strings.Builder
	b.WriteString(m.header("") + "\n\n")

	var active *JDK
	for i := range m.jdks {
		if m.jdks[i].Active {
			active = &m.jdks[i]
		}
	}
	if active != nil {
		b.WriteString(sPillUsed.Render(" IN USE ") + "  " +
			sText.Bold(true).Render(fmt.Sprintf("Java %d", active.Major)) +
			sMuted.Render(fmt.Sprintf("  ·  %s %s", active.Vendor, active.Version)) + "\n")
		b.WriteString(sFaint.Render(truncate("         JAVA_HOME → "+tildify(usedPath()), w)) + "\n\n")
	} else {
		b.WriteString(sPillSTS.Render(" NO JDK ") + "  " + sMuted.Render("nothing selected yet — pick one below") + "\n\n")
	}

	b.WriteString(sHeading.Render("INSTALLED") + sFaint.Render(truncate(fmt.Sprintf("  %d in %s", len(m.jdks), tildify(jdkRoot())), w-10)) + "\n")
	if len(m.jdks) == 0 {
		b.WriteString("\n" + sMuted.Render("  Your cupboard is empty. Press ") + sKey.Render("i") + sMuted.Render(" to download a JDK.") + "\n")
	}
	start, end := window(m.cursor, len(m.jdks), m.listHeight(20))
	if start > 0 {
		b.WriteString(sFaint.Render("   ↑ more") + "\n")
	} else {
		b.WriteString("\n")
	}
	nameW := w - 38
	for i := start; i < end; i++ {
		j := m.jdks[i]
		sel := i == m.cursor
		cur := "  "
		if sel {
			cur = sKey.Render("❯ ")
		}
		dot := sFaint.Render("○")
		if j.Active {
			dot = sGood.Render("●")
		}
		vendor := pad(sText.Render(truncate(j.Vendor, 11)), 12)
		ver := pad(sAccent.Render(truncate(j.Version, 13)), 14)
		name := sMuted.Render(truncate(j.Name, nameW))
		row := cur + dot + " " + majorPill(j.Major) + "  " + vendor + ver + name
		if sel {
			row = sSelRow.Render(pad(row, w))
		}
		b.WriteString(row + "\n")
	}
	if end < len(m.jdks) {
		b.WriteString(sFaint.Render("   ↓ more") + "\n")
	}

	b.WriteString("\n")
	switch {
	case m.confirm != "":
		b.WriteString(sBad.Render("? ") + sText.Render("Delete ") + sAccent.Render(m.confirm) + sText.Render(" from disk? ") + sKey.Render("y") + sMuted.Render("/") + sKey.Render("N"))
	case m.status != "":
		b.WriteString(m.statusLine())
	case !m.shellOK:
		b.WriteString(lipgloss.NewStyle().Foreground(cCaramel).Render("! ") + sMuted.Render("Shell isn't using ~/.jdks/used yet — press ") + sKey.Render("s") + sMuted.Render(" to set it up"))
	default:
		b.WriteString(sFaint.Render("Switching is instant and sticks across terminals and reboots."))
	}

	help := helpBar("↑↓", "move", "⏎", "use", "i", "install", "x", "remove", "s", "setup shell", "q", "quit")
	return b.String(), help
}

func (m model) viewDistro() (string, string) {
	w := m.innerWidth()
	var b strings.Builder
	b.WriteString(m.header("install") + "\n\n")
	b.WriteString(sHeading.Render("CHOOSE A DISTRIBUTION") + "\n\n")
	for i, d := range distributions {
		sel := i == m.distCursor
		cur := "  "
		if sel {
			cur = sKey.Render("❯ ")
		}
		row := cur + pad(sText.Bold(sel).Render(d.Name), 22) + sMuted.Render(truncate(d.Blurb, w-24))
		if sel {
			row = sSelRow.Render(pad(row, w))
		}
		b.WriteString(row + "\n")
	}
	if m.status != "" {
		b.WriteString("\n" + m.statusLine())
	} else {
		b.WriteString("\n" + sFaint.Render("Not sure? Temurin is a safe pick for everything."))
	}
	return b.String(), helpBar("↑↓", "move", "⏎", "choose", "esc", "back")
}

func (m model) viewVersions() (string, string) {
	w := m.innerWidth()
	var b strings.Builder
	b.WriteString(m.header("install › "+m.dist.Name) + "\n\n")
	if m.loading {
		b.WriteString(m.spin.View() + sMuted.Render(" Fetching the menu from foojay.io…") + "\n")
		return b.String(), helpBar("esc", "back")
	}
	b.WriteString(sHeading.Render("CHOOSE A VERSION") + sFaint.Render("  latest build of each release · type a number to jump") + "\n")
	start, end := window(m.pkgCur, len(m.pkgs), m.listHeight(14))
	if start > 0 {
		b.WriteString(sFaint.Render("   ↑ more") + "\n")
	} else {
		b.WriteString("\n")
	}
	for i := start; i < end; i++ {
		p := m.pkgs[i]
		sel := i == m.pkgCur
		cur := "  "
		if sel {
			cur = sKey.Render("❯ ")
		}
		tag := sFaint.Render("    ")
		if p.LTS() {
			tag = lipgloss.NewStyle().Foreground(cCaramel).Render("LTS ")
		}
		size := ""
		if p.Size > 0 {
			size = humanBytes(p.Size)
		}
		state := ""
		if m.installed(p.DirName()) {
			state = sGood.Render("✓ installed")
		}
		row := cur + majorPill(p.Major) + "  " + tag + " " + pad(sAccent.Render(truncate(p.Version(), 16)), 18) +
			pad(sMuted.Render(size), 11) + state
		if sel {
			row = sSelRow.Render(pad(row, w))
		}
		b.WriteString(row + "\n")
	}
	if end < len(m.pkgs) {
		b.WriteString(sFaint.Render("   ↓ more") + "\n")
	}
	b.WriteString("\n")
	if m.status != "" {
		b.WriteString(m.statusLine())
	} else if len(m.pkgs) > 0 {
		p := m.pkgs[m.pkgCur]
		b.WriteString(sMuted.Render("installs to ") + sText.Render(truncate(tildify(jdkRoot())+"/"+p.DirName(), w-12)))
	}
	return b.String(), helpBar("↑↓", "move", "0-9", "jump", "⏎", "download", "esc", "back")
}

func (m model) viewInstall() (string, string) {
	w := m.innerWidth()
	var b strings.Builder
	b.WriteString(m.header("brewing") + "\n\n")
	b.WriteString(majorPill(m.pkg.Major) + "  " + sText.Bold(true).Render(m.dist.Name+" "+m.pkg.Version()) + "\n")
	b.WriteString(sFaint.Render(truncate("      → "+tildify(jdkRoot())+"/"+m.pkg.DirName(), w)) + "\n\n")

	steps := []struct {
		ph    Phase
		label string
	}{
		{PhaseResolve, "Locate package"},
		{PhaseDownload, "Download"},
		{PhaseVerify, "Verify SHA-256"},
		{PhaseExtract, "Unpack"},
	}
	for _, s := range steps {
		var icon, label string
		switch {
		case m.prog.Phase > s.ph:
			icon, label = sGood.Render("✓"), sMuted.Render(s.label)
		case m.prog.Phase == s.ph:
			icon, label = m.spin.View(), sText.Bold(true).Render(s.label)
		default:
			icon, label = sFaint.Render("·"), sFaint.Render(s.label)
		}
		b.WriteString("  " + icon + " " + label + "\n")
		if s.ph == PhaseDownload && m.prog.Phase == PhaseDownload {
			pct := 0.0
			if m.prog.Total > 0 {
				pct = float64(m.prog.Done) / float64(m.prog.Total)
			}
			m.bar.Width = w - 4
			b.WriteString("\n    " + m.bar.ViewAs(pct) + "\n")
			info := fmt.Sprintf("%s / %s", humanBytes(m.prog.Done), humanBytes(m.prog.Total))
			if m.speed > 0 {
				info += fmt.Sprintf("  ·  %s/s", humanBytes(int64(m.speed)))
				if left := float64(m.prog.Total-m.prog.Done) / m.speed; left > 0 && m.prog.Total > 0 {
					info += fmt.Sprintf("  ·  %s left", (time.Duration(left) * time.Second).Round(time.Second))
				}
			}
			b.WriteString("    " + pad(sAccent.Render(fmt.Sprintf("%3.0f%%", pct*100)), 6) + sMuted.Render(info) + "\n\n")
		}
	}
	return b.String(), helpBar("esc", "cancel")
}
