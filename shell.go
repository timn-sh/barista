package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	markBegin = "# >>> barista (JDK switcher) >>>"
	markEnd   = "# <<< barista (JDK switcher) <<<"
)

// rootExpr renders the JDK root with $HOME kept symbolic when possible.
func rootExpr(homeVar string) string {
	home, _ := os.UserHomeDir()
	root := jdkRoot()
	if rel, err := filepath.Rel(home, root); err == nil && !strings.HasPrefix(rel, "..") {
		return homeVar + "/" + rel
	}
	return root
}

type shellTarget struct {
	Label   string
	Path    string
	Content string // full block to write
	Whole   bool   // file is owned entirely by barista
}

func shellTargets() []shellTarget {
	home, _ := os.UserHomeDir()
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		cfg = filepath.Join(home, ".config")
	}
	java := rootExpr("$HOME") + "/" + UsedName
	block := func(body string) string { return markBegin + "\n" + body + markEnd + "\n" }
	posix := block(fmt.Sprintf(`export JAVA_HOME="%s"
case ":$PATH:" in *":$JAVA_HOME/bin:"*) ;; *) export PATH="$JAVA_HOME/bin:$PATH" ;; esac
`, java))

	var ts []shellTarget
	add := func(label, path, content string, whole bool) {
		ts = append(ts, shellTarget{label, path, content, whole})
	}

	// POSIX login shells (sh, dash, ksh, bash without .bash_profile) and many display managers
	add("sh / login", filepath.Join(home, ".profile"), posix, false)

	if installed("zsh") || exists(filepath.Join(home, ".zshrc")) {
		zdot := zshDir(home)
		// .zshenv is read by every zsh, scripts included; .zshrc re-applies it after
		// /etc/zprofile, which on some distros resets PATH for login shells
		add("zsh", filepath.Join(zdot, ".zshrc"), posix, false)
		add("zsh (scripts)", filepath.Join(zdot, ".zshenv"), posix, false)
	}

	if installed("bash") || exists(filepath.Join(home, ".bashrc")) {
		add("bash", filepath.Join(home, ".bashrc"), posix, false)
		// login bash reads .bash_profile instead of .profile; cover it unless it already chains to one of ours
		bp := filepath.Join(home, ".bash_profile")
		if b, err := os.ReadFile(bp); err == nil && !strings.Contains(string(b), ".bashrc") && !strings.Contains(string(b), ".profile") {
			add("bash (login)", bp, posix, false)
		}
	}

	if installed("fish") || exists(filepath.Join(cfg, "fish")) {
		add("fish", filepath.Join(cfg, "fish", "conf.d", "barista.fish"), block(fmt.Sprintf(`set -gx JAVA_HOME "%s"
contains -- $JAVA_HOME/bin $PATH; or set -gx PATH $JAVA_HOME/bin $PATH
`, java)), true)
	}

	if installed("nu") || exists(filepath.Join(cfg, "nushell")) {
		// files in autoload/ are sourced automatically (nushell 0.101+)
		nuHome := fmt.Sprintf("%q", jdkRoot()+"/"+UsedName)
		if r := rootExpr("$HOME"); strings.HasPrefix(r, "$HOME/") {
			nuHome = fmt.Sprintf("($env.HOME | path join %q %q)", strings.TrimPrefix(r, "$HOME/"), UsedName)
		}
		add("nushell", filepath.Join(cfg, "nushell", "autoload", "barista.nu"), block(fmt.Sprintf(`$env.JAVA_HOME = %s
$env.PATH = ($env.PATH | split row (char esep) | prepend ($env.JAVA_HOME | path join "bin") | uniq)
`, nuHome)), true)
	}

	tcshrc, cshrc := filepath.Join(home, ".tcshrc"), filepath.Join(home, ".cshrc")
	if installed("tcsh") || installed("csh") || exists(tcshrc) || exists(cshrc) {
		// tcsh reads .tcshrc if present, otherwise .cshrc (which plain csh also reads)
		rc := cshrc
		if exists(tcshrc) || (!exists(cshrc) && installed("tcsh")) {
			rc = tcshrc
		}
		add("tcsh / csh", rc, block(fmt.Sprintf(`setenv JAVA_HOME "%s"
if ( ":${PATH}:" !~ *:${JAVA_HOME}/bin:* ) setenv PATH "${JAVA_HOME}/bin:${PATH}"
`, java)), false)
	}

	// systemd user session: makes GUI apps (IDEs, launchers) see the JDK too
	if exists("/run/systemd/system") {
		r := rootExpr("${HOME}") + "/" + UsedName
		add("desktop session", filepath.Join(cfg, "environment.d", "50-barista.conf"),
			block(fmt.Sprintf("JAVA_HOME=%s\nPATH=%s/bin:${PATH}\n", r, r)), true)
	}
	return ts
}

// installed reports whether a shell is on PATH or is the user's login shell.
func installed(name string) bool {
	if filepath.Base(os.Getenv("SHELL")) == name {
		return true
	}
	_, err := exec.LookPath(name)
	return err == nil
}

// zshDir finds where zsh reads its dotfiles: $ZDOTDIR is often set inside ~/.zshenv,
// so when it isn't exported we ask zsh itself.
func zshDir(home string) string {
	if d := os.Getenv("ZDOTDIR"); d != "" {
		return d
	}
	if _, err := exec.LookPath("zsh"); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "zsh", "-c", `print -rn -- "${ZDOTDIR:-$HOME}"`).Output()
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if d := strings.TrimSpace(lines[len(lines)-1]); err == nil && filepath.IsAbs(d) {
			return d
		}
	}
	return home
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func hasBlock(path string) bool {
	b, err := os.ReadFile(path)
	return err == nil && strings.Contains(string(b), markBegin)
}

// ShellReady reports whether the user's login shell has the integration installed.
func ShellReady() bool {
	ts := shellTargets()
	shell := filepath.Base(os.Getenv("SHELL"))
	if shell == "dash" || shell == "ksh" || shell == "mksh" {
		shell = "sh"
	}
	for _, t := range ts {
		if strings.SplitN(t.Label, " ", 2)[0] == shell || (shell == "nu" && t.Label == "nushell") || (shell == "csh" && t.Label == "tcsh / csh") {
			return hasBlock(t.Path)
		}
	}
	for _, t := range ts {
		if !hasBlock(t.Path) {
			return false
		}
	}
	return len(ts) > 0
}

// SetupShell installs (or refreshes) the integration. Returns human-readable results.
func SetupShell() ([]string, error) {
	var done []string
	for _, t := range shellTargets() {
		if err := writeBlock(t); err != nil {
			return done, fmt.Errorf("%s: %w", t.Path, err)
		}
		done = append(done, fmt.Sprintf("%-16s %s", t.Label, tildify(t.Path)))
	}
	return done, nil
}

func writeBlock(t shellTarget) error {
	if err := os.MkdirAll(filepath.Dir(t.Path), 0o755); err != nil {
		return err
	}
	if t.Whole {
		return os.WriteFile(t.Path, []byte(t.Content), 0o644)
	}
	old, _ := os.ReadFile(t.Path)
	s := string(old)
	if i := strings.Index(s, markBegin); i >= 0 {
		if j := strings.Index(s[i:], markEnd); j >= 0 {
			end := i + j + len(markEnd)
			if end < len(s) && s[end] == '\n' {
				end++
			}
			s = s[:i] + t.Content + s[end:]
			return os.WriteFile(t.Path, []byte(s), 0o644)
		}
	}
	if s != "" && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	if s != "" {
		s += "\n"
	}
	return os.WriteFile(t.Path, []byte(s+t.Content), 0o644)
}

func tildify(p string) string {
	home, _ := os.UserHomeDir()
	if strings.HasPrefix(p, home+"/") {
		return "~" + p[len(home):]
	}
	return p
}
