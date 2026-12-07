package docprocessing

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/chendingplano/deepdoc/server/api/pathutil"
)

const DefaultEventSubject = "kb.pdf.start-doc-processing"

type LineFileGeneratedEvent struct {
	RecordID int64
	// UserID is the id of the user who triggered this run, carried on the
	// event by its generator (jetstreamhandler.PublishEvent for manual
	// triggers). Threaded into every LLM call this run makes via
	// withLLMUserID (see llm_capture_input.go) -- doc-processing only
	// extracts it here, it does not invent one when the generator omitted it.
	UserID           string
	Filename         string
	Force            bool
	ForceClear       bool
	AllowRemoteDoc   bool
	Type             string
	Status           string
	Operations       []string
	// RunScope is the manual launch's run scope (see run_scope.go). Only
	// RunScopeForce changes handleEvent: it clears the selected processors'
	// rows before they run.
	RunScope         string
	StartReason      string
	PipelineOverride string
	// ProcessorGateOverrides carries run-scoped processor-gate overrides
	// (processor name -> effect: "require"|"enable"|"skip"|"defer"), parsed
	// from the event's processor_gate_overrides object. ResolveProcessorGate
	// gives a run override precedence over policy gates while retaining its
	// audit annotation (spec 2026080102 section 5.2); this field was
	// previously always nil, so that precedence path could never fire in
	// production (P5 review 2026080302 finding P5-20).
	ProcessorGateOverrides map[string]string
}

func ParseLineFileGeneratedEvent(payload []byte) (LineFileGeneratedEvent, error) {
	raw, err := decodeEventPayload(payload)
	if err != nil {
		return LineFileGeneratedEvent{}, fmt.Errorf("decode event: %w", err)
	}

	rid, err := parseRecordID(raw["record_id"])
	if err != nil {
		return LineFileGeneratedEvent{}, err
	}

	force := true
	if v, ok := raw["force"]; ok {
		b, bErr := asBool(v, true)
		if bErr != nil {
			return LineFileGeneratedEvent{}, fmt.Errorf("invalid force: %w", bErr)
		}
		force = b
	}

	forceClear := false
	if v, ok := raw["force_clear"]; ok {
		b, bErr := asBool(v, false)
		if bErr != nil {
			return LineFileGeneratedEvent{}, fmt.Errorf("invalid force_clear: %w", bErr)
		}
		forceClear = b
	}

	allowRemote, _ := raw["allow_remote_doc"].(bool)
	gateOverrides, gateErr := asStringMap(raw["processor_gate_overrides"])
	if gateErr != nil {
		return LineFileGeneratedEvent{}, fmt.Errorf("invalid processor_gate_overrides: %w", gateErr)
	}

	runScope, err := runScopeFromRaw(raw)
	if err != nil {
		return LineFileGeneratedEvent{}, err
	}

	return LineFileGeneratedEvent{
		RunScope:               runScope,
		StartReason:            strings.TrimSpace(asString(raw["start_reason"])),
		RecordID:               rid,
		UserID:                 strings.TrimSpace(asString(raw["user_id"])),
		Filename:               firstNonEmptyTrimmed(asString(raw["filename"]), asString(raw["line_file_filename"])),
		Force:                  force,
		ForceClear:             forceClear,
		AllowRemoteDoc:         allowRemote,
		Type:                   strings.ToLower(strings.TrimSpace(asString(raw["type"]))),
		Status:                 strings.ToLower(strings.TrimSpace(asString(raw["status"]))),
		Operations:             parseOperations(firstPresentValue(raw, "operation", "processor_override", "processor_overrides", "doc-processors", "doc_processors")),
		PipelineOverride:       strings.TrimSpace(asString(raw["pipeline_override"])),
		ProcessorGateOverrides: gateOverrides,
	}, nil
}

// asStringMap converts a decoded JSON object (map[string]any with string
// values) into a map[string]string. A nil/absent value returns (nil, nil).
func asStringMap(v any) (map[string]string, error) {
	if v == nil {
		return nil, nil
	}
	raw, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("expected an object, got %T", v)
	}
	if len(raw) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(raw))
	for key, value := range raw {
		str, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("value for %q must be a string, got %T", key, value)
		}
		out[strings.TrimSpace(key)] = strings.TrimSpace(str)
	}
	return out, nil
}

func decodeEventPayload(payload []byte) (map[string]any, error) {
	trimmed := bytes.TrimSpace(payload)
	if len(trimmed) == 0 {
		return nil, errors.New("empty payload")
	}

	var raw map[string]any
	if err := json.Unmarshal(trimmed, &raw); err == nil {
		return raw, nil
	}

	var encoded string
	if err := json.Unmarshal(trimmed, &encoded); err == nil {
		inner := bytes.TrimSpace([]byte(encoded))
		if len(inner) == 0 {
			return nil, errors.New("empty string payload")
		}
		if err := json.Unmarshal(inner, &raw); err == nil {
			return raw, nil
		}
	}

	return nil, errors.New(previewInvalidEventPayload(trimmed))
}

func previewInvalidEventPayload(payload []byte) string {
	const maxLen = 160
	if len(payload) > maxLen {
		payload = payload[:maxLen]
	}
	preview := strings.ReplaceAll(string(payload), "\n", "\\n")
	preview = strings.ReplaceAll(preview, "\r", "\\r")
	preview = strings.ReplaceAll(preview, "\t", "\\t")
	return fmt.Sprintf("invalid JSON payload preview=%q", preview)
}

func ShouldSkipLineFileGeneratedEvent(evt LineFileGeneratedEvent) bool {
	return skipReasonLineFileGeneratedEvent(evt) != ""
}

func skipReasonLineFileGeneratedEvent(evt LineFileGeneratedEvent) string {
	if evt.Type != "" && evt.Type != "pdf" && evt.Type != "web" && evt.Type != "markdown" {
		return fmt.Sprintf("type=%q", evt.Type)
	}
	if evt.Status != "" && evt.Status != "success" {
		return fmt.Sprintf("status=%q", evt.Status)
	}
	return ""
}

func ResolveInputFilePath(evt LineFileGeneratedEvent, resultFilename string, parserName string, stagingFilename string) (string, error) {
	resultPath := pathutil.ResolveDataHomePath(resultFilename)
	if strings.TrimSpace(evt.Filename) != "" {
		f := strings.TrimSpace(evt.Filename)
		if hasPathSeparator(f) {
			if !filepath.IsAbs(f) {
				return "", fmt.Errorf("filename with path must be absolute: %s", f)
			}
			return normalizeWorkingLineFilePath(filepath.Clean(f)), nil
		}
		if resultPath == "" {
			return "", errors.New("missing result filename")
		}
		return normalizeWorkingLineFilePath(filepath.Join(filepath.Dir(resultPath), f)), nil
	}

	if resultPath == "" {
		return "", errors.New("missing result filename")
	}
	if strings.TrimSpace(parserName) == "" {
		return "", errors.New("missing parser name")
	}

	root := strings.TrimSuffix(filepath.Base(pathutil.ResolveDataHomePath(stagingFilename)), filepath.Ext(strings.TrimSpace(stagingFilename)))
	if root == "" {
		root = strings.TrimSuffix(filepath.Base(resultPath), filepath.Ext(resultPath))
	}
	if root == "" {
		root = "result"
	}
	return normalizeWorkingLineFilePath(filepath.Join(filepath.Dir(resultPath), root+"_"+strings.TrimSpace(parserName)+".txt")), nil
}

func normalizeWorkingLineFilePath(path string) string {
	trimmed := strings.TrimSpace(path)
	if strings.HasSuffix(strings.ToLower(trimmed), ".origin") {
		return trimmed[:len(trimmed)-len(".origin")] + ".txt"
	}
	return trimmed
}

func parseOperations(v any) []string {
	if v == nil {
		return nil
	}
	out := make([]string, 0, 4)
	appendOp := func(raw string) {
		op := canonicalOperationName(raw)
		if op != "" {
			out = append(out, op)
		}
	}

	switch x := v.(type) {
	case string:
		for _, part := range strings.Split(x, ",") {
			appendOp(part)
		}
	case []any:
		for _, item := range x {
			appendOp(asString(item))
		}
	}
	return out
}

func canonicalOperationName(raw string) string {
	op := strings.ToLower(strings.TrimSpace(raw))
	op = strings.ReplaceAll(op, "-", "_")
	switch op {
	case "static_analzyer":
		return "static_analyzer"
	case "chunked":
		return "chunking"
	case "extract_metadata":
		return "extract_doc_metadata"
	default:
		return op
	}
}

func parseRecordID(v any) (int64, error) {
	s := strings.TrimSpace(asString(v))
	if s == "" {
		return 0, errors.New("missing record_id")
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("invalid record_id: %q", s)
	}
	return n, nil
}

func asBool(v any, defaultValue bool) (bool, error) {
	if v == nil {
		return defaultValue, nil
	}
	s := strings.ToLower(strings.TrimSpace(asString(v)))
	switch s {
	case "", "null", "none":
		return defaultValue, nil
	case "1", "true", "yes", "y", "on":
		return true, nil
	case "0", "false", "no", "n", "off":
		return false, nil
	default:
		return false, fmt.Errorf("invalid bool value: %v", v)
	}
}

func firstNonEmptyTrimmed(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
