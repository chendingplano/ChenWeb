package kbhandler

import "testing"

func TestCheckCrawlURL(t *testing.T) {
	for _, raw := range []string{
		"http://127.0.0.1/", "http://10.1.2.3/", "http://172.16.0.1/", "http://192.168.0.1/",
		"http://169.254.169.254/", "http://[::1]/", "http://[::ffff:127.0.0.1]/", "http://[fc00::1]/",
		"http://[fe80::1]/", "http://0.0.0.0/", "http://100.64.0.1/", "http://192.0.2.1/",
		"http://198.18.0.1/", "http://224.0.0.1/", "http://255.255.255.255/", "http://[2001:db8::1]/",
		"http://[64:ff9b::7f00:1]/", "http://[2002:7f00:1::]/", "file:///tmp/a",
	} {
		t.Run(raw, func(t *testing.T) {
			if _, err := checkCrawlURL(raw); err == nil {
				t.Errorf("accepted nonpublic destination %s", raw)
			}
		})
	}
	for _, raw := range []string{"https://93.184.216.34/", "https://[2606:4700:4700::1111]/"} {
		if _, err := checkCrawlURL(raw); err != nil {
			t.Errorf("rejected public address: %v", err)
		}
	}
	// Names are never resolved here; the guarded service resolves and checks them.
	got, err := checkCrawlURL("HTTPS://EXAMPLE.COM:443/?utm_source=x#top")
	if err != nil || got != "https://example.com/" {
		t.Fatalf("got %q, %v", got, err)
	}
}
