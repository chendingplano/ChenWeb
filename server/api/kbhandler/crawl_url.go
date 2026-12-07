package kbhandler

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// canonicalCrawlURL establishes page identity; network access must still be
// constrained independently at the crawler's network boundary.
func canonicalCrawlURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil || u.Opaque != "" || u.User != nil || u.Hostname() == "" {
		return "", fmt.Errorf("invalid crawl URL (MID-20261207-16)")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("crawl URL must use HTTP or HTTPS (MID-20261207-20)")
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", fmt.Errorf("invalid crawl URL port (MID-20261207-27)")
		}
		port = strconv.Itoa(n)
	}
	if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	} else {
		u.Host = host
	}
	if u.Path == "" {
		u.Path = "/"
	}
	u.Fragment = ""
	u.RawFragment = ""
	_, err = url.ParseQuery(u.RawQuery)
	if err != nil {
		return "", fmt.Errorf("invalid crawl URL query (MID-20261207-48)")
	}
	var kept []string
	for _, part := range strings.Split(u.RawQuery, "&") {
		key, _, _ := strings.Cut(part, "=")
		key, _ = url.QueryUnescape(key)
		if part != "" && !strings.HasPrefix(strings.ToLower(key), "utm_") {
			kept = append(kept, part)
		}
	}
	u.RawQuery = strings.Join(kept, "&")
	u.ForceQuery = false
	return u.String(), nil
}
