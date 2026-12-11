// Package clickhouseconn resolves the optional ClickHouse endpoint for clients and monitors.
package clickhouseconn

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Config contains credentials; never serialize or log it.
type Config struct{ URL, Username, Password string }

// FromEnv prefers host/port and username, accepting the older HTTP_URL and USER aliases.
func FromEnv() Config {
	host := strings.TrimSpace(os.Getenv("CLICKHOUSE_HOST"))
	endpoint := strings.TrimRight(strings.TrimSpace(os.Getenv("CLICKHOUSE_HTTP_URL")), "/")
	if host != "" {
		port := strings.TrimSpace(os.Getenv("CLICKHOUSE_PORT"))
		if port == "" {
			port = "8123"
		}
		endpoint = "http://" + net.JoinHostPort(strings.Trim(host, "[]"), port)
	}
	user := strings.TrimSpace(os.Getenv("CLICKHOUSE_USERNAME"))
	if user == "" {
		user = strings.TrimSpace(os.Getenv("CLICKHOUSE_USER"))
	}
	return Config{URL: endpoint, Username: user, Password: os.Getenv("CLICKHOUSE_PASSWORD")}
}

func (c Config) Enabled() bool { return c.URL != "" }

// Status is safe to display or persist. SQL responses and credentials are never included in errors.
type Status struct {
	URL       string `json:"url"`
	OK        bool   `json:"ok"`
	Version   string `json:"version,omitempty"`
	Uptime    uint64 `json:"uptime,omitempty"`
	Error     string `json:"error,omitempty"`
	CheckedAt string `json:"checked_at"`
}

// Check executes an authenticated query rather than trusting the unauthenticated /ping endpoint.
func (c Config) Check(ctx context.Context) Status {
	st := Status{CheckedAt: time.Now().UTC().Format(time.RFC3339)}
	u, err := url.Parse(c.URL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		st.Error = "Invalid ClickHouse endpoint configuration (MID-20261211-55)"
		return st
	}
	st.URL = u.String()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader("SELECT version() AS version, uptime() AS uptime FORMAT JSONEachRow"))
	if err != nil {
		st.Error = "Invalid ClickHouse request (MID-20261211-63)"
		return st
	}
	if c.Username != "" {
		req.SetBasicAuth(c.Username, c.Password)
	}
	client := &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		st.Error = "ClickHouse is not answering (MID-20261211-72)"
		return st
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		st.Error = fmt.Sprintf("ClickHouse query returned HTTP %d (MID-20261211-77)", resp.StatusCode)
		return st
	}
	var result struct {
		Version string `json:"version"`
		Uptime  uint64 `json:"uptime"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&result); err != nil || result.Version == "" {
		st.Error = "ClickHouse returned an invalid query result (MID-20261211-85)"
		return st
	}
	st.OK, st.Version, st.Uptime = true, result.Version, result.Uptime
	return st
}
