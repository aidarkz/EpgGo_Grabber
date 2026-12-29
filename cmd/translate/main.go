// epg_translate: builds final_epgRU.xml.gz from final_epg.xml.gz by translating
// <title> and <sub-title> into Russian with the dictionaries in ./dict.
//
//      ./epg_translate_bin                       build the RU file
//      ./epg_translate_bin -t "Football EPL Game 38"   try one title
//      ./epg_translate_bin -f titles.txt         try many titles (one per line)
//
// Besides the output file it writes two review files:
//
//      translate_changed.tsv  what was translated (most frequent first): count, before, after
//      translate_unknown.tsv  Latin words left untranslated (most titles first):
//                             candidates for the dictionaries. Filtered: function
//                             words, words the dictionaries already know (they
//                             remain only inside segments blocked by some OTHER
//                             unknown word), keep-phrase words (protected brands /
//                             show names) and ALL-CAPS abbreviations ("NHL").
package main

import (
        "bufio"
        "compress/gzip"
        "flag"
        "fmt"
        "html"
        "io"
        "os"
        "regexp"
        "sort"
        "strings"
        "unicode"

        "epg/internal/translate"
)

var (
        reTitleTag = regexp.MustCompile(`(<(?:title|sub-title)\b([^>]*)>)([^<]*)(</(?:title|sub-title)>)`)
        reLang     = regexp.MustCompile(`lang="([^"]*)"`)
        reCyrTok   = regexp.MustCompile(`[А-Яа-яЁё][\p{L}\p{N}'’-]*`)
        reLatinTok = regexp.MustCompile(`[\p{Latin}\p{Greek}\p{Hebrew}][\p{L}\p{N}'’]*`) // Latin, Greek or Hebrew words
)

// stopwords are function words that would drown the report. Same list the
// translation engine uses, so "est", "auf", "ile" ... don't show up here as
// candidates when the engine already ignores them.
var stopwords = func() map[string]struct{} {
        m := make(map[string]struct{})
        for w := range translate.StopWords() {
                m[w] = struct{}{}
        }
        for _, w := range strings.Fields(`при към със или над под как защо като още има тази този това които която което след преди между всеки`) { // Bulgarian
                m[w] = struct{}{}
        }
        for _, w := range strings.Fields(`der die das und von mit den dem des ein eine les des une aux sur pour dans par del los las una por con que el la le du de en et`) {
                m[w] = struct{}{}
        }
        return m
}()

func xmlEscape(s string) string {
        s = strings.ReplaceAll(s, "&", "&amp;")
        s = strings.ReplaceAll(s, "<", "&lt;")
        return strings.ReplaceAll(s, ">", "&gt;")
}

type changed struct {
        before, after, lang string
        count               int
}

type unknown struct {
        titles  int
        example string
}

func main() {
        in := flag.String("in", envOr("EPG_OUT", "/var/www/html/final_epg.xml.gz"), "input EPG (.xml or .xml.gz)")
        out := flag.String("out", envOr("EPG_OUT_RU", "/var/www/html/final_epgRU.xml.gz"), "output EPG (.xml.gz)")
        dict := flag.String("dict", "./dict", "dictionary folder")
        text := flag.String("t", "", "translate one title and exit")
        file := flag.String("f", "", "translate titles from a file (one per line) and exit")
        lang := flag.String("lang", "", "language of -t / -f titles (en, de, ...; empty = try all)")
        flag.Parse()

        tr, err := translate.Load(*dict)
        if err != nil {
                fmt.Fprintf(os.Stderr, "[!] dictionaries: %v\n", err)
                os.Exit(1)
        }

        if *text != "" {
                fmt.Println(tr.Translate(*text, *lang))
                return
        }
        if *file != "" {
                f, err := os.Open(*file)
                if err != nil {
                        fmt.Fprintf(os.Stderr, "[!] %v\n", err)
                        os.Exit(1)
                }
                defer f.Close()
                sc := bufio.NewScanner(f)
                for sc.Scan() {
                        line := strings.TrimSpace(sc.Text())
                        if line == "" {
                                continue
                        }
                        fmt.Printf("%s\n  → %s\n", line, tr.Translate(line, *lang))
                }
                return
        }

        fmt.Printf("[+] %s\n", tr.Stats())

        fi, err := os.Open(*in)
        if err != nil {
                fmt.Fprintf(os.Stderr, "[!] %v\n", err)
                os.Exit(1)
        }
        defer fi.Close()
        var r io.Reader = fi
        if strings.HasSuffix(*in, ".gz") {
                gz, err := gzip.NewReader(fi)
                if err != nil {
                        fmt.Fprintf(os.Stderr, "[!] %v\n", err)
                        os.Exit(1)
                }
                defer gz.Close()
                r = gz
        }

        // write to a temp name and rename, so a half-written file is never published
        tmpOut := *out + ".tmp"
        fo, err := os.Create(tmpOut)
        if err != nil {
                fmt.Fprintf(os.Stderr, "[!] %v\n", err)
                os.Exit(1)
        }
        gw, _ := gzip.NewWriterLevel(fo, 6)
        bw := bufio.NewWriterSize(gw, 1<<20)

        memo := make(map[string]string)
        changes := make(map[string]*changed)
        unknowns := make(map[string]*unknown)
        var tags, translated, same, skipped int

        br := bufio.NewReaderSize(r, 1<<20)
        for {
                line, rerr := br.ReadString('\n')
                if line != "" {
                        if strings.Contains(line, "<title") || strings.Contains(line, "<sub-title") {
                                line = reTitleTag.ReplaceAllStringFunc(line, func(m string) string {
                                        sub := reTitleTag.FindStringSubmatch(m)
                                        open, attrs, raw, closeTag := sub[1], sub[2], sub[3], sub[4]
                                        l := ""
                                        if lm := reLang.FindStringSubmatch(attrs); lm != nil {
                                                l = lm[1]
                                        }
                                        tags++
                                        key := l + "\x00" + raw
                                        res, ok := memo[key]
                                        if !ok {
                                                plain := html.UnescapeString(raw)
                                                t := tr.Translate(plain, l)
                                                if t == plain {
                                                        res = raw
                                                } else {
                                                        res = xmlEscape(t)
                                                }
                                                memo[key] = res
                                        }
                                        // words still in Latin letters after translation: candidates for dict/
                                        uw := html.UnescapeString(res)
                                        if translate.CyrillicSource(l) {
                                                uw = html.UnescapeString(raw) // the Bulgarian words, not the Russian result
                                        }
                                        for _, w := range uniqueWords(tr, uw, titleIsAllCaps(uw), translate.CyrillicSource(l)) {
                                                u := unknowns[w]
                                                if u == nil {
                                                        u = &unknown{example: uw}
                                                        unknowns[w] = u
                                                }
                                                u.titles++
                                        }
                                        if res == raw {
                                                if reLatinTok.MatchString(raw) {
                                                        same++
                                                } else {
                                                        skipped++
                                                }
                                                return m
                                        }
                                        translated++
                                        ck := raw + "\x00" + res
                                        c := changes[ck]
                                        if c == nil {
                                                c = &changed{before: html.UnescapeString(raw), after: html.UnescapeString(res), lang: l}
                                                changes[ck] = c
                                        }
                                        c.count++
                                        return open + res + closeTag
                                })
                        }
                        bw.WriteString(line)
                }
                if rerr != nil {
                        break
                }
        }
        bw.Flush()
        gw.Close()
        fo.Close()
        if err := os.Rename(tmpOut, *out); err != nil {
                fmt.Fprintf(os.Stderr, "[!] rename: %v\n", err)
                os.Exit(1)
        }

        writeChanged(changes)
        writeUnknown(unknowns)

        fmt.Printf("[OK] %s\n", *out)
        fmt.Printf("[OK] title tags: %d  translated: %d  Latin but unchanged: %d  other scripts / Cyrillic: %d\n",
                tags, translated, same, skipped)
        fmt.Println("[OK] review: translate_changed.tsv (what changed), translate_unknown.tsv (words to add to dict/)")
}

// titleIsAllCaps reports whether the title is written in capitals (the per-word
// abbreviation filter would then hide every word and must not be applied).
func titleIsAllCaps(s string) bool {
        letters := 0
        for _, r := range s {
                if unicode.IsLetter(r) {
                        if unicode.IsLower(r) {
                                return false
                        }
                        if unicode.IsUpper(r) {
                                letters++
                        }
                }
        }
        return letters >= 2
}

// isAllCapsToken reports whether tok is written in capitals ("NHL", "ESPN"):
// a brand abbreviation, not a word the dictionaries could translate.
func isAllCapsToken(tok string) bool {
	letters := 0
	for _, r := range tok {
		if unicode.IsLetter(r) {
			letters++
			if unicode.IsLower(r) {
				return false
			}
		}
	}
	return letters >= 2
}

// capsLetters counts the letters of tok ("F1" -> 1, "ATP" -> 3).
func capsLetters(tok string) int {
	n := 0
	for _, r := range tok {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}

// uniqueWords returns the distinct lower-case Latin words (3+ letters) of a
// title that are real dictionary candidates. Filtered out: function words,
// words the dictionaries already know, words protected by keep-phrases and
// brand abbreviations. Digit-bearing tokens ("T20Is", "MW10") are codes.
func uniqueWords(tr *translate.Translator, s string, allCapsTitle bool, cyr bool) []string {
        seen := make(map[string]struct{})
        var out []string
        re := reLatinTok
        if cyr {
                re = reCyrTok // Bulgarian titles: the words to add are Cyrillic
        }
        for _, tok := range re.FindAllString(s, -1) {
                w := strings.ToLower(tok)
                if len([]rune(w)) < 3 {
                        continue
                }
                if _, stop := stopwords[w]; stop {
                        continue
                }
                if tr.KnownWord(w) || tr.KeepWord(w) {
                        continue // known or protected: not a dictionary candidate
                }
                if strings.ContainsAny(w, "0123456789") {
                        continue // "T20Is", "MW10" — a code, not a word
                }
                if isAllCapsToken(tok) {
                        // "NHL", "ESPN" — brand abbreviation. An all-caps title
                        // carries no per-word abbreviation signal ("NO GAME
                        // TODAY"), so there only short brand-like tokens
                        // ("ATP" in "ATP 250") are skipped.
                        if !allCapsTitle || capsLetters(tok) <= 5 {
                                continue
                        }
                }
                if _, ok := seen[w]; !ok {
                        seen[w] = struct{}{}
                        out = append(out, w)
                }
        }
        return out
}

func writeChanged(m map[string]*changed) {
        list := make([]*changed, 0, len(m))
        for _, c := range m {
                list = append(list, c)
        }
        sort.Slice(list, func(i, j int) bool {
                if list[i].count != list[j].count {
                        return list[i].count > list[j].count
                }
                return list[i].before < list[j].before
        })
        var b strings.Builder
        b.WriteString("count\tlang\tbefore\tafter\n")
        for i, c := range list {
                if i >= 3000 {
                        break
                }
                fmt.Fprintf(&b, "%d\t%s\t%s\t%s\n", c.count, c.lang, c.before, c.after)
        }
        os.WriteFile("translate_changed.tsv", []byte(b.String()), 0o644)
}

func writeUnknown(m map[string]*unknown) {
        type kv struct {
                w string
                u *unknown
        }
        list := make([]kv, 0, len(m))
        for w, u := range m {
                list = append(list, kv{w, u})
        }
        sort.Slice(list, func(i, j int) bool {
                if list[i].u.titles != list[j].u.titles {
                        return list[i].u.titles > list[j].u.titles
                }
                return list[i].w < list[j].w
        })
        var b strings.Builder
        b.WriteString("titles\tword\texample title\n")
        for i, e := range list {
                if i >= 3000 {
                        break
                }
                fmt.Fprintf(&b, "%d\t%s\t%s\n", e.u.titles, e.w, e.u.example)
        }
        os.WriteFile("translate_unknown.tsv", []byte(b.String()), 0o644)
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
