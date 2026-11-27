package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// UsedName is the symlink inside the JDK root that points at the active JDK.
const UsedName = "used"

// tmpPrefix marks barista's in-progress download/extract directories.
const tmpPrefix = ".barista-tmp-"

// JDK describes one installed JDK directory.
type JDK struct {
	Name        string // directory name, e.g. "temurin-21.0.13.1"
	Path        string
	Vendor      string // pretty vendor name, e.g. "Temurin"
	Version     string // full version, e.g. "21.0.13.1"
	Major       int
	Implementor string
	Active      bool
}

func jdkRoot() string {
	if r := os.Getenv("BARISTA_HOME"); r != "" {
		return r
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".jdks")
}

func usedPath() string { return filepath.Join(jdkRoot(), UsedName) }

// activeName returns the directory name the "used" symlink points at ("" if none).
func activeName() (string, error) {
	fi, err := os.Lstat(usedPath())
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		return "", fmt.Errorf("%s exists but is not a symlink — move it away so barista can manage it", usedPath())
	}
	target, err := os.Readlink(usedPath())
	if err != nil {
		return "", err
	}
	return filepath.Base(filepath.Clean(target)), nil
}

// ScanJDKs lists every JDK directory in the root, newest major first.
func ScanJDKs() ([]JDK, error) {
	root := jdkRoot()
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	active, _ := activeName()
	var out []JDK
	for _, e := range entries {
		name := e.Name()
		if name == UsedName || strings.HasPrefix(name, ".") || !e.IsDir() {
			continue
		}
		p := filepath.Join(root, name)
		if _, err := os.Stat(filepath.Join(p, "bin", "java")); err != nil {
			continue
		}
		j := readJDK(p)
		j.Active = name == active
		out = append(out, j)
	}
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].Major != out[b].Major {
			return out[a].Major > out[b].Major
		}
		if c := compareVersions(out[a].Version, out[b].Version); c != 0 {
			return c > 0
		}
		return out[a].Name < out[b].Name
	})
	return out, nil
}

func readJDK(path string) JDK {
	j := JDK{Name: filepath.Base(path), Path: path}
	props := readRelease(filepath.Join(path, "release"))
	j.Implementor = props["IMPLEMENTOR"]
	ver := props["JAVA_VERSION"]
	if ver == "" {
		// fall back to whatever digits the directory name carries
		ver = strings.TrimLeft(j.Name[strings.IndexAny(j.Name+"0", "0123456789"):], "-")
	}
	j.Version, j.Major = normalizeVersion(ver)
	j.Vendor = prettyVendor(j.Implementor, props["IMPLEMENTOR_VERSION"], j.Name)
	if iv := props["IMPLEMENTOR_VERSION"]; strings.Contains(strings.ToLower(iv), "graalvm") {
		j.Vendor = "GraalVM"
	}
	return j
}

func readRelease(path string) map[string]string {
	m := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return m
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		m[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
	}
	return m
}

// normalizeVersion turns "1.8.0_514" into ("8.0.514", 8) and "21.0.13" into ("21.0.13", 21).
func normalizeVersion(v string) (string, int) {
	v = strings.TrimSpace(v)
	if strings.HasPrefix(v, "1.") {
		v = strings.Replace(strings.TrimPrefix(v, "1."), "_", ".", 1)
	}
	if i := strings.IndexAny(v, "+-"); i >= 0 {
		v = v[:i]
	}
	head, _, _ := strings.Cut(v, ".")
	major, _ := strconv.Atoi(head)
	return v, major
}

func prettyVendor(implementor, implVersion, dir string) string {
	low := strings.ToLower(implementor + " " + implVersion)
	switch {
	case strings.Contains(low, "adoptium"), strings.Contains(low, "temurin"):
		return "Temurin"
	case strings.Contains(low, "corretto"), strings.Contains(low, "amazon"):
		return "Corretto"
	case strings.Contains(low, "azul"), strings.Contains(low, "zulu"):
		return "Zulu"
	case strings.Contains(low, "bellsoft"), strings.Contains(low, "liberica"):
		return "Liberica"
	case strings.Contains(low, "microsoft"):
		return "Microsoft"
	case strings.Contains(low, "sap"):
		return "SapMachine"
	case strings.Contains(low, "ibm"), strings.Contains(low, "semeru"), strings.Contains(low, "eclipse openj9"):
		return "Semeru"
	case strings.Contains(low, "graalvm"):
		return "GraalVM"
	case strings.Contains(low, "jetbrains"):
		return "JetBrains"
	case strings.Contains(low, "oracle"):
		return "OpenJDK"
	}
	if implementor != "" {
		return implementor
	}
	head, _, _ := strings.Cut(dir, "-")
	if head == "" {
		return "Unknown"
	}
	return strings.ToUpper(head[:1]) + head[1:]
}

// compareVersions compares dotted numeric versions: -1, 0, 1.
func compareVersions(a, b string) int {
	pa, pb := strings.FieldsFunc(a, isSep), strings.FieldsFunc(b, isSep)
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

func isSep(r rune) bool { return r == '.' || r == '_' || r == '+' || r == '-' }

// Use points the "used" symlink at the named JDK, atomically.
func Use(name string) error {
	if _, err := activeName(); err != nil {
		return err
	}
	target := filepath.Join(jdkRoot(), name)
	if _, err := os.Stat(filepath.Join(target, "bin", "java")); err != nil {
		return fmt.Errorf("%s does not look like a JDK", name)
	}
	tmp := filepath.Join(jdkRoot(), tmpPrefix+"link")
	_ = os.Remove(tmp)
	// relative target keeps the link valid if ~/.jdks is ever moved
	if err := os.Symlink(name, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, usedPath()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Remove deletes an installed JDK (never the active one).
func Remove(name string) error {
	if name == "" || name == UsedName || strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, ".") {
		return fmt.Errorf("invalid JDK name %q", name)
	}
	active, _ := activeName()
	if active == name {
		return fmt.Errorf("%s is in use — switch to another JDK first", name)
	}
	p := filepath.Join(jdkRoot(), name)
	if _, err := os.Stat(filepath.Join(p, "bin", "java")); err != nil {
		return fmt.Errorf("%s is not an installed JDK", name)
	}
	if err := os.RemoveAll(p); err != nil {
		return err
	}
	// IntelliJ keeps a sidecar metadata file next to JDKs it downloaded
	_ = os.Remove(filepath.Join(jdkRoot(), "."+name+".intellij"))
	return nil
}

// FindJDK resolves a user query: exact dir name, major version, or substring.
func FindJDK(jdks []JDK, q string) (JDK, error) {
	q = strings.TrimSpace(strings.ToLower(q))
	for _, j := range jdks {
		if strings.ToLower(j.Name) == q {
			return j, nil
		}
	}
	if major, err := strconv.Atoi(q); err == nil {
		for _, j := range jdks { // already sorted newest first
			if j.Major == major {
				return j, nil
			}
		}
		return JDK{}, fmt.Errorf("no Java %d installed — try: barista install %d", major, major)
	}
	var hits []JDK
	for _, j := range jdks {
		if strings.Contains(strings.ToLower(j.Name+" "+j.Vendor+" "+j.Version), q) {
			hits = append(hits, j)
		}
	}
	switch len(hits) {
	case 0:
		return JDK{}, fmt.Errorf("no installed JDK matches %q", q)
	case 1:
		return hits[0], nil
	}
	names := make([]string, len(hits))
	for i, h := range hits {
		names[i] = h.Name
	}
	return JDK{}, fmt.Errorf("%q is ambiguous: %s", q, strings.Join(names, ", "))
}
