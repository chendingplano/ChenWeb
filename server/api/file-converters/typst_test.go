package fileconverters

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestConvertTypstFile(t *testing.T) {
	if _, err := exec.LookPath("typst"); err != nil {
		t.Skip("typst unavailable")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "doc.typ")
	if err := os.WriteFile(src, []byte("= Heading\n\nFirst paragraph.\n\n- One\n- Two\n\n#table(columns: 2, [A], [B])\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := ConvertTypstFile(context.Background(), src, dir)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Heading", "First paragraph.", "One", "Two", "<table"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %q in %s", want, data)
		}
	}
	for _, row := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if len(strings.Split(row, "\t")) != 7 {
			t.Fatalf("bad line: %q", row)
		}
	}
}

func TestUpdateTypstInputStoresResultMetadata(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectExec(`UPDATE kb\.inputs SET status=\$1::jsonb, error_msg=NULL, file_name=\$2, result_filename=\$2, parser_name='typst', modify_time=NOW\(\) WHERE id=\$3`).
		WithArgs(`[{"operation":"parsed","proc_status":"success"}]`, "/artifacts/0/123/source.typ", int64(123)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	if err := (SQLStore{DB: db}).UpdateTypstInput(context.Background(), 123, `[{"operation":"parsed","proc_status":"success"}]`, "/artifacts/0/123/source.typ"); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHandleTypstMessage(t *testing.T) {
	if _, err := exec.LookPath("typst"); err != nil {
		t.Skip("typst unavailable")
	}
	dir := t.TempDir()
	t.Setenv("ARTIFACT_DIR", dir)
	t.Setenv("DOC_PROCESSOR_MODE", "manual")
	source := filepath.Join(dir, "source.typ")
	if err := os.WriteFile(source, []byte("= Heading\n\nSome text."), 0600); err != nil {
		t.Fatal(err)
	}
	st := &fakeStore{rec: InputRecord{ID: 123, Type: "typst", FileName: source, StatusRaw: "[]"}}
	svc := NewService(st, nil)
	if err := svc.HandleMessage(context.Background(), []byte(`{"record_id":123,"type":"typst","status":"success"}`)); err != nil {
		t.Fatal(err)
	}
	if st.updateCalls != 1 || !HasOperationSuccess(st.updatedStatus, "converted") {
		t.Fatalf("conversion status: %s", st.updatedStatus)
	}
	if !HasParsedSuccess(st.updatedStatus) || st.typstSource == "" {
		t.Fatalf("Typst result metadata missing: status=%s source=%s", st.updatedStatus, st.typstSource)
	}
	if _, err := os.Stat(filepath.Join(dir, "0", "123", "source_typst.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestConvertTypstPreservesStyledHeading(t *testing.T) {
	if _, err := exec.LookPath("typst"); err != nil {
		t.Skip("typst unavailable")
	}
	if _, err := exec.LookPath("java"); err != nil {
		t.Skip("java unavailable")
	}
	jar := os.Getenv("OPENDATA_JAR_PATH")
	if jar == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Skip("home unavailable")
		}
		jar = filepath.Join(home, "Workspace", "ThirdParty", "opendataloader-pdf", "python", "opendataloader-pdf", "src", "opendataloader_pdf", "jar", "opendataloader-pdf-cli.jar")
	}
	if _, err := os.Stat(jar); err != nil {
		t.Skip("OpenDataLoader unavailable")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "doc.typ")
	// A show rule can replace a semantic heading with ordinary styled text in HTML.
	source := "#show heading: it => { it.body }\n= Missing structural heading\n\nBody.\n"
	if err := os.WriteFile(src, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := ConvertTypstFile(context.Background(), src, dir)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "Missing structural heading") || !strings.Contains(string(data), "Body.") {
		t.Fatalf("missing content: %s", data)
	}
}

func TestConvertTypstCannotReadStagingNeighbors(t *testing.T) {
	if _, err := exec.LookPath("typst"); err != nil {
		t.Skip("typst unavailable")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "doc.typ")
	if err := os.WriteFile(filepath.Join(dir, "private.txt"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte(`#read("private.txt")`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ConvertTypstFile(context.Background(), src, t.TempDir()); err == nil {
		t.Fatal("source could access neighboring file")
	}
}

func TestTypstFailureRecordsConversionFailure(t *testing.T) {
	if _, err := exec.LookPath("typst"); err != nil {
		t.Skip("typst unavailable")
	}
	dir := t.TempDir()
	t.Setenv("ARTIFACT_DIR", dir)
	t.Setenv("OPENDATA_JAR_PATH", filepath.Join(dir, "missing.jar"))
	source := filepath.Join(dir, "source.typ")
	if err := os.WriteFile(source, []byte("#show heading: it => it.body\n= Heading\n\nBody."), 0600); err != nil {
		t.Fatal(err)
	}
	st := &fakeStore{rec: InputRecord{ID: 124, Type: "typst", FileName: source, StatusRaw: "[]"}}
	svc := NewService(st, nil)
	if err := svc.HandleMessage(context.Background(), []byte(`{"record_id":124,"type":"typst","status":"success"}`)); err == nil || !strings.Contains(err.Error(), "OPENDATA_JAR_PATH") {
		t.Fatalf("expected missing OpenDataLoader error, got %v", err)
	}
	if st.updateCalls != 1 || HasOperationSuccess(st.updatedStatus, "converted") || HasParsedSuccess(st.updatedStatus) || st.updatedError == nil {
		t.Fatalf("status=%s error=%v", st.updatedStatus, st.updatedError)
	}
}
