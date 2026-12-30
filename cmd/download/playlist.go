package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// fetchPlaylist downloads the master playlist into ./playlist.m3u8 before the EPG
// sources are fetched, so the matcher always works with the current channel list.
//
// The URL comes from EPG_PLAYLIST_URL or from the first line of ./playlist_url.txt
// (that file is git-ignored: the URL usually contains a token). When neither is set
// the step is skipped and the local playlist.m3u8 is used as is.
//
// Safety: the new file replaces the old one only if it looks like a real playlist
// (starts with #EXTM3U, has #EXTINF lines) and did not shrink by more than half;
// otherwise the old playlist is kept and a warning is printed.
func fetchPlaylist() {
	const dst = "./playlist.m3u8"
	url := strings.TrimSpace(os.Getenv("EPG_PLAYLIST_URL"))
	if url == "" {
		if b, err := os.ReadFile("./playlist_url.txt"); err == nil {
			for _, l := range strings.Split(string(b), "\n") {
				l = strings.TrimSpace(l)
				if l != "" && !strings.HasPrefix(l, "#") {
					url = l
					break
				}
			}
		}
	}
	if url == "" {
		return
	}

	fmt.Println("[+] downloading playlist")
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		fmt.Printf("    [!] playlist download failed: %v (keeping the old playlist)\n", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Printf("    [!] playlist: HTTP %d (keeping the old playlist)\n", resp.StatusCode)
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 200<<20))
	if err != nil {
		fmt.Printf("    [!] playlist read failed: %v (keeping the old playlist)\n", err)
		return
	}
	text := strings.TrimPrefix(string(data), "\ufeff")
	if !strings.HasPrefix(strings.TrimSpace(text), "#EXTM3U") {
		fmt.Println("    [!] playlist does not start with #EXTM3U (keeping the old playlist)")
		return
	}
	n := strings.Count(text, "#EXTINF")
	if n == 0 {
		fmt.Println("    [!] playlist has no #EXTINF entries (keeping the old playlist)")
		return
	}
	if old, err := os.ReadFile(dst); err == nil {
		if on := strings.Count(string(old), "#EXTINF"); on > 0 && n*2 < on {
			fmt.Printf("    [!] new playlist has %d channels, old one %d: looks truncated (keeping the old playlist)\n", n, on)
			return
		}
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
		fmt.Printf("    [!] cannot write playlist: %v\n", err)
		return
	}
	if err := os.Rename(tmp, dst); err != nil {
		fmt.Printf("    [!] cannot replace playlist: %v\n", err)
		os.Remove(tmp)
		return
	}
	fmt.Printf("    OK  %d channels → %s\n", n, dst)
}
