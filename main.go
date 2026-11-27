// barista — a cosy terminal JDK switcher.
//
// Every JDK lives in ~/.jdks/<name>; ~/.jdks/used is a symlink to the active
// one. Your shell exports JAVA_HOME=~/.jdks/used and puts its bin/ on PATH, so
// a switch is instant in every terminal and survives reboots.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// version is set at build time via -ldflags "-X main.version=…".
var version = ""

func appVersion() string {
	if version != "" {
		return version
	}
	// `go install …@vX.Y.Z` records the module version in the binary
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return strings.TrimPrefix(bi.Main.Version, "v")
	}
	return "dev"
}

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		runTUI()
		return
	}
	var err error
	switch args[0] {
	case "use", "switch", "u":
		err = cmdUse(args[1:])
	case "list", "ls", "l":
		err = cmdList()
	case "current", "which", "c":
		err = cmdCurrent()
	case "install", "add", "i":
		err = cmdInstall(args[1:])
	case "remove", "rm", "uninstall":
		err = cmdRemove(args[1:])
	case "available", "search":
		err = cmdAvailable(args[1:])
	case "setup", "init":
		err = cmdSetup()
	case "version", "--version", "-v":
		fmt.Println("barista", appVersion())
	case "help", "--help", "-h":
		usage()
	default:
		// `barista 21` is shorthand for `barista use 21`
		if _, perr := strconv.Atoi(args[0]); perr == nil || len(args) == 1 {
			err = cmdUse(args)
		} else {
			usage()
			os.Exit(2)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, sBad.Render("✗ ")+err.Error())
		os.Exit(1)
	}
}

func runTUI() {
	if _, err := tea.NewProgram(newModel(), tea.WithAltScreen()).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// leave a little receipt behind after the alt-screen closes
	_ = cmdCurrent()
}

func usage() {
	k := sKey.Render
	m := sMuted.Render
	fmt.Println(sTitle.Render("☕ barista") + "  " + sTagline.Render("your JDK, freshly brewed") + "\n")
	rows := [][2]string{
		{"barista", "open the interactive switcher"},
		{"barista use <v>", "switch JDK — by major (21), name or vendor"},
		{"barista <v>", "shorthand for use"},
		{"barista list", "list installed JDKs"},
		{"barista current", "show the active JDK"},
		{"barista install [dist] <v>", "download a JDK (default dist: temurin)"},
		{"barista available [dist]", "show downloadable versions"},
		{"barista remove <name>", "delete an installed JDK"},
		{"barista setup", "wire ~/.jdks/used into your shell + desktop"},
	}
	for _, r := range rows {
		fmt.Println("  " + pad(k(r[0]), 30) + m(r[1]))
	}
	var ds []string
	for _, d := range distributions {
		ds = append(ds, d.Short)
	}
	fmt.Println("\n  " + m("distributions: "+strings.Join(ds, ", ")))
}

func cmdUse(args []string) error {
	if len(args) == 0 {
		runTUI()
		return nil
	}
	jdks, err := ScanJDKs()
	if err != nil {
		return err
	}
	j, err := FindJDK(jdks, strings.Join(args, " "))
	if err != nil {
		return err
	}
	if err := Use(j.Name); err != nil {
		return err
	}
	fmt.Println(sGood.Render("✓ ") + "Now brewing " + majorPill(j.Major) + " " + sText.Bold(true).Render(j.Vendor+" "+j.Version) + sMuted.Render("  ("+j.Name+")"))
	if !ShellReady() {
		fmt.Println(sMuted.Render("  tip: run ") + sKey.Render("barista setup") + sMuted.Render(" so your shell picks up ~/.jdks/used"))
	}
	return nil
}

func cmdList() error {
	jdks, err := ScanJDKs()
	if err != nil {
		return err
	}
	if len(jdks) == 0 {
		fmt.Println(sMuted.Render("No JDKs in "+tildify(jdkRoot())+" — try ") + sKey.Render("barista install 21"))
		return nil
	}
	for _, j := range jdks {
		dot := sFaint.Render("○")
		if j.Active {
			dot = sGood.Render("●")
		}
		fmt.Println(" " + dot + " " + majorPill(j.Major) + "  " + pad(sText.Render(j.Vendor), 12) + pad(sAccent.Render(j.Version), 14) + sMuted.Render(j.Name))
	}
	return nil
}

func cmdCurrent() error {
	name, err := activeName()
	if err != nil {
		return err
	}
	if name == "" {
		fmt.Println(sMuted.Render("☕ no JDK selected"))
		return nil
	}
	j := readJDK(usedPath())
	j.Name = name
	fmt.Println(sTitle.Render("☕ ") + majorPill(j.Major) + " " + sText.Bold(true).Render(j.Vendor+" "+j.Version) + sMuted.Render("  "+tildify(usedPath())+" → "+name))
	return nil
}

func parseDistVersion(args []string) (Distribution, int, error) {
	dist := distributions[0]
	var major int
	for _, a := range args {
		if n, err := strconv.Atoi(a); err == nil {
			major = n
		} else if d, ok := distByID(a); ok {
			dist = d
		} else if d, v, ok := strings.Cut(a, "@"); ok { // temurin@21
			dd, ok := distByID(d)
			n, err := strconv.Atoi(v)
			if !ok || err != nil {
				return dist, 0, fmt.Errorf("don't understand %q", a)
			}
			dist, major = dd, n
		} else {
			return dist, 0, fmt.Errorf("unknown distribution %q (see barista help)", a)
		}
	}
	return dist, major, nil
}

func cmdAvailable(args []string) error {
	dist, _, err := parseDistVersion(args)
	if err != nil {
		return err
	}
	pkgs, err := FetchPackages(context.Background(), dist.ID)
	if err != nil {
		return err
	}
	fmt.Println(sHeading.Render(dist.Name) + "\n")
	for _, p := range pkgs {
		lts := "   "
		if p.LTS() {
			lts = sAccent.Render("LTS")
		}
		fmt.Println("  " + majorPill(p.Major) + "  " + lts + "  " + pad(sText.Render(p.Version()), 16) + sMuted.Render(humanBytes(p.Size)))
	}
	return nil
}

func cmdInstall(args []string) error {
	dist, major, err := parseDistVersion(args)
	if err != nil {
		return err
	}
	if major == 0 {
		// no version given: open the TUI straight on the install screen
		m := newModel()
		m.screen = scrDistro
		for i, d := range distributions {
			if d.ID == dist.ID {
				m.distCursor = i
			}
		}
		_, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	pkgs, err := FetchPackages(ctx, dist.ID)
	if err != nil {
		return err
	}
	var pkg *Package
	for i := range pkgs {
		if pkgs[i].Major == major {
			pkg = &pkgs[i]
		}
	}
	if pkg == nil {
		return fmt.Errorf("%s has no Java %d build for this platform", dist.Name, major)
	}
	fmt.Println(sTitle.Render("☕ ") + "Brewing " + majorPill(major) + " " + sText.Bold(true).Render(dist.Name+" "+pkg.Version()))
	labels := map[Phase]string{PhaseResolve: "locating", PhaseVerify: "verifying", PhaseExtract: "unpacking"}
	name, err := Install(ctx, *pkg, func(p Progress) {
		if p.Phase == PhaseDownload {
			pct := 0.0
			if p.Total > 0 {
				pct = float64(p.Done) / float64(p.Total)
			}
			barW := 30
			fill := int(pct * float64(barW))
			bar := sAccent.Render(strings.Repeat("━", fill)) + sFaint.Render(strings.Repeat("━", barW-fill))
			fmt.Printf("\r\033[K  %s %3.0f%%  %s", bar, pct*100, sMuted.Render(humanBytes(p.Done)+" / "+humanBytes(p.Total)))
		} else if l, ok := labels[p.Phase]; ok {
			fmt.Printf("\r\033[K  %s", sMuted.Render(l+"…"))
		}
	})
	fmt.Print("\r\033[K")
	if err != nil {
		return err
	}
	fmt.Println(sGood.Render("✓ ") + "Installed " + sAccent.Render(name) + sMuted.Render(" — switch with ") + sKey.Render(fmt.Sprintf("barista use %d", major)))
	if cur, _ := activeName(); cur == "" {
		if err := Use(name); err == nil {
			fmt.Println(sGood.Render("✓ ") + "No JDK was active, so it's in use now")
		}
	}
	return nil
}

func cmdRemove(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: barista remove <name>")
	}
	jdks, err := ScanJDKs()
	if err != nil {
		return err
	}
	j, err := FindJDK(jdks, strings.Join(args, " "))
	if err != nil {
		return err
	}
	fmt.Print(sBad.Render("? ") + "Delete " + sAccent.Render(j.Name) + "? " + sMuted.Render("[y/N] "))
	var ans string
	fmt.Scanln(&ans)
	if !strings.EqualFold(strings.TrimSpace(ans), "y") {
		fmt.Println(sMuted.Render("kept it"))
		return nil
	}
	if err := Remove(j.Name); err != nil {
		return err
	}
	fmt.Println(sGood.Render("✓ ") + "Removed " + j.Name)
	return nil
}

func cmdSetup() error {
	lines, err := SetupShell()
	for _, l := range lines {
		fmt.Println(sGood.Render("✓ ") + sText.Render(l))
	}
	if err != nil {
		return err
	}
	fmt.Println()
	fmt.Println(sMuted.Render("Open a new terminal (or log out and back in for GUI apps) — after that every switch is instant."))
	return nil
}
