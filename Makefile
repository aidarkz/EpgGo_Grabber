.PHONY: all test clean

all: epg_download_bin epg_match_bin epg_extract_bin epg_translate_bin

epg_download_bin:
	go build -o $@ ./cmd/download

epg_match_bin:
	go build -o $@ ./cmd/match

epg_extract_bin:
	go build -o $@ ./cmd/extract

epg_translate_bin:
	go build -o $@ ./cmd/translate

test:
	go test ./...

clean:
	rm -f epg_download_bin epg_match_bin epg_extract_bin epg_translate_bin
