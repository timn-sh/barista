package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeVersion(t *testing.T) {
	cases := []struct {
		in    string
		want  string
		major int
	}{
		{"1.8.0_514", "8.0.514", 8},
		{"21.0.13.1+2", "21.0.13.1", 21},
		{"25.0.5", "25.0.5", 25},
		{"17-ea", "17", 17},
	}
	for _, c := range cases {
		got, major := normalizeVersion(c.in)
		if got != c.want || major != c.major {
			t.Errorf("normalizeVersion(%q) = %q, %d; want %q, %d", c.in, got, major, c.want, c.major)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"21.0.13.1", "21.0.13", 1},
		{"8.0.514", "8.0.514", 0},
		{"17.0.9", "17.0.21", -1},
		{"25.0.5+10", "25.0.5+2", 1},
	}
	for _, c := range cases {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Errorf("compareVersions(%q, %q) = %d; want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestPackageDirName(t *testing.T) {
	p := Package{Distro: "sap_machine", JavaVersion: "21.0.13.1+2"}
	if got := p.DirName(); got != "sapmachine-21.0.13.1" {
		t.Errorf("DirName() = %q", got)
	}
}

// fakeJDK creates a minimal directory that barista recognises as a JDK.
func fakeJDK(t *testing.T, root, name, version, implementor string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "java"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	release := "IMPLEMENTOR=\"" + implementor + "\"\nJAVA_VERSION=\"" + version + "\"\n"
	if err := os.WriteFile(filepath.Join(dir, "release"), []byte(release), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanUseRemove(t *testing.T) {
	root := t.TempDir()
	t.Setenv("BARISTA_HOME", root)
	fakeJDK(t, root, "temurin-8.0.514", "1.8.0_514", "Eclipse Adoptium")
	fakeJDK(t, root, "corretto-21.0.13", "21.0.13", "Amazon.com Inc.")
	fakeJDK(t, root, "temurin-21.0.9", "21.0.9", "Eclipse Adoptium")
	_ = os.Mkdir(filepath.Join(root, "not-a-jdk"), 0o755)

	jdks, err := ScanJDKs()
	if err != nil {
		t.Fatal(err)
	}
	if len(jdks) != 3 {
		t.Fatalf("found %d JDKs, want 3", len(jdks))
	}
	if jdks[0].Name != "corretto-21.0.13" || jdks[0].Vendor != "Corretto" {
		t.Errorf("newest first expected, got %+v", jdks[0])
	}

	j, err := FindJDK(jdks, "8")
	if err != nil || j.Name != "temurin-8.0.514" {
		t.Fatalf("FindJDK(8) = %v, %v", j.Name, err)
	}
	if _, err := FindJDK(jdks, "temurin"); err == nil {
		t.Error("expected ambiguous match for 'temurin'")
	}
	if _, err := FindJDK(jdks, "11"); err == nil {
		t.Error("expected error for missing Java 11")
	}

	if err := Use("temurin-8.0.514"); err != nil {
		t.Fatal(err)
	}
	if err := Use("corretto-21.0.13"); err != nil {
		t.Fatal(err)
	}
	if active, _ := activeName(); active != "corretto-21.0.13" {
		t.Errorf("active = %q", active)
	}
	if _, err := os.Stat(filepath.Join(root, UsedName, "bin", "java")); err != nil {
		t.Errorf("used symlink does not resolve: %v", err)
	}

	if err := Remove("corretto-21.0.13"); err == nil {
		t.Error("removing the active JDK must fail")
	}
	if err := Remove("../etc"); err == nil {
		t.Error("path traversal in Remove must fail")
	}
	if err := Remove("temurin-8.0.514"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "temurin-8.0.514")); !os.IsNotExist(err) {
		t.Error("JDK directory still exists after Remove")
	}
}

func TestUseRefusesRealDirectory(t *testing.T) {
	root := t.TempDir()
	t.Setenv("BARISTA_HOME", root)
	fakeJDK(t, root, "temurin-21", "21", "Eclipse Adoptium")
	_ = os.Mkdir(filepath.Join(root, UsedName), 0o755)
	if err := Use("temurin-21"); err == nil {
		t.Error("Use must not replace a real 'used' directory")
	}
}

func writeTarGz(t *testing.T, path string, entries []tar.Header, body string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, h := range entries {
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(body))
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			_, _ = tw.Write([]byte(body))
		}
	}
	_ = tw.Close()
	_ = gz.Close()
}

func TestExtractAndFindJavaHome(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "jdk.tar.gz")
	writeTarGz(t, archive, []tar.Header{
		{Name: "jdk8u514-b01/", Typeflag: tar.TypeDir, Mode: 0o755},
		{Name: "jdk8u514-b01/bin/java", Typeflag: tar.TypeReg, Mode: 0o755},
		{Name: "jdk8u514-b01/jre/bin/java", Typeflag: tar.TypeReg, Mode: 0o755},
		{Name: "jdk8u514-b01/bin/jre-java", Typeflag: tar.TypeSymlink, Linkname: "../jre/bin/java"},
	}, "x")
	out := filepath.Join(dir, "x")
	if err := extractTarGz(context.Background(), archive, out); err != nil {
		t.Fatal(err)
	}
	home, err := findJavaHome(out)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(home) != "jdk8u514-b01" {
		t.Errorf("findJavaHome = %q, want the top-level JDK dir (not jre/)", home)
	}
}

func TestExtractRejectsUnsafeEntries(t *testing.T) {
	cases := map[string]tar.Header{
		"path traversal":  {Name: "../evil", Typeflag: tar.TypeReg, Mode: 0o644},
		"absolute link":   {Name: "jdk/link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
		"escaping link":   {Name: "jdk/link", Typeflag: tar.TypeSymlink, Linkname: "../../outside"},
		"hardlink escape": {Name: "jdk/hl", Typeflag: tar.TypeLink, Linkname: "../../outside"},
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			archive := filepath.Join(dir, "bad.tar.gz")
			writeTarGz(t, archive, []tar.Header{h}, "x")
			if err := extractTarGz(context.Background(), archive, filepath.Join(dir, "x")); err == nil {
				t.Error("expected extraction to fail")
			}
		})
	}
}

func TestWriteBlockIsIdempotent(t *testing.T) {
	rc := filepath.Join(t.TempDir(), ".zshrc")
	if err := os.WriteFile(rc, []byte("alias ll=ls"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := shellTarget{Label: "zsh", Path: rc, Content: markBegin + "\nexport X=1\n" + markEnd + "\n"}
	for i := 0; i < 3; i++ {
		if err := writeBlock(target); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(rc)
	s := string(b)
	if strings.Count(s, markBegin) != 1 || !strings.HasPrefix(s, "alias ll=ls\n") {
		t.Errorf("unexpected rc contents:\n%s", s)
	}
}

func TestShellTargetsCoverConfiguredShells(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BARISTA_HOME", filepath.Join(home, ".jdks"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("ZDOTDIR", filepath.Join(home, "zdot"))
	t.Setenv("SHELL", "/usr/bin/zsh")
	for _, d := range []string{".config/nushell", ".config/fish"} {
		_ = os.MkdirAll(filepath.Join(home, d), 0o755)
	}
	_ = os.WriteFile(filepath.Join(home, ".tcshrc"), nil, 0o644)

	paths := map[string]string{}
	for _, tg := range shellTargets() {
		paths[tg.Label] = strings.TrimPrefix(tg.Path, home+"/")
		if !strings.Contains(tg.Content, "used") || !strings.Contains(tg.Content, markEnd) {
			t.Errorf("%s: unexpected block:\n%s", tg.Label, tg.Content)
		}
	}
	want := map[string]string{
		"sh / login":    ".profile",
		"zsh":           "zdot/.zshrc",
		"zsh (scripts)": "zdot/.zshenv",
		"fish":          ".config/fish/conf.d/barista.fish",
		"nushell":       ".config/nushell/autoload/barista.nu",
		"tcsh / csh":    ".tcshrc",
	}
	for label, p := range want {
		if paths[label] != p {
			t.Errorf("%s: got %q, want %q", label, paths[label], p)
		}
	}
}
