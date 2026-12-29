package xmlscan

import (
	"bufio"
	"compress/gzip"
	"io"
	"os"
	"regexp"
	"strings"
)

var (
	ReChanOpen    = regexp.MustCompile(`(?i)<channel[\s>]`)
	ReChanClose   = regexp.MustCompile(`(?i)</channel>`)
	ReChannelID   = regexp.MustCompile(`(?i)<channel\b[^>]*\bid="([^"]*)"`)
	ReDisplayName = regexp.MustCompile(`(?i)<display-name\b[^>]*>([^<]*)</display-name>`)
	ReProgOpen    = regexp.MustCompile(`(?i)<programme[\s>]`)
	ReProgClose   = regexp.MustCompile(`(?i)</programme>`)
	ReProgChannel = regexp.MustCompile(`(?i)<programme\b[^>]*\bchannel="([^"]*)"`)
	ReProgStart   = regexp.MustCompile(`(?i)<programme\b[^>]*\bstart="([^"]*)"`)
	ReTitle       = regexp.MustCompile(`(?i)<title\b[^>]*>([^<]*)</title>`)
)

// OpenReader opens a file for line-by-line reading.
// .gz files are transparently decompressed using Go's built-in gzip.
// Returns reader and a closer function.
func OpenReader(path string) (io.Reader, func(), error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}

	if strings.HasSuffix(path, ".gz") {
		gz, err := gzip.NewReader(f)
		if err != nil {
			f.Close()
			return nil, nil, err
		}
		closer := func() { gz.Close(); f.Close() }
		return gz, closer, nil
	}

	return f, func() { f.Close() }, nil
}

// ScanLines returns a bufio.Scanner for a reader with a large buffer.
func ScanLines(r io.Reader) *bufio.Scanner {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 4<<20), 4<<20) // 4 MB line buffer
	return sc
}

// ExtractAttr extracts the first capture group from re applied to block.
func ExtractAttr(re *regexp.Regexp, block string) string {
	if m := re.FindStringSubmatch(block); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// FindAll returns all first capture groups from re applied to block.
func FindAll(re *regexp.Regexp, block string) []string {
	matches := re.FindAllStringSubmatch(block, -1)
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if v := strings.TrimSpace(m[1]); v != "" {
			out = append(out, v)
		}
	}
	return out
}
