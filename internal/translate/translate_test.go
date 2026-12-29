package translate

import (
        "os"
        "path/filepath"
        "testing"
)

// newTestTranslator writes the given dictionary files into a temp dir and
// loads them.
func newTestTranslator(t *testing.T, files map[string]string) *Translator {
        t.Helper()
        dir := t.TempDir()
        for name, content := range files {
                if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
                        t.Fatal(err)
                }
        }
        tr, err := Load(dir)
        if err != nil {
                t.Fatal(err)
        }
        return tr
}

var testDicts = map[string]string{
        "en.txt": `football = футбол
soccer = футбол
basketball = баскетбол
hockey = хоккей
cricket = крикет
!news = новости
!weather = погода
!match = матч
college football = студенческий футбол
highlights = обзор
match highlights = обзор матча
premier league = Премьер-лига
england = Англия
grand prix = Гран-при
`,
        "common.txt": `!sport = спорт
tennis = теннис
`,
        "keep.txt": `NBA Today
Sky Sports News
`,
        "rules.txt": `\s+v(?:s\.?)?\s+ => " — "
^highlights\s*[:\-–—]\s* => "Обзор: "
`,
}

func TestTranslate(t *testing.T) {
        tr := newTestTranslator(t, testDicts)
        cases := map[string]string{
                // --- show names stay whole
                "NBA Today":                           "NBA Today",
                "Sky Sports News":                     "Sky Sports News",
                "College Football Live":               "College Football Live",
                "NFL Game Day":                        "NFL Game Day",
                "Hockey Central Tonight":              "Hockey Central Tonight",
                "Late Football Club":                  "Late Football Club",
                "Women's Football Weekly":             "Women's Football Weekly",
                "Rugby League World Cup":              "Rugby League World Cup",
                "Basketball Past, Present and Future": "Basketball Past, Present and Future",
                // --- abbreviations are never translated or mangled
                "NBA Basketball":               "NBA баскетбол",
                "NBA BASKETBALL":               "NBA БАСКЕТБОЛ",
                "NHL Hockey":                   "NHL хоккей",
                "NFL Football":                 "NFL футбол",
                "ESL-Event - Counter-Strike 2": "ESL-Event - Counter-Strike 2",
                "F1 Grand Prix":                "F1 Гран-при",
                "WTA 2026 Final Highlights":    "WTA 2026 Final Highlights",
                // --- segments: genre words translate, name parts stay
                "Nogomet. SAŽETAK. Liga Prvaka":     "Nogomet. SAŽETAK. Liga Prvaka",
                "Football: England, Premier League": "Футбол: Англия, Премьер-лига",
                "College Football":                  "Студенческий футбол",
                "MATCH HIGHLIGHTS 26/27":            "ОБЗОР МАТЧА 26/27",
                "Cricket Highlights":                "Крикет обзор",
                "News":                              "Новости",
                "News, Weather":                     "Новости, погода",
                "T20: New Zealand vs India":         "T20: New Zealand — India",
                "Highlights: Arsenal - Chelsea":     "Обзор: Arsenal - Chelsea",
                "Football":                          "Футбол",
                "Footbol Xyzzy Qwerty":              "Footbol Xyzzy Qwerty",
        }
        for in, want := range cases {
                if got := tr.Translate(in, ""); got != want {
                        t.Errorf("Translate(%q) =\n  %q\nwant:\n  %q", in, got, want)
                }
        }
}

func TestTranslateLangDict(t *testing.T) {
        tr := newTestTranslator(t, testDicts)
        // lang="en" must not use dictionaries of other languages, common is always on
        if got := tr.Translate("Tennis", "en"); got != "Теннис" {
                t.Errorf("Translate(Tennis, en) = %q", got)
        }
}

func TestIsAbbrevToken(t *testing.T) {
        words := map[string]struct{}{"news": {}, "uefa": {}}
        yes := []string{"NBA", "UEFA2", "F1", "TV2", "T20Is", "HD", "ESPN"}
        no := []string{"News", "news", "Bundesliga", "2026", "A", "iPhone", "UEFA"}
        for _, tok := range yes {
                if !isAbbrevToken(tok, words) {
                        t.Errorf("isAbbrevToken(%q) = false, want true", tok)
                }
        }
        for _, tok := range no {
                if isAbbrevToken(tok, words) {
                        t.Errorf("isAbbrevToken(%q) = true, want false", tok)
                }
        }
}

// TestTranslateRealDicts runs cases from the live production dictionaries
// (epg_go/dict). All expectations were verified with
// ./epg_translate_bin -f against the 2026-11-10 report dumps.
func TestTranslateRealDicts(t *testing.T) {
        tr, err := Load(filepath.Join("..", "..", "dict"))
        if err != nil {
                t.Skipf("no dict/ directory: %v", err)
        }
        cases := []struct {
                in, lang, want string
        }{
                // "No X Today" fillers (rules fire before EVENT is masked as a brand)
                {"No EVENT Today", "", "Сегодня событий нет"},
                {"No Game Today", "", "Сегодня игр нет"},
                {"No Match Today", "", "Сегодня матчей нет"},
                {"No Data", "", "Нет данных"},
                // EPG templates: date kept, 12h clock converted, EST preserved
                {"Next Game: NHL Hockey on 2026-11-14 at 07:00PM EST", "", "Следующая игра: Хоккей NHL 2026-11-14 в 19:00 EST"},
                // brand + sport: natural Russian word order
                {"NHL Hockey", "", "Хоккей NHL"},
                {"NBA Basketball", "", "Баскетбол NBA"},
                {"NFL Football", "", "Американский футбол NFL"},
                // English league / country names reach every language tag
                {"Fußball: England, Premier League", "de", "Футбол: Англия, Премьер-лига"},
                {"Fußball: 2. Bundesliga", "de", "Футбол: Вторая Бундеслига"},
                {"10. Kolejka Premier League", "fr", "10 тур Премьер-лига"},
                // languages without a dictionary fall back to all dictionaries
                {"Nashville Predators – St. Louis Blues. Hokej. NHL", "hr", "Nashville Predators – St. Louis Blues. Хоккей. NHL"},
                {"Manchester City – Brighton. Fudbal. ENGLESKI LIGA KUP", "hr", "Manchester City – Brighton. Футбол. Кубок английской лиги"},
                {"ICC Women's World Cup Cricket. Semi-Final: England v South Africa.", "ru", "ICC Women's World Cup Cricket. Полуфинал: Англия — Южная Африка."},
                {"Piłka nożna: Liga Narodów - mecz: Włochy - Francja", "pl", "Футбол: Лига наций - Матч: Италия - Франция"},
                // "A v B" only between capitalised names; Czech "v" stays
                {"England v India", "", "Англия — Индия"},
                {"Watford v Middlesbrough", "", "Watford — Middlesbrough"},
                {"Týden v motorsportu", "", "Týden v motorsportu"},
                // channel brands survive untouched
                {"Tennis Channel Live at the Finals", "", "Tennis Channel Live at the Finals"},
                {"heute - in Deutschland", "de", "heute - in Deutschland"},
                // leagues spelled apart and together
                {"La Liga", "", "Ла Лига"},
                {"LaLiga", "", "Ла Лига"},
                {"Primeira Liga", "", "Примейра-лига"},
                // ordinals and episode markers
                {"1st ODI: New Zealand vs. India; One-Day International Cricket", "", "1-й ODI: Новая Зеландия — Индия; Крикет ODI"},
                {"Taco to Tikka Season 2 – Bhuj | E06", "", "Taco to Tikka 2 сезон – Bhuj | 6 серия"},
                {"E60. Still They Run.", "", "E60. Still They Run."},
                // other-language dates and counters
                {"Puntata del 08/11/2026", "", "Выпуск от 08/11/2026"},
                {"CEREMONIES DU 11 NOVEMBRE 2026", "", "CEREMONIES DU 11 НОЯБРЯ 2026"},
                {"Cu sânge rece Sezonul 3 - Episodul 8", "", "Cu sânge rece 3 сезон - 8 серия"},
                // guards: no half-translated sentences
                {"Tennis: Finale de la WTA 2026", "fr", "Теннис: Финал WTA 2026"},
                {"La victoire est en elles", "fr", "La victoire est en elles"},
                {"Business Today", "en", "Бизнес сегодня"},
                // Greek titles
                {"Live: Τένις: ATP 250 2026", "", "Прямой эфир: Теннис: ATP 250 2026"},
                // fifth iteration: hybrids from run 3 are gone
                {"Hotel Transylvania: The Series", "", "Отель Трансильвания: Сериал"},
                // sixth iteration (run 4): show names stay whole, songs keep their titles
                {"E-Type - Life ft. Nana Hedin", "", "E-Type - Life ft. Nana Hedin"},
                {"Chris Brown - This Christmas", "", "Chris Brown - This Christmas"},
                {"Die Welt am Abend", "de", "Мир вечером"},
                {"NASCAR Classics: Cup Series", "", "NASCAR Классика: Кубок"},
                {"Forensic Files II - Season 03", "", "Медицинские детективы II - 03 сезон"},
                {"Wheelchair Rugby League World Cup. Pool A: England - Ireland", "", "Кубок мира по регби-лиге на колясках. Pool A: Англия - Ирландия"},
                {"The Tom and Jerry Show", "", "Шоу Тома и Джерри"},
                {"Die Tom und Jerry Show", "de", "Шоу Тома и Джерри"},
                {"Best of the Best", "", "Лучшее из лучших"},
                {"TEORIA BIG BANG", "", "ТЕОРИЯ БОЛЬШОГО ВЗРЫВА"},
                {"Wetterblick um die Welt", "de", "Прогноз погоды по всему миру"},
                {"wetter.com Livecams", "de", "Wetter.com веб-камеры"},
                {"wetter.com Livecams Zeitraffer", "de", "Wetter.com веб-камеры таймлапс"},
                {"UEFA Champions League", "", "Лига чемпионов УЕФА"},
                {"UEFA Nations League", "", "Лига наций УЕФА"},
                {"UEFA Europa Conference League", "", "Лига конференций УЕФА"},
                {"Global Week-End", "de", "Global Week-End"},
                {"Avenged Sevenfold - Bat Country [Official Music Video]", "", "Avenged Sevenfold - Bat Country [Официальный музыкальный клип]"},
        }
        for _, c := range cases {
                if got := tr.Translate(c.in, c.lang); got != c.want {
                        t.Errorf("Translate(%q, %q) =\n  %q\nwant:\n  %q", c.in, c.lang, got, c.want)
                }
        }
}

func TestFixHomoglyphs(t *testing.T) {
	cases := []struct{ in, want string }{
		{"C\u0432\u0438\u043d\u043a\u0430 \u041f\u0435\u043f\u043f\u0430", "\u0421\u0432\u0438\u043d\u043a\u0430 \u041f\u0435\u043f\u043f\u0430"}, // Latin C + Cyrillic
		{"\u0421\u043ce\u043f\u0430a \u044f", "\u0421\u043c\u0435\u043f\u0430\u0430 \u044f"},              // Latin e, a inside a Cyrillic word
		{"Free\u0414\u041e\u041c UA", "Free\u0414\u041e\u041c UA"},                                   // F, r have no twin: brand kept
		{"Return to Paradise", "Return to Paradise"},                           // pure Latin: untouched
		{"\u0421\u0432\u0438\u043d\u043a\u0430 \u041f\u0435\u043f\u043f\u0430", "\u0421\u0432\u0438\u043d\u043a\u0430 \u041f\u0435\u043f\u043f\u0430"}, // already clean
	}
	for _, c := range cases {
		if got := FixHomoglyphs(c.in); got != c.want {
			t.Errorf("FixHomoglyphs(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// A segment is translated only when every foreign word in it is covered by a
// dictionary match: no half-translated phrases like "Return to Англия".
func TestTranslateStrictSegments(t *testing.T) {
	tr := newTestTranslator(t, map[string]string{"en.txt": testDicts["en.txt"]})
	cases := []struct{ in, want string }{
		{"Return to England", "Return to England"},            // "to" stays: a phrase, not a label
		{"Premier League Fever", "Premier League Fever"},      // "Fever" is unknown
		{"Football: Premier League", "Футбол: Премьер-лига"},  // every segment fully known
		{"Football: Fever Pitch", "Футбол: Fever Pitch"},      // blocked segment stays, known one is translated
		{"Match Fever", "Match Fever"},                        // "match" only occurs inside a phrase: not covered
	}
	for _, c := range cases {
		if got := tr.Translate(c.in, "en"); got != c.want {
			t.Errorf("Translate(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// Greek titles are translated too (no Latin letters in them), and dictionary
// keys match regardless of accents, capitals and the final sigma.
func TestTranslateGreek(t *testing.T) {
	tr := newTestTranslator(t, map[string]string{
		"el.txt": "ποδόσφαιρο = футбол\nτότεναμ = Тоттенхэм\nκρίσταλ πάλας = Кристал Пэлас\n",
	})
	cases := []struct{ in, want string }{
		{"Ποδόσφαιρο: Τότεναμ - Κρίσταλ Πάλας", "Футбол: Тоттенхэм - Кристал Пэлас"},
		{"ΠΟΔΟΣΦΑΙΡΟ: ΤΟΤΕΝΑΜ - ΚΡΙΣΤΑΛ ΠΑΛΑΣ", "ФУТБОЛ: ТОТТЕНХЭМ - КРИСТАЛ ПЭЛАС"},
		{"Ποδόσφαιρο: Νέα Σμύρνη", "Футбол: Νέα Σμύρνη"}, // unknown Greek name stays
	}
	for _, c := range cases {
		if got := tr.Translate(c.in, "el"); got != c.want {
			t.Errorf("Translate(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// Hebrew has no capitals: a Hebrew title must not come out in ALL CAPS, and the
// old language code "iw" selects the Hebrew dictionary.
func TestTranslateHebrew(t *testing.T) {
	tr := newTestTranslator(t, map[string]string{
		"he.txt": "כדורגל = футбол\nמכבי תל אביב = Маккаби Тель-Авив\nמבט מבפנים = Взгляд изнутри\n",
	})
	cases := []struct{ in, lang, want string }{
		{"כדורגל: מכבי תל אביב", "he", "Футбол: Маккаби Тель-Авив"},
		{"כדורגל: מכבי תל אביב", "iw", "Футбол: Маккаби Тель-Авив"},
		{"מבט מבפנים - Football NCAA", "he", "Взгляд изнутри - Football NCAA"},
		{"תוכנית לא מוכרת", "he", "תוכנית לא מוכרת"}, // unknown Hebrew stays
	}
	for _, c := range cases {
		if got := tr.Translate(c.in, c.lang); got != c.want {
			t.Errorf("Translate(%q, %q) = %q, want %q", c.in, c.lang, got, c.want)
		}
	}
}

// Bulgarian is Cyrillic but must be translated; every other language leaves
// Cyrillic titles alone.
func TestTranslateBulgarian(t *testing.T) {
	tr := newTestTranslator(t, map[string]string{
		"bg.txt": "спортни новини = спортивные новости\nна живо = в прямом эфире\nхокей = хоккей\n",
	})
	if got := tr.Translate("Хокей на живо", "bg"); got != "Хоккей в прямом эфире" {
		t.Errorf("bg: got %q", got)
	}
	if got := tr.Translate("Спортни новини", "bg-BG"); got != "Спортивные новости" {
		t.Errorf("bg-BG: got %q", got)
	}
	for _, lang := range []string{"ru", "sr", ""} {
		if got := tr.Translate("Хокей на живо", lang); got != "Хокей на живо" {
			t.Errorf("lang %q must leave Cyrillic alone, got %q", lang, got)
		}
	}
}

// An untranslated Hebrew word must block the segment like an untranslated
// Latin word does: Hebrew has no lower case, so it used to slip through.
func TestHebrewLeftoverBlocksSegment(t *testing.T) {
	tr := newTestTranslator(t, map[string]string{"he.txt": "משחק = матч\nספורט = спорт\n"})
	if got := tr.Translate("50 שנים של ספורט", "he"); got != "50 שנים של ספורט" {
		t.Errorf("half-translated Hebrew title: %q", got)
	}
	if got := tr.Translate("משחק ספורט", "he"); got != "Матч спорт" {
		t.Errorf("fully known Hebrew title: %q", got)
	}
}
