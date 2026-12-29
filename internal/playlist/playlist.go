package playlist

import (
	"bufio"
	"os"
	"regexp"
	"strings"

	"epg/internal/normalize"
)

var (
	reTvgID   = regexp.MustCompile(`tvg-id="([^"]+)"`)
	reTvgName = regexp.MustCompile(`tvg-name="([^"]+)"`)
)

// Data holds all parsed playlist data needed for matching.
//
// A playlist often has several entries with the same name (HD/FHD variants,
// backups with different tvg-ids), so every name index maps to a LIST of
// canonical keys: all of them must receive the programme.
type Data struct {
	TvgIDs   map[string]struct{}            // exact tvg-id values
	TvgNames map[string]struct{}            // exact tvg-name values
	IDToName map[string]string              // canonical key -> display name
	Canon    map[string]struct{}            // one canonical key per playlist entry
	CanonCC  map[string]map[string]struct{} // canonical key -> countries of the entry (name marker and/or id suffix)

	NameCanon map[string][]string // exact tvg-name -> canonical keys
	NormNames map[string][]string // normalized name -> canonical keys
	// ByCountry: country -> space-free normalized name without country marker -> canonical keys
	ByCountry map[string]map[string][]string
	// ByBase: space-free normalized name without country marker -> country -> canonical keys
	ByBase map[string]map[string][]string

	// Overrides: EPG channel id (as written in the sources) -> canonical keys that
	// the user bound to it by hand.
	Overrides map[string][]string
}

// Match is one playlist channel an EPG channel can serve, with a score.
type Match struct {
	Canonical string
	Score     int
	Exact     bool // exact tvg-id / tvg-name hit, as opposed to a fuzzy name match
	Override  bool // bound by hand in name_aliases.txt
}

func addUnique(m map[string][]string, key, val string) {
	for _, v := range m[key] {
		if v == val {
			return
		}
	}
	m[key] = append(m[key], val)
}

// Parse reads an M3U8 playlist and extracts channel identifiers.
func Parse(path string) (*Data, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	d := &Data{
		TvgIDs:    make(map[string]struct{}),
		TvgNames:  make(map[string]struct{}),
		IDToName:  make(map[string]string),
		Canon:     make(map[string]struct{}),
		CanonCC:   make(map[string]map[string]struct{}),
		NameCanon: make(map[string][]string),
		NormNames: make(map[string][]string),
		ByCountry: make(map[string]map[string][]string),
		ByBase:    make(map[string]map[string][]string),
		Overrides: make(map[string][]string),
	}

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)

	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "#EXTINF") {
			continue
		}

		var tid, tname, tail string
		if m := reTvgID.FindStringSubmatch(line); m != nil {
			tid = strings.TrimSpace(m[1])
		}
		if m := reTvgName.FindStringSubmatch(line); m != nil {
			tname = strings.TrimSpace(m[1])
		}
		if idx := strings.Index(line, ","); idx >= 0 {
			tail = strings.TrimSpace(line[idx+1:])
		}

		// Players look a channel up by tvg-id, falling back to the name.
		canonical := firstNonEmpty(tid, tname, tail)
		if canonical == "" {
			continue
		}
		d.Canon[canonical] = struct{}{}

		if tid != "" {
			d.TvgIDs[tid] = struct{}{}
			if _, ok := d.IDToName[tid]; !ok {
				d.IDToName[tid] = firstNonEmpty(tname, tail, tid)
			}
		}
		if tname != "" {
			d.TvgNames[tname] = struct{}{}
			addUnique(d.NameCanon, tname, canonical)
			if _, ok := d.IDToName[tname]; !ok {
				d.IDToName[tname] = firstNonEmpty(tail, tname)
			}
		}

		idCC := ""
		idName := ""
		if tid != "" {
			idCC = normalize.IDCountry(tid)
			idName = strings.ReplaceAll(tid, ".", " ")
		}
		for _, dn := range []string{tname, tail} {
			if dn == "" {
				continue
			}
			for _, norm := range normalize.Variants(dn) {
				if norm != "" {
					addUnique(d.NormNames, norm, canonical)
				}
			}
		}
		if idName != "" {
			for _, norm := range normalize.Variants(idName) {
				if norm != "" {
					addUnique(d.NormNames, norm, tid)
				}
			}
		}

		// Country-aware indexes. An entry can carry several countries: "DAZN 2 FHD FR"
		// with id "DAZN2FR.be" is a French-language Belgian feed, so both FR and BE
		// sources are acceptable. The tvg-id is a name source too: "CanalplusSport2.cz".
		ccs := make(map[string]struct{})
		if idCC != "" {
			ccs[idCC] = struct{}{}
		}
		var allBases [][]string
		for _, dn := range []string{tname, tail, idName} {
			if dn == "" {
				continue
			}
			bases, cc := normalize.SplitCountryAll(dn)
			if cc != "" {
				ccs[cc] = struct{}{}
			}
			allBases = append(allBases, bases)
		}
		if len(ccs) > 0 {
			if d.CanonCC[canonical] == nil {
				d.CanonCC[canonical] = make(map[string]struct{})
			}
			for cc := range ccs {
				d.CanonCC[canonical][cc] = struct{}{}
				for _, bases := range allBases {
					for _, base := range bases {
						key := normalize.Compact(base)
						if key == "" {
							continue
						}
						if d.ByCountry[cc] == nil {
							d.ByCountry[cc] = make(map[string][]string)
						}
						addUnique(d.ByCountry[cc], key, canonical)
						if d.ByBase[key] == nil {
							d.ByBase[key] = make(map[string][]string)
						}
						addUnique(d.ByBase[key], cc, canonical)
					}
				}
			}
		}
	}

	return d, scanner.Err()
}

// SetOverrides binds playlist channels to EPG channel ids by hand.
// key is a tvg-id (or the tvg-name of an entry without tvg-id; a tvg-name that
// belongs to entries with ids binds all of them). It returns the keys that match
// nothing in the playlist, so the caller can warn.
func (d *Data) SetOverrides(m map[string][]string) (unknown []string) {
	for key, ids := range m {
		var targets []string
		if _, ok := d.Canon[key]; ok {
			targets = []string{key}
		} else {
			targets = d.NameCanon[key]
		}
		if len(targets) == 0 {
			unknown = append(unknown, key)
			continue
		}
		for _, id := range ids {
			for _, t := range targets {
				addUnique(d.Overrides, id, t)
			}
		}
	}
	return unknown
}

// AllKeys returns one canonical key per playlist entry: the tvg-id when the
// entry has one (that is what players look up), otherwise tvg-name or title.
func (d *Data) AllKeys() map[string]struct{} {
	all := make(map[string]struct{}, len(d.Canon))
	for k := range d.Canon {
		all[k] = struct{}{}
	}
	return all
}

// MatchChannel returns every playlist channel an EPG channel can serve, scored.
//
// Exact tvg-id / tvg-name hits are authoritative. Name-based hits are rejected
// when both countries are known and differ (so "Sport TV HD AZ" never takes the
// Portuguese "Sport TV") and get a bonus when they agree. For sources with no
// country information a name match is accepted only when the playlist has that
// name in exactly one country. fileCC is the country of the source file
// ("" for multi-country sources).
func (d *Data) MatchChannel(epgID string, displayNames []string, fileCC string) []Match {
	chanCC := normalize.ChanCountry(epgID, displayNames, fileCC)
	best := make(map[string]int)
	exactHit := make(map[string]bool)
	overrideHit := make(map[string]bool)
	for _, c := range d.Overrides[epgID] {
		best[c] = 200
		overrideHit[c] = true
	}

	consider := func(canon string, base int, exact bool) {
		score := base
		if !exact {
			if pcc := d.CanonCC[canon]; len(pcc) > 0 && chanCC != "" {
				if _, ok := pcc[chanCC]; !ok {
					return
				}
				score += 20
			}
		}
		score += d.fileBonus(canon, fileCC)
		if exact {
			exactHit[canon] = true
		}
		if score > best[canon] {
			best[canon] = score
		}
	}
	considerAll := func(list []string, base int) {
		for _, c := range list {
			consider(c, base, false)
		}
	}

	if _, ok := d.TvgIDs[epgID]; ok {
		consider(epgID, 100, true)
	}
	for _, c := range d.NameCanon[epgID] {
		consider(c, 90, true)
	}
	for _, dn := range displayNames {
		considerAll(d.NameCanon[dn], 80)
		for _, v := range normalize.Variants(dn) {
			considerAll(d.NormNames[v], 60)
		}
	}
	idText := strings.ReplaceAll(epgID, ".", " ")
	for _, v := range normalize.Variants(idText) {
		considerAll(d.NormNames[v], 50)
	}

	if chanCC != "" {
		// Ignore spaces and the country marker itself: "ESPN 2 US" == "ESPN2".
		if m := d.ByCountry[chanCC]; m != nil {
			for _, dn := range displayNames {
				bases, _ := normalize.SplitCountryAll(dn)
				for _, b := range bases {
					considerAll(m[normalize.Compact(b)], 65)
				}
			}
			bases, _ := normalize.SplitCountryAll(idText)
			for _, b := range bases {
				considerAll(m[normalize.Compact(b)], 55)
			}
		}
	} else {
		// Unknown source country: accept only unambiguous names.
		for _, dn := range displayNames {
			bases, _ := normalize.SplitCountryAll(dn)
			for _, b := range bases {
				if byCC := d.ByBase[normalize.Compact(b)]; d.unambiguous(byCC) {
					for _, list := range byCC {
						considerAll(list, 40)
					}
				}
			}
		}
	}

	out := make([]Match, 0, len(best))
	for c, s := range best {
		out = append(out, Match{Canonical: c, Score: s, Exact: exactHit[c], Override: overrideHit[c]})
	}
	return out
}

// fileBonus prefers a source dedicated to the channel's own country over
// multi-country aggregators when the scores are otherwise equal.
func (d *Data) fileBonus(canon, fileCC string) int {
	if _, ok := d.CanonCC[canon][fileCC]; fileCC != "" && ok {
		return 5
	}
	return 0
}

// unambiguous reports whether every playlist channel behind a country-less name
// shares a country; "Sport TV PT" and "Sport TV AZ" do not, so the name is skipped.
func (d *Data) unambiguous(byCC map[string][]string) bool {
	var canons []string
	seen := make(map[string]bool)
	for _, list := range byCC {
		for _, c := range list {
			if !seen[c] {
				seen[c] = true
				canons = append(canons, c)
			}
		}
	}
	for i := 0; i < len(canons); i++ {
		for j := i + 1; j < len(canons); j++ {
			if disjoint(d.CanonCC[canons[i]], d.CanonCC[canons[j]]) {
				return false
			}
		}
	}
	return len(canons) > 0
}

func disjoint(a, b map[string]struct{}) bool {
	for k := range a {
		if _, ok := b[k]; ok {
			return false
		}
	}
	return true
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
