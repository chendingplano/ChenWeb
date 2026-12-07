package kbhandler

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
)

type crawlTestResolver struct {
	addresses []netip.Addr
	err       error
	calls     int
	failAfter int
}

func (r *crawlTestResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	r.calls++
	if r.failAfter > 0 && r.calls <= r.failAfter {
		return r.addresses, nil
	}
	return r.addresses, r.err
}

func TestValidatePublicCrawlURL(t *testing.T) {
	for _, raw := range []string{
		"http://127.0.0.1/", "http://10.1.2.3/", "http://172.16.0.1/", "http://192.168.0.1/",
		"http://169.254.169.254/", "http://[::1]/", "http://[::ffff:127.0.0.1]/", "http://[fc00::1]/",
		"http://[fe80::1]/", "http://0.0.0.0/", "http://100.64.0.1/", "http://192.0.2.1/",
		"http://198.18.0.1/", "http://224.0.0.1/", "http://255.255.255.255/", "http://[2001:db8::1]/",
		"http://[64:ff9b::7f00:1]/", "http://[2002:7f00:1::]/", "file:///tmp/a",
	} {
		t.Run(raw, func(t *testing.T) {
			resolver := &crawlTestResolver{}
			if _, err := validatePublicCrawlURL(context.Background(), raw, resolver); err == nil {
				t.Errorf("accepted nonpublic destination %s", raw)
			}
			if resolver.calls != 0 {
				t.Fatal("literal destination triggered DNS")
			}
		})
	}
	for _, raw := range []string{"https://93.184.216.34/", "https://[2606:4700:4700::1111]/"} {
		if _, err := validatePublicCrawlURL(context.Background(), raw, &crawlTestResolver{}); err != nil {
			t.Errorf("rejected public address: %v", err)
		}
	}
}

func TestValidatePublicCrawlURLRejectsMixedDNS(t *testing.T) {
	for _, addresses := range [][]netip.Addr{
		nil,
		{netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("10.0.0.1")},
		{netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("::1")},
	} {
		if _, err := validatePublicCrawlURL(context.Background(), "https://example.com/", &crawlTestResolver{addresses: addresses}); err == nil {
			t.Fatalf("accepted mixed or absent DNS results: %v", addresses)
		}
	}
	if _, err := validatePublicCrawlURL(context.Background(), "https://example.com/", &crawlTestResolver{err: errors.New("DNS unavailable")}); err == nil {
		t.Fatal("ignored DNS failure")
	}
	resolver := &crawlTestResolver{addresses: []netip.Addr{netip.MustParseAddr("93.184.216.34")}}
	got, err := validatePublicCrawlURL(context.Background(), "HTTPS://EXAMPLE.COM:443/?utm_source=x#top", resolver)
	if err != nil || got != "https://example.com/" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestCrawlRejectsHostAssignedPublicAddress(t *testing.T) {
	local := func() ([]net.Addr, error) {
		return []net.Addr{&net.IPNet{IP: net.ParseIP("93.184.216.34"), Mask: net.CIDRMask(24, 32)}}, nil
	}
	resolver := &crawlTestResolver{addresses: []netip.Addr{netip.MustParseAddr("93.184.216.34")}}
	if _, err := validatePublicCrawlURL(context.Background(), "https://example.com/", resolver, local); err == nil {
		t.Fatal("accepted host-assigned public address")
	}
	connected := false
	dial := crawlPinnedDialContext(resolver, func(context.Context, string, string) (net.Conn, error) {
		connected = true
		return nil, errors.New("unexpected dial")
	}, local)
	if _, err := dial(context.Background(), "tcp", "example.com:443"); err == nil || connected {
		t.Fatalf("host service dial err=%v connected=%v", err, connected)
	}
}

func TestCrawlFailsClosedIfHostAddressesUnavailable(t *testing.T) {
	local := func() ([]net.Addr, error) { return nil, errors.New("interface enumeration unavailable") }
	if _, err := validatePublicCrawlURL(context.Background(), "https://93.184.216.34/", &crawlTestResolver{}, local); err == nil {
		t.Fatal("accepted URL without local host deny list")
	}
}

func TestCrawlPinnedDialConnectsOnlyToValidatedAddress(t *testing.T) {
	resolver := &crawlTestResolver{addresses: []netip.Addr{netip.MustParseAddr("93.184.216.34")}}
	var connected string
	peer, other := net.Pipe()
	defer other.Close()
	dial := crawlPinnedDialContext(resolver, func(_ context.Context, network, address string) (net.Conn, error) {
		connected = address
		return peer, nil
	})
	conn, err := dial(context.Background(), "tcp", "example.com:443")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if connected != "93.184.216.34:443" || resolver.calls != 1 {
		t.Fatalf("target=%s DNS calls=%d", connected, resolver.calls)
	}
}
