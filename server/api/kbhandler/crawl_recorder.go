package kbhandler

import (
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	fileconverters "github.com/chendingplano/deepdoc/server/api/file-converters"
	"github.com/chendingplano/deepdoc/server/api/llmrun"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

var crawlRecordLogger = loggerutil.CreateDefaultLogger("20261207-614")

type sqlCrawlRecorder struct {
	db          *sql.DB
	artifactDir string
	stagingDir  string
}

func newSQLCrawlRecorder(db *sql.DB, artifactDir, stagingDir string) *sqlCrawlRecorder {
	return &sqlCrawlRecorder{db: db, artifactDir: strings.TrimSpace(artifactDir), stagingDir: strings.TrimSpace(stagingDir)}
}

// Record commits the document, immutable fetch snapshot and processing outbox as
// one transaction. Files exist before commit and only newly created files are
// removed on rollback. The URL-row key makes recovery after commit idempotent.
func (recorder *sqlCrawlRecorder) Record(ctx context.Context, item crawlWorkItem, page crawlFetchedPage) (result crawlRecordResult, resultErr error) {
	defer func() {
		if errors.Is(resultErr, docprocessing.ErrDocumentBusy) {
			crawlRecordLogger.Debug("crawl recording deferred while document is busy (MID-20261207-41)", "job_id", item.JobID, "url_id", item.ID, "loc", "MID-20261207-41")
		} else if resultErr != nil {
			crawlRecordLogger.Error("record crawl page failed (MID-20261207-43)", "job_id", item.JobID, "url_id", item.ID, "error", resultErr, "loc", "MID-20261207-43")
		} else {
			crawlRecordLogger.Info("crawl page recorded (MID-20261207-45)", "job_id", item.JobID, "url_id", item.ID, "input_id", result.InputID, "state", result.State, "loc", "MID-20261207-45")
		}
	}()
	if recorder.db == nil || recorder.artifactDir == "" {
		return result, fmt.Errorf("crawler requires a database and ARTIFACT_DIR (MID-20261207-49)")
	}
	if item.ID <= 0 || item.JobID <= 0 || item.KnowledgeStoreID <= 0 || strings.TrimSpace(item.UserID) == "" || item.UserID == "-" {
		return result, fmt.Errorf("invalid crawl recording identity (MID-20261207-52)")
	}
	canonical, err := canonicalCrawlURL(item.CanonicalURL)
	if err != nil {
		return result, err
	}
	if page.FinalURL == "" || page.Version == "" || page.FetchedAt.IsZero() {
		return result, fmt.Errorf("crawl result is missing provenance (MID-20261207-59)")
	}
	native := len(page.File) > 0
	markdownNative := native && (page.FileType == "markdown" || page.FileType == "text")
	if native && page.FileType != "pdf" && page.FileType != "doc" && page.FileType != "docx" && !markdownNative {
		return result, &crawlFetchError{State: "failed", Reason: "downloaded document type has no configured processing path (MID-20261207-64)"}
	}
	if !native && (page.HTML == "" || strings.TrimSpace(page.Markdown) == "") {
		return result, fmt.Errorf("crawl result is missing HTML or Markdown (MID-20261207-67)")
	}
	if native && recorder.stagingDir == "" {
		return result, fmt.Errorf("crawler document downloads require UPLOAD_FILE_STAGING_DIR (MID-20261207-70)")
	}
	fingerprint := crawlFingerprint(page.Markdown)
	if markdownNative {
		fingerprint = crawlFingerprint(string(page.File))
	}
	if native && !markdownNative {
		sum := md5.Sum(page.File)
		fingerprint = hex.EncodeToString(sum[:])
	}
	tx, err := recorder.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	// This lock serializes first creation too, before a crawl_pages row exists.
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, fmt.Sprintf("crawl/page/%d/%s", item.KnowledgeStoreID, canonical)); err != nil {
		return result, err
	}
	err = tx.QueryRowContext(ctx, `SELECT p.input_id, f.state FROM kb.crawl_fetches f JOIN kb.crawl_pages p ON p.id=f.crawl_page_id WHERE f.crawl_job_url_id=$1`, item.ID).Scan(&result.InputID, &result.State)
	if err == nil {
		return result, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	var pageID, inputID int64
	var oldFingerprint string
	err = tx.QueryRowContext(ctx, `SELECT id, input_id, fingerprint FROM kb.crawl_pages WHERE knowledge_store_id=$1 AND canonical_url=$2 FOR UPDATE`, item.KnowledgeStoreID, canonical).Scan(&pageID, &inputID, &oldFingerprint)
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	unchanged := exists && oldFingerprint == fingerprint
	if exists && !unchanged {
		leaseCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		release, acquired, err := docprocessing.AcquireDocumentLease(leaseCtx, recorder.db, inputID, cancel)
		if err != nil {
			return result, err
		}
		if !acquired {
			return result, docprocessing.ErrDocumentBusy
		}
		defer release()
		ctx = leaseCtx
		var pending bool
		err = tx.QueryRowContext(ctx, `SELECT pipeline_state IN ('pending','running') OR EXISTS (SELECT 1 FROM kb.crawl_processing_events WHERE input_id=$1 AND published_at IS NULL) FROM kb.inputs WHERE id=$1`, inputID).Scan(&pending)
		if err != nil {
			return result, err
		}
		if pending {
			return result, fmt.Errorf("previous crawl processing has not completed: %w (MID-20261207-22)", docprocessing.ErrDocumentBusy)
		}
	}
	if !exists {
		inputType := "web"
		parser := "markdown"
		if native {
			inputType = page.FileType
			parser = defaultCrawlFileParser()
		}
		inputID, err = insertUploadedInputRecord(tx, "kb.inputs", uploadedInputInsert{UserID: item.UserID, HomeKnowledgeStoreID: item.KnowledgeStoreID, Type: inputType, Title: normalizeOptionalString(page.Title), ProcessingMode: "auto", ParserName: parser, MD5: &fingerprint})
		if err != nil {
			return result, err
		}
		if err = addStoreMemberships(ctx, tx, inputID, []int64{item.KnowledgeStoreID}, item.UserID); err != nil {
			return result, err
		}
		err = tx.QueryRowContext(ctx, `INSERT INTO kb.crawl_pages (knowledge_store_id,canonical_url,input_id,fingerprint,last_fetched_at) VALUES ($1,$2,$3,$4,$5) RETURNING id`, item.KnowledgeStoreID, canonical, inputID, fingerprint, page.FetchedAt).Scan(&pageID)
		if err != nil {
			return result, err
		}
	}
	state := "collected"
	if unchanged {
		state = "unchanged"
	}
	provenance := map[string]any{"requested_url": item.RequestedURL, "canonical_url": canonical, "final_url": page.FinalURL, "fetched_at": page.FetchedAt.UTC(), "crawler_version": page.Version, "title": page.Title, "language": page.Language, "links": page.Links, "status_code": page.StatusCode, "crawl_job_id": item.JobID, "crawl_job_url_id": item.ID, "user_id": item.UserID, "settings": page.Settings, "untrusted_source": true, "content_type": page.ContentType}
	encoded, err := json.Marshal(provenance)
	if err != nil {
		return result, err
	}
	var fetchID int64
	err = tx.QueryRowContext(ctx, `INSERT INTO kb.crawl_fetches (crawl_page_id,crawl_job_id,crawl_job_url_id,state,requested_url,final_url,fetched_at,fingerprint,provenance) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb) RETURNING id`, pageID, item.JobID, item.ID, state, item.RequestedURL, page.FinalURL, page.FetchedAt, fingerprint, string(encoded)).Scan(&fetchID)
	if err != nil {
		return result, err
	}
	directory := filepath.Join(recorder.artifactDir, strconv.FormatInt(inputID/1000, 10), strconv.FormatInt(inputID, 10))
	if err = os.MkdirAll(directory, 0755); err != nil {
		return result, err
	}
	var created []string
	committed := false
	defer func() {
		if !committed {
			for _, path := range created {
				_ = os.Remove(path)
			}
		}
	}()
	write := func(path string, data []byte) error {
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		created = append(created, path)
		_, err = file.Write(data)
		if err == nil {
			err = file.Sync()
		}
		return errors.Join(err, file.Close())
	}
	stem := fmt.Sprintf("web-%d", fetchID)
	var htmlPath, markdownPath, documentPath, linePath, pendingPath, stagingName string
	if native {
		extension, err := crawlFileExtension(page.FileType)
		if err != nil {
			return result, err
		}
		documentPath = filepath.Join(directory, stem+extension)
		if err = write(documentPath, page.File); err != nil {
			return result, err
		}
		if !unchanged && page.FileType != "pdf" && !markdownNative {
			if err = os.MkdirAll(recorder.stagingDir, 0755); err != nil {
				return result, err
			}
			stagingName = fmt.Sprintf("crawl-%d-%d%s", inputID, fetchID, extension)
			pendingPath = filepath.Join(recorder.stagingDir, stagingName+".pending")
			if err = write(pendingPath, page.File); err != nil {
				return result, err
			}
		}
	} else {
		htmlPath = filepath.Join(directory, stem+".html")
		markdownPath = filepath.Join(directory, stem+".md")
		if err = write(htmlPath, []byte(page.HTML)); err != nil {
			return result, err
		}
		if err = write(markdownPath, []byte(page.Markdown)); err != nil {
			return result, err
		}
		if !unchanged {
			expected := filepath.Join(directory, stem+"_markdown")
			created = append(created, expected+".txt", expected+".origin")
			linePath, err = fileconverters.ConvertMarkdownFile(markdownPath, directory)
			if err != nil {
				return result, err
			}
		}
	}
	if markdownNative {
		markdownPath = documentPath
		if !unchanged {
			expected := strings.TrimSuffix(documentPath, filepath.Ext(documentPath)) + "_markdown"
			created = append(created, expected+".txt", expected+".origin")
			linePath, err = fileconverters.ConvertMarkdownFile(documentPath, directory)
			if err != nil {
				return result, err
			}
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE kb.crawl_fetches SET html_filename=$1,markdown_filename=$2,document_filename=$3 WHERE id=$4`, htmlPath, markdownPath, documentPath, fetchID); err != nil {
		return result, err
	}
	provenance["crawl_fetch_id"] = fetchID
	processingFetchID := fetchID
	if unchanged {
		err = tx.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(doc_metadata #>> '{web_fetch,processing_fetch_id}','')::bigint,NULLIF(doc_metadata #>> '{web_fetch,crawl_fetch_id}','')::bigint,0) FROM kb.inputs WHERE id=$1`, inputID).Scan(&processingFetchID)
		if err != nil {
			return result, err
		}
	}
	provenance["processing_fetch_id"] = processingFetchID
	provenance["html_filename"] = htmlPath
	provenance["markdown_filename"] = markdownPath
	provenance["document_filename"] = documentPath
	metadata, err := json.Marshal(map[string]any{"web_fetch": provenance, "untrusted_source": true})
	if err != nil {
		return result, err
	}
	if unchanged {
		_, err = tx.ExecContext(ctx, `UPDATE kb.inputs SET doc_metadata=COALESCE(doc_metadata,'{}'::jsonb)||$1::jsonb,modify_time=now() WHERE id=$2`, string(metadata), inputID)
	} else if native && page.FileType == "pdf" {
		_, err = tx.ExecContext(ctx, `UPDATE kb.inputs SET user_id=$1,type='pdf',title=$2,source=$3,doc_origin='web',parser_name=$4,staging_filename=$5,file_name=$6,backup_filename=$6,result_filename=NULL,md5=$7,doc_metadata=COALESCE(doc_metadata,'{}'::jsonb)||$8::jsonb,status='[]'::jsonb,error_msg=NULL,processing_mode='auto',pipeline_state='pending',modify_time=now() WHERE id=$9`, item.UserID, normalizeOptionalString(page.Title), canonical, defaultCrawlFileParser(), filepath.Base(documentPath), documentPath, fingerprint, string(metadata), inputID)
	} else if native && !markdownNative {
		_, err = tx.ExecContext(ctx, `UPDATE kb.inputs SET user_id=$1,type=$2,title=$3,source=$4,doc_origin='web',parser_name=$5,staging_filename=$6,file_name=$7,backup_filename=NULL,result_filename=NULL,md5=$8,doc_metadata=COALESCE(doc_metadata,'{}'::jsonb)||$9::jsonb,status='[]'::jsonb,error_msg=NULL,processing_mode='auto',pipeline_state='pending',modify_time=now() WHERE id=$10`, item.UserID, page.FileType, normalizeOptionalString(page.Title), canonical, defaultCrawlFileParser(), stagingName, filepath.Join(recorder.stagingDir, stagingName), fingerprint, string(metadata), inputID)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE kb.inputs SET user_id=$1,type='web',title=$2,source=$3,doc_origin='web',parser_name='markdown',staging_filename=$4,file_name=$5,result_filename=$6,md5=$7,doc_metadata=COALESCE(doc_metadata,'{}'::jsonb)||$8::jsonb,status='[{"operation":"parsed","proc_status":"success"},{"operation":"converted","proc_status":"success"}]'::jsonb,error_msg=NULL,processing_mode='auto',pipeline_state='pending',modify_time=now() WHERE id=$9`, item.UserID, normalizeOptionalString(page.Title), canonical, filepath.Base(markdownPath), markdownPath, linePath, fingerprint, string(metadata), inputID)
	}
	if err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE kb.crawl_pages SET fingerprint=$1,last_fetched_at=$2 WHERE id=$3`, fingerprint, page.FetchedAt, pageID); err != nil {
		return result, err
	}
	if !unchanged {
		subject := "kb.line-file-generated"
		event := map[string]any{"record_id": inputID, "user_id": item.UserID, "type": "web", "status": "success", "file_format": "txt", "line_file_filename": linePath, "start_reason": "web_collection", "untrusted_source": true}
		if exists {
			event["run_scope"] = "force"
			event["force_clear"] = true
		}
		if native && !markdownNative {
			subject = "crawl.publish-staged-file"
			event = map[string]any{"pending_path": pendingPath, "published_path": filepath.Join(recorder.stagingDir, stagingName), "record_id": inputID}
		}
		if native && page.FileType == "pdf" {
			subject = "kb.pdf.staged"
			event = map[string]any{"record_id": inputID, "user_id": item.UserID, "type": "pdf", "status": "success", "file_format": "pdf", "file_name": documentPath, "force": true, "run_scope": "force", "start_reason": "web_collection", "crawl_fetch_id": fetchID}
		}
		payload, err := json.Marshal(event)
		if err != nil {
			return result, err
		}
		payload, err = llmrun.Stamp(payload)
		if err != nil {
			return result, err
		}
		var eventID int64
		if err = tx.QueryRowContext(ctx, `INSERT INTO kb.crawl_processing_events (input_id,crawl_fetch_id,subject,payload) VALUES ($1,$2,$3,$4::jsonb) RETURNING id`, inputID, fetchID, subject, string(payload)).Scan(&eventID); err != nil {
			return result, err
		}
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	// A lost COMMIT acknowledgement is ambiguous: never remove immutable files
	// after commit has been attempted. Reconcile using the durable URL key.
	committed = true
	if err = tx.Commit(); err != nil {
		checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		var recovered crawlRecordResult
		if queryErr := recorder.db.QueryRowContext(checkCtx, `SELECT p.input_id, f.state FROM kb.crawl_fetches f JOIN kb.crawl_pages p ON p.id=f.crawl_page_id WHERE f.crawl_job_url_id=$1`, item.ID).Scan(&recovered.InputID, &recovered.State); queryErr == nil {
			return recovered, nil
		}
		return result, err
	}
	return crawlRecordResult{InputID: inputID, State: state}, nil
}

func defaultCrawlFileParser() string {
	if configured := strings.TrimSpace(os.Getenv("CRAWL_FILE_PARSER")); configured != "" {
		return configured
	}
	return "mineru"
}

func crawlFileExtension(kind string) (string, error) {
	extensions := map[string]string{"pdf": ".pdf", "doc": ".doc", "docx": ".docx", "excel": ".xlsx", "ppt": ".pptx", "text": ".txt", "json": ".json", "xml": ".xml", "markdown": ".md", "typst": ".typ", "image": ".png"}
	if extension, ok := extensions[kind]; ok {
		return extension, nil
	}
	return "", fmt.Errorf("unsupported downloaded document type (MID-20261207-25)")
}
