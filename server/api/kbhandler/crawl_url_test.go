package kbhandler

import "testing"

func TestCanonicalCrawlURL(t *testing.T) {
	tests := []struct{ input, want string }{
		{"HTTPS://Example.COM:443/a?utm_source=x&b=2#part", "https://example.com/a?b=2"},
		{"http://Example.com:80", "http://example.com/"},
		{"http://Example.com:00080", "http://example.com/"},
		{"https://Example.com:00443", "https://example.com/"},
		{"https://Example.com:08443", "https://example.com:8443/"},
		{"https://example.com:8443/a?x=1&x=2", "https://example.com:8443/a?x=1&x=2"},
		{"https://[2001:db8::1]:443/", "https://[2001:db8::1]/"},
		{"https://example.com/?b=2&utm_medium=mail&a=1", "https://example.com/?b=2&a=1"},
	}
	for _, tt := range tests {
		got, err := canonicalCrawlURL(tt.input)
		if err != nil || got != tt.want {
			t.Errorf("canonicalCrawlURL(%q) = %q, %v; want %q", tt.input, got, err, tt.want)
		}
	}
}

func TestPrepareCrawlURLs(t *testing.T) {
	got, err := prepareCrawlURLs([]string{"https://EXAMPLE.com/a?utm_source=x", "https://example.com/a", "https://example.com/b"}, 200)
	if err != nil || len(got) != 2 || got[0].Requested != "https://EXAMPLE.com/a?utm_source=x" || got[0].Canonical != "https://example.com/a" {
		t.Fatalf("unexpected URLs: %#v, %v", got, err)
	}
	if _, err := prepareCrawlURLs([]string{"https://example.com", "file:///tmp/a"}, 200); err == nil {
		t.Fatal("invalid URL accepted")
	}
	if _, err := prepareCrawlURLs([]string{"https://example.com", "https://example.com"}, 1); err == nil {
		t.Fatal("list limit not enforced before deduplication")
	}
	if _, err := prepareCrawlURLs(nil, 200); err == nil {
		t.Fatal("empty list accepted")
	}
}

func TestCrawlFingerprintNormalizesSpacing(t *testing.T) {
	if crawlFingerprint("# Title\r\n\r\nText\r\n") != crawlFingerprint("# Title\n\nText\n") {
		t.Fatal("equivalent line endings produced different fingerprints")
	}
	if crawlFingerprint("# Title\nText") == crawlFingerprint("# Title\nChanged") {
		t.Fatal("content change was not detected")
	}
}

func TestCanonicalCrawlURLRejectsInvalid(t *testing.T) {
	for _, input := range []string{"", "ftp://example.com", "https:///missing", "https://user:pass@example.com", "https://example.com:99999", "https://example.com/?x=%zz"} {
		if _, err := canonicalCrawlURL(input); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
}

func TestCrawlFingerprintPreservesMarkdownMeaning(t *testing.T) {
	for _, pair := range [][2]string{
		{"first  \nsecond", "first\nsecond"},
		{"    code\n", "code\n"},
		{"```\nvalue \n```", "```\nvalue\n```"},
		{"text\t\nnext", "text\nnext"},
	} {
		if crawlFingerprint(pair[0]) == crawlFingerprint(pair[1]) {
			t.Errorf("meaningful Markdown change ignored: %q and %q", pair[0], pair[1])
		}
	}
}
