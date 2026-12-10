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

func TestApplyProcessHealthStatus(t *testing.T) {
	prevLoad := loadHealthState
	prevLive := findLiveReport
	prevNow := nowFn
	defer func() {
		loadHealthState = prevLoad
		findLiveReport = prevLive
		nowFn = prevNow
	}()

	now := time.Date(2026, 12, 10, 16, 0, 0, 0, time.UTC)
	nowFn = func() time.Time { return now }

	t.Setenv("PROCESS_HEALTH_MONITOR_STATE", "/tmp/fake-state.json")
	t.Setenv("PROCESS_HEALTH_DIR", "/tmp/fake-reports")
	resolved := now.Add(-time.Minute)
	loadHealthState = func(string) (processhealth.MonitorState, error) {
		return processhealth.MonitorState{
			Version:   1,
			UpdatedAt: now.Add(-10 * time.Second),
			Incidents: map[string]*processhealth.Incident{
				"inc1": {Service: "doc-processor", Message: "queue stalled", ResolvedAt: nil},
				"inc2": {Service: "nats", Message: "old issue", ResolvedAt: &resolved},
			},
			Services: map[string]processhealth.ServiceStatus{
				"nats":   {Service: "nats", Healthy: true, State: "healthy", ObservedAt: now.Add(-10 * time.Second)},
				"kratos": {Service: "kratos", Healthy: false, State: "inactive", Message: "Service is not running", ObservedAt: now.Add(-10 * time.Second)},
			},
		}, nil
	}
	findLiveReport = func(_, service string) (processhealth.Report, bool) {
		switch service {
		case "chenweb":
			return processhealth.Report{Service: "chenweb", PID: 100, State: processhealth.Healthy, Message: "Functional checks passed", ObservedAt: now.Add(-15 * time.Second)}, true
		case "doc-service":
			return processhealth.Report{Service: "doc-service", PID: 101, State: processhealth.Healthy, Message: "Functional checks passed", ObservedAt: now.Add(-3 * time.Minute)}, true
		default:
			return processhealth.Report{}, false
		}
	}

	summaries := []systemmonitor.MonitorSummary{
		{ID: "doc-processor", State: "ok", Healthy: true},
		{ID: "nats", State: "ok", Healthy: true},
		{ID: "kratos", State: "ok", Healthy: true},
		{ID: "chenweb", State: "ok", Healthy: true},
		{ID: "doc-service", State: "ok", Healthy: true},
		{ID: "pdf-parser", State: "ok", Healthy: true}, // log exists, but not in health checker
		{ID: "mirage", State: "ok", Healthy: true},     // HTTP health check
	}
	applyProcessHealthStatus(summaries, nil)

	if summaries[0].Healthy || summaries[0].State != "failed" || summaries[0].Detail != "queue stalled" {
		t.Fatalf("expected doc-processor to be failed from incident, got %+v", summaries[0])
	}
	if !summaries[1].Healthy || summaries[1].State != "ok" {
		t.Fatalf("expected nats to be healthy from monitor state, got %+v", summaries[1])
	}
	if summaries[2].Healthy || summaries[2].State != "failed" || summaries[2].Detail != "Service is not running" {
		t.Fatalf("expected kratos to be failed from inactive monitor state, got %+v", summaries[2])
	}
	if !summaries[3].Healthy || summaries[3].State != "ok" {
		t.Fatalf("expected chenweb to be healthy from live report, got %+v", summaries[3])
	}
	if summaries[4].Healthy || summaries[4].State != "failed" {
		t.Fatalf("expected stale doc-service report to be failed, got %+v", summaries[4])
	}
	if summaries[5].Healthy || summaries[5].State != "failed" {
		t.Fatalf("expected unmonitored pdf-parser not to be healthy, got %+v", summaries[5])
	}
	if !summaries[6].Healthy || summaries[6].State != "ok" {
		t.Fatalf("expected mirage to keep its HTTP health status, got %+v", summaries[6])
	}
}

func TestFilterProcessesForUser(t *testing.T) {
	input := []systemmonitor.MonitorSummary{
		{ID: "chenweb", State: "ok", Healthy: true},
		{ID: "deepseek-watcher", State: "failed", Healthy: false},
	}

	withoutRole := filterProcessesForUser(input, &ApiTypes.UserInfo{Admin: true, Roles: []string{"admin"}})
	if len(withoutRole) != 1 || withoutRole[0].ID != "chenweb" {
		t.Fatalf("expected deepseek-watcher hidden without semos_dev role, got %+v", withoutRole)
	}

	withRole := filterProcessesForUser(input, &ApiTypes.UserInfo{Admin: true, Roles: []string{"semos_dev"}})
	if len(withRole) != 2 || withRole[1].ID != "deepseek-watcher" {
		t.Fatalf("expected deepseek-watcher shown with semos_dev role, got %+v", withRole)
	}
}
