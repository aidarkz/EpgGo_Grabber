// Package translate turns foreign EPG titles into Russian with editable text
// dictionaries. Only known words and phrases are translated; everything else
// (team names, tournaments, brands) is left untouched.
package translate

import (
        "fmt"
        "os"
        "path/filepath"
        "regexp"
        "sort"
        "strings"
        "unicode"
)

type rule struct {
        re   *regexp.Regexp
        repl string
}

// Translator holds the loaded dictionaries, regex rules and keep-list.
type Translator struct {
        rules   []rule
        keep    map[string]struct{}
        keepMax int
        dicts   map[string]map[string]string // "common" and two-letter language codes
        maxLen  int
        langs   []string // language dictionaries (not "common"), sorted
        // dictPartWords: every word of every non-exact dictionary key. A token from
        // this set is a translatable word, never a brand abbreviation ("UEFA" is
        // part of the pl phrase "liga europy uefa").
        dictPartWords map[string]struct{}
        // keepWords: every word of every keep-phrase ("Sky Sports News" -> sky,
        // sports, news). cmd/translate uses it to keep keep-protected words out of
        // translate_unknown.tsv.
        keepWords map[string]struct{}
}

var reToken = regexp.MustCompile(`[\p{L}\p{N}]+(?:['’][\p{L}\p{N}]+)*`)

// normKey lower-cases a phrase and joins its words with single spaces.
// isForeign reports whether r is a letter of a script the translator handles:
// Latin, Greek (dict/el.txt) or Hebrew (dict/he.txt). Cyrillic means "already Russian".
func isForeign(r rune) bool {
	return unicode.Is(unicode.Latin, r) || unicode.Is(unicode.Greek, r) || unicode.Is(unicode.Hebrew, r)
}

// greekFold maps accented Greek vowels and the final sigma to their plain
// forms: feeds write "Πάλας", "ΠΑΛΑΣ" and "παλάς" interchangeably, and Go's
// ToLower turns "Σ" into "σ", never "ς".
var greekFold = strings.NewReplacer(
	"ά", "α", "έ", "ε", "ή", "η", "ί", "ι", "ό", "ο", "ύ", "υ", "ώ", "ω",
	"ΐ", "ι", "ΰ", "υ", "ϊ", "ι", "ϋ", "υ", "ς", "σ",
)

// lowerKey lower-cases s for dictionary matching and folds Greek accents.
func lowerKey(s string) string {
	return greekFold.Replace(strings.ToLower(s))
}

func normKey(s string) string {
        toks := reToken.FindAllString(s, -1)
        for i, t := range toks {
                toks[i] = lowerKey(t)
        }
        return strings.Join(toks, " ")
}

func tokenCount(key string) int {
        if key == "" {
                return 0
        }
        return strings.Count(key, " ") + 1
}

// Load reads dir/*.txt: rules.txt ("regex => replacement"), keep.txt (one phrase
// per line) and every other file as a dictionary ("phrase = перевод") named after
// the file (en.txt, de.txt, common.txt ...).
func Load(dir string) (*Translator, error) {
        t := &Translator{
                keep:   make(map[string]struct{}),
                dicts:  make(map[string]map[string]string),
                maxLen: 1,
        }
        files, err := filepath.Glob(filepath.Join(dir, "*.txt"))
        if err != nil {
                return nil, err
        }
        if len(files) == 0 {
                return nil, fmt.Errorf("no *.txt files in %s", dir)
        }
        sort.Strings(files)
        for _, f := range files {
                raw, err := os.ReadFile(f)
                if err != nil {
                        return nil, err
                }
                name := strings.TrimSuffix(filepath.Base(f), ".txt")
                for n, line := range strings.Split(string(raw), "\n") {
                        line = strings.TrimSpace(line)
                        if line == "" || strings.HasPrefix(line, "#") {
                                continue
                        }
                        switch name {
                        case "rules":
                                parts := strings.SplitN(line, "=>", 2)
                                if len(parts) != 2 {
                                        return nil, fmt.Errorf("%s:%d: expected \"regex => replacement\"", f, n+1)
                                }
                                pat := strings.TrimSpace(parts[0])
                                if !strings.HasPrefix(pat, "(?") {
                                        pat = "(?i)" + pat
                                }
                                re, err := regexp.Compile(pat)
                                if err != nil {
                                        return nil, fmt.Errorf("%s:%d: %v", f, n+1, err)
                                }
                                repl := strings.TrimSpace(parts[1])
                                // "..." keeps leading/trailing spaces: "\" — \""
                                if len(repl) >= 2 && strings.HasPrefix(repl, `"`) && strings.HasSuffix(repl, `"`) {
                                        repl = repl[1 : len(repl)-1]
                                }
                                t.rules = append(t.rules, rule{re: re, repl: repl})
                        case "keep":
                                k := normKey(line)
                                if k == "" {
                                        continue
                                }
                                t.keep[k] = struct{}{}
                                if c := tokenCount(k); c > t.keepMax {
                                        t.keepMax = c
                                }
                        default:
                                parts := strings.SplitN(line, "=", 2)
                                if len(parts) != 2 {
                                        return nil, fmt.Errorf("%s:%d: expected \"phrase = перевод\"", f, n+1)
                                }
                                // "!phrase" = translate only when it is the whole title
                                exactOnly := strings.HasPrefix(strings.TrimSpace(parts[0]), "!")
                                k, v := normKey(strings.TrimPrefix(strings.TrimSpace(parts[0]), "!")), strings.TrimSpace(parts[1])
                                if k == "" || v == "" {
                                        continue
                                }
                                if exactOnly {
                                        if t.dicts[name] == nil {
                                                t.dicts[name] = make(map[string]string)
                                        }
                                        t.dicts[name]["!"+k] = v
                                        continue
                                }
                                if t.dicts[name] == nil {
                                        t.dicts[name] = make(map[string]string)
                                }
                                t.dicts[name][k] = v
                                if c := tokenCount(k); c > t.maxLen {
                                        t.maxLen = c
                                }
                        }
                }
        }
        for name := range t.dicts {
                if name != "common" {
                        t.langs = append(t.langs, name)
                }
        }
        sort.Strings(t.langs)

        t.dictPartWords = make(map[string]struct{})
        for _, d := range t.dicts {
                for key := range d {
                        if strings.HasPrefix(key, "!") {
                                continue // exact-only words are not for partial matches
                        }
                        for _, tok := range reToken.FindAllString(key, -1) {
                                t.dictPartWords[tok] = struct{}{}
                        }
                }
        }

        t.keepWords = make(map[string]struct{}, len(t.keep)*2)
        for k := range t.keep {
                for _, tok := range strings.Fields(k) { // keys are normKey'd: lowercase, single spaces
                        t.keepWords[tok] = struct{}{}
                }
        }
        return t, nil
}

// KnownWord reports whether w (case-insensitive) is a word of any dictionary
// entry — a single-word entry or part of a phrase. Such words never need a
// dictionary addition; they stay Latin only inside segments the coverage guard
// blocks ("Sky Sports News." — the fix is keep "Sky", not another "news").
func (t *Translator) KnownWord(w string) bool {
        _, ok := t.dictPartWords[lowerKey(w)]
        return ok
}

// KeepWord reports whether w is part of a keep-protected phrase (brand,
// show name). Those words are left Latin on purpose.
func (t *Translator) KeepWord(w string) bool {
        _, ok := t.keepWords[lowerKey(w)]
        return ok
}

// Stats returns a short description of what was loaded.
func (t *Translator) Stats() string {
        n := 0
        for _, d := range t.dicts {
                n += len(d)
        }
        return fmt.Sprintf("%d dictionary entries in %d files, %d rules, %d keep phrases",
                n, len(t.dicts), len(t.rules), len(t.keep))
}

// cyrillicSourceLangs are languages whose titles are written in Cyrillic and
// still need translating (Bulgarian). For every other language Cyrillic text
// means "already Russian" and the title is left alone.
var cyrillicSourceLangs = map[string]bool{"bg": true}

// normLang reduces a feed language code to the dictionary name ("bg-BG" -> "bg",
// "iw" -> "he").
func normLang(lang string) string {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if len(lang) > 2 {
		lang = lang[:2]
	}
	if a, ok := langAlias[lang]; ok {
		lang = a
	}
	return lang
}

// CyrillicSource reports whether titles in this language are Cyrillic and are
// translated although they contain Cyrillic letters.
func CyrillicSource(lang string) bool { return cyrillicSourceLangs[normLang(lang)] }

// langAlias maps old or alternative language codes to the dictionary name:
// Israeli feeds still use the pre-1989 code "iw" for Hebrew.
var langAlias = map[string]string{"iw": "he"}

// langRelated lists extra dictionaries tried right after a language's own one.
var langRelated = map[string][]string{"sv": {"no"}, "da": {"no"}}

// broadLangs are languages with their own dictionary that still fall back to
// every other dictionary, as a language without one does: Swedish feeds mix in
// German, Dutch and Danish titles ("Dag 4", "Simpsons"), and the all-dictionary
// route used to translate those before sv.txt existed.
var broadLangs = map[string]bool{"sv": true, "da": true, "fi": true, "ro": true, "sq": true}

func langRelatedHas(lang, name string) bool {
	for _, r := range langRelated[lang] {
		if r == name {
			return true
		}
	}
	return false
}

func (t *Translator) dictsFor(lang string) []map[string]string {
        lang = strings.ToLower(strings.TrimSpace(lang))
        if len(lang) > 2 {
                lang = lang[:2]
        }
        if a, ok := langAlias[lang]; ok {
                lang = a
        }
        var out []map[string]string
        if d, ok := t.dicts[lang]; ok && lang != "" {
                out = append(out, d)
        }
        // related languages whose dictionary also applies (Swedish words live in no.txt)
        for _, rel := range langRelated[lang] {
                if d, ok := t.dicts[rel]; ok {
                        out = append(out, d)
                }
        }
        if d, ok := t.dicts["common"]; ok {
                out = append(out, d)
        }
        if lang == "" || t.dicts[lang] == nil || broadLangs[lang] {
                // unknown language (or no dictionary for it — "hr", "bs", "sl", "ru" ...):
                // feeds mix languages freely, so try every dictionary. The coverage and
                // leftover guards below keep wrong guesses from becoming hybrids.
                for _, name := range t.langs {
                        if name == lang || langRelatedHas(lang, name) {
                                continue // already added above
                        }
                        out = append(out, t.dicts[name])
                }
                return out
        }
        // Known language: English terms leak into every feed ("Final", "Highlights",
        // league names), so try English last.
        if lang != "en" {
                if d, ok := t.dicts["en"]; ok {
                        out = append(out, d)
                }
        }
        return out
}

// homoglyphs maps Latin letters that look exactly like a Cyrillic letter to that
// letter. Some feeds type "Cвинка" with a Latin C or "Слeпaя" with Latin e/a:
// the word looks Russian, but the dictionaries, search and sorting treat it as
// a different string.
var homoglyphs = map[rune]rune{
	'A': 'А', 'B': 'В', 'C': 'С', 'E': 'Е', 'H': 'Н', 'K': 'К', 'M': 'М',
	'O': 'О', 'P': 'Р', 'T': 'Т', 'X': 'Х',
	'a': 'а', 'c': 'с', 'e': 'е', 'o': 'о', 'p': 'р', 'x': 'х', 'y': 'у',
}

// FixHomoglyphs repairs words that mix Cyrillic with look-alike Latin letters
// ("Cвинка" -> "Свинка"). A word is touched only when it has at least one real
// Cyrillic letter and EVERY Latin letter in it has a Cyrillic twin, so brands
// like "FreeДОМ" (F, r have no twin) and pure Latin words stay as they are.
func FixHomoglyphs(s string) string {
	if !hasCyrillic(s) {
		return s
	}
	rs := []rune(s)
	isLetter := func(r rune) bool { return unicode.IsLetter(r) }
	changed := false
	for i := 0; i < len(rs); {
		if !isLetter(rs[i]) {
			i++
			continue
		}
		j := i
		for j < len(rs) && isLetter(rs[j]) {
			j++
		}
		cyr, latin, fixable := 0, 0, true
		for _, r := range rs[i:j] {
			switch {
			case unicode.Is(unicode.Cyrillic, r):
				cyr++
			case unicode.Is(unicode.Latin, r):
				latin++
				if _, ok := homoglyphs[r]; !ok {
					fixable = false
				}
			}
		}
		if cyr > 0 && latin > 0 && fixable {
			for k := i; k < j; k++ {
				if c, ok := homoglyphs[rs[k]]; ok {
					rs[k] = c
					changed = true
				}
			}
		}
		i = j
	}
	if !changed {
		return s
	}
	return string(rs)
}

func hasCyrillic(s string) bool {
        for _, r := range s {
                if unicode.Is(unicode.Cyrillic, r) {
                        return true
                }
        }
        return false
}

// hasCyrillicOutsideBrackets reports whether the free part of the title (outside
// "(...)" / "[...]") contains Cyrillic. Feeds and the episode extractor append
// Russian markers like "(с.12)" to otherwise Latin titles — those are translatable.
// A title that is Russian in its main part ("Небесный Титаник (Titanic In The Sky)")
// still has Cyrillic outside the brackets and is left alone.
func hasCyrillicOutsideBrackets(s string) bool {
        depth := 0
        for _, r := range s {
                switch r {
                case '(', '[':
                        depth++
                case ')', ']':
                        if depth > 0 {
                                depth--
                        }
                default:
                        if depth == 0 && unicode.Is(unicode.Cyrillic, r) {
                                return true
                        }
                }
        }
        return false
}

// hasLatin reports whether s has any letter the translator can work on: Latin
// or Greek (the name is historical). A title without them is returned as is.
func hasLatin(s string) bool {
        for _, r := range s {
                if isForeign(r) {
                        return true
                }
        }
        return false
}

// allCaps reports whether the title is written in capitals. Text in brackets is
// ignored: feeds append "(Live)" or "(Updated)" to otherwise upper-case titles.
func allCaps(s string) bool {
        letters, depth := 0, 0
        for _, r := range s {
                switch {
                case r == '(' || r == '[':
                        depth++
                case r == ')' || r == ']':
                        if depth > 0 {
                                depth--
                        }
                case depth == 0 && unicode.IsLetter(r):
                        if unicode.IsLower(r) {
                                return false
                        }
                        if unicode.IsUpper(r) { // Hebrew and other caseless letters are not capitals
                                letters++
                        }
                }
        }
        return letters >= 2
}

// upperOutsideBrackets upper-cases everything except bracketed parts.
func upperOutsideBrackets(s string) string {
        var b strings.Builder
        depth := 0
        for _, r := range s {
                switch {
                case r == '(' || r == '[':
                        depth++
                        b.WriteRune(r)
                case r == ')' || r == ']':
                        if depth > 0 {
                                depth--
                        }
                        b.WriteRune(r)
                case depth == 0:
                        b.WriteRune(unicode.ToUpper(r))
                default:
                        b.WriteRune(r)
                }
        }
        return b.String()
}

// Translate returns the Russian version of text, or text itself when there is
// nothing to translate. Titles that already contain Cyrillic are left alone.
//
// Pipeline:
//  1. whole-title dictionary hit ("!news = новости")
//  2. keep-phrases masked (brands, show names)
//  3. regex rules (tours, dates, "vs")
//  4. brand abbreviations masked (NBA, F1, ESL-Event)
//  5. dictionaries segment by segment, skipping name-like segments
//  6. guards: half-sentence revert, all-caps casing
func (t *Translator) Translate(text, lang string) string {
        text = FixHomoglyphs(text)
        if text == "" {
                return text
        }
        if CyrillicSource(lang) {
                // Bulgarian: Cyrillic is the language to translate, not a sign of a finished title
                if !hasLatin(text) && !hasCyrillic(text) {
                        return text
                }
        } else if hasCyrillicOutsideBrackets(text) || !hasLatin(text) {
                return text
        }
        dicts := t.dictsFor(lang)
        // whole-title entries ("!news = новости")
        whole := "!" + normKey(text)
        for _, d := range dicts {
                if v, ok := d[whole]; ok {
                        v = upperFirst(v)
                        if allCaps(text) {
                                v = upperOutsideBrackets(v)
                        }
                        return v
                }
        }
        s, saved := t.maskKeep(text)
        // Rules run before abbreviation masking: their patterns (tours, dates,
        // "(Live)") must see the real words.
        for _, r := range t.rules {
                s = r.re.ReplaceAllString(s, r.repl)
        }
        // Brand abbreviations are masked so the dictionaries cannot turn them
        // into hybrids ("NBA Сегодня"). A title written in ALL CAPS carries no
        // abbreviation signal — every word is capitals there.
        var abbr []string
        if !allCaps(text) {
                s, abbr = t.maskAbbrevs(s)
        }
        s = t.applySmart(s, dicts)
        for i, orig := range abbr {
                s = strings.Replace(s, string(abbrevBase+rune(i)), orig, 1)
        }
        for i, orig := range saved {
                s = strings.Replace(s, string(rune(0xE000+i)), orig, 1)
        }
        // A title that is mostly a foreign sentence ("Vivez прямой эфир les évènements
        // de CANAL+") reads worse half-translated than untouched: leave it as it was.
        if s != text && leftoverLower(s) >= maxLeftoverLower {
                return text
        }
        if allCaps(text) {
                s = upperOutsideBrackets(s)
        }
        return s
}

// maxLeftoverLower is how many untranslated lower-case Latin words a result may
// contain. Names are capitalised, so lower-case words mean a sentence.
const maxLeftoverLower = 3

func leftoverLower(s string) int {
        n := 0
        for _, tok := range reToken.FindAllString(s, -1) {
                r := []rune(tok)
                if len(r) < 2 || !isForeign(r[0]) || !unicode.IsLower(r[0]) {
                        continue
                }
                digit := false
                for _, c := range r {
                        if unicode.IsDigit(c) {
                                digit = true
                                break
                        }
                }
                if !digit {
                        n++
                }
        }
        return n
}

// maskKeep replaces protected phrases with private-use placeholders so neither
// the rules nor the dictionaries can touch them.
func (t *Translator) maskKeep(s string) (string, []string) {
        if len(t.keep) == 0 {
                return s, nil
        }
        locs := reToken.FindAllStringIndex(s, -1)
        var saved []string
        var b strings.Builder
        pos, i := 0, 0
        for i < len(locs) {
                matched := false
                for n := min(t.keepMax, len(locs)-i); n >= 1 && len(saved) < 6000; n-- {
                        if !joinable(s, locs, i, n) {
                                continue
                        }
                        if _, ok := t.keep[phraseKey(s, locs, i, n)]; ok {
                                b.WriteString(s[pos:locs[i][0]])
                                b.WriteRune(rune(0xE000 + len(saved)))
                                saved = append(saved, s[locs[i][0]:locs[i+n-1][1]])
                                pos = locs[i+n-1][1]
                                i += n
                                matched = true
                                break
                        }
                }
                if !matched {
                        i++
                }
        }
        b.WriteString(s[pos:])
        return b.String(), saved
}

// joinable reports whether tokens i..i+n-1 are separated only by spaces,
// hyphens or dots ("Tom und Jerry", "ESL-Event", "wetter.com", "Mr. Bean").
func joinable(s string, locs [][]int, i, n int) bool {
        for k := i; k < i+n-1; k++ {
                if strings.Trim(s[locs[k][1]:locs[k+1][0]], " \t\u00a0-.") != "" {
                        return false
                }
        }
        return true
}

func phraseKey(s string, locs [][]int, i, n int) string {
        parts := make([]string, n)
        for k := 0; k < n; k++ {
                parts[k] = lowerKey(s[locs[i+k][0]:locs[i+k][1]])
        }
        return strings.Join(parts, " ")
}

// applySmart applies the dictionaries segment by segment. A segment that is
// mostly words the dictionaries do not know ("Liga Prvaka", "NBA Today") is a
// name — it is left untouched, so a title never becomes a half-bred hybrid
// ("Регби League World Cup").
func (t *Translator) applySmart(s string, dicts []map[string]string) string {
        if len(dicts) == 0 || s == "" {
                return s
        }
        var b strings.Builder
        for _, p := range splitSegments(s) {
                b.WriteString(p.sep)
                if p.text == "" {
                        continue
                }
                // whole-segment exact entries ("!news = новости"): a standalone
                // label like "News" or "Weather" is translated even though it is
                // never a partial-match key. Segments holding masked brands
                // ("Noticias 24H" -> "Noticias ▮") are not whole words anymore.
                if !hasPrivateUse(p.text) {
                        if v, ok := exactLookup(dicts, "!"+normKey(p.text)); ok {
                                if p.capStart {
                                        v = upperFirst(v)
                                }
                                b.WriteString(v)
                                continue
                        }
                }
                // Strict rule: a segment is translated only when EVERY foreign word
                // in it is covered by a dictionary match. One leftover word (a name,
                // a function word, even a word that merely occurs inside some
                // dictionary phrase) means the segment is a phrase we cannot
                // render whole, and a half-translated phrase ("Return to рай")
                // reads worse than the original.
                if _, _, leftover := t.coverage(p.text, dicts); leftover > 0 {
                        b.WriteString(p.text)
                        continue
                }
                b.WriteString(t.applyDictAt(p.text, dicts, p.capStart))
        }
        return b.String()
}

// exactLookup returns the first value stored under key in any of the dicts.
func exactLookup(dicts []map[string]string, key string) (string, bool) {
        for _, d := range dicts {
                if v, ok := d[key]; ok {
                        return v, true
                }
        }
        return "", false
}

// hasPrivateUse reports whether s holds a mask placeholder (keep phrase or
// brand abbreviation), which means the text is not the pure words it looks like.
func hasPrivateUse(s string) bool {
        for _, r := range s {
                if r >= 0xE000 && r < 0xF900 {
                        return true
                }
        }
        return false
}

// reSegSplit cuts a title at punctuation borders: "Nogomet. SAŽETAK. Liga
// Prvaka" becomes three independent segments. " (" also cuts: the bracketed
// part is an annotation ("ESPN Live (FC Twente - Ajax Voorbeschouwing)") and
// must not drag the translatable main part below the coverage threshold.
var reSegSplit = regexp.MustCompile(`[.!?:;]\s|\s[-–—]\s|,\s|\s\(`)

type segPiece struct {
        sep      string // separator before this piece ("" for the first)
        text     string // "" for separators themselves
        capStart bool   // capitalize a translation at the start of this piece
}

func splitSegments(s string) []segPiece {
        var pieces []segPiece
        pos := 0
        capsNext := true // the title start starts a sentence
        for _, loc := range reSegSplit.FindAllStringIndex(s, -1) {
                if loc[0] > pos {
                        pieces = append(pieces, segPiece{text: s[pos:loc[0]], capStart: capsNext})
                }
                sep := s[loc[0]:loc[1]]
                pieces = append(pieces, segPiece{sep: sep})
                capsNext = !strings.HasPrefix(sep, ",") // a comma never starts a sentence
                pos = loc[1]
        }
        if pos < len(s) {
                pieces = append(pieces, segPiece{text: s[pos:], capStart: capsNext})
        }
        return pieces
}

// coverage counts how many tokens of s the dictionaries would translate
// (known) and how many foreign words they would leave behind (unknown).
// Digits, Cyrillic, stopwords and masked placeholders do not count.
func (t *Translator) coverage(s string, dicts []map[string]string) (known, unknown, leftover int) {
        locs := reToken.FindAllStringIndex(s, -1)
        for i := 0; i < len(locs); {
                matched := false
                for n := min(t.maxLen, len(locs)-i); n >= 1; n-- {
                        if !joinable(s, locs, i, n) {
                                continue
                        }
                        key := phraseKey(s, locs, i, n)
                        hit := false
                        for _, d := range dicts {
                                if _, ok := d[key]; ok {
                                        hit = true
                                        break
                                }
                        }
                        if hit {
                                known += n
                                i += n
                                matched = true
                                break
                        }
                }
                if !matched {
                        tok := s[locs[i][0]:locs[i][1]]
                        if t.unknownWord(tok) {
                                unknown++
                        }
                        if leftoverWord(tok) {
                                leftover++
                        }
                        i++
                }
        }
        return known, unknown, leftover
}

// leftoverWord reports whether tok, which no dictionary entry matched, is a
// Latin word that would stay in the result: two or more letters, at least one
// lower-case, no digits. Unlike unknownWord it does not excuse function words
// or words that only occur inside a dictionary phrase. ALL-CAPS tokens
// (brands, abbreviations) and Cyrillic words do not count.
func leftoverWord(tok string) bool {
        letters, lower := 0, 0
        for _, r := range tok {
                if unicode.IsDigit(r) {
                        return false
                }
                if isForeign(r) {
                        letters++
                        if !unicode.IsUpper(r) { // lower-case, or caseless (Hebrew)
                                lower++
                        }
                }
        }
        return letters >= 2 && lower > 0
}

// unknownWord reports whether tok is a foreign word the dictionaries have no
// entry for: two or more Latin letters and not a function word. Digits,
// already-Cyrillic words and ALL-CAPS brand tokens ("NBA", "F1") do not count
// — capitals stand for names, not for a foreign sentence. A token whose
// lower-case form occurs in a dictionary key ("Uefa" in "ligi mistrzów uefa")
// is part of a translatable phrase, never an unknown word.
func (t *Translator) unknownWord(tok string) bool {
        if len(tok) < 2 {
                return false
        }
        latin, letters, lower := false, 0, 0
        for _, r := range tok {
                if unicode.IsDigit(r) {
                        return false // "26", "5"
                }
                if isForeign(r) {
                        latin = true
                        letters++
                        if !unicode.IsUpper(r) { // lower-case, or caseless (Hebrew)
                                lower++
                        }
                }
        }
        if !latin || letters < 2 {
                return false
        }
        if lower == 0 {
                return false // ALL-CAPS: a brand or an abbreviation
        }
        if _, ok := t.dictPartWords[lowerKey(tok)]; ok {
                return false // part of a dictionary phrase ("Uefa", "Paryżu")
        }
        return !stopWords[lowerKey(tok)]
}

// stopWords are short function words: not worth counting as unknown content.
// The second block was added after the 2026-11-10 report: German / Italian /
// Dutch / Polish / Czech / Romanian / Turkish / Baltic function words kept
// otherwise translatable segments below the coverage threshold.
var stopWords = func() map[string]bool {
        m := make(map[string]bool)
        for _, w := range strings.Fields(`the and with for from into onto over under about this that these those its
                our your their not are was were has have had but all any can new one two part der die das und von mit
                den dem des ein eine les une aux sur pour dans par del los las una por con que el la le du de en et
                on at in vs of w do na z od iz za po im am zu aus zur vom per
                auf für bei beim nach zum zur über unter vor oder aber noch nur schon sowie ist sind wie wer alle
                est sont avec dans chez très plus tout toute
                di da il lo gli che non per sono della dello degli nella nel para sin sobre este esta esto mas más
                com não até desde mais pelo pela pelas
                hen een dat met voor bij door tot uit niet zijn worden van
                nie jest są dla oraz żeby która które który którego
                je že pro jako ve než
                din cu în pentru care este sunt foarte
                ile bir için olarak daha çok değil
                ir no uz par ka
                now out you they still also your
                um dit het ich bin wir is it it's it’s did be been being does to an or as so by up down off upon when what where who why how if then than just very much more most own same such he she him his they them we us will van się uns meine mein neue till don't
                her yet wanna you're you’re sua seu pret det fra och doch einem wenn ihr als nicht
                feat ft prod`) {
                m[w] = true
        }
        return m
}()

// StopWords returns a copy of the engine stopword list (function words that are
// never counted as unknown). cmd/translate uses it to keep the same noise out of
// translate_unknown.tsv.
func StopWords() map[string]bool {
        out := make(map[string]bool, len(stopWords))
        for w := range stopWords {
                out[w] = true
        }
        return out
}

// abbrevBase is the private-use rune the abbreviation masks start at. Keep
// phrases use 0xE000+, so the two never collide.
const abbrevBase = rune(0xF000)

// maskAbbrevs protects brand abbreviations with private-use placeholders, like
// maskKeep does. Protected: ALL-CAPS tokens of 2..5 letters that no dictionary
// can translate ("NBA", "UEFA", "WTA"), tokens mixing letters and digits
// ("F1", "TV2", "T20Is") and hyphen compounds with such a part ("ESL-Event").
func (t *Translator) maskAbbrevs(s string) (string, []string) {
        locs := reToken.FindAllStringSubmatchIndex(s, -1)
        var saved []string
        var b strings.Builder
        pos, i := 0, 0
        for i < len(locs) {
                n := t.abbrevSpan(s, locs, i)
                if n == 0 || len(saved) >= 4000 {
                        i++
                        continue
                }
                b.WriteString(s[pos:locs[i][0]])
                b.WriteRune(abbrevBase + rune(len(saved)))
                saved = append(saved, s[locs[i][0]:locs[i+n-1][1]])
                pos = locs[i+n-1][1]
                i += n
        }
        b.WriteString(s[pos:])
        return b.String(), saved
}

// abbrevSpan reports how many tokens starting at i form one protected brand:
// 0 = none, 1 = a single token, 2 = a hyphen compound ("ESL-Event").
func (t *Translator) abbrevSpan(s string, locs [][]int, i int) int {
        a := isAbbrevToken(s[locs[i][0]:locs[i][1]], t.dictPartWords)
        if i+1 < len(locs) && s[locs[i][1]:locs[i+1][0]] == "-" {
                if a || isAbbrevToken(s[locs[i+1][0]:locs[i+1][1]], t.dictPartWords) {
                        return 2
                }
        }
        if a {
                return 1
        }
        return 0
}

// isAbbrevToken reports whether tok looks like a brand abbreviation that must
// never be translated. A token whose lower-case form occurs in a dictionary
// key ("News", "Live", "UEFA" in "liga europy uefa") stays translatable.
func isAbbrevToken(tok string, dictPartWords map[string]struct{}) bool {
        var letters, digits, lower, upper int
        for _, r := range tok {
                switch {
                case unicode.IsDigit(r):
                        digits++
                case unicode.IsLetter(r):
                        letters++
                        if unicode.IsLower(r) {
                                lower++
                        }
                        if unicode.IsUpper(r) {
                                upper++
                        }
                default:
                        return false
                }
        }
        if letters == 0 || letters > 5 {
                return false // pure digits or a long word ("Bundesliga")
        }
        if _, ok := dictPartWords[lowerKey(tok)]; ok {
                return false // a dictionary word, translatable
        }
        if digits > 0 {
                return true // F1, TV2, UCL24, T20Is
        }
        return lower == 0 && upper >= 2 // NBA, UEFA, ESPN, HD (caseless Hebrew is never an abbreviation)
}

// segmentStart: the word begins the title or a bracketed / dash-separated part.
// Symbols and emoji ("▶️ ESPN Live", "⋗ теннис", "«MAUCAM”") also read as a
// start: the first letter after them is capitalized.
func segmentStart(s string, start int) bool {
        pre := strings.TrimRight(s[:start], " \t\u00a0")
        if pre == "" {
                return true
        }
        if strings.HasSuffix(pre, " -") {
                return true
        }
        r := []rune(pre)
        last := r[len(r)-1]
        if last >= 0xE000 && last <= 0xF8FF {
                return false // a masked keep-phrase / abbreviation is a word, not a symbol
        }
        if strings.ContainsRune("([:|—–/.!?", last) {
                return true
        }
        return !unicode.IsLetter(last) && !unicode.IsDigit(last) // ▶️ ⋗ « 🏎 …
}

// applyDictAt replaces the longest known phrase at every position of one
// segment. capStart capitalizes a replacement at position 0 (the caller knows
// whether the segment begins a sentence; a comma does not).
func (t *Translator) applyDictAt(s string, dicts []map[string]string, capStart bool) string {
        if len(dicts) == 0 {
                return s
        }
        locs := reToken.FindAllStringIndex(s, -1)
        var b strings.Builder
        pos, i := 0, 0
        for i < len(locs) {
                matched := false
                for n := min(t.maxLen, len(locs)-i); n >= 1; n-- {
                        if !joinable(s, locs, i, n) {
                                continue
                        }
                        key := phraseKey(s, locs, i, n)
                        tr := ""
                        for _, d := range dicts {
                                if v, ok := d[key]; ok {
                                        tr = v
                                        break
                                }
                        }
                        if tr == "" {
                                continue
                        }
                        start := locs[i][0]
                        if (start == 0 && capStart) || (start > 0 && segmentStart(s, start)) {
                                tr = upperFirst(tr)
                        }
                        b.WriteString(s[pos:start])
                        b.WriteString(tr)
                        pos = locs[i+n-1][1]
                        i += n
                        matched = true
                        break
                }
                if !matched {
                        i++
                }
        }
        b.WriteString(s[pos:])
        return b.String()
}

func upperFirst(s string) string {
        r := []rune(s)
        if len(r) == 0 {
                return s
        }
        r[0] = unicode.ToUpper(r[0])
        return string(r)
}

// Debug accessors for the cmd/probe tool.
func NormKeyDebug(s string) string { return normKey(s) }
func (t *Translator) MaxLenDebug() int { return t.maxLen }
func (t *Translator) DictDebug(name string) map[string]string { return t.dicts[name] }
