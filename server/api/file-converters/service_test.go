package fileconverters

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeStore struct {
	rec           InputRecord
	getErr        error
	updatedStatus string
	updatedError  *string
	updateCalls   int
	typstSource   string
}

func (f *fakeStore) UpdateTypstInput(_ context.Context, id int64, statusJSON string, source string) error {
	if id != f.rec.ID {
		return ErrNotFound
	}
	f.updateCalls++
	f.updatedStatus = statusJSON
	f.typstSource = source
	return nil
}

type fakeSubscriber struct {
	subject string
	durable string
	handler func(context.Context, []byte) error
	err     error
}

func boolPtr(v bool) *bool { return &v }

func expectedOpenDataOutputPath(inputJSONPath string) string {
	root := strings.TrimSuffix(inputJSONPath, filepath.Ext(inputJSONPath))
	if strings.HasSuffix(strings.ToLower(root), "_opendata") {
		return root + ".txt"
	}
	return root + "_opendata.txt"
}

func (f *fakeSubscriber) Subscribe(_ context.Context, subject string, durable string, handler func(context.Context, []byte) error) error {
	f.subject = subject
	f.durable = durable
	f.handler = handler
	return f.err
}

func (f *fakeStore) GetInputRecord(_ context.Context, id int64) (InputRecord, error) {
	if f.getErr != nil {
		return InputRecord{}, f.getErr
	}
	if id != f.rec.ID {
		return InputRecord{}, ErrNotFound
	}
	return f.rec, nil
}

func (f *fakeStore) UpdateInputStatus(_ context.Context, id int64, statusJSON string, errorMsg *string) error {
	if id != f.rec.ID {
		return ErrNotFound
	}
	f.updateCalls++
	f.updatedStatus = statusJSON
	f.updatedError = errorMsg
	return nil
}

type fakePublisher struct {
	subject  string
	payload  []byte
	payloads [][]byte
	calls    int
	retErr   error
}

func (f *fakePublisher) Publish(_ context.Context, subject string, payload []byte) error {
	f.subject = subject
	f.payload = append([]byte(nil), payload...)
	f.payloads = append(f.payloads, append([]byte(nil), payload...))
	f.calls++
	return f.retErr
}

func TestHasParsedSuccess(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want bool
	}{
		{"hyphen key", `[{"operation":"parsed","proc-status":"success"}]`, true},
		{"underscore key (mineru/python parser)", `[{"operation":"parsed","proc_status":"success"}]`, true},
		{"legacy status key", `[{"operation":"parsed","status":"success"}]`, true},
		{"missing success", `[{"operation":"parsed","proc_status":"failed"}]`, false},
		{"wrong operation", `[{"operation":"converted","proc_status":"success"}]`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := HasParsedSuccess(tc.raw)
			if got != tc.want {
				t.Fatalf("HasParsedSuccess(%q) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestShouldForceReprocess_DefaultTrue(t *testing.T) {
	if !shouldForceReprocess(ConvertRequest{}) {
		t.Fatalf("expected default force=true")
	}
	if shouldForceReprocess(ConvertRequest{Force: boolPtr(false)}) {
		t.Fatalf("expected force=false when explicitly set")
	}
}

func TestConvertOpenDataFile(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "result.json")
	content := `{
  "kids": [
    {"type":"paragraph","page number":1,"font":"HiddenHorzOCR","font size":11.04,"content":"hello","bounding box":[1,2,3,4]},
    {"type":"heading","page number":2,"heading level":"Doctitle","font":"SimHei","font size":15.96,"content":"Title","bounding box":[5,6,7,8]},
    {"type":"image","page number":2,"source":"img/a.png","bounding box":[9,10,11,12]}
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	out, err := ConvertOpenDataFile(in)
	if err != nil {
		t.Fatalf("ConvertOpenDataFile: %v", err)
	}

	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 lines, got %d", len(lines))
	}
	originPath := strings.TrimSuffix(out, filepath.Ext(out)) + ".origin"
	origin, err := os.ReadFile(originPath)
	if err != nil {
		t.Fatalf("read origin output: %v", err)
	}
	if string(origin) != string(got) {
		t.Fatalf("origin output mismatch:\norigin=%q\ntext=%q", string(origin), string(got))
	}
	info, err := os.Stat(originPath)
	if err != nil {
		t.Fatalf("stat origin output: %v", err)
	}
	if info.Mode().Perm() != 0o444 {
		t.Fatalf("origin mode=%#o, want 0444", info.Mode().Perm())
	}
	if !strings.Contains(lines[0], "1\t1\tparagraph\tHiddenHorzOCR\t11\t[1,2,3,4]\thello") {
		t.Fatalf("unexpected line1: %s", lines[0])
	}
	if !strings.Contains(lines[1], "2\t2\theading(Doctitle)\tSimHei\t16\t[5,6,7,8]\tTitle") {
		t.Fatalf("unexpected line2: %s", lines[1])
	}
	if !strings.Contains(lines[2], "3\t2\timage\tunknown-font\t12\t[9,10,11,12]\timg/a.png") {
		t.Fatalf("unexpected line3: %s", lines[2])
	}
}

func TestConvertOpenDataFile_RewritesExistingReadOnlyOriginFile(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "sample.json")
	input := `{
  "number of pages": 1,
  "kids": [
    {"page number": 1, "type": "paragraph", "content": "hello", "bounding box": [1,2,3,4]}
  ]
}`
	if err := os.WriteFile(in, []byte(input), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	out, err := ConvertOpenDataFile(in)
	if err != nil {
		t.Fatalf("first ConvertOpenDataFile: %v", err)
	}
	originPath := strings.TrimSuffix(out, filepath.Ext(out)) + ".origin"
	if err := os.Chmod(originPath, 0o644); err != nil {
		t.Fatalf("make origin writable for seed: %v", err)
	}
	if err := os.WriteFile(originPath, []byte("stale\n"), 0o644); err != nil {
		t.Fatalf("seed read-only origin: %v", err)
	}
	if err := os.Chmod(originPath, 0o444); err != nil {
		t.Fatalf("make seeded origin read-only: %v", err)
	}

	out, err = ConvertOpenDataFile(in)
	if err != nil {
		t.Fatalf("second ConvertOpenDataFile: %v", err)
	}
	got, err := os.ReadFile(originPath)
	if err != nil {
		t.Fatalf("read rewritten origin: %v", err)
	}
	txt, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output txt: %v", err)
	}
	if string(got) != string(txt) {
		t.Fatalf("rewritten origin mismatch:\norigin=%q\ntext=%q", string(got), string(txt))
	}
	info, err := os.Stat(originPath)
	if err != nil {
		t.Fatalf("stat rewritten origin: %v", err)
	}
	if info.Mode().Perm() != 0o444 {
		t.Fatalf("rewritten origin mode=%#o, want 0444", info.Mode().Perm())
	}
}

func TestConvertOpenDataFile_IgnoresHeaderAndExpandsListItems(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "result.json")
	content := `{
  "kids": [
    {"type":"header","page number":3,"content":"T/CHIA 14.7—2018","bounding box":[446.98,758.876,538.749,770.57]},
    {"type":"heading","page number":3,"heading level":3,"content":"目 次","bounding box":[280.73,695.056,328.73,711.016]},
    {"type":"paragraph","page number":3,"content":"前言 ..................................................................................II","bounding box":[70.944,626.455,538.66,637.015]},
    {"type":"list","page number":3,"bounding box":[70.944,525.025,538.66,613.615],"list items":[
      {"type":"list item","page number":3,"content":"1 范围 .................................................................................1","bounding box":[70.944,603.055,538.66,613.615]},
      {"type":"list item","page number":3,"content":"2 规范性引用文件 .......................................................................1","bounding box":[70.944,583.465,538.66,594.025]}
    ]}
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	out, err := ConvertOpenDataFile(in)
	if err != nil {
		t.Fatalf("ConvertOpenDataFile: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 lines, got %d: %v", len(lines), lines)
	}
	for _, line := range lines {
		if strings.Contains(line, " header ") || strings.Contains(line, " list [") || strings.Contains(line, " footer ") {
			t.Fatalf("unexpected container line in output: %s", line)
		}
	}
	if !strings.Contains(lines[2], "list-item") || !strings.Contains(lines[3], "list-item") {
		t.Fatalf("expected list item lines, got: %v", lines)
	}
}

func TestConvertOpenDataFile_DropsLastNonFooterPageNumber(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "result.json")
	content := `{
  "kids": [
    {"type":"paragraph","page number":3,"content":"5.3 数据元值域代码表 ..............................................................10","bounding box":[91.944,466.465,538.66,477.025]},
    {"type":"paragraph","page number":3,"content":"I","bounding box":[523.66,62.934,528.16,71.934]},
    {"type":"footer","page number":3,"content":"","bounding box":[523.66,56.574,528.16,65.574]},
    {"type":"paragraph","page number":4,"content":"本标准参与起草单位 ...","bounding box":[70.944,314.525,544.158,344.525]},
    {"type":"paragraph","page number":4,"content":"II","bounding box":[519.1,56.574,528.16,65.574]}
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	out, err := ConvertOpenDataFile(in)
	if err != nil {
		t.Fatalf("ConvertOpenDataFile: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	text := string(got)
	if strings.Contains(text, " 3 paragraph I ") {
		t.Fatalf("unexpected page number line I in output: %s", text)
	}
	if strings.Contains(text, " 4 paragraph II ") {
		t.Fatalf("unexpected page number line II in output: %s", text)
	}
	if !strings.Contains(text, "5.3 数据元值域代码表") {
		t.Fatalf("expected real page content to remain: %s", text)
	}
}

func TestConvertOpenDataFile_ConvertsTableToTableRows(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "result.json")
	content := `{
  "kids": [
    {"type":"table","page number":6,"number of rows":3,"number of columns":3,"rows":[
      {"type":"table row","row number":1,"cells":[
        {"type":"table cell","row number":1,"column number":1,"row span":1,"column span":1,"kids":[{"type":"paragraph","content":"元数据子集"}]},
        {"type":"table cell","row number":1,"column number":2,"row span":1,"column span":1,"kids":[{"type":"paragraph","content":"元数据项"}]},
        {"type":"table cell","row number":1,"column number":3,"row span":1,"column span":1,"kids":[{"type":"paragraph","content":"元数据值"}]}
      ]},
      {"type":"table row","row number":2,"cells":[
        {"type":"table cell","row number":2,"column number":1,"row span":2,"column span":1,"kids":[{"type":"paragraph","content":"标识信息子集"}]},
        {"type":"table cell","row number":2,"column number":2,"row span":1,"column span":1,"kids":[{"type":"paragraph","content":"数据命名表名称"}]},
        {"type":"table cell","row number":2,"column number":3,"row span":1,"column span":1,"kids":[{"type":"paragraph","content":"医疗健康物联网 感知设备通信数据命名表 第 7 部分：能量检测仪"}]}
      ]},
      {"type":"table row","row number":3,"cells":[
        {"type":"table cell","row number":3,"column number":2,"row span":1,"column span":1,"kids":[{"type":"paragraph","content":"通信数据命名表特征数 据元允许值值域代码表"}]},
        {"type":"table cell","row number":3,"column number":3,"row span":1,"column span":1,"kids":[{"type":"list","list items":[
          {"type":"list item","content":"CV MHIOT.03.007.002 能量检测仪设备故障代码值域代码表"},
          {"type":"list item","content":"CV MHIOT.04.007.007 能量检测仪测量人体部位值域代码表"}
        ]}]}
      ]}
    ]}
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}
	out, err := ConvertOpenDataFile(in)
	if err != nil {
		t.Fatalf("ConvertOpenDataFile: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	text := strings.TrimSpace(string(got))
	if !strings.Contains(text, "1\t6\ttable-row\tunknown-font\t12\t[]\t|元数据子集|元数据项|元数据值|") {
		t.Fatalf("missing table-row header line: %s", text)
	}
	if !strings.Contains(text, "2\t6\ttable-row\tunknown-font\t12\t[]\t|标识信息子集<br><br>|数据命名表名称|医疗健康物联网 感知设备通信数据命名表 第 7 部分：能量检测仪|") {
		t.Fatalf("missing expected first data row: %s", text)
	}
	if !strings.Contains(text, "3\t6\ttable-row\tunknown-font\t12\t[]\t||通信数据命名表特征数 据元允许值值域代码表|CV MHIOT.03.007.002 能量检测仪设备故障代码值域代码表<br>CV MHIOT.04.007.007 能量检测仪测量人体部位值域代码表|") {
		t.Fatalf("missing expected list-item joined markdown: %s", text)
	}
	if strings.Contains(text, "|---|---|---|") {
		t.Fatalf("unexpected markdown separator row in table-row format: %s", text)
	}
}

func TestConvertOpenDataFile_MergesSplitTablesAcrossPages(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "result.json")
	content := `{
  "kids": [
    {"type":"table","id":120,"page number":7,"bounding box":[63.12,73.8,548.86,105.96],"number of rows":1,"number of columns":3,"next table id":123,"rows":[
      {"type":"table row","row number":1,"cells":[
        {"type":"table cell","row number":1,"column number":1,"kids":[{"type":"paragraph","content":"A"}]},
        {"type":"table cell","row number":1,"column number":2,"kids":[{"type":"paragraph","content":"B"}]},
        {"type":"table cell","row number":1,"column number":3,"kids":[{"type":"paragraph","content":"C"}]}
      ]}
    ]},
    {"type":"footer","page number":7,"bounding box":[523.66,56.574,528.16,65.574]},
    {"type":"header","page number":8,"bounding box":[70.944,758.935,160.344,769.495]},
    {"type":"table","id":123,"page number":8,"bounding box":[63.12,585.19,548.86,743.74],"number of rows":2,"number of columns":3,"previous table id":120,"rows":[
      {"type":"table row","row number":1,"cells":[
        {"type":"table cell","row number":1,"column number":1,"kids":[{"type":"paragraph","content":"r1c1"}]},
        {"type":"table cell","row number":1,"column number":2,"kids":[{"type":"paragraph","content":"r1c2"}]},
        {"type":"table cell","row number":1,"column number":3,"kids":[{"type":"paragraph","content":"r1c3"}]}
      ]},
      {"type":"table row","row number":2,"cells":[
        {"type":"table cell","row number":2,"column number":1,"kids":[{"type":"paragraph","content":"r2c1"}]},
        {"type":"table cell","row number":2,"column number":2,"kids":[{"type":"paragraph","content":"r2c2"}]},
        {"type":"table cell","row number":2,"column number":3,"kids":[{"type":"paragraph","content":"r2c3"}]}
      ]}
    ]}
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	out, err := ConvertOpenDataFile(in)
	if err != nil {
		t.Fatalf("ConvertOpenDataFile: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	text := strings.TrimSpace(string(got))
	if strings.Contains(text, "|---|---|---|") {
		t.Fatalf("did not expect markdown separator rows after merge: %s", text)
	}
	if !strings.Contains(text, "1\t7\ttable-row\tunknown-font\t12\t[63,74,549,106]\t|A|B|C|") {
		t.Fatalf("missing merged header row: %s", text)
	}
	if !strings.Contains(text, "2\t8\ttable-row\tunknown-font\t12\t[63,585,549,744]\t|r1c1|r1c2|r1c3|") ||
		!strings.Contains(text, "3\t8\ttable-row\tunknown-font\t12\t[63,585,549,744]\t|r2c1|r2c2|r2c3|") {
		t.Fatalf("missing merged data rows: %s", text)
	}
}

func TestConvertOpenDataFile_TableRowEscapesPipeAndUsesRowBBox(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "result.json")
	content := `{
  "kids": [
    {"type":"table","id":201,"page number":5,"number of rows":1,"number of columns":2,"rows":[
      {"type":"table row","row number":1,"cells":[
        {"type":"table cell","row number":1,"column number":1,"bounding box":[10,20,30,40],"kids":[{"type":"paragraph","content":"A|B"}]},
        {"type":"table cell","row number":1,"column number":2,"bounding box":[25,18,55,45],"kids":[{"type":"paragraph","content":"C"}]}
      ]}
    ]}
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	out, err := ConvertOpenDataFile(in)
	if err != nil {
		t.Fatalf("ConvertOpenDataFile: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	text := strings.TrimSpace(string(got))
	if !strings.Contains(text, `1	5	table-row	unknown-font	12	[10,18,55,45]	|A\|B|C|`) {
		t.Fatalf("expected escaped pipe and row bbox union, got: %s", text)
	}
}

func TestConvertOpenDataFile_RemovesRepeatedContentAcrossAllPagesByDefault(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "result.json")
	content := `{
  "number of pages": 3,
  "kids": [
    {"type":"paragraph","page number":1,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":1,"content":"page-1-body","bounding box":[30,30,40,40]},
    {"type":"paragraph","page number":2,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":2,"content":"page-2-body","bounding box":[30,30,40,40]},
    {"type":"paragraph","page number":3,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":3,"content":"page-3-body","bounding box":[30,30,40,40]}
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	out, err := ConvertOpenDataFile(in)
	if err != nil {
		t.Fatalf("ConvertOpenDataFile: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	text := string(got)
	if strings.Contains(text, "www.weboos.com") {
		t.Fatalf("expected repeated line to be removed, got: %s", text)
	}
	if !strings.Contains(text, "page-1-body") || !strings.Contains(text, "page-2-body") || !strings.Contains(text, "page-3-body") {
		t.Fatalf("expected page body lines to remain, got: %s", text)
	}
}

func TestConvertOpenDataFile_KeepsRepeatedContentWhenEnvDisabled(t *testing.T) {
	t.Setenv("LINE_FILE_REMOVE_REPEAT_LINES", "false")

	tmp := t.TempDir()
	in := filepath.Join(tmp, "result.json")
	content := `{
  "number of pages": 2,
  "kids": [
    {"type":"paragraph","page number":1,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":1,"content":"page-1-body","bounding box":[30,30,40,40]},
    {"type":"paragraph","page number":2,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":2,"content":"page-2-body","bounding box":[30,30,40,40]}
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	out, err := ConvertOpenDataFile(in)
	if err != nil {
		t.Fatalf("ConvertOpenDataFile: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	text := string(got)
	if strings.Count(text, "www.weboos.com") != 2 {
		t.Fatalf("expected repeated line to remain when disabled, got: %s", text)
	}
}

func TestConvertOpenDataFile_RemovesRepeatedContentWhenAbovePercentThreshold(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "result.json")
	content := `{
  "number of pages": 10,
  "kids": [
    {"type":"paragraph","page number":1,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":2,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":3,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":4,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":5,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":6,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":7,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":8,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":9,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":10,"content":"page-10-only","bounding box":[10,10,20,20]}
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	out, err := ConvertOpenDataFile(in)
	if err != nil {
		t.Fatalf("ConvertOpenDataFile: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	text := string(got)
	if strings.Contains(text, "www.weboos.com") {
		t.Fatalf("expected repeated line above threshold to be removed, got: %s", text)
	}
	if !strings.Contains(text, "page-10-only") {
		t.Fatalf("expected non-matching lines to remain, got: %s", text)
	}
}

func TestConvertOpenDataFile_KeepsRepeatedContentWhenBelowPercentThreshold(t *testing.T) {
	t.Setenv("LINE_FILE_REMOVE_REPEAT_PERCENT", "95")

	tmp := t.TempDir()
	in := filepath.Join(tmp, "result.json")
	content := `{
  "number of pages": 10,
  "kids": [
    {"type":"paragraph","page number":1,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":2,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":3,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":4,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":5,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":6,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":7,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":8,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":9,"content":"www.weboos.com","bounding box":[10,10,20,20]},
    {"type":"paragraph","page number":10,"content":"page-10-only","bounding box":[10,10,20,20]}
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	out, err := ConvertOpenDataFile(in)
	if err != nil {
		t.Fatalf("ConvertOpenDataFile: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	text := string(got)
	if strings.Count(text, "www.weboos.com") != 9 {
		t.Fatalf("expected repeated line below threshold to remain, got: %s", text)
	}
}

func TestConvertOpenDataFile_WithPagesKey(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "result_opendata.json")
	content := `{
  "pages": [
    {"type":"paragraph","page number":1,"font":"SimSun","font size":12,"content":"hello","bounding box":[1,2,3,4]},
    {"type":"image","page number":2,"source":"img/b.png","bounding box":[5,6,7,8]}
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	out, err := ConvertOpenDataFile(in)
	if err != nil {
		t.Fatalf("ConvertOpenDataFile: %v", err)
	}

	if out != in[:len(in)-len(".json")]+".txt" {
		t.Fatalf("expected output path %s, got %s", in[:len(in)-len(".json")]+".txt", out)
	}
	if filepath.Base(out) == "result_opendata_opendata.txt" {
		t.Fatalf("output path has double _opendata suffix: %s", out)
	}

	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d: %v", len(lines), lines)
	}
	if !strings.Contains(lines[0], "paragraph") || !strings.Contains(lines[0], "hello") {
		t.Fatalf("unexpected line0: %s", lines[0])
	}
	if !strings.Contains(lines[1], "image") || !strings.Contains(lines[1], "img/b.png") {
		t.Fatalf("unexpected line1: %s", lines[1])
	}
}

func TestHandleRequestSuccessAppendsConvertedStatus(t *testing.T) {
	tmp := t.TempDir()
	jsonPath := filepath.Join(tmp, "source_opendata.json")
	if err := os.WriteFile(jsonPath, []byte(`{"kids":[{"type":"paragraph","page number":1,"content":"ok","bounding box":[1,2,3,4]}]}`), 0o644); err != nil {
		t.Fatalf("write json: %v", err)
	}

	st := &fakeStore{rec: InputRecord{
		ID:             11,
		Type:           "pdf",
		ParserName:     "opendata",
		StatusRaw:      `[{"operation":"parsed","proc_status":"success"}]`,
		FileName:       filepath.Join(tmp, "source.pdf"),
		ResultFilename: filepath.Base(jsonPath),
		UserID:         "test-tenant",
	}}

	svc := NewService(st, slog.Default())
	pub := &fakePublisher{}
	svc.Publisher = pub
	now := time.Date(2026, 4, 9, 17, 0, 30, 0, time.Local)
	svc.Now = func() time.Time { return now }

	err := svc.HandleRequest(context.Background(), ConvertRequest{
		RecordID:       11,
		ResultFilename: filepath.Base(jsonPath),
		FileFormat:     "json",
	})
	if err != nil {
		t.Fatalf("HandleRequest: %v", err)
	}
	if st.updateCalls != 1 {
		t.Fatalf("expected updateCalls=1, got %d", st.updateCalls)
	}
	if st.updatedError != nil {
		t.Fatalf("expected nil error msg, got %v", *st.updatedError)
	}
	if pub.calls != 1 {
		t.Fatalf("expected 1 publish call, got %d", pub.calls)
	}
	if pub.subject != DefaultLineFileGeneratedSubject {
		t.Fatalf("unexpected publish subject: %s", pub.subject)
	}

	var entries []map[string]any
	if err := json.Unmarshal([]byte(st.updatedStatus), &entries); err != nil {
		t.Fatalf("unmarshal status: %v", err)
	}
	last := entries[len(entries)-1]
	if last["operation"] != "converted" || last["proc_status"] != "success" {
		t.Fatalf("unexpected status entry: %+v", last)
	}

	outPath := expectedOpenDataOutputPath(jsonPath)
	if _, err := os.Stat(outPath); err != nil {
		t.Fatalf("expected output txt: %v", err)
	}
	originPath := strings.TrimSuffix(outPath, filepath.Ext(outPath)) + ".origin"
	if _, err := os.Stat(originPath); err != nil {
		t.Fatalf("expected output origin: %v", err)
	}
	var ev LineFileGeneratedEvent
	if err := json.Unmarshal(pub.payload, &ev); err != nil {
		t.Fatalf("unmarshal publish payload: %v", err)
	}
	if ev.RecordID != 11 || ev.Status != "success" || ev.LineFileFilename != outPath {
		t.Fatalf("unexpected event payload: %+v", ev)
	}
}

func TestHandleRequestSkipsPublishWhenDocProcessorModeIsNotAuto(t *testing.T) {
	t.Setenv("DOC_PROCESSOR_MODE", "dev")
	tmp := t.TempDir()
	jsonPath := filepath.Join(tmp, "source_opendata.json")
	if err := os.WriteFile(jsonPath, []byte(`{"kids":[{"type":"paragraph","page number":1,"content":"ok","bounding box":[1,2,3,4]}]}`), 0o644); err != nil {
		t.Fatalf("write json: %v", err)
	}

	st := &fakeStore{rec: InputRecord{
		ID:             11,
		Type:           "pdf",
		ParserName:     "opendata",
		StatusRaw:      `[{"operation":"parsed","proc_status":"success"}]`,
		FileName:       filepath.Join(tmp, "source.pdf"),
		ResultFilename: filepath.Base(jsonPath),
	}}

	svc := NewService(st, slog.Default())
	pub := &fakePublisher{}
	svc.Publisher = pub
	svc.Now = func() time.Time { return time.Date(2026, 4, 9, 17, 0, 30, 0, time.Local) }

	err := svc.HandleRequest(context.Background(), ConvertRequest{
		RecordID:       11,
		ResultFilename: filepath.Base(jsonPath),
		FileFormat:     "json",
	})
	if err != nil {
		t.Fatalf("HandleRequest: %v", err)
	}
	if st.updateCalls != 1 {
		t.Fatalf("expected updateCalls=1, got %d", st.updateCalls)
	}
	if pub.calls != 0 {
		t.Fatalf("expected no publish when DOC_PROCESSOR_MODE=dev, got %d", pub.calls)
	}
}

func TestHandleRequestMarksConvertedFailedWhenDownstreamPublishFails(t *testing.T) {
	tmp := t.TempDir()
	jsonPath := filepath.Join(tmp, "source_opendata.json")
	if err := os.WriteFile(jsonPath, []byte(`{"kids":[{"type":"paragraph","page number":1,"content":"ok","bounding box":[1,2,3,4]}]}`), 0o644); err != nil {
		t.Fatalf("write json: %v", err)
	}

	st := &fakeStore{rec: InputRecord{
		ID:             11,
		Type:           "pdf",
		ParserName:     "opendata",
		StatusRaw:      `[{"operation":"parsed","proc_status":"success"}]`,
		FileName:       filepath.Join(tmp, "source.pdf"),
		ResultFilename: filepath.Base(jsonPath),
		UserID:         "test-tenant",
	}}

	svc := NewService(st, slog.Default())
	pub := &fakePublisher{retErr: errors.New("nats publish failed")}
	svc.Publisher = pub
	now := time.Date(2026, 4, 9, 17, 0, 30, 0, time.Local)
	svc.Now = func() time.Time { return now }

	err := svc.HandleRequest(context.Background(), ConvertRequest{
		RecordID:       11,
		ResultFilename: filepath.Base(jsonPath),
		FileFormat:     "json",
	})
	if err == nil {
		t.Fatal("expected publish failure")
	}
	if st.updateCalls != 1 {
		t.Fatalf("expected updateCalls=1, got %d", st.updateCalls)
	}
	if st.updatedError == nil || !strings.Contains(*st.updatedError, "nats publish failed") {
		t.Fatalf("expected persisted publish failure, got %v", st.updatedError)
	}

	var entries []map[string]any
	if err := json.Unmarshal([]byte(st.updatedStatus), &entries); err != nil {
		t.Fatalf("unmarshal status: %v", err)
	}
	last := entries[len(entries)-1]
	if last["operation"] != "converted" || last["proc_status"] != "failed" {
		t.Fatalf("unexpected status entry: %+v", last)
	}
}

func TestHandleRequestDiscoversParserFilesByNamingConvention(t *testing.T) {
	tmp := t.TempDir()
	// An unrelated file that should not be converted.
	unrelated := filepath.Join(tmp, "parse_result_20.json")
	if err := os.WriteFile(unrelated, []byte(`{"ignored":true}`), 0o644); err != nil {
		t.Fatalf("write unrelated json: %v", err)
	}
	// The correctly-named parser output file.
	sourceJSON := filepath.Join(tmp, "stdGk_3032172_opendata.json")
	if err := os.WriteFile(sourceJSON, []byte(`{
  "kids":[{"type":"paragraph","page number":1,"content":"hello","bounding box":[1,2,3,4]}]
}`), 0o644); err != nil {
		t.Fatalf("write source json: %v", err)
	}

	st := &fakeStore{rec: InputRecord{
		ID:         20,
		Type:       "pdf",
		ParserName: "opendata",
		StatusRaw:  `[{"operation":"parsed","proc_status":"success"}]`,
		FileName:   filepath.Join(tmp, "stdGk_3032172.pdf"),
	}}

	svc := NewService(st, slog.Default())
	err := svc.HandleRequest(context.Background(), ConvertRequest{RecordID: 20})
	if err != nil {
		t.Fatalf("HandleRequest: %v", err)
	}

	// The unrelated file must not produce any output.
	unrelatedTxt := expectedOpenDataOutputPath(unrelated)
	if _, err := os.Stat(unrelatedTxt); !os.IsNotExist(err) {
		t.Fatalf("expected no output for unrelated file, got err=%v", err)
	}
	// The correctly-named parser output file must be converted.
	sourceTxt := expectedOpenDataOutputPath(sourceJSON)
	out, err := os.ReadFile(sourceTxt)
	if err != nil {
		t.Fatalf("read source txt: %v", err)
	}
	if !strings.Contains(string(out), "1\t1\tparagraph\tunknown-font\t12\t[1,2,3,4]\thello") {
		t.Fatalf("unexpected source txt content: %s", string(out))
	}
}

func TestHandleMessageIgnoresMineruContentListIntermediate(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"doc_content_list.json": `{"pages":[]}`,
		"doc_mineru.json":       `{"pages":[{"page_number":1,"items":[{"type":"text","text":"hello"}]}]}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	st := &fakeStore{rec: InputRecord{
		ID: 20, Type: "pdf", ParserName: "mineru",
		StatusRaw: `[{"operation":"parsed","proc_status":"success"}]`,
		FileName:  filepath.Join(dir, "doc.pdf"), UserID: "test-tenant",
	}}
	pub := &fakePublisher{}
	svc := NewService(st, slog.Default())
	svc.Publisher = pub
	t.Setenv("DOC_PROCESSOR_MODE", "auto")
	if err := svc.HandleMessage(context.Background(), []byte(`{"record_id":20,"type":"pdf","status":"success"}`)); err != nil {
		t.Fatalf("HandleMessage: %v", err)
	}
	if st.updateCalls != 1 || st.updatedError != nil || !HasOperationSuccess(st.updatedStatus, "converted") {
		t.Fatalf("expected converted success, got status=%s error=%v", st.updatedStatus, st.updatedError)
	}
	if pub.calls != 1 {
		t.Fatalf("expected one canonical line-file event, got %d", pub.calls)
	}
	out, err := os.ReadFile(filepath.Join(dir, "doc_mineru.txt"))
	if err != nil || !strings.Contains(string(out), "hello") {
		t.Fatalf("canonical line file=%q, err=%v", out, err)
	}
}

func TestHandleRequestFailureAppendsFailedStatus(t *testing.T) {
	st := &fakeStore{rec: InputRecord{
		ID:         12,
		Type:       "pdf",
		ParserName: "opendata",
		StatusRaw:  `[]`,
		FileName:   "/tmp/source.pdf",
	}}

	svc := NewService(st, slog.Default())
	err := svc.HandleRequest(context.Background(), ConvertRequest{RecordID: 12})
	if err == nil {
		t.Fatalf("expected error")
	}
	if !errors.Is(err, ErrMissingParsedSuccess) {
		t.Fatalf("expected ErrMissingParsedSuccess, got: %v", err)
	}
	if st.updateCalls != 1 {
		t.Fatalf("expected update status call")
	}
	if st.updatedError == nil || *st.updatedError == "" {
		t.Fatalf("expected error message to be persisted")
	}
	if !strings.Contains(st.updatedStatus, `"operation":"converted"`) || !strings.Contains(st.updatedStatus, `"proc_status":"failed"`) {
		t.Fatalf("missing converted failed status: %s", st.updatedStatus)
	}
}

func TestHandleRequestFailureDoesNotPublishLineFileGeneratedEvent(t *testing.T) {
	st := &fakeStore{rec: InputRecord{
		ID:         12,
		Type:       "pdf",
		ParserName: "opendata",
		StatusRaw:  `[]`,
		FileName:   "/tmp/source.pdf",
	}}
	pub := &fakePublisher{}

	svc := NewService(st, slog.Default())
	svc.Publisher = pub

	err := svc.HandleRequest(context.Background(), ConvertRequest{RecordID: 12})
	if err == nil {
		t.Fatalf("expected error")
	}
	if pub.calls != 0 {
		t.Fatalf("expected no publish on failed conversion, got %d", pub.calls)
	}
}

func TestHandleRequestUnsupportedParserIsNonRetryable(t *testing.T) {
	tmp := t.TempDir()
	// File is named <stem>_<parser>.json so the scanner discovers it and extracts parser="xyz".
	jsonPath := filepath.Join(tmp, "source_xyz.json")
	if err := os.WriteFile(jsonPath, []byte(`{"kids":[{"type":"paragraph","content":"x"}]}`), 0o644); err != nil {
		t.Fatalf("write json: %v", err)
	}

	st := &fakeStore{rec: InputRecord{
		ID:         29,
		Type:       "pdf",
		ParserName: "xyz",
		StatusRaw:  `[{"operation":"parsed","proc_status":"success"}]`,
		FileName:   filepath.Join(tmp, "source.pdf"),
	}}

	svc := NewService(st, slog.Default())
	err := svc.HandleRequest(context.Background(), ConvertRequest{RecordID: 29})
	if err == nil {
		t.Fatalf("expected error")
	}
	if !errors.Is(err, ErrUnsupportedParserName) {
		t.Fatalf("expected ErrUnsupportedParserName, got: %v", err)
	}
	if st.updateCalls != 1 {
		t.Fatalf("expected update status call")
	}
	if st.updatedError == nil || !strings.Contains(*st.updatedError, `unsupported parser_name="xyz"`) {
		t.Fatalf("expected persisted unsupported parser error, got: %v", st.updatedError)
	}
}

func TestAppendConvertedStatusOverridesExistingConvertedEntry(t *testing.T) {
	raw := `[{"operation":"parsed","proc_status":"success"},{"operation":"converted","proc_status":"success","start_time":"x","ms-used":1},{"operation":"converted","proc_status":"failed","start_time":"y","ms-used":2}]`
	start := time.Date(2026, 4, 12, 8, 57, 6, 0, time.Local)
	out, err := appendConvertedStatus(raw, start, 9, errors.New("boom"))
	if err != nil {
		t.Fatalf("appendConvertedStatus: %v", err)
	}

	var entries []map[string]any
	if err := json.Unmarshal([]byte(out), &entries); err != nil {
		t.Fatalf("unmarshal status: %v", err)
	}
	converted := 0
	for _, e := range entries {
		if strings.EqualFold(fmt.Sprint(e["operation"]), "converted") {
			converted++
			if fmt.Sprint(e["proc_status"]) != "failed" {
				t.Fatalf("expected converted proc_status failed, got %v", e["proc_status"])
			}
			if fmt.Sprint(e["error"]) != "boom" {
				t.Fatalf("expected converted error boom, got %v", e["error"])
			}
		}
	}
	if converted != 1 {
		t.Fatalf("expected exactly 1 converted entry, got %d", converted)
	}
}

func TestResolveInputFileFallsBackToAnyJSONInRecordDir(t *testing.T) {
	tmp := t.TempDir()
	pdfPath := filepath.Join(tmp, "stdGk_3032172.pdf")
	if err := os.WriteFile(pdfPath, []byte("%PDF"), 0o644); err != nil {
		t.Fatalf("write pdf: %v", err)
	}
	jsonPath := filepath.Join(tmp, "stdGk_3032172.json")
	if err := os.WriteFile(jsonPath, []byte(`{"kids":[{"type":"paragraph","content":"ok"}]}`), 0o644); err != nil {
		t.Fatalf("write json: %v", err)
	}

	got, err := resolveInputFile(ConvertRequest{RecordID: 20}, InputRecord{
		ID:       20,
		FileName: pdfPath,
	})
	if err != nil {
		t.Fatalf("resolveInputFile: %v", err)
	}
	if got != jsonPath {
		t.Fatalf("expected json fallback %s, got %s", jsonPath, got)
	}
}

func TestHandleRequestSkipsWhenForceFalseAndConvertedAlreadySucceeded(t *testing.T) {
	st := &fakeStore{rec: InputRecord{
		ID:         13,
		Type:       "pdf",
		ParserName: "opendata",
		StatusRaw:  `[{"operation":"parsed","proc_status":"success"},{"operation":"converted","proc_status":"success"}]`,
		FileName:   "/tmp/source.pdf",
	}}

	svc := NewService(st, slog.Default())
	err := svc.HandleRequest(context.Background(), ConvertRequest{
		RecordID: 13,
		Force:    boolPtr(false),
	})
	if err != nil {
		t.Fatalf("expected skip without error, got: %v", err)
	}
	if st.updateCalls != 0 {
		t.Fatalf("expected no status update when skipped, got %d", st.updateCalls)
	}
}

func TestRunRegistersSubscription(t *testing.T) {
	st := &fakeStore{rec: InputRecord{ID: 1}}
	svc := NewService(st, slog.Default())
	sub := &fakeSubscriber{}

	if err := svc.Run(context.Background(), sub, "kb.pdf.parsed", "convertor"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if sub.subject != "kb.pdf.parsed" {
		t.Fatalf("unexpected subject: %s", sub.subject)
	}
	if sub.durable != "convertor" {
		t.Fatalf("unexpected durable: %s", sub.durable)
	}
	if sub.handler == nil {
		t.Fatalf("expected handler to be registered")
	}
}

func TestRunRejectsInvalidArgs(t *testing.T) {
	st := &fakeStore{rec: InputRecord{ID: 1}}
	svc := NewService(st, slog.Default())

	if err := svc.Run(context.Background(), nil, "x", "y"); err == nil {
		t.Fatalf("expected error for nil subscriber")
	}
	sub := &fakeSubscriber{}
	if err := svc.Run(context.Background(), sub, " ", "y"); err == nil {
		t.Fatalf("expected error for empty subject")
	}
}

func TestHandleMessageFiltersByTypeAndStatus(t *testing.T) {
	st := &fakeStore{rec: InputRecord{
		ID:             99,
		Type:           "pdf",
		ParserName:     "opendata",
		StatusRaw:      `[{"operation":"parsed","proc_status":"success"}]`,
		FileName:       "/tmp/a.pdf",
		ResultFilename: "/tmp/a.json",
	}}
	svc := NewService(st, slog.Default())

	err := svc.HandleMessage(context.Background(), []byte(`{"record_id":99,"type":"txt","status":"success"}`))
	if err != nil {
		t.Fatalf("HandleMessage should ignore non-pdf type: %v", err)
	}
	if st.updateCalls != 0 {
		t.Fatalf("expected no update for ignored message")
	}
}

func expectedMineruOutputPath(inputJSONPath string) string {
	root := strings.TrimSuffix(inputJSONPath, filepath.Ext(inputJSONPath))
	if strings.HasSuffix(strings.ToLower(root), "_mineru") {
		return root + ".txt"
	}
	return root + "_mineru.txt"
}

func TestHandleRequestMineruSuccess(t *testing.T) {
	tmp := t.TempDir()
	jsonPath := filepath.Join(tmp, "std_1521701_mineru.json")
	inputJSON := `{
  "pages": [
    {"page_number":1,"items":[
      {"type":"text","text":"Hello","bbox":[1,2,3,4]}
    ]}
  ]
}`
	if err := os.WriteFile(jsonPath, []byte(inputJSON), 0o644); err != nil {
		t.Fatalf("write json: %v", err)
	}

	st := &fakeStore{rec: InputRecord{
		ID:             203,
		Type:           "pdf",
		ParserName:     "mineru",
		StatusRaw:      `[{"operation":"parsed","proc_status":"success"}]`,
		FileName:       filepath.Join(tmp, "std_1521701.pdf"),
		ResultFilename: filepath.Base(jsonPath),
		UserID:         "test-tenant",
	}}

	svc := NewService(st, slog.Default())
	pub := &fakePublisher{}
	svc.Publisher = pub

	err := svc.HandleRequest(context.Background(), ConvertRequest{
		RecordID:       203,
		ResultFilename: filepath.Base(jsonPath),
	})
	if err != nil {
		t.Fatalf("HandleRequest: %v", err)
	}
	if st.updateCalls != 1 {
		t.Fatalf("expected updateCalls=1, got %d", st.updateCalls)
	}
	if st.updatedError != nil {
		t.Fatalf("expected nil error, got %v", *st.updatedError)
	}
	if pub.calls != 1 {
		t.Fatalf("expected 1 publish, got %d", pub.calls)
	}

	outPath := expectedMineruOutputPath(jsonPath)
	if _, err := os.Stat(outPath); err != nil {
		t.Fatalf("expected output txt: %v", err)
	}
	originPath := strings.TrimSuffix(outPath, filepath.Ext(outPath)) + ".origin"
	if _, err := os.Stat(originPath); err != nil {
		t.Fatalf("expected origin file: %v", err)
	}

	var ev LineFileGeneratedEvent
	if err := json.Unmarshal(pub.payload, &ev); err != nil {
		t.Fatalf("unmarshal event: %v", err)
	}
	if ev.RecordID != 203 || ev.Status != "success" || ev.LineFileFilename != outPath {
		t.Fatalf("unexpected event: %+v", ev)
	}
}

func TestHandleRequestConvertsAllParserFiles(t *testing.T) {
	tmp := t.TempDir()
	openDataJSON := filepath.Join(tmp, "doc_opendata.json")
	if err := os.WriteFile(openDataJSON, []byte(`{"kids":[{"type":"paragraph","page number":1,"content":"from opendata","bounding box":[1,2,3,4]}]}`), 0o644); err != nil {
		t.Fatalf("write opendata json: %v", err)
	}
	mineruJSON := filepath.Join(tmp, "doc_mineru.json")
	if err := os.WriteFile(mineruJSON, []byte(`{"pages":[{"page_number":1,"items":[{"type":"text","text":"from mineru","bbox":[1,2,3,4]}]}]}`), 0o644); err != nil {
		t.Fatalf("write mineru json: %v", err)
	}

	st := &fakeStore{rec: InputRecord{
		ID:         301,
		Type:       "pdf",
		ParserName: "mineru",
		StatusRaw:  `[{"operation":"parsed","proc_status":"success"}]`,
		FileName:   filepath.Join(tmp, "doc.pdf"),
		UserID:     "test-tenant",
	}}

	pub := &fakePublisher{}
	svc := NewService(st, slog.Default())
	svc.Publisher = pub

	err := svc.HandleRequest(context.Background(), ConvertRequest{RecordID: 301})
	if err != nil {
		t.Fatalf("HandleRequest: %v", err)
	}
	if st.updateCalls != 1 {
		t.Fatalf("expected updateCalls=1, got %d", st.updateCalls)
	}
	if st.updatedError != nil {
		t.Fatalf("expected nil error, got %v", *st.updatedError)
	}
	if pub.calls != 2 {
		t.Fatalf("expected 2 publish calls (one per parser), got %d", pub.calls)
	}

	openDataTxt := expectedOpenDataOutputPath(openDataJSON)
	if out, err := os.ReadFile(openDataTxt); err != nil {
		t.Fatalf("read opendata txt: %v", err)
	} else if !strings.Contains(string(out), "from opendata") {
		t.Fatalf("unexpected opendata txt content: %s", out)
	}

	mineruTxt := expectedMineruOutputPath(mineruJSON)
	if out, err := os.ReadFile(mineruTxt); err != nil {
		t.Fatalf("read mineru txt: %v", err)
	} else if !strings.Contains(string(out), "from mineru") {
		t.Fatalf("unexpected mineru txt content: %s", out)
	}

	// Each event must reference its own line file.
	lineFiles := map[string]bool{}
	for _, payload := range pub.payloads {
		var ev LineFileGeneratedEvent
		if err := json.Unmarshal(payload, &ev); err != nil {
			t.Fatalf("unmarshal event: %v", err)
		}
		if ev.RecordID != 301 || ev.Status != "success" {
			t.Fatalf("unexpected event fields: %+v", ev)
		}
		lineFiles[ev.LineFileFilename] = true
	}
	if !lineFiles[openDataTxt] {
		t.Fatalf("missing event for opendata line file %s", openDataTxt)
	}
	if !lineFiles[mineruTxt] {
		t.Fatalf("missing event for mineru line file %s", mineruTxt)
	}
}

func TestConvertMineruFile_BasicTypes(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "result_mineru.json")
	content := `{
  "pages": [
    {
      "page_number": 1,
      "items": [
        {"type":"text","text":"Title","text_level":1,"bbox":[10,20,30,40]},
        {"type":"text","text":"Body text","bbox":[10,50,30,60]},
        {"type":"page_number","text":"1","bbox":[0,0,10,10]},
        {"type":"list","list_items":["item one","item two"],"bbox":[10,70,30,90]},
        {"type":"equation","text":"$$E=mc^2$$","bbox":[10,100,30,110]}
      ]
    },
    {
      "page_number": 2,
      "items": [
        {"type":"header","text":"HEADER","bbox":[0,0,10,10]},
        {"type":"footer","text":"FOOTER","bbox":[0,0,10,10]},
        {"type":"page_number","text":"2","bbox":[0,0,10,10]}
      ]
    }
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	out, err := ConvertMineruFile(in)
	if err != nil {
		t.Fatalf("ConvertMineruFile: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 lines (heading, paragraph, 2 list-items, equation), got %d:\n%s", len(lines), string(got))
	}
	if !strings.Contains(lines[0], "1\t1\theading(1)\tunknown-font\t12\t[10, 20, 30, 40]\tTitle") {
		t.Fatalf("unexpected heading line: %s", lines[0])
	}
	if !strings.Contains(lines[1], "2\t1\tparagraph\tunknown-font\t12\t[10, 50, 30, 60]\tBody text") {
		t.Fatalf("unexpected paragraph line: %s", lines[1])
	}
	if !strings.Contains(lines[2], "3\t1\tlist-item\tunknown-font\t12\t[10, 70, 30, 90]\titem one") {
		t.Fatalf("unexpected list-item 1: %s", lines[2])
	}
	if !strings.Contains(lines[3], "4\t1\tlist-item\tunknown-font\t12\t[10, 70, 30, 90]\titem two") {
		t.Fatalf("unexpected list-item 2: %s", lines[3])
	}
	if !strings.Contains(lines[4], "5\t1\tequation\tunknown-font\t12\t[10, 100, 30, 110]\t$$E=mc^2$$") {
		t.Fatalf("unexpected equation line: %s", lines[4])
	}
	for _, line := range lines {
		for _, banned := range []string{"HEADER", "FOOTER"} {
			if strings.Contains(line, banned) {
				t.Fatalf("unexpected content %q in output line: %s", banned, line)
			}
		}
	}
}

// A GB cover page's masthead (ICS/CCS codes, "中华人民共和国国家标准", the
// standard number) and publisher block are tagged header/footer by MinerU.
// On page 1 they are document content and must be kept; on later pages the
// same types are running headers/footers and are still dropped.
func TestConvertMineruFile_KeepsCoverPageHeaderAndFooter(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "cover_mineru.json")
	content := `{
  "pages": [
    {
      "page_number": 1,
      "items": [
        {"type":"text","text":"电子数显指示表的设计和计量特性","text_level":1,"bbox":[179,392,868,428]},
        {"type":"text","text":"2023-09-07 发布","bbox":[112,864,282,883]},
        {"type":"header","text":"ICS 17.040.30 ","bbox":[114,32,226,46]},
        {"type":"header","text":"CCS J 42 ","bbox":[114,46,194,59]},
        {"type":"header","text":"中华人民共和国国家标准","bbox":[115,138,929,173]},
        {"type":"header","text":"GB/T 43150—2023/ISO 13102:2012 ","bbox":[527,206,907,223]},
        {"type":"footer","text":"国家市场监督管理总局","bbox":[319,907,638,931]},
        {"type":"page_number","text":"1","bbox":[0,0,10,10]}
      ]
    },
    {
      "page_number": 2,
      "items": [
        {"type":"header","text":"GB/T 43150—2023/ISO 13102:2012 ","bbox":[527,40,907,55]},
        {"type":"text","text":"1 范围","text_level":1,"bbox":[100,100,300,120]},
        {"type":"footer","text":"running footer","bbox":[0,950,10,960]}
      ]
    }
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	out, err := ConvertMineruFile(in)
	if err != nil {
		t.Fatalf("ConvertMineruFile: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	want := []string{
		"1\t1\tparagraph\tunknown-font\t12\t[114, 32, 226, 46]\tICS 17.040.30",
		"2\t1\tparagraph\tunknown-font\t12\t[114, 46, 194, 59]\tCCS J 42",
		"3\t1\tparagraph\tunknown-font\t12\t[115, 138, 929, 173]\t中华人民共和国国家标准",
		"4\t1\tparagraph\tunknown-font\t12\t[527, 206, 907, 223]\tGB/T 43150—2023/ISO 13102:2012",
		"5\t1\theading(1)\tunknown-font\t12\t[179, 392, 868, 428]\t电子数显指示表的设计和计量特性",
		"6\t1\tparagraph\tunknown-font\t12\t[112, 864, 282, 883]\t2023-09-07 发布",
		"7\t1\tparagraph\tunknown-font\t12\t[319, 907, 638, 931]\t国家市场监督管理总局",
		"8\t2\theading(1)\tunknown-font\t12\t[100, 100, 300, 120]\t1 范围",
	}
	if len(lines) != len(want) {
		t.Fatalf("expected %d lines, got %d:\n%s", len(want), len(lines), string(got))
	}
	for i := range want {
		if !strings.Contains(lines[i], want[i]) {
			t.Fatalf("line %d:\n got: %s\nwant: %s", i+1, lines[i], want[i])
		}
	}
}

func TestConvertMineruFile_ListUsesPerItemBBoxesWhenPresent(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "result_mineru.json")
	content := `{
  "pages": [
    {
      "page_number": 6,
      "items": [
        {
          "type": "list",
          "list_items": ["6.2.1.1 first", "6.2.1.2 second"],
          "list_item_bboxes": [[112, 741, 905, 754], [112, 755, 905, 767]],
          "bbox": [112, 741, 905, 854]
        }
      ]
    }
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	out, err := ConvertMineruFile(in)
	if err != nil {
		t.Fatalf("ConvertMineruFile: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d:\n%s", len(lines), string(got))
	}
	if !strings.Contains(lines[0], "[112, 741, 905, 754]\t6.2.1.1 first") {
		t.Fatalf("expected item 1 to use its own bbox, got: %s", lines[0])
	}
	if !strings.Contains(lines[1], "[112, 755, 905, 767]\t6.2.1.2 second") {
		t.Fatalf("expected item 2 to use its own bbox, got: %s", lines[1])
	}
	// The two items must not share a bbox anymore.
	if lines[0] == lines[1] {
		t.Fatalf("list items unexpectedly share a bbox")
	}
}

func TestConvertMineruFile_ListFallsBackToSharedBBoxWhenCountMismatch(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "result_mineru.json")
	content := `{
  "pages": [
    {
      "page_number": 1,
      "items": [
        {
          "type": "list",
          "list_items": ["a", "b", "c"],
          "list_item_bboxes": [[1, 2, 3, 4], [5, 6, 7, 8]],
          "bbox": [10, 70, 30, 90]
        }
      ]
    }
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	out, err := ConvertMineruFile(in)
	if err != nil {
		t.Fatalf("ConvertMineruFile: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 lines, got %d:\n%s", len(lines), string(got))
	}
	for i, line := range lines {
		if !strings.Contains(line, "[10, 70, 30, 90]") {
			t.Fatalf("expected item %d to fall back to shared bbox, got: %s", i, line)
		}
	}
}

func TestConvertMineruFile_ImageWithCaptionAndFootnote(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "doc_mineru.json")
	content := `{
  "pages": [
    {
      "page_number": 8,
      "items": [
        {
          "type": "image",
          "img_path": "images/1f20c6a5.jpg",
          "image_caption": ["图1 室内家庭场景"],
          "image_footnote": ["注：示意图"],
          "bbox": [227, 96, 801, 352]
        },
        {"type": "text", "text": "正文段落", "bbox": [79, 395, 931, 429]}
      ]
    }
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	out, err := ConvertMineruFile(in)
	if err != nil {
		t.Fatalf("ConvertMineruFile: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 lines (caption, image, footnote, paragraph), got %d:\n%s", len(lines), string(got))
	}
	if !strings.Contains(lines[0], "image-caption") || !strings.Contains(lines[0], "图1 室内家庭场景") {
		t.Fatalf("unexpected image-caption line: %s", lines[0])
	}
	if !strings.Contains(lines[1], "image") || !strings.Contains(lines[1], "images/1f20c6a5.jpg") {
		t.Fatalf("unexpected image line: %s", lines[1])
	}
	if !strings.Contains(lines[2], "image-footnote") || !strings.Contains(lines[2], "注：示意图") {
		t.Fatalf("unexpected image-footnote line: %s", lines[2])
	}
	if !strings.Contains(lines[3], "paragraph") || !strings.Contains(lines[3], "正文段落") {
		t.Fatalf("unexpected paragraph line: %s", lines[3])
	}
}

func TestConvertMineruFile_EquationWithImagePath(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "doc_mineru.json")
	content := `{
  "pages": [
    {
      "page_number": 11,
      "items": [
        {
          "type": "equation",
          "text": "$$E=mc^2$$",
          "img_path": "images/equation-11-1.jpg",
          "bbox": [159,487,897,521]
        }
      ]
    }
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	out, err := ConvertMineruFile(in)
	if err != nil {
		t.Fatalf("ConvertMineruFile: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected equation and equation-image lines, got %d:\n%s", len(lines), string(got))
	}
	if !strings.Contains(lines[0], "equation\tunknown-font\t12\t[159, 487, 897, 521]\t$$E=mc^2$$") {
		t.Fatalf("unexpected equation line: %s", lines[0])
	}
	if !strings.Contains(lines[1], "equation-image\tunknown-font\t12\t[159, 487, 897, 521]\timages/equation-11-1.jpg") {
		t.Fatalf("unexpected equation-image line: %s", lines[1])
	}
}

func TestConvertMineruFile_OutputPathNaming(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "std_1521701_mineru.json")
	if err := os.WriteFile(in, []byte(`{"pages":[]}`), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}
	out, err := ConvertMineruFile(in)
	if err != nil {
		t.Fatalf("ConvertMineruFile: %v", err)
	}
	want := filepath.Join(tmp, "std_1521701_mineru.txt")
	if out != want {
		t.Fatalf("expected %s, got %s", want, out)
	}
	if strings.Contains(filepath.Base(out), "_mineru_mineru") {
		t.Fatalf("double _mineru suffix: %s", out)
	}
}

func TestConvertMineruFile_WritesReadOnlyOriginFile(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "doc_mineru.json")
	content := `{"pages":[{"page_number":1,"items":[{"type":"text","text":"hello","bbox":[1,2,3,4]}]}]}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}
	out, err := ConvertMineruFile(in)
	if err != nil {
		t.Fatalf("ConvertMineruFile: %v", err)
	}
	originPath := strings.TrimSuffix(out, filepath.Ext(out)) + ".origin"
	origin, err := os.ReadFile(originPath)
	if err != nil {
		t.Fatalf("read origin: %v", err)
	}
	txt, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read txt: %v", err)
	}
	if string(origin) != string(txt) {
		t.Fatalf("origin mismatch: origin=%q txt=%q", string(origin), string(txt))
	}
	info, err := os.Stat(originPath)
	if err != nil {
		t.Fatalf("stat origin: %v", err)
	}
	if info.Mode().Perm() != 0o444 {
		t.Fatalf("origin mode=%#o, want 0444", info.Mode().Perm())
	}
}

func TestConvertMineruFile_TableWithCaptionBodyFootnote(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "doc_mineru.json")
	content := `{
  "pages": [
    {
      "page_number": 3,
      "items": [
        {
          "type": "table",
          "img_path": "images/table-3-1.jpg",
          "table_caption": ["表3.1 评价等级"],
          "table_footnote": ["注：分数为整数"],
          "table_body": "<table><tr><td>评分</td><td>等级</td></tr><tr><td>90</td><td>优秀</td></tr></table>",
          "bbox": [100,200,500,400]
        }
      ]
    }
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}
	out, err := ConvertMineruFile(in)
	if err != nil {
		t.Fatalf("ConvertMineruFile: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	text := string(got)
	if !strings.Contains(text, "table-caption\tunknown-font\t12\t[100, 200, 500, 400]\t表3.1 评价等级") {
		t.Fatalf("missing table-caption: %s", text)
	}
	if !strings.Contains(text, "table-image\tunknown-font\t12\t[100, 200, 500, 400]\timages/table-3-1.jpg") {
		t.Fatalf("missing table-image: %s", text)
	}
	if !strings.Contains(text, "table\tunknown-font\t12\t[100, 200, 500, 400]\t<table><tr><td>评分</td><td>等级</td></tr><tr><td>90</td><td>优秀</td></tr></table>") {
		t.Fatalf("missing table HTML body: %s", text)
	}
	if !strings.Contains(text, "table-footnote\tunknown-font\t12\t[100, 200, 500, 400]\t注：分数为整数") {
		t.Fatalf("missing table-footnote: %s", text)
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 lines (caption+image+table+footnote), got %d:\n%s", len(lines), text)
	}
}

func TestConvertMineruFile_TablePreservesHTMLBody(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "doc_mineru.json")
	content := `{
  "pages": [
    {
      "page_number": 1,
      "items": [
        {
          "type": "table",
          "table_caption": [],
          "table_footnote": [],
          "table_body": "<table><tr><td>A&lt;B</td><td>C&amp;D</td></tr></table>",
          "bbox": [0,0,100,100]
        }
      ]
    }
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}
	out, err := ConvertMineruFile(in)
	if err != nil {
		t.Fatalf("ConvertMineruFile: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	text := string(got)
	if !strings.Contains(text, "table\tunknown-font\t12\t[0, 0, 100, 100]\t<table><tr><td>A&lt;B</td><td>C&amp;D</td></tr></table>") {
		t.Fatalf("expected HTML table body preserved, got: %s", text)
	}
	if strings.Contains(text, "table-row") || strings.Contains(text, "|A<B|C&D|") {
		t.Fatalf("expected no markdown table-row output, got: %s", text)
	}
}

func TestConvertMineruFile_TableHTMLMayContainPipes(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "doc_mineru.json")
	content := `{
  "pages": [
    {
      "page_number": 1,
      "items": [
        {
          "type": "table",
          "table_caption": [],
          "table_footnote": [],
          "table_body": "<table><tr><td>A|B</td><td>C</td></tr></table>",
          "bbox": [0,0,100,100]
        }
      ]
    }
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}
	out, err := ConvertMineruFile(in)
	if err != nil {
		t.Fatalf("ConvertMineruFile: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	text := string(got)
	if !strings.Contains(text, "<table><tr><td>A|B</td><td>C</td></tr></table>") {
		t.Fatalf("expected pipe preserved inside HTML table body, got: %s", text)
	}
	if strings.Contains(text, `A\|B`) {
		t.Fatalf("expected no markdown pipe escaping in HTML table body, got: %s", text)
	}
}

func TestConvertMineruFile_RemovesRepeatedContent(t *testing.T) {
	tmp := t.TempDir()
	in := filepath.Join(tmp, "doc_mineru.json")
	content := `{
  "pages": [
    {"page_number":1,"items":[
      {"type":"text","text":"running-header","bbox":[0,0,10,10]},
      {"type":"text","text":"page-1-body","bbox":[10,10,20,20]}
    ]},
    {"page_number":2,"items":[
      {"type":"text","text":"running-header","bbox":[0,0,10,10]},
      {"type":"text","text":"page-2-body","bbox":[10,10,20,20]}
    ]},
    {"page_number":3,"items":[
      {"type":"text","text":"running-header","bbox":[0,0,10,10]},
      {"type":"text","text":"page-3-body","bbox":[10,10,20,20]}
    ]}
  ]
}`
	if err := os.WriteFile(in, []byte(content), 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}
	out, err := ConvertMineruFile(in)
	if err != nil {
		t.Fatalf("ConvertMineruFile: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	text := string(got)
	if strings.Contains(text, "running-header") {
		t.Fatalf("expected repeated running-header removed, got: %s", text)
	}
	if !strings.Contains(text, "page-1-body") || !strings.Contains(text, "page-2-body") || !strings.Contains(text, "page-3-body") {
		t.Fatalf("expected page body lines to remain, got: %s", text)
	}
}

// A manual re-convert from the Restart dialog carries the processors the user
// selected. The list must reach doc-service; an explicitly empty list means
// "convert only" and must not trigger doc processing at all. An absent list
// (the parser's own kb.pdf.parsed event) keeps the full downstream chain.
func TestParseRequestOperations(t *testing.T) {
	cases := []struct {
		name    string
		payload string
		want    []string
	}{
		{"absent", `{"record_id":"642"}`, nil},
		{"empty", `{"record_id":"642","operation":[]}`, []string{}},
		{"list", `{"record_id":"642","operation":["extract_metrics"]}`, []string{"extract_metrics"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, err := ParseRequest([]byte(tc.payload))
			if err != nil {
				t.Fatalf("ParseRequest: %v", err)
			}
			if (req.Operations == nil) != (tc.want == nil) {
				t.Fatalf("Operations nil=%v, want nil=%v", req.Operations == nil, tc.want == nil)
			}
			if tc.want != nil && strings.Join(*req.Operations, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("Operations=%v, want %v", *req.Operations, tc.want)
			}
		})
	}
}

func TestHandleRequestMineruOperations(t *testing.T) {
	run := func(t *testing.T, ops *[]string) *fakePublisher {
		tmp := t.TempDir()
		jsonPath := filepath.Join(tmp, "doc_mineru.json")
		if err := os.WriteFile(jsonPath, []byte(`{"pages":[{"page_number":1,"items":[{"type":"text","text":"Hello","bbox":[1,2,3,4]}]}]}`), 0o644); err != nil {
			t.Fatalf("write json: %v", err)
		}
		st := &fakeStore{rec: InputRecord{
			ID:             642,
			Type:           "pdf",
			ParserName:     "mineru",
			StatusRaw:      `[{"operation":"parsed","proc_status":"success"}]`,
			FileName:       filepath.Join(tmp, "doc.pdf"),
			ResultFilename: filepath.Base(jsonPath),
			UserID:         "test-tenant",
		}}
		svc := NewService(st, slog.Default())
		pub := &fakePublisher{}
		svc.Publisher = pub
		if err := svc.HandleRequest(context.Background(), ConvertRequest{RecordID: 642, Operations: ops}); err != nil {
			t.Fatalf("HandleRequest: %v", err)
		}
		if st.updateCalls != 1 {
			t.Fatalf("expected converted status update, got %d", st.updateCalls)
		}
		return pub
	}

	t.Run("empty list converts only", func(t *testing.T) {
		pub := run(t, &[]string{})
		if pub.calls != 0 {
			t.Fatalf("expected no doc-processing event, got %d publishes: %s", pub.calls, pub.payload)
		}
	})
	t.Run("list is forwarded", func(t *testing.T) {
		pub := run(t, &[]string{"extract_metrics"})
		if pub.calls != 1 {
			t.Fatalf("expected 1 publish, got %d", pub.calls)
		}
		var ev map[string]any
		if err := json.Unmarshal(pub.payload, &ev); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		ops, _ := ev["operation"].([]any)
		if len(ops) != 1 || ops[0] != "extract_metrics" {
			t.Fatalf("expected operation=[extract_metrics], got %s", pub.payload)
		}
	})
	t.Run("absent list omits operation", func(t *testing.T) {
		pub := run(t, nil)
		if pub.calls != 1 {
			t.Fatalf("expected 1 publish, got %d", pub.calls)
		}
		if strings.Contains(string(pub.payload), `"operation"`) {
			t.Fatalf("expected no operation field, got %s", pub.payload)
		}
	})
}

func TestParserDiscoveryIgnoresIntermediateAndCompanionFiles(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"doc_mineru.json", "doc_content_list.json", "doc_CONTENT_LIST.JSON", "doc_mineru.table-geometry.json", "doc.pdf-table-geometry.json"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(`{}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	got := findParserJSONs(dir, "doc")
	if len(got) != 1 || got[0].parser != "mineru" {
		t.Fatalf("parser files=%+v", got)
	}
}

func TestParseRequestPreservesUnfinishedScope(t *testing.T) {
	req, err := ParseRequest([]byte(`{"record_id":856,"run_scope":"unfinished"}`))
	if err != nil {
		t.Fatal(err)
	}
	if req.RunScope != "unfinished" {
		t.Fatalf("run scope = %q", req.RunScope)
	}
}

func TestConversionForwardsUnfinishedScope(t *testing.T) {
	t.Setenv("DOC_PROCESSOR_MODE", "auto")
	publisher := &fakePublisher{}
	svc := NewService(&fakeStore{}, nil)
	svc.Publisher = publisher
	if err := svc.emitLineFileGeneratedEvent(context.Background(), 856, "/tmp/example.txt", "test-user", []string{"extract_metrics"}, "unfinished", "manual_run", "pdf"); err != nil {
		t.Fatal(err)
	}
	var event map[string]any
	if err := json.Unmarshal(publisher.payload, &event); err != nil {
		t.Fatal(err)
	}
	if event["run_scope"] != "unfinished" {
		t.Fatalf("event = %#v", event)
	}
	if event["start_reason"] != "manual_run" {
		t.Fatalf("start_reason = %#v, want manual_run", event["start_reason"])
	}
}

func TestConversionDefaultsStartReasonToAutomatic(t *testing.T) {
	t.Setenv("DOC_PROCESSOR_MODE", "auto")
	publisher := &fakePublisher{}
	svc := NewService(&fakeStore{}, nil)
	svc.Publisher = publisher
	if err := svc.emitLineFileGeneratedEvent(context.Background(), 857, "/tmp/example.txt", "test-user", nil, "", "", "pdf"); err != nil {
		t.Fatal(err)
	}
	var event map[string]any
	if err := json.Unmarshal(publisher.payload, &event); err != nil {
		t.Fatal(err)
	}
	if event["start_reason"] != "automatic" {
		t.Fatalf("start_reason = %#v, want automatic", event["start_reason"])
	}
}
