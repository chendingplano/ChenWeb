package harnessfrontend

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/chendingplano/deepdoc/server/api/harnessaccounts"
	"github.com/chendingplano/shared/go/api/ApiTypes"
)

// accountStore is a small in-memory harnessaccounts.Store.
type accountStore struct {
	modes map[string]string
	creds map[string]harnessaccounts.Credential
}

func (s *accountStore) Mode(_ context.Context, u, a string) (string, error) {
	return s.modes[u+"|"+a], nil
}
func (s *accountStore) SetMode(_ context.Context, u, a, m string) error {
	s.modes[u+"|"+a] = m
	return nil
}
func (s *accountStore) Credentials(_ context.Context, u, a string) ([]harnessaccounts.Credential, error) {
	var out []harnessaccounts.Credential
	for k, c := range s.creds {
		if strings.HasPrefix(k, u+"|"+a+"|") {
			out = append(out, c)
		}
	}
	return out, nil
}
func (s *accountStore) SetCredential(_ context.Context, u, a string, c harnessaccounts.Credential) error {
	s.creds[u+"|"+a+"|"+c.Kind] = c
	return nil
}
func (s *accountStore) DeleteCredential(context.Context, string, string, string) (bool, error) {
	return false, nil
}

func TestTurnRunsOnTheUsersAccount(t *testing.T) {
	t.Setenv("TEST_ACCOUNT_KEY", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))))
	accounts := harnessaccounts.NewService(&accountStore{modes: map[string]string{}, creds: map[string]harnessaccounts.Credential{}}, "TEST_ACCOUNT_KEY", []string{"claude-code"})
	ctx := context.Background()
	_ = accounts.SetMode(ctx, "own-user", "claude-code", harnessaccounts.ModeOwn)
	_ = accounts.SetMode(ctx, "empty-user", "claude-code", harnessaccounts.ModeOwn)
	_ = accounts.SetCredential(ctx, "own-user", "claude-code", harnessaccounts.KindSubscription, "sub-token-1234")
	e, calls := fakeGatewayHandler(t, func(h *Handler) { h.WithAccounts(accounts) })
	const turns = "/api/v1/harness-frontend/claude-code/turns"

	// No choice made: the system account, with no secret from SemOS.
	withUser(t, &ApiTypes.UserInfo{UserId: "new-user", Admin: true})
	if rec := request(e, http.MethodPost, turns, `{"message":"hi"}`); rec.Code != http.StatusOK {
		t.Fatalf("default: %d %s", rec.Code, rec.Body.String())
	}
	account, _ := (*calls)[len(*calls)-1].body["account"].(map[string]any)
	if account["mode"] != "system" || account["kind"] != "api_key" || account["secret"] != nil {
		t.Fatalf("system account sent %v", account)
	}

	// Own subscription reaches the gateway for that user.
	withUser(t, &ApiTypes.UserInfo{UserId: "own-user", Admin: true})
	request(e, http.MethodPost, turns, `{"message":"hi"}`)
	account, _ = (*calls)[len(*calls)-1].body["account"].(map[string]any)
	if account["mode"] != "own" || account["kind"] != "subscription" || account["secret"] != "sub-token-1234" {
		t.Fatalf("own account sent %v", account)
	}

	// Own account with nothing set: refused here, nothing reaches the gateway.
	withUser(t, &ApiTypes.UserInfo{UserId: "empty-user", Admin: true})
	before := len(*calls)
	rec := request(e, http.MethodPost, turns, `{"message":"hi"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "own_account_empty") || !strings.Contains(rec.Body.String(), "MID-20261201-") || len(*calls) != before {
		t.Fatalf("empty own account: %d %s, calls %d->%d", rec.Code, rec.Body.String(), before, len(*calls))
	}
	// An assistant without an account choice sends none.
	if strings.Contains(rec.Body.String(), "sub-token") {
		t.Fatal("a secret leaked into a refusal")
	}
}

func TestUsageIsAskedOnlyForASubscription(t *testing.T) {
	t.Setenv("TEST_ACCOUNT_KEY", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))))
	accounts := harnessaccounts.NewService(&accountStore{modes: map[string]string{}, creds: map[string]harnessaccounts.Credential{}}, "TEST_ACCOUNT_KEY", []string{"claude-code"})
	ctx := context.Background()
	for _, u := range []string{"sub-user", "key-user"} {
		_ = accounts.SetMode(ctx, u, "claude-code", harnessaccounts.ModeOwn)
	}
	_ = accounts.SetCredential(ctx, "sub-user", "claude-code", harnessaccounts.KindSubscription, "sub-token-1234")
	_ = accounts.SetCredential(ctx, "key-user", "claude-code", harnessaccounts.KindAPIKey, "sk-key-5678")
	e, calls := fakeGatewayHandler(t, func(h *Handler) { h.WithAccounts(accounts) })
	const usage = "/api/v1/harness-frontend/claude-code/usage"

	withUser(t, &ApiTypes.UserInfo{UserId: "key-user", Admin: true})
	rec := request(e, http.MethodGet, usage, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"available":false`) || len(*calls) != 0 {
		t.Fatalf("api key: %d %s calls=%d", rec.Code, rec.Body.String(), len(*calls))
	}
	withUser(t, &ApiTypes.UserInfo{UserId: "sub-user", Admin: true})
	if rec := request(e, http.MethodGet, usage, ""); rec.Code != http.StatusOK {
		t.Fatalf("subscription: %d %s", rec.Code, rec.Body.String())
	}
	last := (*calls)[len(*calls)-1]
	sent, _ := last.body["account"].(map[string]any)
	if last.path != "/v1/usage" || sent["secret"] != "sub-token-1234" {
		t.Fatalf("gateway got %s %v", last.path, last.body)
	}
}

func TestSignInUsesOneStableHomeKeyPerUser(t *testing.T) {
	t.Setenv("TEST_ACCOUNT_KEY", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))))
	accounts := harnessaccounts.NewService(&accountStore{modes: map[string]string{}, creds: map[string]harnessaccounts.Credential{}}, "TEST_ACCOUNT_KEY", []string{"claude-code"})
	e, calls := fakeGatewayHandler(t, func(h *Handler) { h.WithAccounts(accounts) })
	const login = "/api/v1/harness-frontend/claude-code/account/login"

	withUser(t, &ApiTypes.UserInfo{UserId: "u1", Admin: true})
	if rec := request(e, http.MethodPost, login, ""); rec.Code != http.StatusOK {
		t.Fatalf("start: %d %s", rec.Code, rec.Body.String())
	}
	first := (*calls)[len(*calls)-1]
	sent, _ := first.body["account"].(map[string]any)
	key, _ := sent["secret"].(string)
	if first.path != "/v1/login/start" || sent["mode"] != "own" || sent["kind"] != "subscription" || len(key) != 32 {
		t.Fatalf("gateway got %s %v", first.path, first.body)
	}
	// Asking again reuses the same home, and the state call carries it too.
	request(e, http.MethodGet, login, "")
	again := (*calls)[len(*calls)-1]
	if again.path != "/v1/login/state" || again.body["account"].(map[string]any)["secret"] != key {
		t.Fatalf("second call %s %v", again.path, again.body)
	}
	// Another user gets another home.
	withUser(t, &ApiTypes.UserInfo{UserId: "u2", Admin: true})
	request(e, http.MethodPost, login, "")
	other := (*calls)[len(*calls)-1].body["account"].(map[string]any)["secret"]
	if other == key {
		t.Fatal("two users share one sign-in home")
	}
	// An assistant with no account choice has no sign-in.
	if rec := request(e, http.MethodPost, "/api/v1/harness-frontend/codex/account/login", ""); rec.Code == http.StatusOK {
		t.Fatalf("assistant without a choice: %d", rec.Code)
	}
}

func TestSignInCodeReachesTheGatewayWithTheAccount(t *testing.T) {
	t.Setenv("TEST_ACCOUNT_KEY", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))))
	accounts := harnessaccounts.NewService(&accountStore{modes: map[string]string{}, creds: map[string]harnessaccounts.Credential{}}, "TEST_ACCOUNT_KEY", []string{"claude-code"})
	e, calls := fakeGatewayHandler(t, func(h *Handler) { h.WithAccounts(accounts) })
	const code = "/api/v1/harness-frontend/claude-code/account/login/code"

	withUser(t, &ApiTypes.UserInfo{UserId: "u1", Admin: true})
	if rec := request(e, http.MethodPost, code, `{"code":"  abc#def  "}`); rec.Code != http.StatusOK {
		t.Fatalf("code: %d %s", rec.Code, rec.Body.String())
	}
	last := (*calls)[len(*calls)-1]
	sent, _ := last.body["account"].(map[string]any)
	if last.path != "/v1/login/code" || last.body["code"] != "abc#def" || len(sent["secret"].(string)) != 32 {
		t.Fatalf("gateway got %s %v", last.path, last.body)
	}
	before := len(*calls)
	if rec := request(e, http.MethodPost, code, `{"code":"  "}`); rec.Code != http.StatusBadRequest || len(*calls) != before {
		t.Fatalf("empty code: %d, gateway calls %d -> %d", rec.Code, before, len(*calls))
	}
}

func TestSignInReplacesATokenPastedBeforeSignInsExisted(t *testing.T) {
	t.Setenv("TEST_ACCOUNT_KEY", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))))
	accounts := harnessaccounts.NewService(&accountStore{modes: map[string]string{}, creds: map[string]harnessaccounts.Credential{}}, "TEST_ACCOUNT_KEY", []string{"claude-code"})
	if err := accounts.SetCredential(context.Background(), "u1", "claude-code", harnessaccounts.KindSubscription, "sk-ant-oat01-pasted-token"); err != nil {
		t.Fatal(err)
	}
	account, err := accounts.EnsureSignInKey(context.Background(), "u1", "claude-code")
	if err != nil || len(account.Secret) != 32 || strings.HasPrefix(account.Secret, "sk-ant") {
		t.Fatalf("got %v, %v: a pasted token must not become the sign-in's folder name", account, err)
	}
}

func TestGeminiAccountRoutes(t *testing.T) {
	t.Setenv("TEST_ACCOUNT_KEY", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))))
	accounts := harnessaccounts.NewService(&accountStore{modes: map[string]string{}, creds: map[string]harnessaccounts.Credential{}}, "TEST_ACCOUNT_KEY", []string{"gemini"})
	e, calls := fakeGatewayHandler(t, func(h *Handler) {
		h.WithAccounts(accounts)
		host, _ := h.registry.Get("claude-code")
		if err := h.registry.Add(NewHost("gemini", host.baseURL, host.secret, host.client)); err != nil {
			t.Fatal(err)
		}
	})
	withUser(t, &ApiTypes.UserInfo{UserId: "first", Admin: true})
	const base = "/api/v1/harness-frontend/gemini/"
	check := func(method, path, body, want string) string {
		t.Helper()
		before := len(*calls)
		rec := request(e, method, base+path, body)
		if rec.Code != 200 || len(*calls) != before+1 {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
		call := (*calls)[before]
		account, _ := call.body["account"].(map[string]any)
		if account["kind"] != want || strings.Contains(call.path, "private-key") {
			t.Fatal("wrong account or secret in URL")
		}
		return call.path
	}
	first := check("GET", "models", "", "api_key")
	if !strings.Contains(first, "/system/") {
		t.Fatal(first)
	}
	ctx := context.Background()
	if err := accounts.SetMode(ctx, "first", "gemini", "own"); err != nil {
		t.Fatal(err)
	}
	if rec := request(e, "GET", base+"models", ""); rec.Code != 409 {
		t.Fatal(rec.Code)
	}
	if err := accounts.SetCredential(ctx, "first", "gemini", "api_key", "private-key"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(check("GET", "models", "", "api_key"), "/api_key:") {
		t.Fatal("personal key ignored")
	}
	check("POST", "account/login", "", "subscription")
	check("POST", "account/login/code", `{"code":"example"}`, "subscription")
	if !strings.Contains(check("GET", "models", "", "subscription"), "/subscription:") {
		t.Fatal("subscription ignored")
	}
	check("POST", "turns", `{"message":"test","model":"agy:example"}`, "subscription")
	withUser(t, &ApiTypes.UserInfo{UserId: "second", Admin: true})
	if check("GET", "models", "", "api_key") == first {
		t.Fatal("shared Gemini namespace")
	}
}
