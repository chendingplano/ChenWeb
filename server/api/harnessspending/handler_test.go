package harnessspending

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

func asUser(t *testing.T, user *ApiTypes.UserInfo) {
	t.Helper()
	old := EchoFactory.DefaultAuthenticator
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) { return user, nil }
	t.Cleanup(func() { EchoFactory.DefaultAuthenticator = old })
}

func call(e *echo.Echo, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func routes(_ *testing.T) (*echo.Echo, *memStore) {
	s, store, _ := fixture()
	h := &Handler{Service: s, Users: func(ApiTypes.JimoLogger) ([]*ApiTypes.UserInfo, error) {
		return []*ApiTypes.UserInfo{{UserId: "u1", FirstName: "Ada", LastName: "Lovelace", Email: "ada@x.test"}}, nil
	}}
	e := echo.New()
	RegisterRoutes(e.Group("/api/v1/harness-accounts/spending"), e.Group("/api/v1/system-admin/assistant-spending"), h)
	return e, store
}

const (
	mine  = "/api/v1/harness-accounts/spending"
	admin = "/api/v1/system-admin/assistant-spending"
)

func TestUserReadsAndSetsOnlyTheirOwnLimits(t *testing.T) {
	e, store := routes(t)
	spend(store, "u1", "system", 1.25, time.Hour)
	store.def = &Limit{FiveHourUSD: f(5)}
	asUser(t, &ApiTypes.UserInfo{UserId: "u1"})

	rec := call(e, http.MethodGet, mine, "")
	var got Spending
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Shared.FiveHour.UsedUSD != 1.25 || *got.Shared.FiveHour.LimitUSD != 5 || got.Shared.Editable {
		t.Fatalf("read: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(e, http.MethodPut, mine+"/own-limits", `{"assistant": "claude-code", "five_hour_usd": 3, "weekly_usd": null}`); rec.Code != http.StatusOK {
		t.Fatalf("set own: %d %s", rec.Code, rec.Body.String())
	}
	if l := store.limits[limitKey("u1", ScopeOwn, "claude-code")]; *l.FiveHourUSD != 3 || l.WeeklyUSD != nil {
		t.Fatalf("stored: %+v", l)
	}
	if _, shared := store.limits[limitKey("u1", ScopeShared, "")]; shared {
		t.Fatal("a user must not be able to write a shared-key limit")
	}
	for _, bad := range []string{
		`{"assistant": "claude-code", "five_hour_usd": -1}`,
		`{"assistant": "claude-code", "five_hour_usd": "lots"}`,
		`{"assistant": "unknown", "five_hour_usd": 1}`,
		`{"shared": 1}`,
		`nonsense`,
	} {
		if rec := call(e, http.MethodPut, mine+"/own-limits", bad); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "(MID-") {
			t.Fatalf("%s: %d %s", bad, rec.Code, rec.Body.String())
		}
	}
	// clearing both removes the limit
	call(e, http.MethodPut, mine+"/own-limits", `{"assistant": "claude-code", "five_hour_usd": null, "weekly_usd": null}`)
	if _, there := store.limits[limitKey("u1", ScopeOwn, "claude-code")]; there {
		t.Fatal("clearing should remove the limit")
	}
}

func TestSignedOutIsRefused(t *testing.T) {
	e, _ := routes(t)
	asUser(t, nil)
	for _, c := range [][2]string{{http.MethodGet, mine}, {http.MethodPut, mine + "/own-limits"}} {
		if rec := call(e, c[0], c[1], `{}`); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%v: %d", c, rec.Code)
		}
	}
}

func TestOnlyAnAdministratorManagesSharedKeyLimits(t *testing.T) {
	e, store := routes(t)
	asUser(t, &ApiTypes.UserInfo{UserId: "u1", Roles: []string{"user"}})
	for _, c := range [][2]string{{http.MethodGet, admin}, {http.MethodPut, admin + "/default"}, {http.MethodPut, admin + "/users/u1"}} {
		if rec := call(e, c[0], c[1], `{"weekly_usd": 999}`); rec.Code != http.StatusForbidden {
			t.Fatalf("%v by a non-administrator: %d %s", c, rec.Code, rec.Body.String())
		}
	}
	if store.def != nil || len(store.limits) != 0 {
		t.Fatal("a refused request changed a limit")
	}

	asUser(t, &ApiTypes.UserInfo{UserId: "admin1", Admin: true})
	if rec := call(e, http.MethodPut, admin+"/default", `{"five_hour_usd": 5, "weekly_usd": 20}`); rec.Code != http.StatusOK {
		t.Fatalf("default: %d %s", rec.Code, rec.Body.String())
	}
	rec := call(e, http.MethodPut, admin+"/users/u1", `{"weekly_usd": 50}`)
	var view AdminView
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &view) != nil {
		t.Fatalf("override: %d %s", rec.Code, rec.Body.String())
	}
	if store.limitsBy[limitKey("u1", ScopeShared, "")] != "admin1" || *store.limits[limitKey("u1", ScopeShared, "")].WeeklyUSD != 50 {
		t.Fatalf("override not stored with the administrator: %+v by %q", store.limits[limitKey("u1", ScopeShared, "")], store.limitsBy[limitKey("u1", ScopeShared, "")])
	}
	if len(view.Users) != 1 || view.Users[0].Name != "Ada Lovelace" || *view.Users[0].SharedEffective.WeeklyUSD != 50 || *view.Users[0].SharedEffective.FiveHourUSD != 5 {
		t.Fatalf("view: %+v", view)
	}
	// the default alone is not a user line; an administrator cannot touch a user's own limit
	if rec := call(e, http.MethodPut, admin+"/users/u1", `{"weekly_usd": -5}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad limit: %d", rec.Code)
	}
	if _, own := store.limits[limitKey("u1", ScopeOwn, "claude-code")]; own {
		t.Fatal("an administrator must not write an own limit")
	}
}
