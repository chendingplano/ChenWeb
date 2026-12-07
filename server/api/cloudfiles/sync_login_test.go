package cloudfiles

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

const goodPassword = "correct horse battery"

// passwordChecker stands in for the identity service: alice@example.test with goodPassword.
func passwordChecker(calls *int) func(ctx context.Context, identifier, password string) (string, bool, error) {
	return func(ctx context.Context, identifier, password string) (string, bool, error) {
		*calls++
		if identifier == "alice@example.test" && password == goodPassword {
			return alice.UserID, true, nil
		}
		return "", false, nil
	}
}

func TestPasswordSignIn(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	calls := 0
	f.s.PasswordCheck = passwordChecker(&calls)

	nd, err := f.s.PasswordSignIn(ctx, " alice@example.test ", goodPassword, "Linux box", "linux", "10.0.0.5")
	if err != nil {
		t.Fatalf("sign-in: %v", err)
	}
	if !strings.HasPrefix(nd.Key, "sfk_") || nd.Device.UserID != alice.UserID || nd.Device.Name != "Linux box" {
		t.Fatalf("device = %+v", nd)
	}

	wrong, err := f.s.PasswordSignIn(ctx, "alice@example.test", "nope", "Linux box", "linux", "10.0.0.5")
	if wrong != nil || err == nil || err.Status != http.StatusUnauthorized || err.Code != "sign_in_refused" {
		t.Fatalf("wrong password: %+v %v", wrong, err)
	}
	_, unknown := f.s.PasswordSignIn(ctx, "nobody@example.test", goodPassword, "Linux box", "linux", "10.0.0.6")
	if unknown == nil || unknown.Code != err.Code || unknown.Msg != err.Msg {
		t.Fatalf("an unknown email must get the same answer as a wrong password: %v / %v", unknown, err)
	}
	// Refusals are recorded, and no record holds the password.
	refused := 0
	for _, e := range f.sync.events {
		if strings.Contains(e.Reason, "nope") || strings.Contains(e.Reason, goodPassword) {
			t.Fatalf("history holds a password: %+v", e)
		}
		if e.Kind == EventRefused {
			refused++
		}
	}
	if refused != 2 {
		t.Fatalf("refused events = %d, want 2", refused)
	}
	// Bad device name.
	if _, err := f.s.PasswordSignIn(ctx, "alice@example.test", goodPassword, " ", "linux", "10.0.0.5"); err == nil || err.Code != "device_name_invalid" {
		t.Fatalf("empty name: %v", err)
	}
}

func TestPasswordSignInLimit(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	calls := 0
	f.s.PasswordCheck = passwordChecker(&calls)

	for i := 0; i < signInMaxFails; i++ {
		if _, err := f.s.PasswordSignIn(ctx, "Alice@Example.test", "guess", "PC", "linux", "10.0.0."+string(rune('1'+i))); err == nil || err.Code != "sign_in_refused" {
			t.Fatalf("try %d: %v", i, err)
		}
	}
	before := calls
	_, err := f.s.PasswordSignIn(ctx, "alice@example.test", goodPassword, "PC", "linux", "10.9.9.9")
	if err == nil || err.Status != http.StatusTooManyRequests || err.Code != "sign_in_throttled" || err.Params["minutes"] == "" {
		t.Fatalf("sixth try: %v", err)
	}
	if calls != before {
		t.Fatal("a blocked sign-in must not ask the identity service")
	}
	// The window passes.
	f.clock = f.clock.Add(signInFailWindow + time.Second)
	if _, err := f.s.PasswordSignIn(ctx, "alice@example.test", goodPassword, "PC", "linux", "10.9.9.9"); err != nil {
		t.Fatalf("after the window: %v", err)
	}

	// Per address: five failures from one address with different emails block that address.
	for i := 0; i < signInMaxFails; i++ {
		_, _ = f.s.PasswordSignIn(ctx, "user"+string(rune('a'+i))+"@example.test", "guess", "PC", "linux", "10.7.7.7")
	}
	if _, err := f.s.PasswordSignIn(ctx, "alice@example.test", goodPassword, "PC", "linux", "10.7.7.7"); err == nil || err.Code != "sign_in_throttled" {
		t.Fatalf("address limit: %v", err)
	}
	if _, err := f.s.PasswordSignIn(ctx, "alice@example.test", goodPassword, "PC", "linux", "10.8.8.8"); err != nil {
		t.Fatalf("another address: %v", err)
	}
}

func TestPasswordSignInUnavailable(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	if _, err := f.s.PasswordSignIn(ctx, "alice@example.test", goodPassword, "PC", "linux", "1.2.3.4"); err == nil || err.Code != "password_sign_in_off" {
		t.Fatalf("no checker: %v", err)
	}
	f.s.PasswordCheck = func(context.Context, string, string) (string, bool, error) {
		return "", false, errors.New("identity service down")
	}
	_, err := f.s.PasswordSignIn(ctx, "alice@example.test", goodPassword, "PC", "linux", "1.2.3.4")
	if err == nil || err.Status != http.StatusBadGateway || err.Code != "sign_in_unavailable" {
		t.Fatalf("checker error: %v", err)
	}
}

// Over HTTP: /sync/login gives a working key; DELETE /sync/device removes only the caller.
func TestSyncPasswordLoginAndRemoveSelf(t *testing.T) {
	ss := newSyncServer(t)
	calls := 0
	ss.s.PasswordCheck = passwordChecker(&calls)
	anon := &syncClient{t: t, base: ss.srv.URL + "/api/v1/sync"}

	r := anon.send("POST", "/login", map[string]string{"identifier": "alice@example.test", "password": "nope", "device_name": "Linux box", "os": "linux"})
	if r.status != http.StatusUnauthorized || r.code() != "sign_in_refused" {
		t.Fatalf("wrong password: %d %s", r.status, r.body)
	}
	r = anon.send("POST", "/login", map[string]string{"identifier": "alice@example.test", "password": goodPassword, "device_name": "Linux box", "os": "linux"})
	key, _ := r.json()["key"].(string)
	if r.status != http.StatusOK || !strings.HasPrefix(key, "sfk_") {
		t.Fatalf("login: %d %s", r.status, r.body)
	}
	if r.header.Get("Cache-Control") != "no-store" {
		t.Fatal("the key answer must not be cached")
	}
	linux := &syncClient{t: t, base: anon.base, key: key}
	if r := linux.do("GET", "/settings", nil, nil); r.status != http.StatusOK {
		t.Fatalf("key from password sign-in: %d %s", r.status, r.body)
	}
	other := ss.client(t, alice, "Mac")

	if r := linux.do("DELETE", "/device", nil, nil); r.status != http.StatusOK {
		t.Fatalf("remove self: %d %s", r.status, r.body)
	}
	if r := linux.do("GET", "/settings", nil, nil); r.status != http.StatusUnauthorized {
		t.Fatalf("removed key still works: %d", r.status)
	}
	if r := other.do("GET", "/settings", nil, nil); r.status != http.StatusOK {
		t.Fatalf("the other device must keep working: %d", r.status)
	}
	gone := false
	for _, e := range ss.sync.events {
		if e.Kind == EventDeviceGone && e.UserID == alice.UserID {
			gone = true
		}
	}
	if !gone {
		t.Fatal("self-removal not recorded as device_removed")
	}
}
