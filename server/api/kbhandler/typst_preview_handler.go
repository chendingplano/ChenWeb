package kbhandler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/chendingplano/shared/go/api/typstpreview"
	"github.com/labstack/echo/v4"
)

const (
	typstPreviewMaxBody = 512 * 1024
	typstPreviewTimeout = 30 * time.Second
)

type typstPreviewRequest struct {
	Body string `json:"body"`
}

type typstPreviewError struct {
	Status   bool                      `json:"status"`
	Code     string                    `json:"code"`
	ErrorMsg string                    `json:"error_msg"`
	Errors   []typstpreview.Diagnostic `json:"errors,omitempty"`
}

// PreviewInputTypst handles POST /api/v1/kb/inputs/:id/typst-preview.
// The body is the Typst source as the viewer holds it, which may differ from the stored file.
// It is compiled alone in a temporary folder and returned as a PDF, or refused with the errors.
func PreviewInputTypst(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "CWB_KB_TYP_001")
	defer rc.Close()
	logger := rc.GetLogger()

	id, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid id (CWB_KB_TYP_010)"})
	}

	db := ApiTypes.ProjectDBHandle
	inputTable, err := resolveInputTable(db)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to resolve table (CWB_KB_TYP_020)"})
	}

	var fileName, docType sql.NullString
	q := "SELECT i.file_name, i.type FROM " + inputTable + " i WHERE i.id = $1"
	if err := db.QueryRow(q, id).Scan(&fileName, &docType); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "record not found (CWB_KB_TYP_030)"})
		}
		logger.Error("query typst input failed", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to retrieve record (CWB_KB_TYP_031)"})
	}
	if !isTypstInput(fileName.String, docType.String) {
		return c.JSON(http.StatusUnprocessableEntity, errorResponse{Status: false, ErrorMsg: "this input is not a Typst file (CWB_KB_TYP_040)"})
	}

	var req typstPreviewRequest
	decoder := json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, typstPreviewMaxBody))
	if err := decoder.Decode(&req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid request body (CWB_KB_TYP_050)"})
	}

	pdf, err := typstpreview.Compile(c.Request().Context(), []byte(req.Body), typstPreviewTimeout)
	if err != nil {
		return typstPreviewFailure(c, logger, id, err)
	}
	c.Response().Header().Set("Content-Type", "application/pdf")
	c.Response().Header().Set("Content-Disposition", `inline; filename="preview.pdf"`)
	c.Response().Header().Set("X-Content-Type-Options", "nosniff")
	return c.Blob(http.StatusOK, "application/pdf", pdf)
}

func typstPreviewFailure(c echo.Context, logger ApiTypes.JimoLogger, id int64, err error) error {
	var ce *typstpreview.CompileError
	switch {
	case errors.As(err, &ce):
		return c.JSON(http.StatusUnprocessableEntity, typstPreviewError{
			Status: false, Code: "compile_failed", ErrorMsg: "The Typst source does not compile (CWB_KB_TYP_060)", Errors: ce.Diagnostics,
		})
	case errors.Is(err, typstpreview.ErrUnavailable):
		logger.Error("typst command missing", "loc", "MID-20261206-01", "input_id", id)
		return c.JSON(http.StatusServiceUnavailable, typstPreviewError{
			Status: false, Code: "typst_unavailable", ErrorMsg: "Typst previews are not available on the server (MID-20261206-01)",
		})
	case errors.Is(err, typstpreview.ErrTimeout):
		return c.JSON(http.StatusGatewayTimeout, typstPreviewError{
			Status: false, Code: "compile_timeout", ErrorMsg: "The compile took longer than " + strconv.Itoa(int(typstPreviewTimeout/time.Second)) + " seconds (MID-20261206-02)",
		})
	}
	logger.Error("typst preview failed", "loc", "MID-20261206-03", "input_id", id, "err", err)
	return c.JSON(http.StatusInternalServerError, typstPreviewError{Status: false, Code: "internal", ErrorMsg: "The preview could not be made (MID-20261206-03)"})
}

// isTypstInput reports whether a stored input is Typst source, by its type or its file name.
func isTypstInput(fileName, docType string) bool {
	return strings.EqualFold(strings.TrimSpace(docType), "typst") ||
		strings.EqualFold(filepath.Ext(strings.TrimSpace(fileName)), ".typ")
}
