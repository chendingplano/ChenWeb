package docprocessing

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/shared/go/api/ApiTypes"
)

func TestClassContractRefreshFailureRecordsStep(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	old := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db
	defer func() { ApiTypes.ProjectDBHandle = old }()
	mock.ExpectQuery("SELECT DISTINCT").WillReturnError(errors.New("synthetic database failure"))
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, StatusRaw: `[{"operation":"project_semantics","proc_status":"active"}]`}}}
	svc := &ControlService{InputStore: store}
	refreshClassContractSearchForRecord(svc.withProcessorSteps(context.Background(), 42, "project_semantics"), 42, &fakeLogger{})
	rec, _ := store.GetInputRecord(context.Background(), 42)
	step, ok := decodeDocMetaStatus(rec.StatusRaw)[0]["8_refresh_class_search"].(map[string]any)
	if !ok || step["step_status"] != "failed" {
		t.Fatalf("status=%s", rec.StatusRaw)
	}
}
