package kbhandler

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"strings"
)

type crawlURL struct {
	Requested string
	Canonical string
	Aliases   []string
}

// prepareCrawlURLs validates the complete request before deduplicating it.
func prepareCrawlURLs(urls []string, limit int) ([]crawlURL, error) {
	if limit <= 0 || len(urls) == 0 || len(urls) > limit {
		return nil, fmt.Errorf("crawl URL list is empty or exceeds the configured limit (MID-20261207-19)")
	}
	seen := make(map[string]int, len(urls))
	result := make([]crawlURL, 0, len(urls))
	for _, raw := range urls {
		canonical, err := canonicalCrawlURL(raw)
		if err != nil {
			return nil, err
		}
		if index, exists := seen[canonical]; exists {
			result[index].Aliases = append(result[index].Aliases, strings.TrimSpace(raw))
		} else {
			seen[canonical] = len(result)
			result = append(result, crawlURL{Requested: strings.TrimSpace(raw), Canonical: canonical, Aliases: []string{strings.TrimSpace(raw)}})
		}
	}
	return result, nil
}

// crawlFingerprint normalizes transport line endings and empty boundary lines.
// Spaces and tabs are preserved: Markdown uses them for indentation, hard line
// breaks, and literal content in fenced blocks. The inputs.md5 field stores it.
func crawlFingerprint(markdown string) string {
	markdown = strings.ReplaceAll(markdown, "\r\n", "\n")
	markdown = strings.ReplaceAll(markdown, "\r", "\n")
	normalized := strings.Trim(markdown, "\n")
	digest := md5.Sum([]byte(normalized))
	return hex.EncodeToString(digest[:])
}
