package kbhandler

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chendingplano/deepdoc/server/api/pathutil"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

// orientationTimeout bounds one Tesseract OSD run.
const orientationTimeout = 30 * time.Second

var osdRotateRe = regexp.MustCompile(`(?m)^Rotate:\s*(\d+)\s*$`)

// orientationKey identifies one version of an image file, so a replaced file is re-detected.
type orientationKey struct {
	path    string
	modTime int64
	size    int64
}

// orientationCache holds detected rotations for the life of the process.
var orientationCache sync.Map // orientationKey -> int

// parseOSDRotation extracts the clockwise rotation (0, 90, 180 or 270) that
// `tesseract --psm 0` reports as the correction needed to make the text upright.
func parseOSDRotation(output string) (int, bool) {
	m := osdRotateRe.FindStringSubmatch(output)
	if m == nil {
		return 0, false
	}
	deg, err := strconv.Atoi(m[1])
	if err != nil || deg < 0 || deg >= 360 || deg%90 != 0 {
		return 0, false
	}
	return deg, true
}

// detectImageRotation runs Tesseract orientation detection on the image at path.
// ok is false when the page has too little text to decide; callers treat that as
// "leave the image as it is".
func detectImageRotation(ctx context.Context, path string) (rotation int, ok bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, orientationTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "tesseract", path, "stdout", "--psm", "0", "-l", "osd")
	out, runErr := cmd.CombinedOutput()
	if deg, found := parseOSDRotation(string(out)); found {
		return deg, true, nil
	}
	if ctx.Err() != nil {
		return 0, false, ctx.Err()
	}
	if _, notFound := runErr.(*exec.Error); notFound {
		return 0, false, runErr
	}
	// Tesseract exits non-zero with "Too few characters" on pages it cannot judge.
	return 0, false, nil
}

// GetInputOrientation handles GET /api/v1/kb/inputs/:id/orientation.
// It reports the clockwise rotation (0, 90, 180 or 270) that makes an image
// input upright. rotation is 0 when the page cannot be judged.
func GetInputOrientation(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "CWB_KB_OR_001")
	defer rc.Close()
	logger := rc.GetLogger()

	id, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{
			Status: false, ErrorMsg: "invalid id (MID-20261202-83)",
		})
	}

	db := ApiTypes.ProjectDBHandle
	inputTable, err := resolveInputTable(db)
	if err != nil {
		logger.Error("resolve input table failed", "loc", "MID-20261202-90", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{
			Status: false, ErrorMsg: "failed to resolve table (MID-20261202-92)",
		})
	}

	var fileName, backupName, resultName *string
	q := fmt.Sprintf(`SELECT file_name, backup_filename, result_filename FROM %s WHERE id = $1`, inputTable)
	if err := db.QueryRow(q, id).Scan(&fileName, &backupName, &resultName); err != nil {
		logger.Error("query input file failed", "loc", "MID-20261202-99", "record_id", id, "err", err)
		return c.JSON(http.StatusNotFound, errorResponse{
			Status: false, ErrorMsg: "record not found (MID-20261202-01)",
		})
	}

	path := ""
	switch {
	case fileName != nil && strings.TrimSpace(*fileName) != "":
		path = pathutil.ResolveDataHomePath(*fileName)
	case backupName != nil && strings.TrimSpace(*backupName) != "":
		path = pathutil.ResolveBackupPath(*backupName)
	case resultName != nil && strings.TrimSpace(*resultName) != "":
		path = pathutil.ResolveDataHomePath(*resultName)
	}
	info, statErr := os.Stat(path)
	if path == "" || statErr != nil {
		return c.JSON(http.StatusNotFound, errorResponse{
			Status: false, ErrorMsg: "file not found (MID-20261202-17)",
		})
	}

	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".bmp", ".tif", ".tiff", ".webp":
	default:
		return c.JSON(http.StatusOK, map[string]any{"status": true, "rotation": 0})
	}

	key := orientationKey{path: path, modTime: info.ModTime().UnixNano(), size: info.Size()}
	if cached, hit := orientationCache.Load(key); hit {
		return c.JSON(http.StatusOK, map[string]any{"status": true, "rotation": cached.(int)})
	}

	rotation, _, err := detectImageRotation(c.Request().Context(), path)
	if err != nil {
		logger.Error("orientation detection failed", "loc", "MID-20261202-34", "record_id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{
			Status: false, ErrorMsg: "orientation detection failed (MID-20261202-36)",
		})
	}
	orientationCache.Store(key, rotation)
	logger.Info("image orientation detected", "record_id", id, "rotation", rotation)
	return c.JSON(http.StatusOK, map[string]any{"status": true, "rotation": rotation})
}
