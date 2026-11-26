package harnesssessions

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/chendingplano/deepdoc/server/api/harnessfrontend"
	"github.com/labstack/echo/v4"
)

var (
	harnessPattern   = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
	sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:@-]{1,200}$`)
)

// Handler serves the Harness Sessions page. Every route is admin-only: the
// index holds conversation text, including what was sent to third-party
// providers and anything pasted into a conversation.
type Handler struct {
	db            func() *sql.DB
	syncer        *Syncer
	retentionDays int
}

func NewHandler(db func() *sql.DB, syncer *Syncer, retentionDays int) *Handler {
	return &Handler{db: db, syncer: syncer, retentionDays: retentionDays}
}

func RegisterRoutes(group *echo.Group, h *Handler) {
	group.GET("", h.List)
	group.GET("/status", h.Status)
	group.POST("/sync", h.Sync)
	group.GET("/:harness/:sessionId", h.Detail)
	group.DELETE("/:harness/:sessionId", h.Delete)
}

// SessionRow is one session of the list, with the matching text when searched.
type SessionRow struct {
	Harness      string        `json:"harness"`
	SessionID    string        `json:"session_id"`
	Title        string        `json:"title"`
	FirstPrompt  string        `json:"first_prompt"`
	Provider     string        `json:"provider"`
	Model        string        `json:"model"`
	Directory    string        `json:"directory"`
	Turns        int           `json:"turns"`
	MessageCount int           `json:"message_count"`
	Updated      int64         `json:"updated"`   // milliseconds since the epoch
	SyncedAt     int64         `json:"synced_at"` // 0 when the row predates the index
	Truncated    bool          `json:"truncated"`
	Snippet      []SnippetPart `json:"snippet,omitempty"`
	MessageIndex *int          `json:"message_index,omitempty"`
}

func bad(c echo.Context, message string) error {
	return c.JSON(http.StatusBadRequest, map[string]string{"error": message})
}

// parseDay reads a YYYY-MM-DD date as the start of that day in UTC.
func parseDay(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	return time.Parse("2006-01-02", value)
}

func (h *Handler) List(c echo.Context) error {
	rc, ok := harnessfrontend.AdminOnly(c, "20261126-741")
	if !ok {
		return nil
	}
	defer rc.Close()
	db := h.db()
	if db == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "database unavailable"})
	}
	q := c.QueryParams()
	p := ListParams{Harness: q.Get("harness"), Provider: q.Get("provider"), Model: q.Get("model"), Directory: q.Get("directory"), Query: q.Get("q")}
	if p.Harness != "" && !harnessPattern.MatchString(p.Harness) {
		return bad(c, "invalid harness")
	}
	var err error
	if p.From, err = parseDay(q.Get("from")); err != nil {
		return bad(c, "invalid from date, use YYYY-MM-DD")
	}
	if to, err := parseDay(q.Get("to")); err != nil {
		return bad(c, "invalid to date, use YYYY-MM-DD")
	} else if !to.IsZero() {
		p.To = to.AddDate(0, 0, 1) // the whole last day
	}
	p.Limit, _ = strconv.Atoi(q.Get("limit"))
	p.Offset, _ = strconv.Atoi(q.Get("offset"))

	statement, args := buildList(p)
	rows, err := db.QueryContext(c.Request().Context(), statement, args...)
	if err != nil {
		rc.GetLogger().Error("harness sessions list failed", "error", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "search failed"})
	}
	defer rows.Close()
	sessions := []SessionRow{}
	total := 0
	for rows.Next() {
		var r SessionRow
		var snippet string
		var index int
		if err := rows.Scan(&r.Harness, &r.SessionID, &r.Title, &r.FirstPrompt, &r.Provider, &r.Model, &r.Directory,
			&r.Turns, &r.MessageCount, &r.Updated, &r.SyncedAt, &r.Truncated, &total, &snippet, &index); err != nil {
			return c.JSON(http.StatusInternalServerError, map[string]string{"error": "search failed"})
		}
		if r.Provider == "" {
			r.Provider = ProviderUnknown
		}
		if snippet != "" {
			r.Snippet = snippetParts(snippet)
		}
		if index >= 0 && snippet != "" {
			r.MessageIndex = &index
		}
		sessions = append(sessions, r)
	}
	if err := rows.Err(); err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "search failed"})
	}
	return c.JSON(http.StatusOK, map[string]any{"sessions": sessions, "total": total})
}

type messageOut struct {
	Index   int             `json:"index"`
	Role    string          `json:"role"`
	Message json.RawMessage `json:"message"`
}

func (h *Handler) Detail(c echo.Context) error {
	rc, ok := harnessfrontend.AdminOnly(c, "20261126-742")
	if !ok {
		return nil
	}
	defer rc.Close()
	harness, id := c.Param("harness"), c.Param("sessionId")
	if !harnessPattern.MatchString(harness) || !sessionIDPattern.MatchString(id) {
		return bad(c, "invalid session")
	}
	db := h.db()
	if db == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "database unavailable"})
	}
	ctx := c.Request().Context()
	var r SessionRow
	err := db.QueryRowContext(ctx, `
		SELECT harness_name, session_id, title, first_prompt, provider, model_name, directory, turns, message_count,
		       (EXTRACT(EPOCH FROM COALESCE(source_updated, updated)) * 1000)::bigint,
		       COALESCE((EXTRACT(EPOCH FROM synced_at) * 1000)::bigint, 0), truncated
		FROM kb.harness_sessions WHERE harness_name = $1 AND session_id = $2`, harness, id).
		Scan(&r.Harness, &r.SessionID, &r.Title, &r.FirstPrompt, &r.Provider, &r.Model, &r.Directory, &r.Turns, &r.MessageCount, &r.Updated, &r.SyncedAt, &r.Truncated)
	if errors.Is(err, sql.ErrNoRows) {
		return c.JSON(http.StatusNotFound, map[string]string{"error": "session not in the index"})
	}
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "read failed"})
	}
	if r.Provider == "" {
		r.Provider = ProviderUnknown
	}
	rows, err := db.QueryContext(ctx, `
		SELECT message_index, role, message_json FROM kb.harness_messages
		WHERE harness_name = $1 AND session_id = $2 ORDER BY message_index`, harness, id)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "read failed"})
	}
	defer rows.Close()
	messages := []messageOut{}
	for rows.Next() {
		var m messageOut
		var raw []byte
		if err := rows.Scan(&m.Index, &m.Role, &raw); err != nil {
			return c.JSON(http.StatusInternalServerError, map[string]string{"error": "read failed"})
		}
		m.Message = json.RawMessage(raw)
		messages = append(messages, m)
	}
	if err := rows.Err(); err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "read failed"})
	}
	return c.JSON(http.StatusOK, map[string]any{"session": r, "messages": messages})
}

// Delete removes a session from the index only. The harness keeps it, and a
// later sync may add it back.
func (h *Handler) Delete(c echo.Context) error {
	rc, ok := harnessfrontend.AdminOnly(c, "20261126-743")
	if !ok {
		return nil
	}
	defer rc.Close()
	harness, id := c.Param("harness"), c.Param("sessionId")
	if !harnessPattern.MatchString(harness) || !sessionIDPattern.MatchString(id) {
		return bad(c, "invalid session")
	}
	db := h.db()
	if db == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "database unavailable"})
	}
	result, err := db.ExecContext(c.Request().Context(), `DELETE FROM kb.harness_sessions WHERE harness_name = $1 AND session_id = $2`, harness, id)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "delete failed"})
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return c.JSON(http.StatusNotFound, map[string]string{"error": "session not in the index"})
	}
	rc.GetLogger().Info("harness session deleted from the index", "harness", harness, "session_id", id)
	return c.JSON(http.StatusOK, map[string]string{"status": "deleted_from_index"})
}

type harnessStatusOut struct {
	HarnessStatus
	Sessions       int   `json:"sessions"`
	LastSyncedAtMS int64 `json:"last_synced_at_ms,omitempty"`
}

// Status reports, per harness, how many sessions are indexed and how the last
// syncs went. Harnesses that only have old rows (Chad) are included.
func (h *Handler) Status(c echo.Context) error {
	rc, ok := harnessfrontend.AdminOnly(c, "20261126-744")
	if !ok {
		return nil
	}
	defer rc.Close()
	db := h.db()
	if db == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "database unavailable"})
	}
	rows, err := db.QueryContext(c.Request().Context(), `
		SELECT harness_name, COUNT(*), COALESCE((EXTRACT(EPOCH FROM MAX(synced_at)) * 1000)::bigint, 0)
		FROM kb.harness_sessions GROUP BY harness_name ORDER BY harness_name`)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "status failed"})
	}
	defer rows.Close()
	counts := map[string]harnessStatusOut{}
	for rows.Next() {
		var name string
		var out harnessStatusOut
		if err := rows.Scan(&name, &out.Sessions, &out.LastSyncedAtMS); err != nil {
			return c.JSON(http.StatusInternalServerError, map[string]string{"error": "status failed"})
		}
		counts[name] = out
	}
	if err := rows.Err(); err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "status failed"})
	}
	var harnesses []harnessStatusOut
	seen := map[string]bool{}
	for _, st := range h.syncer.Status() {
		out := counts[st.Harness]
		out.HarnessStatus = st
		harnesses = append(harnesses, out)
		seen[st.Harness] = true
	}
	for name, out := range counts {
		if !seen[name] {
			out.Harness = name
			harnesses = append(harnesses, out)
		}
	}
	providers, err := h.distinct(c.Request().Context(), db, "provider")
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "status failed"})
	}
	models, err := h.distinct(c.Request().Context(), db, "model_name")
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "status failed"})
	}
	return c.JSON(http.StatusOK, map[string]any{"harnesses": harnesses, "retention_days": h.retentionDays, "providers": providers, "models": models})
}

// distinct lists the values of one column of the index, for the page's filters.
// The column name is a constant of this package, never request input.
func (h *Handler) distinct(ctx context.Context, db *sql.DB, column string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT `+column+` FROM kb.harness_sessions WHERE `+column+` <> '' ORDER BY 1 LIMIT 300`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []string{}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		values = append(values, v)
	}
	return values, rows.Err()
}

// Sync starts a sync of one harness or all of them and returns at once; the
// page polls Status.
func (h *Handler) Sync(c echo.Context) error {
	rc, ok := harnessfrontend.AdminOnly(c, "20261126-745")
	if !ok {
		return nil
	}
	defer rc.Close()
	var body struct {
		Harness string `json:"harness"`
	}
	if c.Request().ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, 4096)).Decode(&body); err != nil {
			return bad(c, "invalid request")
		}
	}
	names := map[string]bool{}
	for _, st := range h.syncer.Status() {
		names[st.Harness] = true
		if body.Harness == st.Harness && st.Running {
			return c.JSON(http.StatusConflict, map[string]string{"error": "a sync of this harness is already running"})
		}
	}
	if body.Harness != "" && !names[body.Harness] {
		return c.JSON(http.StatusNotFound, map[string]string{"error": "harness is not configured"})
	}
	rc.GetLogger().Info("harness sessions sync requested", "harness", body.Harness)
	go func(harness string) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		if harness == "" {
			h.syncer.SyncAll(ctx)
		} else {
			_ = h.syncer.SyncHarness(ctx, harness)
		}
	}(body.Harness)
	return c.JSON(http.StatusAccepted, map[string]string{"status": "started"})
}
