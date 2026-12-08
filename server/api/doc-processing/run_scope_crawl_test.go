package docprocessing

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/shared/go/api/ApiTypes"
)

func TestForcedWebSourceRetainsPreparationProcessors(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	original := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = db
	t.Cleanup(func() { ApiTypes.ProjectDBHandle = original })
	// The fresh source makes earlier chunk runs describe a file that is no longer current.
	mock.ExpectExec(`DELETE FROM kb.chunks WHERE source_record_id = \$1`).WithArgs(int64(5)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`DELETE FROM kb.topics WHERE input_record_id = \$1`).WithArgs(int64(5)).WillReturnResult(sqlmock.NewResult(0, 1))
	var calls []string
	processors := []Processor{fakeProcessor{name: "static_analyzer", calls: &calls}, fakeProcessor{name: "chunking", calls: &calls}, fakeProcessor{name: "generate_topics", calls: &calls}, fakeProcessor{name: "unknown_processor", calls: &calls}}
	kept, err := (&ControlService{}).clearForcedProcessorOutputs(context.Background(), 5, processors, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(kept) != 3 || kept[0].Name() != "static_analyzer" || kept[1].Name() != "chunking" || kept[2].Name() != "generate_topics" {
		t.Fatalf("fresh source preparation was dropped: %#v", kept)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
