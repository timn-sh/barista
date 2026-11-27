package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"runtime"
	"sort"
	"strings"
	"time"
)

const foojayAPI = "https://api.foojay.io/disco/v3.0"

// Distribution is a JDK vendor build offered for download.
type Distribution struct {
	ID    string // foojay id
	Short string // used in directory names
	Name  string
	Blurb string
}

var distributions = []Distribution{
	{"temurin", "temurin", "Eclipse Temurin", "the community default · Adoptium"},
	{"corretto", "corretto", "Amazon Corretto", "Amazon's long-term supported build"},
	{"zulu", "zulu", "Azul Zulu", "widest range of versions, back to 6"},
	{"liberica", "liberica", "BellSoft Liberica", "lean builds, optional JavaFX"},
	{"microsoft", "microsoft", "Microsoft OpenJDK", "LTS releases only"},
	{"sap_machine", "sapmachine", "SapMachine", "SAP's OpenJDK build"},
	{"semeru", "semeru", "IBM Semeru", "OpenJ9 VM · low memory footprint"},
	{"graalvm_community", "graalvm", "GraalVM Community", "polyglot + native-image"},
	{"oracle_open_jdk", "openjdk", "Oracle OpenJDK", "reference builds from jdk.java.net"},
}

func distByID(id string) (Distribution, bool) {
	id = strings.ToLower(id)
	for _, d := range distributions {
		if d.ID == id || d.Short == id {
			return d, true
		}
	}
	return Distribution{}, false
}

// Package is one downloadable JDK build.
type Package struct {
	ID          string `json:"id"`
	Major       int    `json:"major_version"`
	JavaVersion string `json:"java_version"`
	DistVersion string `json:"distribution_version"`
	Distro      string `json:"distribution"`
	Filename    string `json:"filename"`
	Size        int64  `json:"size"`
	Term        string `json:"term_of_support"`
	JavaFX      bool   `json:"javafx_bundled"`
	Direct      bool   `json:"directly_downloadable"`
}

// Version returns the clean version without build metadata.
func (p Package) Version() string {
	v, _ := normalizeVersion(p.JavaVersion)
	return v
}

func (p Package) LTS() bool { return strings.EqualFold(p.Term, "lts") }

// DirName is the directory the package installs into, e.g. "temurin-21.0.13.1".
func (p Package) DirName() string {
	short := p.Distro
	if d, ok := distByID(p.Distro); ok {
		short = d.Short
	}
	return short + "-" + p.Version()
}

type pkgInfo struct {
	URL          string `json:"direct_download_uri"`
	Checksum     string `json:"checksum"`
	ChecksumType string `json:"checksum_type"`
}

var httpClient = &http.Client{Timeout: 30 * time.Second}

func foojayArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "arm64":
		return "aarch64"
	case "386":
		return "x86"
	}
	return runtime.GOARCH
}

func getJSON(ctx context.Context, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "barista-jdk-manager")
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("foojay API: %s", resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

// FetchPackages returns the latest GA build per major version for a distribution.
func FetchPackages(ctx context.Context, dist string) ([]Package, error) {
	q := url.Values{
		"distribution":     {dist},
		"architecture":     {foojayArch()},
		"archive_type":     {"tar.gz"},
		"package_type":     {"jdk"},
		"operating_system": {runtime.GOOS},
		"latest":           {"available"},
		"release_status":   {"ga"},
		"lib_c_type":       {"glibc"},
	}
	var res struct {
		Result []Package `json:"result"`
	}
	if err := getJSON(ctx, foojayAPI+"/packages?"+q.Encode(), &res); err != nil {
		return nil, err
	}
	best := map[int]Package{}
	for _, p := range res.Result {
		if p.JavaFX || !p.Direct {
			continue
		}
		cur, ok := best[p.Major]
		if !ok || compareVersions(p.JavaVersion, cur.JavaVersion) > 0 {
			best[p.Major] = p
		}
	}
	out := make([]Package, 0, len(best))
	for _, p := range best {
		out = append(out, p)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Major > out[b].Major })
	if len(out) == 0 {
		return nil, fmt.Errorf("no %s builds found for %s/%s", dist, runtime.GOOS, foojayArch())
	}
	return out, nil
}

func fetchPkgInfo(ctx context.Context, id string) (pkgInfo, error) {
	var res struct {
		Result []pkgInfo `json:"result"`
	}
	if err := getJSON(ctx, foojayAPI+"/ids/"+url.PathEscape(id), &res); err != nil {
		return pkgInfo{}, err
	}
	if len(res.Result) == 0 || res.Result[0].URL == "" {
		return pkgInfo{}, fmt.Errorf("no download link for package %s", id)
	}
	return res.Result[0], nil
}
