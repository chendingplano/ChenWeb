package kbhandler

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/shared/go/api/ApiTypes"
)

const subjectLookupQuery = `SELECT id, name, status, COALESCE\(subject, ''\), access_role FROM kb\.knowledge_stores\s+WHERE subject IS NOT NULL AND lower\(btrim\(subject\)\) = ANY\(\$1\)`

func scopeUser(roles ...string) *ApiTypes.UserInfo {
	return &ApiTypes.UserInfo{UserId: "u-1", Roles: roles}
}

func refusedStatus(t *testing.T, err error) (int, string) {
	t.Helper()
	refused, ok := err.(*storeAccessError)
	if !ok {
		t.Fatalf("error %v is not a refusal", err)
	}
	return refused.Status, refused.Message
}

func TestResolveSearchStoresAddsSubjectStoresOnce(t *testing.T) {
	withAccessRoles(t, "k_engineer")
	db, mock, _ := sqlmock.New()
	defer db.Close()
	expectStoreAccess(mock, storeAccessRows().AddRow(int64(3), "Standards", "active", "food safety", []byte(`["k_engineer"]`)))
	mock.ExpectQuery(subjectLookupQuery).WillReturnRows(storeAccessRows().
		AddRow(int64(3), "Standards", "active", "food safety", []byte(`["k_engineer"]`)).
		AddRow(int64(8), "Customer A", "active", "Food  Safety", []byte(`["k_engineer"]`)))

	got, err := resolveSearchStores(context.Background(), db, scopeUser("k_engineer"), []int64{3}, []string{" Food Safety "}, nil)
	if err != nil || !reflect.DeepEqual(got, []int64{3, 8}) {
		t.Fatalf("stores = %v err = %v, want [3 8]", got, err)
	}
}

func TestResolveSearchStoresRefusesUnknownSubject(t *testing.T) {
	withAccessRoles(t, "k_engineer")
	db, mock, _ := sqlmock.New()
	defer db.Close()
	mock.ExpectQuery(subjectLookupQuery).WillReturnRows(storeAccessRows())

	_, err := resolveSearchStores(context.Background(), db, scopeUser("k_engineer"), nil, []string{"fod safety"}, nil)
	if status, msg := refusedStatus(t, err); status != http.StatusBadRequest || !strings.Contains(msg, "fod safety") {
		t.Fatalf("refusal = %d %q, want 400 naming the subject", status, msg)
	}
}

func TestResolveSearchStoresSkipsSubjectStoreTheUserMayNotUse(t *testing.T) {
	withAccessRoles(t, "k_engineer", "admin")
	db, mock, _ := sqlmock.New()
	defer db.Close()
	mock.ExpectQuery(subjectLookupQuery).WillReturnRows(storeAccessRows().
		AddRow(int64(3), "Standards", "active", "food safety", []byte(`["k_engineer"]`)).
		AddRow(int64(8), "Customer A", "active", "food safety", []byte(`["admin"]`)).
		AddRow(int64(9), "Old", "inactive", "food safety", []byte(`["k_engineer"]`)))

	got, err := resolveSearchStores(context.Background(), db, scopeUser("k_engineer"), nil, []string{"food safety"}, nil)
	if err != nil || !reflect.DeepEqual(got, []int64{3}) {
		t.Fatalf("stores = %v err = %v, want [3]", got, err)
	}
}

func TestResolveSearchStoresRefusesNamedStoreTheUserMayNotUse(t *testing.T) {
	withAccessRoles(t, "k_engineer", "admin")
	db, mock, _ := sqlmock.New()
	defer db.Close()
	expectStoreAccess(mock, storeAccessRows().
		AddRow(int64(3), "Standards", "active", "", []byte(`["k_engineer"]`)).
		AddRow(int64(8), "Customer A", "active", "", []byte(`["admin"]`)))

	_, err := resolveSearchStores(context.Background(), db, scopeUser("k_engineer"), []int64{3, 8}, nil, nil)
	if status, msg := refusedStatus(t, err); status != http.StatusForbidden || !strings.Contains(msg, "knowledge store 8") {
		t.Fatalf("refusal = %d %q, want 403 naming store 8", status, msg)
	}
}

func TestResolveSearchStoresEmptyAccessListAllowsNoOne(t *testing.T) {
	withAccessRoles(t, "k_engineer")
	db, mock, _ := sqlmock.New()
	defer db.Close()
	expectStoreAccess(mock, storeAccessRows().AddRow(int64(3), "Closed", "active", "", []byte(`[]`)))

	_, err := resolveSearchStores(context.Background(), db, scopeUser("k_engineer"), []int64{3}, nil, nil)
	if status, _ := refusedStatus(t, err); status != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", status)
	}
}

func TestResolveSearchStoresTransitionUsesDefaultStore(t *testing.T) {
	withAccessRoles(t, "admin")
	withDefaultKnowledgeStoreName(t, "Research")
	db, mock, _ := sqlmock.New()
	defer db.Close()
	expectDefaultStoreIDLookup(mock, "Research", 4)
	expectDefaultStoreFetch(mock, 4, "Research")

	transitioned := false
	got, err := resolveSearchStores(context.Background(), db, scopeUser("admin"), nil, nil, func() { transitioned = true })
	if err != nil || !reflect.DeepEqual(got, []int64{4}) || !transitioned {
		t.Fatalf("stores = %v err = %v transitioned = %v, want [4] through the transition rule", got, err, transitioned)
	}
}

func TestResolveSearchStoresWithoutStoresOrDefaultIsRefused(t *testing.T) {
	withAccessRoles(t, "admin")
	withDefaultKnowledgeStoreName(t, "")
	db, _, _ := sqlmock.New()
	defer db.Close()

	_, err := resolveSearchStores(context.Background(), db, scopeUser("admin"), nil, nil, nil)
	if status, _ := refusedStatus(t, err); status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", status)
	}
}

func TestParseStoreIDAndSubjectLists(t *testing.T) {
	ids, err := parseStoreIDList([]string{"3, 8", "3", "12"})
	if err != nil || !reflect.DeepEqual(ids, []int64{3, 8, 12}) {
		t.Fatalf("ids = %v err = %v", ids, err)
	}
	if _, err := parseStoreIDList([]string{"3,x"}); err == nil {
		t.Fatal("non-numeric store id accepted")
	}
	if got := parseSubjectList([]string{" Food  Safety ,food safety", "chemicals"}); !reflect.DeepEqual(got, []string{"Food Safety", "chemicals"}) {
		t.Fatalf("subjects = %v", got)
	}
}

func TestCanManageStoreAccess(t *testing.T) {
	for _, tc := range []struct {
		user *ApiTypes.UserInfo
		want bool
	}{
		{nil, false},
		{&ApiTypes.UserInfo{Roles: []string{"k_engineer"}}, false},
		{&ApiTypes.UserInfo{Roles: []string{"ROOT"}}, true},
		{&ApiTypes.UserInfo{Roles: []string{"admin"}}, true},
		{&ApiTypes.UserInfo{Admin: true}, true},
		{&ApiTypes.UserInfo{IsOwner: true}, true},
	} {
		if got := canManageStoreAccess(tc.user); got != tc.want {
			t.Errorf("canManageStoreAccess(%+v) = %v, want %v", tc.user, got, tc.want)
		}
	}
}
