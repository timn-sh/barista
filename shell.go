package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
	posix := fmt.Sprintf(`%s
export JAVA_HOME="%s/%s"
case ":$PATH:" in *":$JAVA_HOME/bin:"*) ;; *) export PATH="$JAVA_HOME/bin:$PATH" ;; esac
%s
`, markBegin, rootExpr("$HOME"), UsedName, markEnd)

	var ts []shellTarget
	shell := filepath.Base(os.Getenv("SHELL"))
	zshrc := filepath.Join(home, ".zshrc")
	if shell == "zsh" || exists(zshrc) {
		ts = append(ts, shellTarget{"zsh", zshrc, posix, false})
	}
	bashrc := filepath.Join(home, ".bashrc")
	if shell == "bash" || exists(bashrc) {
		ts = append(ts, shellTarget{"bash", bashrc, posix, false})
	}
	if shell == "fish" || exists(filepath.Join(cfg, "fish")) {
		ts = append(ts, shellTarget{"fish", filepath.Join(cfg, "fish", "conf.d", "barista.fish"), fmt.Sprintf(`%s
set -gx JAVA_HOME "%s/%s"
contains -- $JAVA_HOME/bin $PATH; or set -gx PATH $JAVA_HOME/bin $PATH
%s
`, markBegin, rootExpr("$HOME"), UsedName, markEnd), true})
	}
	// systemd user session: makes GUI apps (IDEs, launchers) see the JDK too
	if exists("/run/systemd/system") {
		r := rootExpr("${HOME}")
		ts = append(ts, shellTarget{"desktop session", filepath.Join(cfg, "environment.d", "50-barista.conf"), fmt.Sprintf(`%s
JAVA_HOME=%s/%s
PATH=%s/%s/bin:${PATH}
%s
`, markBegin, r, UsedName, r, UsedName, markEnd), true})
	}
	return ts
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
	for _, t := range ts {
		if t.Label == shell {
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
