package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// API is what the engine needs from the server. *Client implements it.
type API interface {
	Changes(ctx context.Context, cursor int64) (*Changes, error)
	Tree(ctx context.Context, loc Loc, after string) (*Tree, error)
	Stat(ctx context.Context, loc Loc) (*TreeEntry, error)
	Events(ctx context.Context, cursor int64, fn func(Event)) error
	BeginUpload(ctx context.Context, loc Loc, base string, size int64, sha256 string) (*Upload, error)
	UploadOffset(ctx context.Context, id string) (int64, error)
	AppendUpload(ctx context.Context, id string, offset int64, body io.Reader, n int64) (*Upload, error)
	CommitUpload(ctx context.Context, id string) (*PutResult, error)
	Download(ctx context.Context, loc Loc, offset int64) (body io.ReadCloser, fingerprint string, start int64, err error)
	Folder(ctx context.Context, loc Loc) error
	Move(ctx context.Context, space string, root int64, from, to, fingerprint string) (*PutResult, error)
	Delete(ctx context.Context, loc Loc, fingerprint string) error
	SharedFolders(ctx context.Context) ([]SharedFolder, error)
	SetSharedFolder(ctx context.Context, root int64, path string, sync bool) (*SharedFolder, error)
	Settings(ctx context.Context) (*Settings, error)
	Locks(ctx context.Context) ([]Lock, error)
	Lock(ctx context.Context, loc Loc, minutes int) (*Lock, error)
	ExtendLock(ctx context.Context, loc Loc, minutes int) (*Lock, error)
	Unlock(ctx context.Context, loc Loc) error
	MyHistory(ctx context.Context, before int64, limit int) (*HistoryPage, error)
	RemoveSelf(ctx context.Context) error
}

// APIError is a refusal from the server: its HTTP status, code, message, LOC and parameters.
type APIError struct {
	Status int               `json:"-"`
	Code   string            `json:"code"`
	Msg    string            `json:"error"`
	Loc    string            `json:"loc"`
	Params map[string]string `json:"params,omitempty"`
}

func (e *APIError) Error() string {
	if e.Msg == "" {
		return fmt.Sprintf("the server answered HTTP %d", e.Status)
	}
	return e.Msg
}

// StatusOf returns the HTTP status of an APIError, or 0 for any other error (such as a network
// failure).
func StatusOf(err error) int {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Status
	}
	return 0
}

// CodeOf returns the code of an APIError, or "".
func CodeOf(err error) string {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ""
}

// Client calls one SemOS server. Key is the device key; calls that need none leave it unused.
type Client struct {
	BaseURL   string // the server's address, such as https://semos.example; no trailing slash
	Key       string
	UserAgent string
	HTTP      *http.Client // for ordinary calls; nil means one with a 60-second timeout
	Stream    *http.Client // for the event stream and transfers; nil means no timeout
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 60 * time.Second}
}

func (c *Client) stream() *http.Client {
	if c.Stream != nil {
		return c.Stream
	}
	return &http.Client{}
}

func (c *Client) url(p string, q url.Values) string {
	u := strings.TrimRight(c.BaseURL, "/") + "/api/v1/sync" + p
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

func (c *Client) request(ctx context.Context, method, p string, q url.Values, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.url(p, q), body)
	if err != nil {
		return nil, err
	}
	if c.Key != "" {
		req.Header.Set("Authorization", "Bearer "+c.Key)
	}
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	return req, nil
}

// failure reads a refusal's JSON body into an APIError.
func failure(res *http.Response) error {
	e := &APIError{Status: res.StatusCode}
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	_ = json.Unmarshal(b, e)
	e.Status = res.StatusCode
	return e
}

// call sends a JSON request (body may be nil) and reads a JSON answer into out (may be nil).
func (c *Client) call(ctx context.Context, method, p string, q url.Values, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := c.request(ctx, method, p, q, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return failure(res)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, res.Body)
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

func locQuery(loc Loc, extra ...string) url.Values {
	q := url.Values{"space": {loc.Space}, "root": {strconv.FormatInt(loc.Root, 10)}, "path": {loc.Path}}
	for i := 0; i+1 < len(extra); i += 2 {
		q.Set(extra[i], extra[i+1])
	}
	return q
}

// Token trades a one-time code and the PKCE verifier for a device key.
func (c *Client) Token(ctx context.Context, code, verifier, deviceName, osName string) (*NewDevice, error) {
	var out NewDevice
	err := c.call(ctx, "POST", "/token", nil, map[string]string{"code": code, "verifier": verifier, "device_name": deviceName, "os": osName}, &out)
	return &out, err
}

// PasswordLogin signs in with email and password for a device key.
func (c *Client) PasswordLogin(ctx context.Context, identifier, password, deviceName, osName string) (*NewDevice, error) {
	var out NewDevice
	err := c.call(ctx, "POST", "/login", nil, map[string]string{"identifier": identifier, "password": password, "device_name": deviceName, "os": osName}, &out)
	return &out, err
}

// RemoveSelf removes this device on the server; its key stops working.
func (c *Client) RemoveSelf(ctx context.Context) error {
	return c.call(ctx, "DELETE", "/device", nil, nil, nil)
}

// Releases lists the driver downloads.
func (c *Client) Releases(ctx context.Context) (*Releases, error) {
	var out Releases
	err := c.call(ctx, "GET", "/driver/releases", nil, nil, &out)
	return &out, err
}

// ReleaseFile streams one release file (or SHA256SUMS) from the server.
func (c *Client) ReleaseFile(ctx context.Context, name string) (io.ReadCloser, error) {
	req, err := c.request(ctx, "GET", "/driver/files/"+url.PathEscape(name), nil, nil)
	if err != nil {
		return nil, err
	}
	res, err := c.stream().Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		defer res.Body.Close()
		return nil, failure(res)
	}
	return res.Body, nil
}

func (c *Client) Changes(ctx context.Context, cursor int64) (*Changes, error) {
	var out Changes
	err := c.call(ctx, "GET", "/changes", url.Values{"cursor": {strconv.FormatInt(cursor, 10)}, "limit": {"500"}}, nil, &out)
	return &out, err
}

func (c *Client) Tree(ctx context.Context, loc Loc, after string) (*Tree, error) {
	q := locQuery(loc, "limit", "500")
	if after != "" {
		q.Set("after", after)
	}
	var out Tree
	err := c.call(ctx, "GET", "/tree", q, nil, &out)
	return &out, err
}

// Stat returns one file or folder as the server's index has it, or nil when it is not there. A
// tree listing of a path starts with the path itself, so one entry is enough.
func (c *Client) Stat(ctx context.Context, loc Loc) (*TreeEntry, error) {
	var out Tree
	if err := c.call(ctx, "GET", "/tree", locQuery(loc, "limit", "1"), nil, &out); err != nil {
		if StatusOf(err) == http.StatusNotFound {
			return nil, nil
		}
		return nil, err
	}
	if len(out.Entries) == 0 || out.Entries[0].Path != loc.Path {
		return nil, nil
	}
	return &out.Entries[0], nil
}

// Events keeps the event stream open and calls fn for each event until the stream ends, the
// context is cancelled or the connection breaks.
func (c *Client) Events(ctx context.Context, cursor int64, fn func(Event)) error {
	req, err := c.request(ctx, "GET", "/events", url.Values{"cursor": {strconv.FormatInt(cursor, 10)}}, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	res, err := c.stream().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return failure(res)
	}
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	var kind string
	var data bytes.Buffer
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if kind != "" {
				fn(Event{Kind: kind, Data: bytes.Clone(data.Bytes())})
			}
			kind = ""
			data.Reset()
		case strings.HasPrefix(line, "event:"):
			kind = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			data.WriteString(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}

func (c *Client) BeginUpload(ctx context.Context, loc Loc, base string, size int64, sha256 string) (*Upload, error) {
	var out Upload
	err := c.call(ctx, "POST", "/uploads", nil, map[string]any{"space": loc.Space, "root": loc.Root, "path": loc.Path,
		"base_fingerprint": base, "size": size, "sha256": sha256}, &out)
	return &out, err
}

func (c *Client) UploadOffset(ctx context.Context, id string) (int64, error) {
	req, err := c.request(ctx, "HEAD", "/uploads/"+url.PathEscape(id), nil, nil)
	if err != nil {
		return 0, err
	}
	res, err := c.http().Do(req)
	if err != nil {
		return 0, err
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 0, &APIError{Status: res.StatusCode}
	}
	return strconv.ParseInt(res.Header.Get("Upload-Offset"), 10, 64)
}

func (c *Client) AppendUpload(ctx context.Context, id string, offset int64, body io.Reader, n int64) (*Upload, error) {
	req, err := c.request(ctx, "PATCH", "/uploads/"+url.PathEscape(id), nil, body)
	if err != nil {
		return nil, err
	}
	req.ContentLength = n
	req.Header.Set("Upload-Offset", strconv.FormatInt(offset, 10))
	req.Header.Set("Content-Type", "application/offset+octet-stream")
	res, err := c.stream().Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return nil, failure(res)
	}
	var out Upload
	return &out, json.NewDecoder(res.Body).Decode(&out)
}

func (c *Client) CommitUpload(ctx context.Context, id string) (*PutResult, error) {
	var out PutResult
	err := c.call(ctx, "POST", "/uploads/"+url.PathEscape(id)+"/commit", nil, nil, &out)
	return &out, err
}

// Download opens a file from offset. start is where the body begins: offset when the server
// honoured the range, 0 when it sent the whole file.
func (c *Client) Download(ctx context.Context, loc Loc, offset int64) (io.ReadCloser, string, int64, error) {
	req, err := c.request(ctx, "GET", "/files", locQuery(loc), nil)
	if err != nil {
		return nil, "", 0, err
	}
	if offset > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(offset, 10)+"-")
	}
	res, err := c.stream().Do(req)
	if err != nil {
		return nil, "", 0, err
	}
	switch res.StatusCode {
	case http.StatusOK:
		return res.Body, res.Header.Get("X-Fingerprint"), 0, nil
	case http.StatusPartialContent:
		return res.Body, res.Header.Get("X-Fingerprint"), offset, nil
	}
	defer res.Body.Close()
	return nil, "", 0, failure(res)
}

func (c *Client) Folder(ctx context.Context, loc Loc) error {
	return c.call(ctx, "POST", "/folders", nil, loc, nil)
}

func (c *Client) Move(ctx context.Context, space string, root int64, from, to, fingerprint string) (*PutResult, error) {
	var out PutResult
	err := c.call(ctx, "POST", "/move", nil, map[string]any{"space": space, "root": root, "from": from, "to": to, "fingerprint": fingerprint}, &out)
	return &out, err
}

func (c *Client) Delete(ctx context.Context, loc Loc, fingerprint string) error {
	return c.call(ctx, "DELETE", "/files", locQuery(loc, "fingerprint", fingerprint), nil, nil)
}

func (c *Client) SharedFolders(ctx context.Context) ([]SharedFolder, error) {
	var out []SharedFolder
	err := c.call(ctx, "GET", "/shared-folders", nil, nil, &out)
	return out, err
}

func (c *Client) SetSharedFolder(ctx context.Context, root int64, path string, sync bool) (*SharedFolder, error) {
	var out SharedFolder
	err := c.call(ctx, "PUT", "/shared-folders", nil, map[string]any{"root": root, "path": path, "sync": sync}, &out)
	return &out, err
}

func (c *Client) Settings(ctx context.Context) (*Settings, error) {
	var out Settings
	err := c.call(ctx, "GET", "/settings", nil, nil, &out)
	return &out, err
}

func (c *Client) Locks(ctx context.Context) ([]Lock, error) {
	var out []Lock
	err := c.call(ctx, "GET", "/locks", nil, nil, &out)
	return out, err
}

func (c *Client) Lock(ctx context.Context, loc Loc, minutes int) (*Lock, error) {
	var out Lock
	err := c.call(ctx, "POST", "/lock", nil, map[string]any{"space": loc.Space, "root": loc.Root, "path": loc.Path, "minutes": minutes}, &out)
	return &out, err
}

func (c *Client) ExtendLock(ctx context.Context, loc Loc, minutes int) (*Lock, error) {
	var out Lock
	err := c.call(ctx, "POST", "/lock/extend", nil, map[string]any{"space": loc.Space, "root": loc.Root, "path": loc.Path, "minutes": minutes}, &out)
	return &out, err
}

func (c *Client) Unlock(ctx context.Context, loc Loc) error {
	return c.call(ctx, "POST", "/unlock", nil, loc, nil)
}

func (c *Client) MyHistory(ctx context.Context, before int64, limit int) (*HistoryPage, error) {
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if before > 0 {
		q.Set("before", strconv.FormatInt(before, 10))
	}
	var out HistoryPage
	err := c.call(ctx, "GET", "/history/mine", q, nil, &out)
	return &out, err
}
