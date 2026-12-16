package rootaccount

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/chendingplano/shared/go/api/loggerutil"
)

// fakeKratos is a minimal Kratos Admin API: identity lookup by identifier,
// create, get by id and update.
type fakeKratos struct {
	mu         sync.Mutex
	identities map[string]map[string]interface{} // id -> identity
	posts      int
	puts       int
	createBody map[string]interface{}
}

func newFakeKratos() *fakeKratos {
	return &fakeKratos{identities: map[string]map[string]interface{}{}}
}

func (f *fakeKratos) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/admin/identities":
		want := r.URL.Query().Get("credentials_identifier")
		out := []map[string]interface{}{}
		for _, ident := range f.identities {
			traits, _ := ident["traits"].(map[string]interface{})
			if traits["username"] == want || traits["email"] == want {
				out = append(out, ident)
			}
		}
		_ = json.NewEncoder(w).Encode(out)

	case r.Method == http.MethodPost && r.URL.Path == "/admin/identities":
		f.posts++
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &f.createBody)
		// Like the real identity schema: name.first / name.last have minLength 1.
		traits, _ := f.createBody["traits"].(map[string]interface{})
		if name, ok := traits["name"].(map[string]interface{}); ok {
			for _, part := range []string{"first", "last"} {
				if v, present := name[part]; present && v == "" {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"error":{"code":400,"reason":"name.` + part + ` length must be >= 1"}}`))
					return
				}
			}
		}
		ident := map[string]interface{}{
			"id":        "id-root-1",
			"schema_id": "default",
			"state":     "active",
			"traits":    f.createBody["traits"],
		}
		f.identities["id-root-1"] = ident
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(ident)

	case r.Method == http.MethodGet && len(r.URL.Path) > len("/admin/identities/"):
		id := r.URL.Path[len("/admin/identities/"):]
		ident, ok := f.identities[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(ident)

	case r.Method == http.MethodPut && len(r.URL.Path) > len("/admin/identities/"):
		f.puts++
		id := r.URL.Path[len("/admin/identities/"):]
		var upd map[string]interface{}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &upd)
		upd["id"] = id
		f.identities[id] = upd
		_ = json.NewEncoder(w).Encode(upd)

	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func setEnv(t *testing.T, adminURL, password string) {
	t.Helper()
	t.Setenv("AUTH_USE_KRATOS", "true")
	t.Setenv("KRATOS_ADMIN_URL", adminURL)
	t.Setenv(envRootUsername, "")
	t.Setenv(envRootEmail, "")
	t.Setenv(envRootPassword, password)
}

func TestEnsureRootAccountCreatesThenLeavesAlone(t *testing.T) {
	fk := newFakeKratos()
	srv := httptest.NewServer(fk)
	defer srv.Close()
	setEnv(t, srv.URL, "test-only-password")
	logger := loggerutil.CreateDefaultLogger("20261215-417")

	if err := EnsureRootAccount(context.Background(), logger); err != nil {
		t.Fatalf("first run: %v", err)
	}
	if fk.posts != 1 {
		t.Fatalf("posts = %d, want 1", fk.posts)
	}

	traits := fk.createBody["traits"].(map[string]interface{})
	if traits["username"] != "root" || traits["email"] != "root@chenweb.local" {
		t.Fatalf("traits = %v", traits)
	}
	addrs, _ := fk.createBody["verifiable_addresses"].([]interface{})
	if len(addrs) != 1 || addrs[0].(map[string]interface{})["verified"] != true {
		t.Fatalf("verifiable_addresses = %v", fk.createBody["verifiable_addresses"])
	}

	mp, _ := fk.identities["id-root-1"]["metadata_public"].(map[string]interface{})
	if mp["admin"] != true || mp["is_owner"] != true {
		t.Fatalf("metadata_public = %v", mp)
	}
	roles, _ := mp["roles"].([]interface{})
	if len(roles) != 2 || roles[0] != "root" || roles[1] != "admin" {
		t.Fatalf("roles = %v", mp["roles"])
	}

	// Second start, with a different password: nothing is written.
	putsBefore := fk.puts
	t.Setenv(envRootPassword, "a-different-password")
	if err := EnsureRootAccount(context.Background(), logger); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if fk.posts != 1 || fk.puts != putsBefore {
		t.Fatalf("second run wrote: posts=%d puts=%d (before %d)", fk.posts, fk.puts, putsBefore)
	}
}

func TestEnsureRootAccountFindsExistingByEmail(t *testing.T) {
	fk := newFakeKratos()
	fk.identities["id-old"] = map[string]interface{}{
		"id": "id-old", "traits": map[string]interface{}{"email": "root@chenweb.local"},
	}
	srv := httptest.NewServer(fk)
	defer srv.Close()
	setEnv(t, srv.URL, "test-only-password")

	if err := EnsureRootAccount(context.Background(), loggerutil.CreateDefaultLogger("20261215-418")); err != nil {
		t.Fatalf("run: %v", err)
	}
	if fk.posts != 0 || fk.puts != 0 {
		t.Fatalf("existing account was modified: posts=%d puts=%d", fk.posts, fk.puts)
	}
}

func TestEnsureRootAccountSkips(t *testing.T) {
	fk := newFakeKratos()
	srv := httptest.NewServer(fk)
	defer srv.Close()
	logger := loggerutil.CreateDefaultLogger("20261215-419")

	setEnv(t, srv.URL, "")
	if err := EnsureRootAccount(context.Background(), logger); err != nil {
		t.Fatalf("no password: %v", err)
	}

	setEnv(t, srv.URL, "test-only-password")
	t.Setenv("AUTH_USE_KRATOS", "")
	if err := EnsureRootAccount(context.Background(), logger); err != nil {
		t.Fatalf("kratos disabled: %v", err)
	}
	if fk.posts != 0 {
		t.Fatalf("skip paths created an identity: posts=%d", fk.posts)
	}
}

func TestEnsureRootAccountKratosDownReturnsError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close() // dead port
	setEnv(t, srv.URL, "test-only-password")

	if err := EnsureRootAccount(context.Background(), loggerutil.CreateDefaultLogger("20261215-420")); err == nil {
		t.Fatal("expected an error when Kratos is unreachable")
	}
}
