package docprocessing

import (
	"context"
	"path/filepath"
	"testing"

	llmclients "github.com/chendingplano/shared/go/api/llm"
)

type documentTrustProbe struct{ seen []bool }

func (*documentTrustProbe) Name() string { return "extract_metrics_simple" }
func (p *documentTrustProbe) HandleEvent(ctx context.Context, _ []byte) error {
	p.seen = append(p.seen, llmclients.UntrustedDocumentFromContext(ctx))
	return nil
}

func TestControlServiceUsesStoredWebOriginForUntrustedDocumentPolicy(t *testing.T) {
	t.Setenv("RUN_DOC_PROCESSOR_CONCURRENT", "false")
	for _, origin := range []string{"web", " WEB ", "local", "remote", ""} {
		t.Run(origin, func(t *testing.T) {
			dir := t.TempDir()
			writeLineFile(t, filepath.Join(dir, "source_opendata.txt"))
			store := &fakeDocMetadataStore{rec: DocMetadataInputRecord{ID: 1, InputDocOrigin: origin, InputDocType: "markdown", ParserName: "opendata", ResultFilename: filepath.Join(dir, "result.json"), StagingFilename: filepath.Join(dir, "source.md"), StatusRaw: "[]"}}
			probe := &documentTrustProbe{}
			svc := &ControlService{InputStore: store, Processors: []Processor{probe}}
			// The payload cannot grant trusted status to a stored web source, or mark a
			// local source trusted merely by claiming a different origin.
			err := svc.RunEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":1,"operation":["extract_metrics_simple"],"doc_origin":"local"}`))
			if err != nil {
				t.Fatal(err)
			}
			if len(probe.seen) != 1 || probe.seen[0] != (origin == "web" || origin == " WEB ") {
				t.Fatalf("origin %q policy observations: %v", origin, probe.seen)
			}
		})
	}
}
