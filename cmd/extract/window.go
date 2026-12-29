package main

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Окно хранения программ в итоговом EPG.
// По умолчанию: 3 дня назад и 4 дня вперёд (переопределяется переменными окружения
// EPG_KEEP_DAYS_BACK и EPG_KEEP_DAYS_AHEAD; 0 или отрицательное = без ограничения).
var (
	winFrom, winTo time.Time
	winOn          bool
	reStopAttr     = regexp.MustCompile(`(?i)\bstop="([^"]*)"`)
)

func envDays(name string, def int) int {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func init() {
	back := envDays("EPG_KEEP_DAYS_BACK", 3)
	ahead := envDays("EPG_KEEP_DAYS_AHEAD", 4)
	if back > 0 && ahead > 0 {
		now := time.Now()
		winFrom = now.Add(-time.Duration(back) * 24 * time.Hour)
		winTo = now.Add(time.Duration(ahead) * 24 * time.Hour)
		winOn = true
	}
}

func winParse(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse("20060102150405 -0700", s); err == nil {
		return t, true
	}
	if len(s) >= 14 {
		if t, err := time.Parse("20060102150405", s[:14]); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// inWindow: true, если программа попадает в окно хранения или даты не разобрались
// (тогда программу не трогаем).
func inWindow(start, block string) bool {
	if !winOn {
		return true
	}
	st, ok := winParse(start)
	if !ok {
		return true
	}
	if !st.Before(winTo) {
		return false
	}
	if m := reStopAttr.FindStringSubmatch(block); m != nil {
		if en, ok := winParse(m[1]); ok && !en.After(winFrom) {
			return false
		}
	} else if st.Before(winFrom) {
		return false
	}
	return true
}
