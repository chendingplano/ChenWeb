package docprocessing

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildBlocks_SinglePage(t *testing.T) {
	input := "1\t1\theading\tArial\t12\t[0,0,100,20]\tHello"
	buf, err := buildBlocks([]byte(input), 3, 1, 1, false)
	if err != nil {
		t.Fatalf("buildBlocks error: %v", err)
	}
	if len(buf.Blocks) != 1 {
		t.Fatalf("want 1 block, got %d", len(buf.Blocks))
	}
	b := buf.Blocks[0]
	if b.Index != 1 {
		t.Errorf("block index: want 1, got %d", b.Index)
	}
	if len(b.Lines) != 1 {
		t.Fatalf("want 1 line, got %d", len(b.Lines))
	}
	if b.Lines[0].Flag != "n" {
		t.Errorf("flag: want n, got %s", b.Lines[0].Flag)
	}
	if b.Lines[0].Content != "Hello" {
		t.Errorf("content: want Hello, got %s", b.Lines[0].Content)
	}
}

func TestBuildBlocks_NoPreviousOverlapOnFirstBlock(t *testing.T) {
	// 4 pages, block size 3 → 2 blocks
	// block 1: core pages 1-3 (n) + next-overlap page 4 (o)
	// block 2: prev-overlap page 3 (o) + core page 4 (n)
	lines := []string{
		"1\t1\theading\tArial\t12\t[0,0,1,1]\tPage1Line1",
		"2\t2\tparagraph\tArial\t11\t[0,0,1,1]\tPage2Line1",
		"3\t3\tparagraph\tArial\t11\t[0,0,1,1]\tPage3Line1",
		"4\t4\tparagraph\tArial\t11\t[0,0,1,1]\tPage4Line1",
	}
	buf, err := buildBlocks([]byte(strings.Join(lines, "\n")), 3, 1, 1, false)
	if err != nil {
		t.Fatalf("buildBlocks error: %v", err)
	}
	if len(buf.Blocks) != 2 {
		t.Fatalf("want 2 blocks, got %d", len(buf.Blocks))
	}

	b1 := buf.Blocks[0]
	// 3 normal (pages 1,2,3) + 1 overlap (page 4)
	if len(b1.Lines) != 4 {
		t.Fatalf("block1: want 4 lines, got %d", len(b1.Lines))
	}
	for i := 0; i < 3; i++ {
		if b1.Lines[i].Flag != "n" {
			t.Errorf("block1 line %d: want flag n, got %s", i, b1.Lines[i].Flag)
		}
	}
	if b1.Lines[3].Flag != "o" {
		t.Errorf("block1 last line: want flag o, got %s", b1.Lines[3].Flag)
	}

	b2 := buf.Blocks[1]
	// 1 overlap (page 3) + 1 normal (page 4)
	if len(b2.Lines) != 2 {
		t.Fatalf("block2: want 2 lines, got %d", len(b2.Lines))
	}
	if b2.Lines[0].Flag != "o" || b2.Lines[0].PageNumber != 3 {
		t.Errorf("block2[0]: want o/page3, got %s/page%d", b2.Lines[0].Flag, b2.Lines[0].PageNumber)
	}
	if b2.Lines[1].Flag != "n" || b2.Lines[1].PageNumber != 4 {
		t.Errorf("block2[1]: want n/page4, got %s/page%d", b2.Lines[1].Flag, b2.Lines[1].PageNumber)
	}
}

func TestBuildBlocks_ThreeFullBlocks(t *testing.T) {
	// 9 pages, block size 3 → 3 blocks
	// block 1: pages 1-3 (n), page 4 (o)              = 4 lines
	// block 2: page 3 (o), pages 4-6 (n), page 7 (o)  = 5 lines
	// block 3: page 6 (o), pages 7-9 (n)              = 4 lines
	var lines []string
	for pg := 1; pg <= 9; pg++ {
		lines = append(lines, fmt.Sprintf("1\t%d\tparagraph\tArial\t11\t[0,0,1,1]\tcontent", pg))
	}
	buf, err := buildBlocks([]byte(strings.Join(lines, "\n")), 3, 1, 1, false)
	if err != nil {
		t.Fatalf("buildBlocks error: %v", err)
	}
	if len(buf.Blocks) != 3 {
		t.Fatalf("want 3 blocks, got %d", len(buf.Blocks))
	}
	if len(buf.Blocks[0].Lines) != 4 {
		t.Errorf("block1: want 4 lines, got %d", len(buf.Blocks[0].Lines))
	}
	if len(buf.Blocks[1].Lines) != 5 {
		t.Errorf("block2: want 5 lines, got %d", len(buf.Blocks[1].Lines))
	}
	if len(buf.Blocks[2].Lines) != 4 {
		t.Errorf("block3: want 4 lines, got %d", len(buf.Blocks[2].Lines))
	}

	// Spot-check overlap flags in block 2
	b2 := buf.Blocks[1]
	if b2.Lines[0].Flag != "o" || b2.Lines[0].PageNumber != 3 {
		t.Errorf("block2[0]: want o/page3, got %s/page%d", b2.Lines[0].Flag, b2.Lines[0].PageNumber)
	}
	if b2.Lines[4].Flag != "o" || b2.Lines[4].PageNumber != 7 {
		t.Errorf("block2[4]: want o/page7, got %s/page%d", b2.Lines[4].Flag, b2.Lines[4].PageNumber)
	}
}

func TestBuildBlocks_EmptyInput(t *testing.T) {
	buf, err := buildBlocks([]byte(""), 3, 1, 1, false)
	if err != nil {
		t.Fatalf("buildBlocks error: %v", err)
	}
	if len(buf.Blocks) != 0 {
		t.Errorf("want 0 blocks, got %d", len(buf.Blocks))
	}
}

func TestBuildBlocks_MalformedLinesSkipped(t *testing.T) {
	input := "not-valid\n1\t1\theading\tArial\t12\t[0,0,1,1]\tGood"
	buf, err := buildBlocks([]byte(input), 3, 1, 1, false)
	if err != nil {
		t.Fatalf("buildBlocks error: %v", err)
	}
	if len(buf.Blocks) != 1 {
		t.Fatalf("want 1 block, got %d", len(buf.Blocks))
	}
	if len(buf.Blocks[0].Lines) != 1 {
		t.Errorf("want 1 line, got %d", len(buf.Blocks[0].Lines))
	}
}

func TestBuildBlocks_FontFieldsDropped(t *testing.T) {
	input := "1\t1\theading\tTimes\t14\t[1,2,3,4]\tContent Here"
	buf, err := buildBlocks([]byte(input), 3, 1, 1, false)
	if err != nil {
		t.Fatalf("buildBlocks error: %v", err)
	}
	line := buf.Blocks[0].Lines[0]
	if line.Content != "Content Here" {
		t.Errorf("content: want 'Content Here', got %q", line.Content)
	}
	out := line.String()
	if strings.Contains(out, "Times") || strings.Contains(out, "\t14\t") || strings.Contains(out, "[1,2,3,4]") {
		t.Errorf("output should not contain font/size/coordinate fields: %s", out)
	}
}

func TestBuildBlocks_RemoveTOC(t *testing.T) {
	lines := []string{
		"1\t1\ttoc\tArial\t12\t[0,0,1,1]\tTable of Contents",
		"2\t1\theading\tArial\t12\t[0,0,1,1]\tIntroduction",
		"3\t2\ttoc\tArial\t12\t[0,0,1,1]\tChapter 1",
		"4\t2\tparagraph\tArial\t11\t[0,0,1,1]\tBody text",
	}
	input := strings.Join(lines, "\n")

	bufWithTOC, err := buildBlocks([]byte(input), 3, 1, 1, false)
	if err != nil {
		t.Fatalf("buildBlocks error: %v", err)
	}
	totalWithTOC := 0
	for _, b := range bufWithTOC.Blocks {
		totalWithTOC += len(b.Lines)
	}
	if totalWithTOC != 4 {
		t.Errorf("without filter: want 4 lines total, got %d", totalWithTOC)
	}

	bufFiltered, err := buildBlocks([]byte(input), 3, 1, 1, true)
	if err != nil {
		t.Fatalf("buildBlocks error: %v", err)
	}
	for _, b := range bufFiltered.Blocks {
		for _, l := range b.Lines {
			if l.LineType == "toc" {
				t.Errorf("removeTOC=true: found toc line in output: %s", l.String())
			}
		}
	}
	totalFiltered := 0
	for _, b := range bufFiltered.Blocks {
		totalFiltered += len(b.Lines)
	}
	if totalFiltered != 2 {
		t.Errorf("with filter: want 2 non-toc lines total, got %d", totalFiltered)
	}
}

func TestBuildBlocks_CustomOverlap(t *testing.T) {
	// 6 pages, block size 2, prevOverlap=2, nextOverlap=2
	var lines []string
	for pg := 1; pg <= 6; pg++ {
		lines = append(lines, fmt.Sprintf("1\t%d\tparagraph\tArial\t11\t[0,0,1,1]\tpage%d", pg, pg))
	}
	buf, err := buildBlocks([]byte(strings.Join(lines, "\n")), 2, 2, 2, false)
	if err != nil {
		t.Fatalf("buildBlocks error: %v", err)
	}
	// block 1: core pages 1-2 (n) + next-overlap pages 3-4 (o)         = 4 lines
	// block 2: prev-overlap pages 1-2 (o) + core 3-4 (n) + next 5-6 (o) = 6 lines
	// block 3: prev-overlap pages 3-4 (o) + core 5-6 (n)               = 4 lines
	if len(buf.Blocks) != 3 {
		t.Fatalf("want 3 blocks, got %d", len(buf.Blocks))
	}
	if len(buf.Blocks[0].Lines) != 4 {
		t.Errorf("block1: want 4 lines, got %d", len(buf.Blocks[0].Lines))
	}
	if len(buf.Blocks[1].Lines) != 6 {
		t.Errorf("block2: want 6 lines, got %d", len(buf.Blocks[1].Lines))
	}
	if len(buf.Blocks[2].Lines) != 4 {
		t.Errorf("block3: want 4 lines, got %d", len(buf.Blocks[2].Lines))
	}
}

func TestBlockLine_String(t *testing.T) {
	l := BlockLine{Flag: "n", LineNumber: 5, PageNumber: 2, LineType: "paragraph", Content: "hello world"}
	got := l.String()
	want := "n\t5\t2\tparagraph\thello world"
	if got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}

func TestBlockBufferFromContext_NilWhenNotSet(t *testing.T) {
	if buf := BlockBufferFromContext(context.Background()); buf != nil {
		t.Errorf("expected nil block buffer from plain context")
	}
}

func TestBlockBufferFromContext_ReturnsAfterSet(t *testing.T) {
	ctx, h := withBlockBufferHolder(context.Background())
	h.mu.Lock()
	h.buffer = &BlockBuffer{Blocks: []Block{{Index: 1}}}
	h.mu.Unlock()

	buf := BlockBufferFromContext(ctx)
	if buf == nil {
		t.Fatal("expected non-nil block buffer")
	}
	if len(buf.Blocks) != 1 {
		t.Errorf("want 1 block, got %d", len(buf.Blocks))
	}
}

func TestControlService_BlockingProcessorAlwaysRuns(t *testing.T) {
	// Even when operations filters to a specific processor, blocking still runs first.
	got := make([]string, 0, 3)
	svc := &ControlService{
		BlockingProcessor: fakeProcessor{name: "blocking", calls: &got},
		Processors: []Processor{
			fakeProcessor{name: "static_analyzer", calls: &got},
			fakeProcessor{name: "chunking", calls: &got},
			fakeProcessor{name: "extract_doc_metadata", calls: &got},
		},
	}

	// Request only chunking — blocking should still run before it.
	svc.HandleEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"1","operation":["chunking"]}`))

	if len(got) != 2 {
		t.Fatalf("want 2 calls (blocking + chunking), got %v", got)
	}
	if got[0] != "blocking" {
		t.Errorf("first call: want blocking, got %s", got[0])
	}
	if got[1] != "chunking" {
		t.Errorf("second call: want chunking, got %s", got[1])
	}
}

func TestControlService_BlockingProcessorRunsWithNoOperations(t *testing.T) {
	got := make([]string, 0, 3)
	svc := &ControlService{
		BlockingProcessor: fakeProcessor{name: "blocking", calls: &got},
		Processors: []Processor{
			fakeProcessor{name: "chunking", calls: &got},
		},
	}

	svc.HandleEvent(context.Background(), []byte(`{"user_id":"test-user","record_id":"1"}`))

	if len(got) != 2 {
		t.Fatalf("want 2 calls, got %v", got)
	}
	if got[0] != "blocking" {
		t.Errorf("first call: want blocking, got %s", got[0])
	}
}

func TestBlockingRecordsReadAndBuildSteps(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input.txt")
	if err := os.WriteFile(path, []byte("1\t1\tparagraph\tArial\t12\t[0,0,1,1]\ttext\n"), 0600); err != nil {
		t.Fatal(err)
	}
	store := &fakeDocProcessingCommandStore{records: map[int64]DocMetadataInputRecord{42: {ID: 42, ResultFilename: path, ParserName: "opendata"}}}
	service := &ControlService{InputStore: store}
	p := NewBlockingProcessor(store, &fakeLogger{})
	payload := []byte(fmt.Sprintf(`{"record_id":"42","filename":%q}`, path))
	if res := service.runSingleProcessorCollect(context.Background(), payload, p, 42); res.failed {
		t.Fatal(res.err)
	}
	rec, _ := store.GetInputRecord(context.Background(), 42)
	for _, entry := range decodeDocMetaStatus(rec.StatusRaw) {
		if entry["operation"] != "blocking" {
			continue
		}
		for _, key := range []string{"2_read_input", "3_build_blocks"} {
			if _, ok := entry[key]; !ok {
				t.Fatalf("missing %s in %s", key, rec.StatusRaw)
			}
		}
		return
	}
	t.Fatalf("missing blocking entry: %s", rec.StatusRaw)
}
