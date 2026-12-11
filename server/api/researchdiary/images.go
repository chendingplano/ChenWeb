package researchdiary

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

const (
	maxAgentDocImageBytes = 20 << 20 // 20 MiB
	imageURLPrefix        = "/api/v1/research/diaries/images/"
)

var (
	// ErrImagesDirUnset is returned when neither AGENT_DOC_IMAGES_DIR nor AGENT_DOC_IMAGE_DIR is set.
	ErrImagesDirUnset = errors.New("AGENT_DOC_IMAGES_DIR is not set")
	// ErrUnsupportedImageType is returned for disallowed image MIME types.
	ErrUnsupportedImageType = errors.New("unsupported image type")
	// ErrImageTooLarge is returned when an uploaded or embedded image exceeds maxAgentDocImageBytes.
	ErrImageTooLarge = errors.New("image exceeds maximum allowed size")

	dataImageURIRe = regexp.MustCompile(`data:image/(png|jpe?g|gif|webp|avif);base64,([A-Za-z0-9+/=\r\n]+)`)
	safeFilenameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
)

// ImagesDir returns the directory configured to store images referenced by agent docs.
// It checks AGENT_DOC_IMAGES_DIR first, falling back to AGENT_DOC_IMAGE_DIR. No path is hard-coded.
func ImagesDir() string {
	if dir := strings.TrimSpace(os.Getenv("AGENT_DOC_IMAGES_DIR")); dir != "" {
		return dir
	}
	return strings.TrimSpace(os.Getenv("AGENT_DOC_IMAGE_DIR"))
}

func extForImageMIME(mimeType string) (string, bool) {
	mt := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	switch mt {
	case "image/png", "png":
		return ".png", true
	case "image/jpeg", "image/jpg", "jpeg", "jpg":
		return ".jpg", true
	case "image/gif", "gif":
		return ".gif", true
	case "image/webp", "webp":
		return ".webp", true
	case "image/avif", "avif":
		return ".avif", true
	default:
		return "", false
	}
}

// SaveImageBytes stores raw image bytes in imagesDir using a content-addressed filename and
// returns the filename, API URL reference, and full disk path.
func SaveImageBytes(imagesDir string, data []byte, mimeType string) (filename, urlPath, diskPath string, err error) {
	imagesDir = strings.TrimSpace(imagesDir)
	if imagesDir == "" {
		return "", "", "", ErrImagesDirUnset
	}
	if len(data) == 0 {
		return "", "", "", errors.New("empty image data")
	}
	if len(data) > maxAgentDocImageBytes {
		return "", "", "", ErrImageTooLarge
	}
	ext, ok := extForImageMIME(mimeType)
	if !ok {
		// Fall back to sniffing the content type from bytes.
		ext, ok = extForImageMIME(http.DetectContentType(data))
		if !ok {
			return "", "", "", ErrUnsupportedImageType
		}
	}
	if err := os.MkdirAll(imagesDir, 0o755); err != nil {
		return "", "", "", err
	}

	sum := sha256.Sum256(data)
	filename = hex.EncodeToString(sum[:12]) + ext
	diskPath = filepath.Join(imagesDir, filename)
	urlPath = imageURLPrefix + filename

	if _, statErr := os.Stat(diskPath); statErr == nil {
		return filename, urlPath, diskPath, nil
	}

	tmp, err := os.CreateTemp(imagesDir, ".agent-doc-img-*")
	if err != nil {
		return "", "", "", err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", "", "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", "", "", err
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		_ = os.Remove(tmpPath)
		return "", "", "", err
	}
	if err := os.Rename(tmpPath, diskPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", "", "", err
	}
	return filename, urlPath, diskPath, nil
}

// ExtractAndStoreImages finds embedded base64 data:image/... URIs in content, writes each image
// to imagesDir, and rewrites the URI to reference /api/v1/research/diaries/images/<filename>.
// If imagesDir is empty or no embedded images exist, content is returned unchanged.
func ExtractAndStoreImages(content, imagesDir string) (string, error) {
	if content == "" || !strings.Contains(content, "data:image/") {
		return content, nil
	}
	imagesDir = strings.TrimSpace(imagesDir)
	if imagesDir == "" {
		return content, nil
	}
	var firstErr error
	rewritten := dataImageURIRe.ReplaceAllStringFunc(content, func(match string) string {
		if firstErr != nil {
			return match
		}
		sub := dataImageURIRe.FindStringSubmatch(match)
		if len(sub) != 3 {
			return match
		}
		subtype := sub[1]
		b64 := strings.NewReplacer("\r", "", "\n", "").Replace(sub[2])
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			raw, err = base64.RawStdEncoding.DecodeString(b64)
			if err != nil {
				return match
			}
		}
		_, urlPath, _, err := SaveImageBytes(imagesDir, raw, subtype)
		if err != nil {
			firstErr = err
			return match
		}
		return urlPath
	})
	if firstErr != nil {
		return content, firstErr
	}
	return rewritten, nil
}

// HandleUploadImage handles POST /api/v1/research/diaries/images.
func HandleUploadImage(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-801")
	defer rc.Close()
	logger := rc.GetLogger()

	if authenticatedUserID(rc) == "" {
		return c.JSON(http.StatusUnauthorized, errorResponse{Error: "Authenticated user is required (MID-20261211-64)"})
	}

	imagesDir := ImagesDir()
	if imagesDir == "" {
		logger.Warn("agent doc images directory not configured", "loc", "MID-20261211-69")
		return c.JSON(http.StatusServiceUnavailable, errorResponse{Error: "AGENT_DOC_IMAGES_DIR is not set (MID-20261211-69)"})
	}

	fh, err := c.FormFile("file")
	if err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Image file is required (MID-20261211-75)"})
	}
	if fh.Size > maxAgentDocImageBytes {
		return c.JSON(http.StatusRequestEntityTooLarge, errorResponse{Error: "Image exceeds 20 MB limit (MID-20261211-78)"})
	}
	f, err := fh.Open()
	if err != nil {
		logger.Error("failed to open uploaded agent doc image", "loc", "MID-20261211-82", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to read uploaded image (MID-20261211-82)"})
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxAgentDocImageBytes+1))
	if err != nil {
		logger.Error("failed to read uploaded agent doc image", "loc", "MID-20261211-89", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to read uploaded image (MID-20261211-89)"})
	}
	if len(data) > maxAgentDocImageBytes {
		return c.JSON(http.StatusRequestEntityTooLarge, errorResponse{Error: "Image exceeds 20 MB limit (MID-20261211-93)"})
	}

	mimeType := fh.Header.Get("Content-Type")
	filename, urlPath, diskPath, err := SaveImageBytes(imagesDir, data, mimeType)
	if errors.Is(err, ErrUnsupportedImageType) {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Unsupported image type (MID-20261211-99)"})
	}
	if err != nil {
		logger.Error("failed to store agent doc image", "loc", "MID-20261211-02", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to store image (MID-20261211-02)"})
	}

	logger.Info("stored agent doc image", "filename", filename, "bytes", len(data))
	return c.JSON(http.StatusCreated, map[string]string{
		"filename": filename,
		"url":      urlPath,
		"path":     diskPath,
	})
}

// HandleServeImage handles GET /api/v1/research/diaries/images/:filename.
func HandleServeImage(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-802")
	defer rc.Close()
	logger := rc.GetLogger()

	filename := strings.TrimSpace(c.Param("filename"))
	if !safeFilenameRe.MatchString(filename) || strings.Contains(filename, "..") {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid image filename (MID-20261211-21)"})
	}

	imagesDir := ImagesDir()
	if imagesDir == "" {
		return c.JSON(http.StatusServiceUnavailable, errorResponse{Error: "AGENT_DOC_IMAGES_DIR is not set (MID-20261211-26)"})
	}

	diskPath := filepath.Join(imagesDir, filename)
	absDir, err := filepath.Abs(imagesDir)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to resolve image directory (MID-20261211-32)"})
	}
	absFile, err := filepath.Abs(diskPath)
	if err != nil || !strings.HasPrefix(absFile, absDir+string(filepath.Separator)) {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid image path (MID-20261211-36)"})
	}

	f, err := os.Open(absFile)
	if errors.Is(err, os.ErrNotExist) {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Image not found (MID-20261211-41)"})
	}
	if err != nil {
		logger.Error("failed to open agent doc image", "loc", "MID-20261211-44", "filename", filename, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to read image (MID-20261211-44)"})
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Image not found (MID-20261211-51)"})
	}

	ct := mime.TypeByExtension(strings.ToLower(filepath.Ext(filename)))
	if ct == "" {
		ct = "application/octet-stream"
	}
	h := c.Response().Header()
	h.Set("Content-Type", ct)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(c.Response(), c.Request(), filename, info.ModTime(), f)
	return nil
}
