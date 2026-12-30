// ЭТАП 1: Скачивает все EPG источники на диск в папку ./epg_sources/
// Запуск: ./epg_download_bin  (список источников берётся из sources.txt)
package main

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	downloadDir = "./epg_sources"
	httpTimeout = 30 * time.Second
)

// sourcesFile is a plain text file with one EPG URL per line ('#' starts a comment).
// Override the path with the EPG_SOURCES environment variable.
func loadSources() ([]string, error) {
	path := os.Getenv("EPG_SOURCES")
	if path == "" {
		path = "./sources.txt"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w (copy sources.example.txt to sources.txt)", path, err)
	}
	var list []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		list = append(list, line)
	}
	return list, nil
}

func urlToFilename(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "unknown.xml"
	}
	host := strings.NewReplacer(".", "_", ":", "_").Replace(u.Hostname())
	base := filepath.Base(u.Path)
	if base == "" || base == "." || base == "/" {
		base = host + ".xml"
	}
	return host + "__" + base
}

func dedupe(list []string) []string {
	seen := make(map[string]struct{}, len(list))
	out := make([]string, 0, len(list))
	for _, v := range list {
		if _, ok := seen[v]; !ok {
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	return out
}

func main() {
	fetchPlaylist()
	if err := os.MkdirAll(downloadDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "[!] cannot create %s: %v\n", downloadDir, err)
		os.Exit(1)
	}

	sources, err := loadSources()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[!] %v\n", err)
		os.Exit(1)
	}
	uniq := dedupe(sources)
	fmt.Printf("[+] %d sources to download → %s/\n", len(uniq), downloadDir)

	client := &http.Client{Timeout: httpTimeout}
	ok, fail := 0, 0

	for i, rawURL := range uniq {
		fname := urlToFilename(rawURL)
		outPath := filepath.Join(downloadDir, fname)

		if info, err := os.Stat(outPath); err == nil && info.Size() > 0 {
			fmt.Printf("  [%d/%d] SKIP (already exists): %s\n", i+1, len(uniq), fname)
			ok++
			continue
		}

		fmt.Printf("  [%d/%d] %s\n", i+1, len(uniq), rawURL)

		if err := downloadFile(client, rawURL, outPath); err != nil {
			fmt.Printf("    FAIL: %v\n", err)
			os.Remove(outPath)
			fail++
			continue
		}

		info, _ := os.Stat(outPath)
		sizeMB := float64(info.Size()) / 1024 / 1024
		fmt.Printf("    OK  %.1f MB  → %s\n", sizeMB, fname)
		ok++
	}

	fmt.Printf("\n[done] downloaded: %d, failed: %d\n", ok, fail)
	fmt.Println("[next] run: ./epg_match")
}

func downloadFile(client *http.Client, rawURL, outPath string) error {
	resp, err := client.Get(rawURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()

	buf := make([]byte, 1<<16)
	_, err = io.CopyBuffer(f, resp.Body, buf)
	return err
}
