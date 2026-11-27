package kbhandler

import (
	"context"
	"database/sql"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"

	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
)

// withAccessRoles sets [system].access_roles for one test.
func withAccessRoles(t *testing.T, roles ...string) {
	t.Helper()
	old := appconfig.AppConfig.System.AccessRoles
	appconfig.AppConfig.System.AccessRoles = roles
	t.Cleanup(func() { appconfig.AppConfig.System.AccessRoles = old })
}

// stubStoreUser signs in a user with the given roles and configures those roles as valid.
func stubStoreUser(t *testing.T, userID string, roles ...string) {
	t.Helper()
	withAccessRoles(t, roles...)
	oldAuth := EchoFactory.DefaultAuthenticator
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) {
		return &ApiTypes.UserInfo{UserId: userID, Roles: roles}, nil
	}
	t.Cleanup(func() { EchoFactory.DefaultAuthenticator = oldAuth })
}

var storeAccessQuery = regexp.QuoteMeta(`SELECT ` + storeAccessColumns + ` FROM ` + knowledgeStoresTable + ` WHERE id = ANY($1)`)

// storeAccessRows builds rows for the store access lookup: id, name, status, subject, access_role.
func storeAccessRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "name", "status", "subject", "access_role"})
}

// expectStoreAccess expects the store access lookup to return the given rows.
func expectStoreAccess(mock sqlmock.Sqlmock, rows *sqlmock.Rows) {
	mock.ExpectQuery(storeAccessQuery).WillReturnRows(rows)
}

// expectResultStores expects the lookup of the searched stores each result belongs to.
func expectResultStores(mock sqlmock.Sqlmock, rows ...[2]int64) {
	r := sqlmock.NewRows([]string{"input_id", "knowledge_store_id"})
	for _, row := range rows {
		r.AddRow(row[0], row[1])
	}
	mock.ExpectQuery(`SELECT input_id, knowledge_store_id FROM kb\.knowledge_store_inputs\s+WHERE input_id = ANY\(\$1\) AND knowledge_store_id = ANY\(\$2\)`).WillReturnRows(r)
}

// expectDocumentStores expects the lookup of every store of the listed documents.
func expectDocumentStores(mock sqlmock.Sqlmock, rows ...[2]int64) {
	r := sqlmock.NewRows([]string{"input_id", "knowledge_store_id"})
	for _, row := range rows {
		r.AddRow(row[0], row[1])
	}
	mock.ExpectQuery(`SELECT input_id, knowledge_store_id FROM kb\.knowledge_store_inputs\s+WHERE input_id = ANY\(\$1\) ORDER BY`).WillReturnRows(r)
}

// stubSearchStoreScope makes every search resolve to the given stores, with the given result
// memberships (input ID -> stores), so search handler tests need no store queries.
func stubSearchStoreScope(t *testing.T, storeIDs []int64, memberships map[int64][]int64) {
	t.Helper()
	oldScope, oldLookup := searchStoreScope, lookupResultStores
	t.Cleanup(func() { searchStoreScope, lookupResultStores = oldScope, oldLookup })
	searchStoreScope = func(echo.Context, *ApiTypes.UserInfo, ApiTypes.JimoLogger) ([]int64, error) {
		return storeIDs, nil
	}
	lookupResultStores = func(context.Context, *sql.DB, []int64, []int64) (map[int64][]int64, error) {
		if memberships == nil {
			return map[int64][]int64{}, nil
		}
		return memberships, nil
	}
}
