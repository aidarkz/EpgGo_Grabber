// ЭТАП 3: Извлечение каналов и программ, сборка final_epg.xml.gz
//
// Для каждого канала плейлиста берётся ОДИН лучший источник (кандидаты из
// matched.json отсортированы по оценке). Если у лучшего нет программ — берётся
// следующий. Расписания разных источников никогда не смешиваются.
//
// Запуск: ./epg_extract_bin
package main

import (
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"epg/internal/xmlscan"
)

// outputGZ is where the final EPG is written (override: EPG_OUT).
var outputGZ = envOr("EPG_OUT", "/var/www/html/final_epg.xml.gz")

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

const (
	downloadDir = "./epg_sources"
	matchedFile = "./matched.json"
	reportFile  = "./no_epg_report.tsv"
	choiceFile  = "./epg_choice.tsv"
)

// Cand mirrors the candidate structure written by epg_match.
type Cand struct {
	EPGID    string `json:"epg_id"`
	File     string `json:"file"`
	Score    int    `json:"score"`
	Exact    bool   `json:"exact"`
	Override bool   `json:"override"`
}

// Stats tracks what was written for each playlist channel.
type Stats struct {
	Count map[string]int            // canonical key -> programmes written
	From  map[string]map[string]int // canonical key -> "file:epg_id" -> programmes
	First map[string]string         // canonical key -> first start attribute seen
}

// parseStart parses an XMLTV start attribute ("20260601003000 +0300"; a missing
// offset is read as UTC).
func parseStart(start string) (time.Time, bool) {
	for _, layout := range []string{"20060102150405 -0700", "20060102150405"} {
		if t, err := time.Parse(layout, start); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// startKey turns a start into a UTC unix time so the same slot from two
// sources with different offsets is recognised as one.
func startKey(start string) string {
	if t, ok := parseStart(start); ok {
		return strconv.FormatInt(t.Unix(), 10)
	}
	return start
}

// progCounts is how much schedule a source has for one channel.
type progCounts struct{ fresh, total int }

// countProgrammes counts programmes per wanted EPG channel in one file.
// fresh = starting after cutoff, i.e. still useful to a player.
func countProgrammes(fpath string, ids map[string]struct{}, cutoff time.Time) map[string]progCounts {
	out := make(map[string]progCounts)
	r, closer, err := xmlscan.OpenReader(fpath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "    [!] open error: %v\n", err)
		return out
	}
	defer closer()
	sc := xmlscan.ScanLines(r)
	for sc.Scan() {
		line := sc.Text()
		if !strings.Contains(line, "<programme") && !strings.Contains(line, "<PROGRAMME") {
			continue
		}
		epg := xmlscan.ExtractAttr(xmlscan.ReProgChannel, line)
		if _, ok := ids[epg]; !ok {
			continue
		}
		pc := out[epg]
		pc.total++
		if t, ok := parseStart(xmlscan.ExtractAttr(xmlscan.ReProgStart, line)); ok && t.After(cutoff) {
			pc.fresh++
		}
		out[epg] = pc
	}
	return out
}

// MatchedOutput mirrors the JSON structure from epg_match.
type MatchedOutput struct {
	Candidates map[string][]Cand `json:"candidates"`
	IDToName   map[string]string `json:"id_to_name"`
	Missing    []string          `json:"missing"`
}

// progHash returns a uint64 hash of "epgID|start|title".
// In Go we use FNV-1a 64-bit — fast, no external deps, 8 bytes per entry.
func progHash(epgID, start, title string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(epgID))
	h.Write([]byte("|"))
	h.Write([]byte(start))
	h.Write([]byte("|"))
	h.Write([]byte(title))
	// Mix in a second hash to reduce collision probability
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], h.Sum64())
	h2 := fnv.New64a()
	h2.Write(buf[:])
	return h.Sum64() ^ (h2.Sum64() << 32)
}

var (
	reChanIDAttr   = regexp.MustCompile(`(?i)(<channel\b[^>]*\bid=")[^"]*(")`)
	reProgChanAttr = regexp.MustCompile(`(?i)(<programme\b[^>]*\bchannel=")[^"]*(")`)
)

// replaceAttr rewrites the id/channel attribute of the opening tag to the
// playlist key, so the player finds programmes by its own tvg-id.
func replaceAttr(re *regexp.Regexp, block, value string) string {
	esc := xmlEscape(value)
	done := false
	return re.ReplaceAllStringFunc(block, func(m string) string {
		if done {
			return m
		}
		done = true
		sub := re.FindStringSubmatch(m)
		return sub[1] + esc + sub[2]
	})
}

func xmlEscape(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	s = strings.ReplaceAll(s, `"`, "&quot;")
	return s
}

func main() {
	if _, err := os.Stat(matchedFile); err != nil {
		fmt.Fprintf(os.Stderr, "[!] %s not found. Run ./epg_match_bin first.\n", matchedFile)
		os.Exit(1)
	}

	fmt.Printf("[+] loading %s...\n", matchedFile)
	raw, err := os.ReadFile(matchedFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[!] %v\n", err)
		os.Exit(1)
	}
	var data MatchedOutput
	if err := json.Unmarshal(raw, &data); err != nil {
		fmt.Fprintf(os.Stderr, "[!] %v\n", err)
		os.Exit(1)
	}
	raw = nil
	fmt.Printf("    %d channels with candidates, %d without\n", len(data.Candidates), len(data.Missing))

	tmpFile, err := os.CreateTemp("", "epg_build_*.xml")
	if err != nil {
		fmt.Fprintf(os.Stderr, "[!] %v\n", err)
		os.Exit(1)
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	tmpFile.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n<tv>\n")

	writtenChannels := make(map[string]struct{}) // canonical keys that have a <channel>
	st := &Stats{
		Count: make(map[string]int),
		From:  make(map[string]map[string]int),
		First: make(map[string]string),
	}
	seenProgs := make(map[uint64]struct{}, 1<<20)
	totalProg := 0

	// runFiles streams the given files and writes the wanted channels/programmes.
	runFiles := func(label string, fileWanted map[string]map[string][]string, pending int) {
		if pending == 0 {
			return
		}
		var files []string
		for f := range fileWanted {
			files = append(files, f)
		}
		sort.Strings(files)
		fmt.Printf("\n== %s: %d channels, %d files ==\n", label, pending, len(files))

		for i, fname := range files {
			fpath := filepath.Join(downloadDir, fname)
			info, err := os.Stat(fpath)
			if err != nil {
				fmt.Printf("  [%d/%d] MISSING: %s\n", i+1, len(files), fname)
				continue
			}
			wanted := fileWanted[fname]
			fmt.Printf("  [%d/%d] %s  (%.1f MB, %d ch wanted)",
				i+1, len(files), fname, float64(info.Size())/1024/1024, len(wanted))

			newCh, newProg, skipProg := extractFile(fpath, fname, wanted, writtenChannels, st, seenProgs, tmpFile)
			totalProg += newProg
			fmt.Printf("  → +%d ch, +%d prog (skip %d dupes) | total prog: %d\n",
				newCh, newProg, skipProg, totalProg)
		}
	}
	addWanted := func(fw map[string]map[string][]string, c Cand, canon string) {
		if fw[c.File] == nil {
			fw[c.File] = make(map[string][]string)
		}
		fw[c.File][c.EPGID] = append(fw[c.File][c.EPGID], canon)
	}

	// pickBest measures how much schedule each candidate source has (upcoming
	// programmes) and writes the best one per channel.
	pickBest := func(label string, pendingCanon map[string][]Cand) {
		if len(pendingCanon) == 0 {
			return
		}
		cutoff := time.Now().Add(-6 * time.Hour)
		type key struct{ file, epg string }
		need := make(map[string]map[string]struct{})
		for _, list := range pendingCanon {
			for _, c := range list {
				if need[c.File] == nil {
					need[c.File] = make(map[string]struct{})
				}
				need[c.File][c.EPGID] = struct{}{}
			}
		}
		var files []string
		for f := range need {
			files = append(files, f)
		}
		sort.Strings(files)
		fmt.Printf("\n== %s: measuring coverage, %d channels, %d files ==\n", label, len(pendingCanon), len(files))
		counts := make(map[key]progCounts)
		for i, fname := range files {
			fpath := filepath.Join(downloadDir, fname)
			if _, err := os.Stat(fpath); err != nil {
				continue
			}
			fmt.Printf("  [%d/%d] %s\n", i+1, len(files), fname)
			for epg, pc := range countProgrammes(fpath, need[fname], cutoff) {
				counts[key{fname, epg}] = pc
			}
		}

		fw := make(map[string]map[string][]string)
		picked := 0
		for canon, list := range pendingCanon {
			bestIdx := -1
			var best progCounts
			for i, c := range list {
				pc := counts[key{c.File, c.EPGID}]
				if pc.total == 0 {
					continue
				}
				// candidates are sorted by match score, so ties keep the better match
				if bestIdx < 0 || pc.fresh > best.fresh || (pc.fresh == best.fresh && pc.total > best.total) {
					bestIdx, best = i, pc
				}
			}
			if bestIdx >= 0 {
				addWanted(fw, list[bestIdx], canon)
				picked++
			}
		}
		runFiles(label, fw, picked)
	}

	// Phase 0: manual bindings (name_aliases.txt "key => epg_id"). The id was looked
	// up in every source; the one with the best coverage wins. If none has
	// programmes the channel falls through to the automatic phases below.
	{
		pend := make(map[string][]Cand)
		for canon, list := range data.Candidates {
			var ov []Cand
			for _, c := range list {
				if c.Override {
					ov = append(ov, c)
				}
			}
			if len(ov) > 0 {
				pend[canon] = ov
			}
		}
		pickBest("manual bindings", pend)
	}

	// Phase 1: every exact tvg-id source, merged (slots deduplicated by UTC start).
	{
		fw := make(map[string]map[string][]string)
		pending := 0
		for canon, list := range data.Candidates {
			if st.Count[canon] > 0 {
				continue
			}
			has := false
			for _, c := range list {
				if c.Exact {
					addWanted(fw, c, canon)
					has = true
				}
			}
			if has {
				pending++
			}
		}
		runFiles("exact tvg-id sources", fw, pending)
	}

	// Phase 2: channels still without programmes get the fuzzy source with the
	// best coverage, not just the first one that has any.
	{
		pend := make(map[string][]Cand)
		for canon, list := range data.Candidates {
			if st.Count[canon] > 0 {
				continue
			}
			var fuzzy []Cand
			for _, c := range list {
				if !c.Exact && !c.Override {
					fuzzy = append(fuzzy, c)
				}
			}
			if len(fuzzy) > 0 {
				pend[canon] = fuzzy
			}
		}
		pickBest("best fuzzy source per channel", pend)
	}

	// Stubs for every playlist key that has no <channel> yet.
	stubKeys := make(map[string]struct{})
	for _, k := range data.Missing {
		stubKeys[k] = struct{}{}
	}
	for k := range data.Candidates {
		stubKeys[k] = struct{}{}
	}
	// Choice report: which source(s) every channel's programmes came from.
	var withKeys []string
	for k, n := range st.Count {
		if n > 0 {
			withKeys = append(withKeys, k)
		}
	}
	sort.Strings(withKeys)
	var cb strings.Builder
	cb.WriteString("key\tname\tprogrammes\tfirst_start\tsources (file:epg_id=count)\n")
	for _, k := range withKeys {
		var srcs []string
		for src, n := range st.From[k] {
			srcs = append(srcs, fmt.Sprintf("%s=%d", src, n))
		}
		sort.Strings(srcs)
		fmt.Fprintf(&cb, "%s\t%s\t%d\t%s\t%s\n", k, data.IDToName[k], st.Count[k], st.First[k], strings.Join(srcs, " | "))
	}
	if err := os.WriteFile(choiceFile, []byte(cb.String()), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "[!] choice report: %v\n", err)
	}

	// Report: why each playlist channel ended up without programmes.
	var noProg []string
	for k := range stubKeys {
		if st.Count[k] == 0 {
			noProg = append(noProg, k)
		}
	}
	sort.Strings(noProg)
	var rb strings.Builder
	rb.WriteString("key\tname\treason\tcandidates (file:epg_id(score))\n")
	noMatch, emptySrc := 0, 0
	for _, k := range noProg {
		list := data.Candidates[k]
		reason := "no match in any source"
		var tried []string
		if len(list) > 0 {
			reason = "matched, but the source has no programmes"
			emptySrc++
			for _, c := range list {
				tried = append(tried, fmt.Sprintf("%s:%s(%d)", c.File, c.EPGID, c.Score))
			}
		} else {
			noMatch++
		}
		fmt.Fprintf(&rb, "%s\t%s\t%s\t%s\n", k, data.IDToName[k], reason, strings.Join(tried, " | "))
	}
	if err := os.WriteFile(reportFile, []byte(rb.String()), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "[!] report: %v\n", err)
	} else {
		fmt.Printf("\n[report] %s: %d without programmes (%d not matched anywhere, %d matched but empty)\n",
			reportFile, len(noProg), noMatch, emptySrc)
	}

	var stubs []string
	for k := range stubKeys {
		if _, ok := writtenChannels[k]; !ok {
			stubs = append(stubs, k)
		}
	}
	sort.Strings(stubs)
	if len(stubs) > 0 {
		fmt.Printf("\n[i] writing %d stub channel entries...\n", len(stubs))
		for _, cid := range stubs {
			name := data.IDToName[cid]
			if name == "" {
				name = cid
			}
			fmt.Fprintf(tmpFile, `<channel id="%s"><display-name>%s</display-name></channel>`+"\n",
				xmlEscape(cid), xmlEscape(name))
		}
	}

	tmpFile.WriteString("</tv>\n")
	tmpFile.Close()

	fmt.Printf("\n[+] compressing → %s ...\n", outputGZ)
	if err := os.MkdirAll(filepath.Dir(outputGZ), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "[!] %v\n", err)
		os.Exit(1)
	}
	if err := compressGZ(tmpPath, outputGZ); err != nil {
		fmt.Fprintf(os.Stderr, "[!] compress: %v\n", err)
		os.Exit(1)
	}

	withProg := 0
	for _, n := range st.Count {
		if n > 0 {
			withProg++
		}
	}
	tmpInfo, _ := os.Stat(tmpPath)
	outInfo, _ := os.Stat(outputGZ)
	fmt.Printf("[OK] xml: %.1f MB → gz: %.1f MB\n",
		float64(tmpInfo.Size())/1024/1024, float64(outInfo.Size())/1024/1024)
	fmt.Printf("[OK] channels with programmes: %d, stub channels: %d, programmes: %d\n",
		withProg, len(stubs), totalProg)
	fmt.Printf("[OK] %s\n", outputGZ)
}

// extractFile does a single streaming pass over one EPG file.
// wanted maps an EPG channel id to the playlist keys it should be written as.
func extractFile(
	fpath, fname string,
	wanted map[string][]string,
	writtenChannels map[string]struct{},
	st *Stats,
	seenProgs map[uint64]struct{},
	out io.Writer,
) (newCh, newProg, skipProg int) {

	r, closer, err := xmlscan.OpenReader(fpath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "\n    [!] open error: %v\n", err)
		return
	}
	defer closer()

	sc := xmlscan.ScanLines(r)

	inBlock := false
	blockTag := ""
	var blockLines []string

	flush := func() {
		block := strings.Join(blockLines, "\n") + "\n"
		switch blockTag {
		case "channel":
			epgID := xmlscan.ExtractAttr(xmlscan.ReChannelID, block)
			for _, canon := range wanted[epgID] {
				if _, done := writtenChannels[canon]; done {
					continue
				}
				io.WriteString(out, replaceAttr(reChanIDAttr, block, canon))
				writtenChannels[canon] = struct{}{}
				newCh++
			}

		case "programme":
			epgID := xmlscan.ExtractAttr(xmlscan.ReProgChannel, block)
			canons := wanted[epgID]
			if len(canons) == 0 {
				return
			}
			start := xmlscan.ExtractAttr(xmlscan.ReProgStart, block)
			if !inWindow(start, block) {
				return
			}
			for _, canon := range canons {
				// one slot per channel and start instant, whichever source wrote it first
				h := progHash(canon, startKey(start), "")
				if _, seen := seenProgs[h]; seen {
					skipProg++
					continue
				}
				seenProgs[h] = struct{}{}
				io.WriteString(out, replaceAttr(reProgChanAttr, block, canon))
				if st.From[canon] == nil {
					st.From[canon] = make(map[string]int)
					st.First[canon] = start
				}
				st.From[canon][fname+":"+epgID]++
				st.Count[canon]++
				newProg++
			}
		}
	}

	for sc.Scan() {
		line := sc.Text()

		if !inBlock {
			if xmlscan.ReChanOpen.MatchString(line) {
				inBlock = true
				blockTag = "channel"
				blockLines = []string{line}
				if xmlscan.ReChanClose.MatchString(line) {
					flush()
					inBlock = false
					blockLines = nil
				}
			} else if xmlscan.ReProgOpen.MatchString(line) {
				inBlock = true
				blockTag = "programme"
				blockLines = []string{line}
				if xmlscan.ReProgClose.MatchString(line) {
					flush()
					inBlock = false
					blockLines = nil
				}
			}
		} else {
			blockLines = append(blockLines, line)
			if blockTag == "channel" && xmlscan.ReChanClose.MatchString(line) {
				flush()
				inBlock = false
				blockLines = nil
			} else if blockTag == "programme" && xmlscan.ReProgClose.MatchString(line) {
				flush()
				inBlock = false
				blockLines = nil
			}
		}
	}
	return
}

func compressGZ(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	gz, err := gzip.NewWriterLevel(out, gzip.BestSpeed) // level 1 — fast, still good ratio
	if err != nil {
		return err
	}
	defer gz.Close()

	buf := make([]byte, 1<<20) // 1 MB buffer
	_, err = io.CopyBuffer(gz, in, buf)
	return err
}
