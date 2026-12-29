package normalize

import "testing"

func TestName(t *testing.T) {
        cases := map[string]string{
                "Sport ᴴᴰ":                   "sport",
                "Eurosport ᶠᴴᴰ":              "eurosport",
                "Discovery ⁴ᴷ":               "discovery",
                "Canal+ Sport 2 CZ FHD":      "canal plus sport 2 cz",
                "CZ - Canal plus Sport 2":    "canal plus sport 2",
                "[TV4SPL4] TV4 Sport Live 4": "tv4 sport live 4",
                "ТНТ +2":                     "тнт plus2",
                "Pink Plus":                  "pink plus",
        }
        for in, want := range cases {
                if got := Name(in); got != want {
                        t.Errorf("Name(%q) = %q, want %q", in, got, want)
                }
        }
}

func TestSetAliases(t *testing.T) {
        SetAliases(map[string]string{"s spor+": "s sport plus"})
        cases := map[string]string{
                // playlist spelling and source spelling must meet in the middle
                "S Spor+ 1":      "s sport plus 1",
                "S Sport Plus 1": "s sport plus 1",
                "S SPOR+ 1 HD":   "s sport plus 1",
                // other channels must be untouched
                "Pink Plus": "pink plus",
        }
        for in, want := range cases {
                if got := Name(in); got != want {
                        t.Errorf("Name(%q) = %q, want %q", in, got, want)
                }
        }
}

func TestSplitCountry(t *testing.T) {
        cases := []struct{ in, base, cc string }{
                {"ESPN 2 HD US", "espn 2", "US"},
                {"US| ESPN 2", "espn 2", "US"},
                {"CZ - Canal plus Sport 2", "canal plus sport 2", "CZ"},
                {"Eurosport 4K RU", "eurosport", "RU"},
                {"Nova TV SR", "nova tv", "SR"},
                {"Pink", "pink", ""},
        }
        for _, c := range cases {
                base, cc := SplitCountry(c.in)
                if base != c.base || cc != c.cc {
                        t.Errorf("SplitCountry(%q) = (%q,%q), want (%q,%q)", c.in, base, cc, c.base, c.cc)
                }
        }
}
