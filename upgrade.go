package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const repoSlug = "gabrielmsilva00/nv"

type ghRelease struct {
	TagName string    `json:"tag_name"`
	Assets  []ghAsset `json:"assets"`
}

type ghAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

func compareVersions(a, b string) int {
	pa := parseSemver(a)
	pb := parseSemver(b)
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1
		}
		if pa[i] > pb[i] {
			return 1
		}
	}
	return 0
}

func parseSemver(v string) [3]int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	var out [3]int
	for i := 0; i < 3 && i < len(parts); i++ {
		out[i], _ = strconv.Atoi(parts[i])
	}
	return out
}

func verifyChecksum(data []byte, filename, checksumsTxt string) error {
	sum := sha256.Sum256(data)
	actual := hex.EncodeToString(sum[:])
	for _, line := range strings.Split(checksumsTxt, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.TrimPrefix(fields[1], "*") == filename {
			if strings.EqualFold(fields[0], actual) {
				return nil
			}
			return fmt.Errorf("checksum mismatch for %s: expected %s, got %s", filename, fields[0], actual)
		}
	}
	return fmt.Errorf("checksum entry for %s not found in checksums.txt", filename)
}

func selfUpgrade(ctx context.Context, currentVersion string, out io.Writer) error {
	fmt.Fprintf(out, "Checking for updates (current: v%s)...\n", currentVersion)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", repoSlug), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "nv-updater")
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("failed to check latest release: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub API returned status %d", resp.StatusCode)
	}
	var rel ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return err
	}
	latest := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	if latest == "" {
		return fmt.Errorf("latest release has no version tag")
	}
	if compareVersions(currentVersion, latest) >= 0 {
		fmt.Fprintf(out, "Already on the latest version (v%s).\n", currentVersion)
		return nil
	}

	ext := "tar.gz"
	binName := "nv"
	if runtime.GOOS == "windows" {
		ext = "zip"
		binName = "nv.exe"
	}
	targetOS := runtime.GOOS
	if targetOS == "linux" && (os.Getenv("TERMUX_VERSION") != "" || strings.Contains(os.Getenv("PREFIX"), "com.termux")) && runtime.GOARCH == "arm64" {
		targetOS = "android"
	}
	candidates := []string{fmt.Sprintf("nv_%s_%s_%s.%s", latest, targetOS, runtime.GOARCH, ext)}
	if targetOS == "android" {
		candidates = append(candidates, fmt.Sprintf("nv_%s_linux_%s.%s", latest, runtime.GOARCH, ext))
	}
	var assetName, assetURL, checksumURL string
	for _, a := range rel.Assets {
		if a.Name == "checksums.txt" {
			checksumURL = a.BrowserDownloadURL
		}
	}
	for _, cand := range candidates {
		for _, a := range rel.Assets {
			if a.Name == cand {
				assetName = a.Name
				assetURL = a.BrowserDownloadURL
				break
			}
		}
		if assetURL != "" {
			break
		}
	}
	if assetURL == "" {
		return fmt.Errorf("release v%s does not provide asset %s", latest, candidates[0])
	}

	fmt.Fprintf(out, "Downloading nv v%s (%s)...\n", latest, assetName)
	archiveBytes, err := httpGetBytes(ctx, assetURL)
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	if checksumURL != "" {
		csBytes, err := httpGetBytes(ctx, checksumURL)
		if err != nil {
			return fmt.Errorf("failed to download checksums.txt: %w", err)
		}
		if err := verifyChecksum(archiveBytes, assetName, string(csBytes)); err != nil {
			return err
		}
		fmt.Fprintln(out, "Checksum verified (SHA-256).")
	}

	var binBytes []byte
	if ext == "zip" {
		binBytes, err = extractZipBinary(archiveBytes, binName)
	} else {
		binBytes, err = extractTarGzBinary(archiveBytes, binName)
	}
	if err != nil {
		return fmt.Errorf("failed to extract %s: %w", binName, err)
	}

	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("cannot locate current executable: %w", err)
	}
	exePath, _ = filepath.EvalSymlinks(exePath)

	tmp, err := os.CreateTemp(filepath.Dir(exePath), ".nv-upgrade-*")
	if err != nil {
		return fmt.Errorf("cannot write to %s: %w", filepath.Dir(exePath), err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(binBytes); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, exePath); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("failed to replace %s: %w", exePath, err)
	}
	fmt.Fprintf(out, "Upgraded nv v%s -> v%s (%s)\n", currentVersion, latest, exePath)
	return nil
}

func httpGetBytes(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "nv-updater")
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	return io.ReadAll(resp.Body)
}

func extractTarGzBinary(data []byte, target string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if filepath.Base(hdr.Name) == target && hdr.Typeflag == tar.TypeReg {
			return io.ReadAll(tr)
		}
	}
	return nil, fmt.Errorf("%s not found in tar.gz archive", target)
}

func extractZipBinary(data []byte, target string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if filepath.Base(f.Name) == target {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return io.ReadAll(rc)
		}
	}
	return nil, fmt.Errorf("%s not found in zip archive", target)
}
