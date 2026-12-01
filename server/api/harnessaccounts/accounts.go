// Package harnessaccounts decides whose account an assistant session uses (openspec
// assistant-accounts). Each user chooses, for each assistant, the system account (the default:
// a pay-as-you-go API key held by the gateway) or their own (a subscription or an API key they
// entered). Credentials are stored encrypted and are never returned.
package harnessaccounts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/chendingplano/shared/go/api/security"
)

const (
	ModeSystem = "system"
	ModeOwn    = "own"

	KindSubscription = "subscription"
	KindAPIKey       = "api_key"
)

// Credential is what the screens may know about a stored credential.
type Credential struct {
	Kind      string
	LastFour  string
	Encrypted string
	UpdatedAt time.Time
}

// Store keeps modes and encrypted credentials.
type Store interface {
	Mode(ctx context.Context, user, assistant string) (string, error) // "" when never chosen
	SetMode(ctx context.Context, user, assistant, mode string) error
	Credentials(ctx context.Context, user, assistant string) ([]Credential, error)
	SetCredential(ctx context.Context, user, assistant string, c Credential) error
	DeleteCredential(ctx context.Context, user, assistant, kind string) (bool, error)
}

// Account is what the gateway is told for one turn. For the system account Secret is empty:
// the gateway holds the system's pay-as-you-go key.
type Account struct {
	Mode   string `json:"mode"`
	Kind   string `json:"kind"`
	Secret string `json:"secret,omitempty"`
}

// Fingerprint names the account without revealing it; a session started on one fingerprint is
// restarted when a turn arrives with another.
func (a Account) Fingerprint() string {
	if a.Mode == ModeSystem {
		return "system"
	}
	sum := sha256.Sum256([]byte(a.Kind + "\x00" + a.Secret))
	return a.Kind + ":" + hex.EncodeToString(sum[:8])
}

// Refusal is a turn that cannot start because the account is missing. It marshals to the JSON
// the browser shows and carries its HTTP status.
type Refusal struct {
	Code    string `json:"code"`
	Message string `json:"error"`
	status  int
}

func (r *Refusal) Error() string   { return r.Message }
func (r *Refusal) HTTPStatus() int { return r.status }

// Service resolves accounts and manages credentials.
type Service struct {
	Store Store
	// Key is the 32-byte key that encrypts credentials; without it none can be stored or used.
	Key []byte
	// Assistants lists the assistants that have an account choice. A new assistant is added here.
	Assistants []string
	Now        func() time.Time
}

// NewService reads the key from the named environment variable. A missing key is not an error:
// system accounts still work, and storing a credential says which variable to set.
func NewService(store Store, keyVar string, assistants []string) *Service {
	key, _ := security.LoadKeyFromEnv(keyVar)
	return &Service{Store: store, Key: key, Assistants: assistants, Now: time.Now}
}

// Has reports whether an assistant has an account choice.
func (s *Service) Has(assistant string) bool { return slices.Contains(s.Assistants, assistant) }

// Resolve picks the account for a user's turn. An assistant without a choice gets nil, nil.
func (s *Service) Resolve(ctx context.Context, user, assistant string) (*Account, error) {
	if !s.Has(assistant) {
		return nil, nil
	}
	mode, err := s.Store.Mode(ctx, user, assistant)
	if err != nil {
		return nil, err
	}
	if mode != ModeOwn {
		return &Account{Mode: ModeSystem, Kind: KindAPIKey}, nil
	}
	credentials, err := s.Store.Credentials(ctx, user, assistant)
	if err != nil {
		return nil, err
	}
	for _, kind := range []string{KindSubscription, KindAPIKey} {
		for _, c := range credentials {
			if c.Kind != kind {
				continue
			}
			if len(s.Key) == 0 {
				return nil, &Refusal{Code: "credentials_key_missing", status: http.StatusServiceUnavailable,
					Message: "Your own account cannot be used because the server has no credentials key; ask an administrator to set ASSISTANT_CREDENTIALS_KEY (MID-20261201-198)"}
			}
			secret, derr := security.DecryptString(c.Encrypted, s.Key)
			if derr != nil {
				return nil, &Refusal{Code: "credential_unreadable", status: http.StatusConflict,
					Message: "Your saved " + strings.ReplaceAll(kind, "_", " ") + " cannot be read; enter it again in Settings (MID-20261201-243)"}
			}
			return &Account{Mode: ModeOwn, Kind: kind, Secret: secret}, nil
		}
	}
	return nil, &Refusal{Code: "own_account_empty", status: http.StatusConflict,
		Message: "You chose your own account for " + assistant + " but have not added a subscription or an API key; add one in Settings (MID-20261201-300)"}
}

// SetMode records a user's choice.
func (s *Service) SetMode(ctx context.Context, user, assistant, mode string) error {
	if !s.Has(assistant) {
		return ErrUnknownAssistant
	}
	if mode != ModeSystem && mode != ModeOwn {
		return ErrBadMode
	}
	return s.Store.SetMode(ctx, user, assistant, mode)
}

// SetCredential stores a user's credential encrypted.
func (s *Service) SetCredential(ctx context.Context, user, assistant, kind, value string) error {
	value = strings.TrimSpace(value)
	switch {
	case !s.Has(assistant):
		return ErrUnknownAssistant
	case kind != KindSubscription && kind != KindAPIKey:
		return ErrBadKind
	case value == "" || len(value) > 8192 || strings.ContainsAny(value, "\r\n\x00") || strings.ContainsAny(value, " \t"):
		return ErrBadValue
	case len(s.Key) == 0:
		return ErrNoKey
	}
	encrypted, err := security.EncryptString(value, s.Key)
	if err != nil {
		return err
	}
	last := value
	if len(last) > 4 {
		last = last[len(last)-4:]
	}
	return s.Store.SetCredential(ctx, user, assistant, Credential{Kind: kind, LastFour: last, Encrypted: encrypted, UpdatedAt: s.Now()})
}

// signInKeyForm is what EnsureSignInKey makes: 32 hex characters.
var signInKeyForm = regexp.MustCompile(`^[0-9a-f]{32}$`)

// EnsureSignInKey returns the user's subscription "credential" for an assistant whose subscription
// is a sign-in kept by the assistant itself (Codex): a random name for the sign-in's home on the
// gateway, made on first use. The sign-in's tokens never reach SemOS.
func (s *Service) EnsureSignInKey(ctx context.Context, user, assistant string) (*Account, error) {
	if !s.Has(assistant) {
		return nil, ErrUnknownAssistant
	}
	if len(s.Key) == 0 {
		return nil, ErrNoKey
	}
	credentials, err := s.Store.Credentials(ctx, user, assistant)
	if err != nil {
		return nil, err
	}
	for _, c := range credentials {
		if c.Kind != KindSubscription {
			continue
		}
		secret, derr := security.DecryptString(c.Encrypted, s.Key)
		if derr != nil || !signInKeyForm.MatchString(secret) {
			break // unreadable, or a token pasted before sign-ins existed: make a new sign-in below
		}
		return &Account{Mode: ModeOwn, Kind: KindSubscription, Secret: secret}, nil
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return nil, err
	}
	key := hex.EncodeToString(random)
	if err := s.SetCredential(ctx, user, assistant, KindSubscription, key); err != nil {
		return nil, err
	}
	return &Account{Mode: ModeOwn, Kind: KindSubscription, Secret: key}, nil
}

// View is a user's settings for one assistant. It never holds a secret.
type View struct {
	Assistant    string          `json:"assistant"`
	Mode         string          `json:"mode"`
	Subscription *CredentialView `json:"subscription,omitempty"`
	APIKey       *CredentialView `json:"api_key,omitempty"`
}

// CredentialView says that a credential is set and shows its last four characters.
type CredentialView struct {
	LastFour  string    `json:"last_four"`
	UpdatedAt time.Time `json:"updated_at"`
}

// List returns the user's settings for every assistant with an account choice.
func (s *Service) List(ctx context.Context, user string) ([]View, error) {
	views := make([]View, 0, len(s.Assistants))
	for _, assistant := range s.Assistants {
		mode, err := s.Store.Mode(ctx, user, assistant)
		if err != nil {
			return nil, err
		}
		if mode != ModeOwn {
			mode = ModeSystem
		}
		view := View{Assistant: assistant, Mode: mode}
		credentials, err := s.Store.Credentials(ctx, user, assistant)
		if err != nil {
			return nil, err
		}
		for _, c := range credentials {
			cv := &CredentialView{LastFour: c.LastFour, UpdatedAt: c.UpdatedAt}
			if c.Kind == KindSubscription {
				view.Subscription = cv
			} else {
				view.APIKey = cv
			}
		}
		views = append(views, view)
	}
	return views, nil
}

var (
	ErrUnknownAssistant = errors.New("this assistant has no account choice")
	ErrBadMode          = errors.New("mode must be system or own")
	ErrBadKind          = errors.New("kind must be subscription or api_key")
	ErrBadValue         = errors.New("the value must be one line without spaces, at most 8192 characters")
	ErrNoKey            = errors.New("the server has no credentials key: set ASSISTANT_CREDENTIALS_KEY")
)
