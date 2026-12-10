package systemdashboard

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/deepdoc/server/api/systemmonitor"
	"github.com/chendingplano/deepdoc/server/processhealth"
	"github.com/chendingplano/shared/go/api/ApiTypes"
)

func TestIsAdmin(t *testing.T) {
	if isAdmin(nil) {
		t.Fatal("nil user should not be admin")
	}
	if !isAdmin(&ApiTypes.UserInfo{Admin: true}) {
		t.Fatal("Admin=true should be admin")
	}
	if !isAdmin(&ApiTypes.UserInfo{Roles: []string{"Root"}}) {
		t.Fatal("root role should be admin")
	}
	if isAdmin(&ApiTypes.UserInfo{Roles: []string{"viewer"}}) {
		t.Fatal("viewer should not be admin")
	}
}

func TestQueryAlerts(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	mock.ExpectQuery(`FROM public\.jimo_alert_log`).
		WillReturnRows(sqlmock.NewRows([]string{"open_err", "total_err", "open_warn", "total_warn"}).
			AddRow(int64(3), int64(12), int64(5), int64(20)))

	bucketTime := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	mock.ExpectQuery(`date_trunc\('hour', created_at\)`).
		WillReturnRows(sqlmock.NewRows([]string{"bucket", "errors", "warnings"}).
			AddRow(bucketTime, int64(2), int64(4)))

	errs, warns, trend := queryAlerts(context.Background(), db, nil)
	if errs.Open != 3 || errs.Total != 12 {
		t.Fatalf("unexpected errors: %+v", errs)
	}
	if warns.Open != 5 || warns.Total != 20 {
		t.Fatalf("unexpected warnings: %+v", warns)
	}
	if len(trend) != 1 || trend[0].Errors != 2 || trend[0].Warnings != 4 || trend[0].Bucket != "2026-12-10T14:00:00Z" {
		t.Fatalf("unexpected trend: %+v", trend)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestOverlayProcessHealthIncidents(t *testing.T) {
	prevLoad := loadHealthState
	defer func() { loadHealthState = prevLoad }()

	t.Setenv("PROCESS_HEALTH_MONITOR_STATE", "/tmp/fake-state.json")
	resolved := time.Now()
	loadHealthState = func(string) (processhealth.MonitorState, error) {
		return processhealth.MonitorState{
			Incidents: map[string]*processhealth.Incident{
				"inc1": {Service: "doc-processor", Message: "queue stalled", ResolvedAt: nil},
				"inc2": {Service: "nats", Message: "old issue", ResolvedAt: &resolved},
			},
		}, nil
	}

	summaries := []systemmonitor.MonitorSummary{
		{ID: "doc-processor", State: "ok", Healthy: true},
		{ID: "nats", State: "ok", Healthy: true},
	}
	overlayProcessHealthIncidents(summaries, nil)
	if summaries[0].Healthy || summaries[0].Detail != "queue stalled" {
		t.Fatalf("expected doc-processor to be marked unhealthy, got %+v", summaries[0])
	}
	if !summaries[1].Healthy {
		t.Fatalf("expected resolved incident not to mark nats unhealthy, got %+v", summaries[1])
	}
}
