package kbhandler

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

var errDriveNotConnected = errors.New("google drive not connected")

type gdriveOAuthState struct {
	userID    string
	expiresAt time.Time
}

var (
	gdriveStatesMu sync.Mutex
	gdriveStates   = map[string]gdriveOAuthState{}
)

type gdriveDocRecord struct {
	DocID      string `json:"doc_id"`
	URL        string `json:"url"`
	SourcePath string `json:"source_path,omitempty"`
	UpdatedAt  string `json:"updated_at,omitempty"`
}

func googleDriveOAuthConfig(c echo.Context) (*oauth2.Config, error) {
	clientID := strings.TrimSpace(os.Getenv("GOOGLE_OAUTH_CLIENT_ID"))
	clientSecret := strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_SECRET"))
	if clientID == "" || clientSecret == "" {
		return nil, errors.New("missing GOOGLE_OAUTH_CLIENT_ID or GOOGLE_CLIENT_SECRET")
	}
	redirectURL := strings.TrimSpace(os.Getenv("GOOGLE_DRIVE_OAUTH_REDIRECT_URL"))
	if redirectURL == "" && c != nil {
		scheme := "http"
		if c.Request().TLS != nil || strings.EqualFold(c.Request().Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		redirectURL = fmt.Sprintf("%s://%s/api/v1/google-drive/auth/callback", scheme, c.Request().Host)
	}
	return &oauth2.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		RedirectURL:  redirectURL,
		Scopes:       []string{"https://www.googleapis.com/auth/drive.file"},
		Endpoint:     google.Endpoint,
	}, nil
}

func generateOAuthState() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func saveGoogleDriveToken(ctx context.Context, db *sql.DB, userID string, tok *oauth2.Token) error {
	if db == nil {
		return errors.New("project database handle is nil")
	}
	tokenType := tok.TokenType
	if tokenType == "" {
		tokenType = "Bearer"
	}
	var expiry sql.NullTime
	if !tok.Expiry.IsZero() {
		expiry = sql.NullTime{Time: tok.Expiry, Valid: true}
	}
	_, err := db.ExecContext(ctx, `
		INSERT INTO kb.google_drive_tokens (user_id, access_token, refresh_token, token_type, expiry, updated_at)
		VALUES ($1, $2, $3, $4, $5, NOW())
		ON CONFLICT (user_id) DO UPDATE SET
			access_token = EXCLUDED.access_token,
			refresh_token = CASE WHEN EXCLUDED.refresh_token <> '' THEN EXCLUDED.refresh_token ELSE kb.google_drive_tokens.refresh_token END,
			token_type = EXCLUDED.token_type,
			expiry = EXCLUDED.expiry,
			updated_at = NOW()
	`, userID, tok.AccessToken, tok.RefreshToken, tokenType, expiry)
	return err
}

func loadGoogleDriveToken(ctx context.Context, db *sql.DB, userID string) (*oauth2.Token, error) {
	if db == nil {
		return nil, errors.New("project database handle is nil")
	}
	var accessToken, refreshToken, tokenType string
	var expiry sql.NullTime
	err := db.QueryRowContext(ctx, `
		SELECT access_token, refresh_token, token_type, expiry
		FROM kb.google_drive_tokens
		WHERE user_id = $1
	`, userID).Scan(&accessToken, &refreshToken, &tokenType, &expiry)
	if err == sql.ErrNoRows {
		return nil, errDriveNotConnected
	}
	if err != nil {
		return nil, err
	}
	tok := &oauth2.Token{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		TokenType:    tokenType,
	}
	if expiry.Valid {
		tok.Expiry = expiry.Time
	}
	return tok, nil
}

func deleteGoogleDriveToken(ctx context.Context, db *sql.DB, userID string) {
	if db == nil {
		return
	}
	_, _ = db.ExecContext(ctx, `DELETE FROM kb.google_drive_tokens WHERE user_id = $1`, userID)
}

// StartGoogleDriveAuth redirects the authenticated user to Google OAuth to grant drive.file access.
func StartGoogleDriveAuth(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261202-145")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil || user.UserId == "" {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "Please sign in (MID-20261202-50)"})
	}
	cfg, err := googleDriveOAuthConfig(c)
	if err != nil {
		logger.Error("google drive oauth config failed", "loc", "MID-20261202-54", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "Google Drive OAuth is not configured (MID-20261202-55)"})
	}
	state, err := generateOAuthState()
	if err != nil {
		logger.Error("generate oauth state failed", "loc", "MID-20261202-59", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "Failed to initiate Google Drive authorization (MID-20261202-60)"})
	}
	now := time.Now()
	gdriveStatesMu.Lock()
	for k, v := range gdriveStates {
		if now.After(v.expiresAt) {
			delete(gdriveStates, k)
		}
	}
	gdriveStates[state] = gdriveOAuthState{userID: user.UserId, expiresAt: now.Add(10 * time.Minute)}
	gdriveStatesMu.Unlock()

	c.SetCookie(&http.Cookie{
		Name:     "gdrive_oauth_state",
		Value:    state,
		Path:     "/",
		MaxAge:   600,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	authURL := cfg.AuthCodeURL(state, oauth2.AccessTypeOffline, oauth2.ApprovalForce)
	return c.Redirect(http.StatusTemporaryRedirect, authURL)
}

// GoogleDriveAuthCallback handles the OAuth callback from Google and persists the Drive token.
func GoogleDriveAuthCallback(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261202-186")
	defer rc.Close()
	logger := rc.GetLogger()

	if errParam := strings.TrimSpace(c.QueryParam("error")); errParam != "" {
		return c.HTML(http.StatusBadRequest, fmt.Sprintf(
			"<!doctype html><html><body><p>Google Drive authorization failed: %s (MID-20261202-92)</p></body></html>",
			htmlEscape(errParam),
		))
	}
	state := strings.TrimSpace(c.QueryParam("state"))
	code := strings.TrimSpace(c.QueryParam("code"))
	cookie, cookieErr := c.Cookie("gdrive_oauth_state")
	if state == "" || code == "" || cookieErr != nil || cookie.Value != state {
		return c.HTML(http.StatusBadRequest, "<!doctype html><html><body><p>Invalid Google Drive OAuth state (MID-20261202-00)</p></body></html>")
	}

	gdriveStatesMu.Lock()
	entry, ok := gdriveStates[state]
	delete(gdriveStates, state)
	gdriveStatesMu.Unlock()
	if !ok || time.Now().After(entry.expiresAt) {
		return c.HTML(http.StatusBadRequest, "<!doctype html><html><body><p>Expired Google Drive OAuth state (MID-20261202-09)</p></body></html>")
	}

	cfg, err := googleDriveOAuthConfig(c)
	if err != nil {
		logger.Error("google drive oauth config failed in callback", "loc", "MID-20261202-14", "err", err)
		return c.HTML(http.StatusInternalServerError, "<!doctype html><html><body><p>Google Drive OAuth is not configured (MID-20261202-15)</p></body></html>")
	}
	tok, err := cfg.Exchange(c.Request().Context(), code)
	if err != nil {
		logger.Error("google drive oauth exchange failed", "loc", "MID-20261202-19", "err", err)
		return c.HTML(http.StatusBadGateway, "<!doctype html><html><body><p>Failed to exchange Google Drive authorization code (MID-20261202-20)</p></body></html>")
	}
	if err := saveGoogleDriveToken(c.Request().Context(), ApiTypes.ProjectDBHandle, entry.userID, tok); err != nil {
		logger.Error("save google drive token failed", "loc", "MID-20261202-24", "user_id", entry.userID, "err", err)
		return c.HTML(http.StatusInternalServerError, "<!doctype html><html><body><p>Failed to save Google Drive token (MID-20261202-25)</p></body></html>")
	}
	logger.Info("google drive authorized", "loc", "MID-20261202-27", "user_id", entry.userID)

	return c.HTML(http.StatusOK, `<!doctype html><html><body>
<p>Google Drive connected. You can close this window.</p>
<script>
try {
  if (window.opener) {
    window.opener.postMessage({ type: 'gdrive-auth-success' }, window.location.origin);
    window.close();
  }
} catch (e) {}
</script>
</body></html>`)
}

// GetGoogleDriveAuthStatus reports whether the current user has connected Google Drive.
func GetGoogleDriveAuthStatus(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261202-243")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil || user.UserId == "" {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "Please sign in (MID-20261202-47)"})
	}
	_, err := loadGoogleDriveToken(c.Request().Context(), ApiTypes.ProjectDBHandle, user.UserId)
	if errors.Is(err, errDriveNotConnected) {
		return c.JSON(http.StatusOK, map[string]any{"status": true, "connected": false})
	}
	if err != nil {
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "Failed to check Google Drive status (MID-20261202-54)"})
	}
	return c.JSON(http.StatusOK, map[string]any{"status": true, "connected": true})
}

func htmlEscape(s string) string {
	replacer := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")
	return replacer.Replace(s)
}

func uploadDocxToGoogleDrive(ctx context.Context, client *http.Client, title, docxPath, existingDocID string) (string, string, int, error) {
	docxBytes, err := os.ReadFile(docxPath)
	if err != nil {
		return "", "", 0, err
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	metaHeader := make(textproto.MIMEHeader)
	metaHeader.Set("Content-Type", "application/json; charset=UTF-8")
	metaPart, err := writer.CreatePart(metaHeader)
	if err != nil {
		return "", "", 0, err
	}
	metaPayload := map[string]string{
		"name":     title,
		"mimeType": "application/vnd.google-apps.document",
	}
	if err := json.NewEncoder(metaPart).Encode(metaPayload); err != nil {
		return "", "", 0, err
	}

	fileHeader := make(textproto.MIMEHeader)
	fileHeader.Set("Content-Type", "application/vnd.openxmlformats-officedocument.wordprocessingml.document")
	filePart, err := writer.CreatePart(fileHeader)
	if err != nil {
		return "", "", 0, err
	}
	if _, err := filePart.Write(docxBytes); err != nil {
		return "", "", 0, err
	}
	if err := writer.Close(); err != nil {
		return "", "", 0, err
	}

	method := http.MethodPost
	endpoint := "https://www.googleapis.com/upload/drive/v3/files?uploadType=multipart&fields=id,webViewLink"
	if existingDocID != "" {
		method = http.MethodPatch
		endpoint = fmt.Sprintf("https://www.googleapis.com/upload/drive/v3/files/%s?uploadType=multipart&fields=id,webViewLink", existingDocID)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body.Bytes()))
	if err != nil {
		return "", "", 0, err
	}
	req.Header.Set("Content-Type", "multipart/related; boundary="+writer.Boundary())

	resp, err := client.Do(req)
	if err != nil {
		return "", "", 0, err
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", resp.StatusCode, fmt.Errorf("google drive upload failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}
	var parsed struct {
		ID          string `json:"id"`
		WebViewLink string `json:"webViewLink"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", "", resp.StatusCode, err
	}
	if parsed.WebViewLink == "" && parsed.ID != "" {
		parsed.WebViewLink = fmt.Sprintf("https://docs.google.com/document/d/%s/edit", parsed.ID)
	}
	return parsed.ID, parsed.WebViewLink, resp.StatusCode, nil
}

// ViewInputMarkdownGoogleDoc converts the Markdown file to .docx, uploads/converts it to a Google Doc,
// saves the .gdoc metadata file in the Markdown directory, and returns the Google Doc URL.
func ViewInputMarkdownGoogleDoc(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261202-338")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil || user.UserId == "" {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "Please sign in (MID-20261202-43)"})
	}
	id, markdownPath, stem, code, errMsg := resolveInputMarkdownPath(c, logger)
	if code != 0 {
		return c.JSON(code, errorResponse{Status: false, ErrorMsg: errMsg + " (MID-20261202-47)"})
	}

	tok, err := loadGoogleDriveToken(c.Request().Context(), ApiTypes.ProjectDBHandle, user.UserId)
	if errors.Is(err, errDriveNotConnected) {
		return c.JSON(http.StatusUnauthorized, map[string]any{
			"status":     false,
			"needs_auth": true,
			"auth_url":   "/api/v1/google-drive/auth/start",
			"error_msg":  "Google Drive authorization is required (MID-20261202-56)",
		})
	}
	if err != nil {
		logger.Error("load google drive token failed", "loc", "MID-20261202-60", "user_id", user.UserId, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "Failed to load Google Drive credentials (MID-20261202-61)"})
	}

	cfg, err := googleDriveOAuthConfig(c)
	if err != nil {
		logger.Error("google drive oauth config failed", "loc", "MID-20261202-66", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "Google Drive OAuth is not configured (MID-20261202-67)"})
	}

	ts := cfg.TokenSource(c.Request().Context(), tok)
	freshTok, err := ts.Token()
	if err != nil {
		deleteGoogleDriveToken(c.Request().Context(), ApiTypes.ProjectDBHandle, user.UserId)
		return c.JSON(http.StatusUnauthorized, map[string]any{
			"status":     false,
			"needs_auth": true,
			"auth_url":   "/api/v1/google-drive/auth/start",
			"error_msg":  "Google Drive authorization expired; please reconnect (MID-20261202-77)",
		})
	}
	if freshTok.AccessToken != tok.AccessToken {
		_ = saveGoogleDriveToken(c.Request().Context(), ApiTypes.ProjectDBHandle, user.UserId, freshTok)
	}

	stem = strings.TrimSuffix(filepath.Base(markdownPath), ".md")
	docxPath, err := ensureInputDocx(c.Request().Context(), markdownPath, stem)
	if err != nil {
		logger.Error("convert markdown to docx for gdoc failed", "loc", "MID-20261202-86", "input_id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "Failed to convert Markdown to Office Doc (MID-20261202-87)"})
	}

	dir := filepath.Dir(markdownPath)
	gdocPath := filepath.Join(dir, stem+".gdoc")
	existingDocID := ""
	if raw, err := os.ReadFile(gdocPath); err == nil {
		var rec gdriveDocRecord
		if json.Unmarshal(raw, &rec) == nil {
			existingDocID = strings.TrimSpace(rec.DocID)
		}
	}

	client := oauth2.NewClient(c.Request().Context(), oauth2.StaticTokenSource(freshTok))
	docID, docURL, statusCode, err := uploadDocxToGoogleDrive(c.Request().Context(), client, stem, docxPath, existingDocID)
	if err != nil && existingDocID != "" && statusCode == http.StatusNotFound {
		docID, docURL, statusCode, err = uploadDocxToGoogleDrive(c.Request().Context(), client, stem, docxPath, "")
	}
	if err != nil {
		if statusCode == http.StatusUnauthorized {
			deleteGoogleDriveToken(c.Request().Context(), ApiTypes.ProjectDBHandle, user.UserId)
			return c.JSON(http.StatusUnauthorized, map[string]any{
				"status":     false,
				"needs_auth": true,
				"auth_url":   "/api/v1/google-drive/auth/start",
				"error_msg":  "Google Drive authorization expired; please reconnect (MID-20261202-12)",
			})
		}
		logger.Error("upload google doc failed", "loc", "MID-20261202-15", "input_id", id, "status", statusCode, "err", err)
		return c.JSON(http.StatusBadGateway, errorResponse{Status: false, ErrorMsg: "Failed to save document to Google Drive (MID-20261202-16)"})
	}

	recBytes, err := json.MarshalIndent(gdriveDocRecord{
		DocID:      docID,
		URL:        docURL,
		SourcePath: filepath.Base(markdownPath),
		UpdatedAt:  time.Now().UTC().Format(time.RFC3339),
	}, "", "  ")
	if err == nil {
		_ = os.WriteFile(gdocPath, recBytes, 0o644)
	}
	logger.Info("saved google doc", "loc", "MID-20261202-28", "input_id", id, "doc_id", docID)
	return c.JSON(http.StatusOK, map[string]any{
		"status": true,
		"doc_id": docID,
		"url":    docURL,
	})
}
