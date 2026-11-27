package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Phase of an installation.
type Phase int

const (
	PhaseResolve Phase = iota
	PhaseDownload
	PhaseVerify
	PhaseExtract
	PhaseDone
)

// Progress is reported while installing.
type Progress struct {
	Phase Phase
	Done  int64
	Total int64
}

// Install downloads, verifies and unpacks a package into the JDK root.
// It returns the directory name of the new JDK.
func Install(ctx context.Context, p Package, report func(Progress)) (string, error) {
	root := jdkRoot()
	name := p.DirName()
	dest := filepath.Join(root, name)
	if _, err := os.Stat(dest); err == nil {
		return name, fmt.Errorf("%s is already installed", name)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}

	report(Progress{Phase: PhaseResolve})
	info, err := fetchPkgInfo(ctx, p.ID)
	if err != nil {
		return "", err
	}

	work, err := os.MkdirTemp(root, tmpPrefix)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)

	archive := filepath.Join(work, "jdk.tar.gz")
	sum, err := download(ctx, info.URL, archive, p.Size, report)
	if err != nil {
		return "", err
	}

	report(Progress{Phase: PhaseVerify})
	if strings.EqualFold(info.ChecksumType, "sha256") && info.Checksum != "" {
		if !strings.EqualFold(sum, strings.TrimSpace(info.Checksum)) {
			return "", fmt.Errorf("checksum mismatch: archive is corrupted or tampered with")
		}
	}

	report(Progress{Phase: PhaseExtract})
	out := filepath.Join(work, "x")
	if err := extractTarGz(ctx, archive, out); err != nil {
		return "", fmt.Errorf("extract: %w", err)
	}
	home, err := findJavaHome(out)
	if err != nil {
		return "", err
	}
	if err := os.Rename(home, dest); err != nil {
		return "", err
	}
	report(Progress{Phase: PhaseDone})
	return name, nil
}

func download(ctx context.Context, url, dst string, size int64, report func(Progress)) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "barista-jdk-manager")
	client := &http.Client{} // no overall timeout: JDKs are big
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download failed: %s", resp.Status)
	}
	total := resp.ContentLength
	if total <= 0 {
		total = size
	}
	f, err := os.Create(dst)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	buf := make([]byte, 256*1024)
	var done, lastReport int64
	report(Progress{Phase: PhaseDownload, Total: total})
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := f.Write(buf[:n]); err != nil {
				return "", err
			}
			h.Write(buf[:n])
			done += int64(n)
			if done-lastReport > 512*1024 || rerr == io.EOF {
				lastReport = done
				report(Progress{Phase: PhaseDownload, Done: done, Total: total})
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return "", rerr
		}
	}
	return hex.EncodeToString(h.Sum(nil)), f.Close()
}

func extractTarGz(ctx context.Context, src, dst string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		target, err := safeJoin(dst, hdr.Name)
		if err != nil {
			return err
		}
		mode := os.FileMode(hdr.Mode).Perm()
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, mode|0o700); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode|0o600)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		case tar.TypeSymlink:
			// reject links that escape the archive
			resolved := filepath.Join(filepath.Dir(target), hdr.Linkname)
			if filepath.IsAbs(hdr.Linkname) || !strings.HasPrefix(resolved, dst+string(os.PathSeparator)) {
				return fmt.Errorf("unsafe symlink %s -> %s", hdr.Name, hdr.Linkname)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		case tar.TypeLink:
			old, err := safeJoin(dst, hdr.Linkname)
			if err != nil {
				return err
			}
			if err := os.Link(old, target); err != nil {
				return err
			}
		}
	}
}

func safeJoin(root, name string) (string, error) {
	p := filepath.Join(root, name)
	if p != root && !strings.HasPrefix(p, root+string(os.PathSeparator)) {
		return "", fmt.Errorf("unsafe path in archive: %s", name)
	}
	return p, nil
}

// findJavaHome locates the directory containing bin/java within an extracted archive.
func findJavaHome(root string) (string, error) {
	var found string
	errFound := errors.New("found")
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() && strings.Count(rel, string(os.PathSeparator)) > 3 {
			return filepath.SkipDir
		}
		if !d.IsDir() && d.Name() == "java" && filepath.Base(filepath.Dir(p)) == "bin" {
			home := filepath.Dir(filepath.Dir(p))
			if filepath.Base(home) == "jre" { // Java 8 ships jre/bin/java too
				return nil
			}
			found = home
			return errFound
		}
		return nil
	})
	if found != "" {
		return found, nil
	}
	if err != nil && !errors.Is(err, errFound) {
		return "", err
	}
	return "", fmt.Errorf("no bin/java found in archive")
}
