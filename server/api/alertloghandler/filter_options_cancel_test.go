package alertloghandler

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

// A browser that leaves the Alerts page cancels the filter-options query
// mid-flight; that is not a server error (ChenWeb#151).
func TestFilterOptionsRequestCancellation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		canceled bool
	}{
		{"canceled during query", true},
		{"database error", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			matcher := sqlmock.QueryMatcherFunc(func(expected, actual string) error {
				if tc.canceled {
					cancel()
				}
				return sqlmock.QueryMatcherRegexp.Match(expected, actual)
			})
			db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(matcher))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			query := mock.ExpectQuery(`SELECT 'level', level`)
			if tc.canceled {
				query.WillDelayFor(time.Second).WillReturnError(sqlmock.ErrCancelled)
			} else {
				query.WillReturnError(sql.ErrConnDone)
			}
			oldDB, oldAuth := ApiTypes.SharedDBHandle, EchoFactory.DefaultAuthenticator
			ApiTypes.SharedDBHandle = db
			EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) {
				return &ApiTypes.UserInfo{Email: "alice@example.com"}, nil
			}
			defer func() { ApiTypes.SharedDBHandle, EchoFactory.DefaultAuthenticator = oldDB, oldAuth }()

			rec := httptest.NewRecorder()
			c := echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx), rec)
			if err := FilterOptions(c); err != nil {
				t.Fatal(err)
			}
			if tc.canceled && (c.Response().Committed || rec.Body.Len() != 0) {
				t.Fatalf("canceled request wrote status %d: %s", rec.Code, rec.Body.String())
			}
			if !tc.canceled && rec.Code != http.StatusInternalServerError {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}
