// ЭТАП 2: Поиск совпадений EPG каналов с плейлистом.
// Сохраняет per-file результаты в ./epg_match/*.json, затем собирает matched.json
// Запуск: ./epg_match
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"epg/internal/normalize"
	"epg/internal/playlist"
	"epg/internal/xmlscan"
)

const (
	playlistFile = "playlist.m3u8"
	downloadDir  = "./epg_sources"
	matchDir     = "./epg_match"
	matchedFile  = "./matched.json"
	aliasFile    = "./name_aliases.txt"
)

// MatchInfo is stored per epg_id in the per-file JSON cache.
type MatchInfo struct {
	Canonical string `json:"canonical"`
	Score     int    `json:"score"`
	Exact     bool   `json:"exact"`
	Override  bool   `json:"override"`
}

// Cand is one possible source of programmes for a playlist channel.
type Cand struct {
	EPGID    string `json:"epg_id"`
	File     string `json:"file"`
	Score    int    `json:"score"`
	Exact    bool   `json:"exact"`
	Override bool   `json:"override"`
	Order    int    `json:"order"`
}

// MatchedOutput is the top-level matched.json structure.
// Candidates are sorted best-first; epg_extract takes the first one that
// actually has programmes, so a channel never mixes schedules from two sources.
type MatchedOutput struct {
	Candidates map[string][]Cand `json:"candidates"`
	IDToName   map[string]string `json:"id_to_name"`
	Missing    []string          `json:"missing"`
}

const maxCandidates = 4

func main() {
	if _, err := os.Stat(playlistFile); err != nil {
		fmt.Fprintf(os.Stderr, "[!] playlist not found: %s\n", playlistFile)
		os.Exit(1)
	}
	if _, err := os.Stat(downloadDir); err != nil {
		fmt.Fprintf(os.Stderr, "[!] %s/ not found. Run ./epg_download_bin first.\n", downloadDir)
		os.Exit(1)
	}
	if err := os.MkdirAll(matchDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "[!] cannot create %s: %v\n", matchDir, err)
		os.Exit(1)
	}

	aliases, overrides, err := loadAliasFile(aliasFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[!] %s: %v\n", aliasFile, err)
	}
	normalize.SetAliases(aliases)
	if len(aliases)+len(overrides) > 0 {
		fmt.Printf("[+] %s: %d name aliases, %d manual bindings\n", aliasFile, len(aliases), len(overrides))
	}

	fmt.Println("[+] parsing playlist...")
	pl, err := playlist.Parse(playlistFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[!] %v\n", err)
		os.Exit(1)
	}
	for _, k := range pl.SetOverrides(overrides) {
		fmt.Printf("[!] %s: key %q is not a tvg-id or tvg-name in the playlist\n", aliasFile, k)
	}
	allKeys := pl.AllKeys()
	fmt.Printf("    %d tvg-ids, %d tvg-names, %d normalized variants, %d with country\n",
		len(pl.TvgIDs), len(pl.TvgNames), len(pl.NormNames), len(pl.CanonCC))

	entries, err := os.ReadDir(downloadDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[!] %v\n", err)
		os.Exit(1)
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	fmt.Printf("[+] scanning %d EPG files...\n", len(files))

	for i, fname := range files {
		outJSON := filepath.Join(matchDir, fname+".json")
		if _, err := os.Stat(outJSON); err == nil {
			fmt.Printf("  [%d/%d] SKIP: %s\n", i+1, len(files), fname)
			continue
		}

		fpath := filepath.Join(downloadDir, fname)
		info, _ := os.Stat(fpath)
		cc := countryFromFile(fname)
		fmt.Printf("  [%d/%d] %s  (%.1f MB, country=%q)", i+1, len(files), fname,
			float64(info.Size())/1024/1024, cc)

		found := scanFile(fpath, pl, cc)

		data, _ := json.Marshal(found)
		if err := os.WriteFile(outJSON, data, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "\n    [!] write error: %v\n", err)
		}
		fmt.Printf("  → %d matches\n", len(found))

		found = nil
		runtime.GC()
	}

	// --- Merge per-file JSONs into ranked candidates ---
	fmt.Printf("\n[+] merging → %s ...\n", matchedFile)

	jsonEntries, err := os.ReadDir(matchDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[!] %v\n", err)
		os.Exit(1)
	}
	var jsonFiles []string
	for _, e := range jsonEntries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			jsonFiles = append(jsonFiles, e.Name())
		}
	}
	sort.Strings(jsonFiles)

	cands := make(map[string][]Cand)
	for order, jfname := range jsonFiles {
		srcEPG := strings.TrimSuffix(jfname, ".json")
		raw, err := os.ReadFile(filepath.Join(matchDir, jfname))
		if err != nil {
			fmt.Fprintf(os.Stderr, "  [!] %s: %v\n", jfname, err)
			continue
		}
		var found map[string][]MatchInfo
		if err := json.Unmarshal(raw, &found); err != nil {
			fmt.Fprintf(os.Stderr, "  [!] %s: %v\n", jfname, err)
			continue
		}
		for epgID, infos := range found {
			for _, info := range infos {
				cands[info.Canonical] = append(cands[info.Canonical],
					Cand{EPGID: epgID, File: srcEPG, Score: info.Score, Exact: info.Exact, Override: info.Override, Order: order})
			}
		}
		found = nil
		runtime.GC()
	}

	for id, canons := range pl.Overrides {
		for _, canon := range canons {
			found := false
			for _, c := range cands[canon] {
				if c.Override && c.EPGID == id {
					found = true
					break
				}
			}
			if !found {
				fmt.Printf("[!] manual binding %q => %q: id not found in any source\n", canon, id)
			}
		}
	}

	for canon, list := range cands {
		sort.Slice(list, func(i, j int) bool {
			if list[i].Score != list[j].Score {
				return list[i].Score > list[j].Score
			}
			if list[i].Order != list[j].Order {
				return list[i].Order < list[j].Order
			}
			return list[i].EPGID < list[j].EPGID
		})
		// Keep every exact-id source (they are merged by epg_extract) and only
		// the best few fuzzy ones.
		kept := list[:0]
		fuzzy := 0
		for _, c := range list {
			if c.Exact || c.Override {
				kept = append(kept, c)
			} else if fuzzy < maxCandidates {
				kept = append(kept, c)
				fuzzy++
			}
		}
		cands[canon] = kept
	}

	var missing []string
	for k := range allKeys {
		if _, ok := cands[k]; !ok {
			missing = append(missing, k)
		}
	}
	sort.Strings(missing)

	covered := 0
	for k := range allKeys {
		if _, ok := cands[k]; ok {
			covered++
		}
	}
	fmt.Printf("[=] playlist keys with a candidate: %d / %d\n", covered, len(allKeys))
	fmt.Printf("[=] no candidate in any source:     %d\n", len(missing))
	if len(missing) > 0 {
		fmt.Println("    first 30 without candidate:")
		for _, k := range missing[:min(30, len(missing))] {
			fmt.Printf("      %q\n", k)
		}
	}

	output := &MatchedOutput{Candidates: cands, IDToName: pl.IDToName, Missing: missing}
	outBytes, _ := json.Marshal(output)
	if err := os.WriteFile(matchedFile, outBytes, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "[!] write %s: %v\n", matchedFile, err)
		os.Exit(1)
	}
	fmt.Printf("\n[OK] saved → %s\n", matchedFile)
	fmt.Println("[next] run: ./epg_extract_bin")
}

// scanFile scans only <channel> blocks from one EPG file.
// Reads the whole file: channels may also appear after programmes.
func scanFile(fpath string, pl *playlist.Data, cc string) map[string][]MatchInfo {
	result := make(map[string][]MatchInfo)

	r, closer, err := xmlscan.OpenReader(fpath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "\n    [!] open error: %v\n", err)
		return result
	}
	defer closer()

	sc := xmlscan.ScanLines(r)

	inChannel := false
	var blockLines []string

	for sc.Scan() {
		line := sc.Text()

		// Do NOT stop at the first <programme>: not every generator puts all
		// channels first. Skip cheaply instead of running the regex on every line.
		if !inChannel && !strings.Contains(line, "<channel") && !strings.Contains(line, "<CHANNEL") {
			continue
		}

		if !inChannel {
			if xmlscan.ReChanOpen.MatchString(line) {
				inChannel = true
				blockLines = []string{line}
				if xmlscan.ReChanClose.MatchString(line) {
					processChannelBlock(strings.Join(blockLines, "\n"), pl, cc, result)
					inChannel = false
					blockLines = nil
				}
			}
		} else {
			blockLines = append(blockLines, line)
			if xmlscan.ReChanClose.MatchString(line) {
				processChannelBlock(strings.Join(blockLines, "\n"), pl, cc, result)
				inChannel = false
				blockLines = nil
			}
		}
	}
	return result
}

func processChannelBlock(block string, pl *playlist.Data, cc string, result map[string][]MatchInfo) {
	epgID := xmlscan.ExtractAttr(xmlscan.ReChannelID, block)
	if epgID == "" {
		return
	}
	dns := xmlscan.FindAll(xmlscan.ReDisplayName, block)
	for _, m := range pl.MatchChannel(epgID, dns, cc) {
		result[epgID] = append(result[epgID], MatchInfo{Canonical: m.Canonical, Score: m.Score, Exact: m.Exact, Override: m.Override})
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

var (
	reRipperCC = regexp.MustCompile(`epg_ripper_([A-Z]{2})(?:\d|_)`)
	reIptvEpCC = regexp.MustCompile(`epg-([a-z]{2})\.xml`)
)

// countryFromFile derives the country code from known per-country source names.
func countryFromFile(fname string) string {
	if m := reRipperCC.FindStringSubmatch(fname); m != nil {
		return m[1]
	}
	if m := reIptvEpCC.FindStringSubmatch(fname); m != nil {
		cc := strings.ToUpper(m[1])
		if cc == "GB" {
			cc = "UK"
		}
		return cc
	}
	return ""
}

// loadAliasFile reads name_aliases.txt. Two kinds of lines ('#' starts a comment):
//
//	from = to          name alias applied to playlist and source names
//	key  => id[, id]   bind a playlist channel (tvg-id, or tvg-name) to EPG channel
//	                   ids, searched in every source (epg.one ids are numbers)
//
// A missing file is fine.
func loadAliasFile(path string) (aliases map[string]string, overrides map[string][]string, err error) {
	aliases = make(map[string]string)
	overrides = make(map[string][]string)
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return aliases, overrides, nil
	}
	if err != nil {
		return aliases, overrides, err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if parts := strings.SplitN(line, "=>", 2); len(parts) == 2 {
			key := strings.TrimSpace(parts[0])
			for _, id := range strings.Split(parts[1], ",") {
				if id = strings.TrimSpace(id); id != "" && key != "" {
					overrides[key] = append(overrides[key], id)
				}
			}
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" {
			continue
		}
		aliases[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
	}
	return aliases, overrides, nil
}
