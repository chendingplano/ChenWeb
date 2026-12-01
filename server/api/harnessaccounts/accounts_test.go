package harnessaccounts

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

type memStore struct {
	modes map[string]string
	creds map[string]Credential
}

func newMem() *memStore                                                 { return &memStore{modes: map[string]string{}, creds: map[string]Credential{}} }
func (m *memStore) Mode(_ context.Context, u, a string) (string, error) { return m.modes[u+"|"+a], nil }
func (m *memStore) SetMode(_ context.Context, u, a, mode string) error {
	m.modes[u+"|"+a] = mode
	return nil
}
func (m *memStore) Credentials(_ context.Context, u, a string) ([]Credential, error) {
	var out []Credential
	for k, c := range m.creds {
		if strings.HasPrefix(k, u+"|"+a+"|") {
			out = append(out, c)
		}
	}
	return out, nil
}
func (m *memStore) SetCredential(_ context.Context, u, a string, c Credential) error {
	m.creds[u+"|"+a+"|"+c.Kind] = c
	return nil
}
func (m *memStore) DeleteCredential(_ context.Context, u, a, k string) (bool, error) {
	_, ok := m.creds[u+"|"+a+"|"+k]
	delete(m.creds, u+"|"+a+"|"+k)
	return ok, nil
}

func service(t *testing.T) *Service {
	t.Helper()
	t.Setenv("TEST_ASSISTANT_KEY", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))))
	return NewService(newMem(), "TEST_ASSISTANT_KEY", []string{"claude-code", "codex"})
}

func refusal(err error) *Refusal {
	var r *Refusal
	if errors.As(err, &r) {
		return r
	}
	return nil
}

func TestDefaultIsSystemAccount(t *testing.T) {
	a, err := service(t).Resolve(context.Background(), "u1", "claude-code")
	if err != nil || a == nil || a.Mode != ModeSystem || a.Kind != KindAPIKey || a.Secret != "" {
		t.Fatalf("got %+v %v", a, err)
	}
}

func TestAssistantWithoutChoiceGetsNoAccount(t *testing.T) {
	a, err := service(t).Resolve(context.Background(), "u1", "pi")
	if a != nil || err != nil {
		t.Fatalf("got %+v %v", a, err)
	}
}

func TestOwnAccountOrder(t *testing.T) {
	s, ctx := service(t), context.Background()
	_ = s.SetMode(ctx, "u1", "codex", ModeOwn)
	if _, err := s.Resolve(ctx, "u1", "codex"); refusal(err) == nil || refusal(err).Code != "own_account_empty" {
		t.Fatalf("empty own account must be refused: %v", err)
	}
	_ = s.SetCredential(ctx, "u1", "codex", KindAPIKey, "sk-key-1234")
	a, _ := s.Resolve(ctx, "u1", "codex")
	if a.Kind != KindAPIKey || a.Secret != "sk-key-1234" {
		t.Fatalf("api key expected: %+v", a)
	}
	_ = s.SetCredential(ctx, "u1", "codex", KindSubscription, "sub-token-5678")
	a, _ = s.Resolve(ctx, "u1", "codex")
	if a.Kind != KindSubscription || a.Secret != "sub-token-5678" {
		t.Fatalf("subscription must win: %+v", a)
	}
}

func TestOwnAccountNeverFallsBackToSystem(t *testing.T) {
	s, ctx := service(t), context.Background()
	_ = s.SetMode(ctx, "u1", "claude-code", ModeOwn)
	a, err := s.Resolve(ctx, "u1", "claude-code")
	if a != nil || refusal(err) == nil || refusal(err).HTTPStatus() != 409 {
		t.Fatalf("got %+v %v", a, err)
	}
}

func TestCredentialsAreEncryptedAndNotShown(t *testing.T) {
	s, ctx := service(t), context.Background()
	_ = s.SetCredential(ctx, "u1", "codex", KindAPIKey, "sk-secret-value-9999")
	stored := s.Store.(*memStore).creds["u1|codex|api_key"]
	if strings.Contains(stored.Encrypted, "secret-value") || stored.LastFour != "9999" {
		t.Fatalf("stored %+v", stored)
	}
	views, _ := s.List(ctx, "u1")
	for _, v := range views {
		if v.Assistant == "codex" && (v.APIKey == nil || v.APIKey.LastFour != "9999") {
			t.Fatalf("view %+v", v)
		}
	}
}

func TestTwoUsersAreIndependent(t *testing.T) {
	s, ctx := service(t), context.Background()
	for _, u := range []string{"a", "b"} {
		_ = s.SetMode(ctx, u, "codex", ModeOwn)
		_ = s.SetCredential(ctx, u, "codex", KindAPIKey, "key-of-"+u)
	}
	a, _ := s.Resolve(ctx, "a", "codex")
	b, _ := s.Resolve(ctx, "b", "codex")
	if a.Secret != "key-of-a" || b.Secret != "key-of-b" || a.Fingerprint() == b.Fingerprint() {
		t.Fatalf("a=%+v b=%+v", a, b)
	}
}

func TestBadInputAndMissingKey(t *testing.T) {
	s, ctx := service(t), context.Background()
	if err := s.SetCredential(ctx, "u", "codex", "other", "x"); !errors.Is(err, ErrBadKind) {
		t.Fatal(err)
	}
	if err := s.SetCredential(ctx, "u", "codex", KindAPIKey, "two words"); !errors.Is(err, ErrBadValue) {
		t.Fatal(err)
	}
	if err := s.SetCredential(ctx, "u", "pi", KindAPIKey, "x"); !errors.Is(err, ErrUnknownAssistant) {
		t.Fatal(err)
	}
	if err := s.SetMode(ctx, "u", "codex", "both"); !errors.Is(err, ErrBadMode) {
		t.Fatal(err)
	}
	s.Key = nil
	if err := s.SetCredential(ctx, "u", "codex", KindAPIKey, "x"); !errors.Is(err, ErrNoKey) {
		t.Fatal(err)
	}
	_ = time.Now
}
