package normalize

import (
        "regexp"
        "sort"
        "strings"
        "unicode"
)

var (
        // "[TV4SPL2] TV4 Sport Live 2" -> "TV4 Sport Live 2"
        reBracketPrefix = regexp.MustCompile(`^\s*\[[^\]]*\]\s*`)
        rePrefixStrip   = regexp.MustCompile(`(?i)^[A-Z]{1,4}[|:]\s*`)
        reSuffixStrip   = regexp.MustCompile(`(?i)\b(HD|FHD|UHD|HDR|4K|2K|SD|H265|HEVC)\b`)
        // keep letters of any alphabet (Cyrillic, etc.) and digits
        reNonAlnum = regexp.MustCompile(`[^\p{L}\p{N}]+`)
        // timeshift marker "+2" / "+ 4" is part of the channel identity: "ТНТ +2" != "ТНТ"
        rePlusShift = regexp.MustCompile(`\s*\+\s*(\d+)`)
)

// superToASCII maps modifier/superscript letters used for quality tags
// ("ᴴᴰ", "ᶠᴴᴰ", "⁴ᴷ", "ᵁᴴᴰ") to plain letters so they are stripped like "HD".
var superToASCII = strings.NewReplacer(
        "ᴬ", "A", "ᴮ", "B", "ᴰ", "D", "ᴱ", "E", "ᴳ", "G", "ᴴ", "H", "ᴵ", "I", "ᴶ", "J",
        "ᴷ", "K", "ᴸ", "L", "ᴹ", "M", "ᴺ", "N", "ᴼ", "O", "ᴾ", "P", "ᴿ", "R", "ᵀ", "T",
        "ᵁ", "U", "ᵂ", "W", "ᶠ", "F", "ʰ", "h", "ᵈ", "d", "ᵘ", "u", "ʳ", "r", "ᵃ", "a",
        "ᵇ", "b", "ᵏ", "k", "ˡ", "l", "ᵐ", "m", "ⁿ", "n", "ᵒ", "o", "ᵖ", "p", "ᵗ", "t",
        "ʷ", "w", "ˣ", "x", "⁰", "0", "¹", "1", "²", "2", "³", "3", "⁴", "4", "⁵", "5",
        "⁶", "6", "⁷", "7", "⁸", "8", "⁹", "9",
)

// countryCodes: trailing 2-letter tokens treated as a country marker.
var countryCodes = map[string]struct{}{
        "AL": {}, "AM": {}, "AR": {}, "AT": {}, "AU": {}, "AZ": {}, "BA": {}, "BE": {}, "BG": {}, "BR": {},
        "BY": {}, "CA": {}, "CH": {}, "CO": {}, "CR": {}, "CY": {}, "CZ": {}, "DE": {}, "DK": {}, "EC": {},
        "EE": {}, "ES": {}, "FI": {}, "FR": {}, "GE": {}, "GR": {}, "HK": {}, "HR": {}, "HU": {}, "IE": {},
        "IL": {}, "IN": {}, "IT": {}, "JM": {}, "KE": {}, "KZ": {}, "LT": {}, "LV": {}, "MD": {}, "MK": {},
        "MX": {}, "MY": {}, "NG": {}, "NL": {}, "NO": {}, "NZ": {}, "PE": {}, "PH": {}, "PL": {}, "PT": {},
        "RO": {}, "RS": {}, "SA": {}, "SE": {}, "SG": {}, "SI": {}, "SK": {}, "SV": {}, "TR": {}, "UA": {},
        "UK": {}, "US": {}, "UY": {}, "UZ": {}, "VN": {},
        // added: Asia / Middle East / CIS / Balkans markers seen in playlists
        "AE": {}, "BD": {}, "BH": {}, "CN": {}, "DZ": {}, "EG": {}, "ID": {}, "IQ": {}, "IR": {},
        "JO": {}, "JP": {}, "KR": {}, "KW": {}, "LB": {}, "LK": {}, "MA": {}, "OM": {}, "PK": {},
        "QA": {}, "RU": {}, "SR": {}, "TH": {}, "TN": {}, "TW": {},
}

// Aliases from name_aliases.txt ("from = to"), installed by epg_match via
// SetAliases before any name is normalized. Applied to playlist AND source
// names in two stages: raw text (case-insensitive, whole tokens) and the
// normalized name (case, "+", HD/FHD, country markers already stripped), so
// the file may use short forms. Raw-stage example: with "s spor+ = s sport
// plus" both playlist "S Spor+ 1" and source "S Sport Plus 1" end up as
// "s sport plus 1" — the raw pass saves "Spor+" from being read as a
// timeshift marker ("s spor plus1") before the normalizer sees it.
var (
        normAliases   = map[string]string{}
        normAliasKeys []string    // normalized keys, longest phrase first
        rawAliases    []rawAlias  // raw keys, most tokens first
        // "+" is part of a token ("Spor+", "M+"): the matched span must cover it,
        // otherwise a dangling "+" becomes a timeshift marker ("plus1") later.
        reRawTok = regexp.MustCompile(`[\p{L}\p{N}+]+`)
)

type rawAlias struct {
        toks  []string // lowercased key tokens
        value string   // replacement text, as written in the file
}

// SetAliases installs the alias table ("from = to" lines of name_aliases.txt).
func SetAliases(m map[string]string) {
        table := make(map[string]string, len(m))
        var keys []string
        var raws []rawAlias
        for k, v := range m {
                v = strings.TrimSpace(v)
                if v == "" {
                        continue
                }
                nk, nv := rawName(k, true), rawName(v, true)
                if nk == "" || nk == nv {
                        continue
                }
                if _, dup := table[nk]; !dup {
                        keys = append(keys, nk)
                }
                table[nk] = nv
                if toks := lowerTokens(k); len(toks) > 0 {
                        raws = append(raws, rawAlias{toks: toks, value: v})
                }
        }
        sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
        sort.Slice(raws, func(i, j int) bool {
                if len(raws[i].toks) != len(raws[j].toks) {
                        return len(raws[i].toks) > len(raws[j].toks)
                }
                return len(raws[i].value) > len(raws[j].value)
        })
        normAliases, normAliasKeys, rawAliases = table, keys, raws
}

func lowerTokens(s string) []string {
        found := reRawTok.FindAllString(s, -1)
        out := make([]string, len(found))
        for i, t := range found {
                out[i] = strings.ToLower(t)
        }
        return out
}

// name normalizes a name and applies the alias table at both stages.
func name(s string, plusWord bool) string {
        return applyAliases(rawName(applyRawAliases(s), plusWord))
}

// applyRawAliases rewrites alias keys in the raw name, before normalization.
// Matching is case-insensitive by whole tokens; only the matched span is
// rewritten, the rest of the string (dashes, dots, brackets) stays intact.
func applyRawAliases(s string) string {
        if len(rawAliases) == 0 || s == "" {
                return s
        }
        locs := reRawTok.FindAllStringSubmatchIndex(s, -1)
        var b strings.Builder
        pos, i := 0, 0
        for i < len(locs) {
                matched := false
                for _, a := range rawAliases {
                        n := len(a.toks)
                        if i+n > len(locs) || !rawJoinable(s, locs, i, n) || !rawTokensEq(s, locs, i, a.toks) {
                                continue
                        }
                        b.WriteString(s[pos:locs[i][0]])
                        b.WriteString(a.value)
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

// rawJoinable reports whether raw tokens i..i+n-1 are separated by spaces only.
func rawJoinable(s string, locs [][]int, i, n int) bool {
        for k := i; k < i+n-1; k++ {
                if strings.Trim(s[locs[k][1]:locs[k+1][0]], " \t") != "" {
                        return false
                }
        }
        return true
}

func rawTokensEq(s string, locs [][]int, i int, toks []string) bool {
        for k, tok := range toks {
                if !strings.EqualFold(s[locs[i+k][0]:locs[i+k][1]], tok) {
                        return false
                }
        }
        return true
}

// applyAliases rewrites alias phrases in an already normalized name.
// Matching is by whole tokens, longest phrase first.
func applyAliases(s string) string {
        if len(normAliasKeys) == 0 || s == "" {
                return s
        }
        for _, from := range normAliasKeys {
                if to, ok := normAliases[from]; ok {
                        s = replacePhrase(s, from, to)
                }
        }
        return s
}

// replacePhrase replaces whole token sequences from -> to. Both sides are
// normalized, so re-joining with single spaces loses nothing.
func replacePhrase(s, from, to string) string {
        ft := strings.Fields(from)
        st := strings.Fields(s)
        if len(ft) == 0 || len(st) == 0 {
                return s
        }
        tt := strings.Fields(to)
        out := make([]string, 0, len(st))
        for i := 0; i < len(st); {
                if i+len(ft) <= len(st) && equalTokens(st[i:i+len(ft)], ft) {
                        out = append(out, tt...)
                        i += len(ft)
                        continue
                }
                out = append(out, st[i])
                i++
        }
        return strings.Join(out, " ")
}

func equalTokens(a, b []string) bool {
        for i := range a {
                if a[i] != b[i] {
                        return false
                }
        }
        return true
}

// rawName normalizes without the alias table. plusWord controls what a "+"
// that is not a timeshift marker becomes: the word "plus" ("Canal+" ->
// "canal plus") or a plain separator ("Canal+" -> "canal").
func rawName(s string, plusWord bool) string {
        s = superToASCII.Replace(strings.TrimSpace(s))
        s = reBracketPrefix.ReplaceAllString(s, "")
        s = rePrefixStrip.ReplaceAllString(s, "")
        if m := reDashPrefix.FindStringSubmatch(s); m != nil && isCC(normCC(m[1])) {
                s = s[len(m[0]):] // "CZ - Canal plus Sport 2" -> "Canal plus Sport 2"
        }
        s = rePlusShift.ReplaceAllString(s, " plus${1}")
        if plusWord {
                s = strings.ReplaceAll(s, "+", " plus ")
        }
        s = reSuffixStrip.ReplaceAllString(s, "")
        s = strings.Map(unicode.ToLower, s)
        s = reNonAlnum.ReplaceAllString(s, " ")
        return strings.TrimSpace(s)
}

// Name normalizes a channel name for fuzzy matching ("+" spelled as "plus").
func Name(s string) string { return name(s, true) }

// Variants returns every spelling worth comparing. Sources disagree on "+":
// some write "Canal+ Sport 2", some "Canal plus Sport 2" (ids like
// "Canal.plus.Sport.2.cz"), some "Canal Sport 2". Index and look up all forms.
// A real word "Plus" is never dropped, so "Pink" does not merge with "Pink Plus".
func Variants(s string) []string {
        a := name(s, true)
        if !strings.Contains(s, "+") {
                return []string{a}
        }
        if b := name(s, false); b != a {
                return []string{a, b}
        }
        return []string{a}
}

var (
        // "CZ|", "CZ:" and "CZ - " (dash form used by some providers)
        rePrefixCC   = regexp.MustCompile(`^\s*([A-Za-z]{2})(?:\s*[|:]|\s+[-–—]\s+)`)
        reDashPrefix = regexp.MustCompile(`^\s*([A-Za-z]{2})\s+[-–—]\s+`)
        reIDSuffixCC = regexp.MustCompile(`\.([A-Za-z]{2})$`)
)

func normCC(cc string) string {
        cc = strings.ToUpper(cc)
        if cc == "GB" {
                return "UK"
        }
        return cc
}

func isCC(cc string) bool {
        _, ok := countryCodes[cc]
        return ok
}

// trimCountrySuffix cuts a trailing country code off an already normalized name.
func trimCountrySuffix(n string) (base, cc string) {
        if idx := strings.LastIndex(n, " "); idx >= 0 {
                if c := normCC(n[idx+1:]); isCC(c) {
                        return strings.TrimSpace(n[:idx]), c
                }
        }
        return n, ""
}

// SplitCountryAll detects a country marker, as a prefix ("US| ESPN 2") or a
// trailing token ("ESPN 2 HD US"), and returns the name without the marker in
// every spelling variant (see Variants). cc is "" when there is no marker.
func SplitCountryAll(s string) (bases []string, cc string) {
        if m := rePrefixCC.FindStringSubmatch(s); m != nil {
                if c := normCC(m[1]); isCC(c) {
                        cc = c
                }
        }
        seen := make(map[string]struct{})
        for _, n := range Variants(s) {
                base, c := trimCountrySuffix(n)
                if cc == "" {
                        cc = c
                }
                if _, dup := seen[base]; !dup {
                        seen[base] = struct{}{}
                        bases = append(bases, base)
                }
        }
        return bases, cc
}

// SplitCountry is SplitCountryAll for callers that need a single spelling.
func SplitCountry(s string) (base, cc string) {
        bases, cc := SplitCountryAll(s)
        return bases[0], cc
}

// Compact removes spaces so "espn 2" and "espn2" compare equal.
func Compact(s string) string { return strings.ReplaceAll(s, " ", "") }

// IDCountry returns the country of an id such as "ESPN2.us" ("" if none).
func IDCountry(id string) string {
        if m := reIDSuffixCC.FindStringSubmatch(strings.TrimSpace(id)); m != nil {
                if c := normCC(m[1]); isCC(c) {
                        return c
                }
        }
        return ""
}

// ChanCountry guesses the country of an EPG channel: id suffix first, then
// a marker in its display names, then the country of the source file.
func ChanCountry(epgID string, displayNames []string, fileCC string) string {
        if c := IDCountry(epgID); c != "" {
                return c
        }
        for _, dn := range displayNames {
                if _, c := SplitCountry(dn); c != "" {
                        return c
                }
        }
        return fileCC
}
