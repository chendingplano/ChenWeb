package researchdiary

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	ontologytopics "github.com/chendingplano/deepdoc/server/api/ontology/topics"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

type errorResponse struct {
	Error string `json:"error"`
}

type createOptionRequest struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}

func resolveDB(override *sql.DB) *sql.DB {
	if override != nil {
		return override
	}
	return ApiTypes.ProjectDBHandle
}

func parseIDParam(c echo.Context) (int64, error) {
	return strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
}

var ensureCanonicalTopicFn = defaultEnsureCanonicalTopic

func defaultEnsureCanonicalTopic(ctx context.Context, db *sql.DB, tenantID, actor, label, lang string) (DiaryTopic, error) {
	store := ontologytopics.NewStore(db, docprocessing.EmbedSearchQuery)
	res, err := store.CreateTopic(ctx, ontologytopics.CreateTopicRequest{
		TenantID:      tenantID,
		Label:         label,
		Lang:          lang,
		Source:        ontologytopics.SourceManual,
		Actor:         actor,
		DirectApprove: false,
	})
	if err != nil {
		return DiaryTopic{}, err
	}
	display := strings.TrimSpace(res.Topic.DisplayLabel)
	if display == "" {
		display = label
	}
	return DiaryTopic{
		TermID: res.Topic.TermID,
		Label:  display,
		Status: res.Topic.Status,
	}, nil
}

func resolveTopicsForSave(c echo.Context, db *sql.DB, actor string, rawTopics []DiaryTopic) ([]DiaryTopic, error) {
	normalized := normalizeTopics(rawTopics)
	if len(normalized) == 0 {
		return normalized, nil
	}
	tenantID := strings.TrimSpace(c.Request().Header.Get("X-Tenant-ID"))
	if tenantID == "" {
		tenantID = ontologytopics.DefaultTenant
	}
	lang := strings.TrimSpace(c.QueryParam("lang"))
	if lang == "" {
		lang = ontologytopics.DefaultLang
	}
	out := make([]DiaryTopic, 0, len(normalized))
	for _, t := range normalized {
		if t.TermID != "" {
			out = append(out, t)
			continue
		}
		ensured, err := ensureCanonicalTopicFn(c.Request().Context(), db, tenantID, actor, t.Label, lang)
		if err != nil {
			return nil, err
		}
		out = append(out, ensured)
	}
	return normalizeTopics(out), nil
}

func authenticatedUserID(rc ApiTypes.RequestContext) string {
	user := rc.IsAuthenticated()
	if user == nil {
		return ""
	}
	if id := strings.TrimSpace(user.UserId); id != "" {
		return id
	}
	return strings.TrimSpace(user.Email)
}

func populateAuthorNames(rc ApiTypes.RequestContext, diaries []ResearchDiary) {
	names := make(map[string]string)
	for i := range diaries {
		id := diaries[i].UserID
		name, found := names[id]
		if !found {
			if user, ok := rc.GetUserInfoByUserID(id); ok && user != nil {
				name = strings.TrimSpace(user.FirstName + " " + user.LastName)
				if name == "" {
					name = strings.TrimSpace(user.UserName)
				}
				if name == "" {
					name = strings.TrimSpace(user.Email)
				}
			}
			names[id] = name
		}
		diaries[i].UserName = name
	}
}

// HandleList handles GET /api/v1/research/diaries.
func HandleList(c echo.Context) error {
	return listWithDB(c, nil)
}

func listWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261209-418")
	defer rc.Close()
	logger := rc.GetLogger()

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-81")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-81)"})
	}

	query := c.QueryParam("q")
	diaries, err := List(c.Request().Context(), db, query)
	if err != nil {
		logger.Error("failed to list research diaries", "loc", "MID-20261211-88", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to list research diaries (MID-20261211-88)"})
	}

	populateAuthorNames(rc, diaries)
	if uid := authenticatedUserID(rc); uid != "" {
		if drafts, derr := AutosavedDiaryIDs(c.Request().Context(), db, uid); derr == nil {
			for i := range diaries {
				diaries[i].HasAutosave = drafts[diaries[i].ID]
			}
		}
	}
	logger.Info("listed research diaries", "count", len(diaries))
	return c.JSON(http.StatusOK, diaries)
}

// HandleGet handles GET /api/v1/research/diaries/:id.
func HandleGet(c echo.Context) error {
	return getWithDB(c, nil)
}

func getWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261209-419")
	defer rc.Close()
	logger := rc.GetLogger()

	id, err := parseIDParam(c)
	if err != nil || id <= 0 {
		logger.Warn("invalid research diary id", "loc", "MID-20261211-09", "id", c.Param("id"))
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid diary ID (MID-20261211-09)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-15")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-15)"})
	}

	diary, err := Get(c.Request().Context(), db, id)
	if errors.Is(err, ErrNotFound) {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Research diary not found (MID-20261211-20)"})
	}
	if err != nil {
		logger.Error("failed to get research diary", "loc", "MID-20261211-24", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to load research diary (MID-20261211-24)"})
	}

	return respondWithDiary(c, rc, db, diary)
}

// respondWithDiary adds the author's name and the caller's autosave flag, then
// writes the doc.
func respondWithDiary(c echo.Context, rc ApiTypes.RequestContext, db *sql.DB, diary *ResearchDiary) error {
	authorDiary := []ResearchDiary{*diary}
	populateAuthorNames(rc, authorDiary)
	diary.UserName = authorDiary[0].UserName
	if uid := authenticatedUserID(rc); uid != "" {
		if a, aerr := GetAutosave(c.Request().Context(), db, diary.ID, uid); aerr == nil && a != nil {
			diary.HasAutosave = true
		}
	}
	return c.JSON(http.StatusOK, diary)
}

// HandleGetByDocumentID handles GET /api/v1/research/diaries/by-document-id/:documentId.
// Same access as HandleGet; used by the agent doc window (openspec send-page-and-page-actions).
func HandleGetByDocumentID(c echo.Context) error {
	return getByDocumentIDWithDB(c, nil)
}

func getByDocumentIDWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261216-238")
	defer rc.Close()
	logger := rc.GetLogger()

	documentID := strings.TrimSpace(c.Param("documentId"))
	if !IsDocumentID(documentID) {
		logger.Warn("invalid agent doc document id", "loc", "MID-20261216-22", "document_id", documentID)
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid document ID; expected YYYYMMDD-NN-<type> (MID-20261216-22)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261216-28")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261216-28)"})
	}

	diary, err := GetByDocumentID(c.Request().Context(), db, documentID)
	if errors.Is(err, ErrNotFound) {
		logger.Info("agent doc not found by document id", "loc", "MID-20261216-34", "document_id", documentID)
		return c.JSON(http.StatusNotFound, errorResponse{Error: "No agent doc " + documentID + " (MID-20261216-34)"})
	}
	if err != nil {
		logger.Error("failed to get agent doc by document id", "loc", "MID-20261216-38", "document_id", documentID, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to load agent doc (MID-20261216-38)"})
	}
	logger.Info("agent doc loaded by document id", "loc", "MID-20261216-40", "document_id", documentID, "id", diary.ID)
	return respondWithDiary(c, rc, db, diary)
}

// HandleCreate handles POST /api/v1/research/diaries.
func HandleCreate(c echo.Context) error {
	return createWithDB(c, nil, "")
}

func createWithDB(c echo.Context, dbOverride *sql.DB, userIDOverride string) error {
	rc := EchoFactory.NewFromEcho(c, "20261209-420")
	defer rc.Close()
	logger := rc.GetLogger()

	userID := strings.TrimSpace(userIDOverride)
	if userID == "" {
		userID = authenticatedUserID(rc)
	}
	if userID == "" {
		logger.Warn("unauthenticated research diary create request", "loc", "MID-20261211-49")
		return c.JSON(http.StatusUnauthorized, errorResponse{Error: "Authenticated user is required (MID-20261211-49)"})
	}

	var input DiaryInput
	if err := c.Bind(&input); err != nil {
		logger.Warn("invalid research diary create payload", "loc", "MID-20261211-55", "err", err)
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid request payload (MID-20261211-55)"})
	}
	if strings.TrimSpace(input.Title) == "" {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Title is required (MID-20261211-58)"})
	}

	input.DiaryType = normalizeDiaryType(input.DiaryType)
	if !validCodePattern.MatchString(input.DiaryType) {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid type code (MID-20261211-63)"})
	}
	input.Action = normalizeAction(input.Action)
	if !validCodePattern.MatchString(input.Action) {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid action code (MID-20261211-67)"})
	}
	input.Status = normalizeStatus(input.Status)
	if input.Status != "" && !validCodePattern.MatchString(input.Status) {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid status code (MID-20261212-01)"})
	}
	input.DocumentID = strings.TrimSpace(input.DocumentID)
	if input.DocumentID != "" && !validDocIDPattern.MatchString(input.DocumentID) {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid document ID format (MID-20261211-71)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-77")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-77)"})
	}

	if input.DocumentID == "" {
		nextID, err := NextDocumentID(c.Request().Context(), db, time.Now().Format("20060102"), input.DiaryType, 0)
		if err != nil {
			logger.Error("failed to generate next document id", "loc", "MID-20261211-84", "err", err)
			return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to generate document ID (MID-20261211-84)"})
		}
		input.DocumentID = nextID.DocumentID
	}

	if imgsDir := ImagesDir(); imgsDir != "" {
		if rewritten, ierr := ExtractAndStoreImages(input.Content, imgsDir); ierr != nil {
			logger.Error("failed to extract embedded images on create", "loc", "MID-20261211-94", "err", ierr)
			return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to store embedded images (MID-20261211-94)"})
		} else {
			input.Content = rewritten
		}
	}

	if len(input.Topics) > 0 {
		resolvedTopics, terr := resolveTopicsForSave(c, db, userID, input.Topics)
		if terr != nil {
			logger.Error("failed to resolve or propose agent doc topics on create", "loc", "MID-20261215-75", "err", terr)
			return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to resolve canonical topics (MID-20261215-75)"})
		}
		input.Topics = resolvedTopics
	}

	diary, err := Create(c.Request().Context(), db, userID, input)
	if errors.Is(err, ErrUnknownStatus) {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Unknown status (MID-20261212-02)"})
	}
	if errors.Is(err, ErrDuplicateDocumentID) {
		logger.Warn("duplicate research diary document_id", "loc", "MID-20261211-92", "document_id", input.DocumentID)
		return c.JSON(http.StatusConflict, errorResponse{Error: "Document ID already exists (MID-20261211-92)"})
	}
	if err != nil {
		logger.Error("failed to create research diary", "loc", "MID-20261211-96", "user_id", userID, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to create research diary (MID-20261211-96)"})
	}

	logger.Info("created research diary", "id", diary.ID, "document_id", diary.DocumentID, "user_id", userID)
	authorDiary := []ResearchDiary{*diary}
	populateAuthorNames(rc, authorDiary)
	diary.UserName = authorDiary[0].UserName
	_, _ = RecordVersion(c.Request().Context(), db, diary, "page", userID)
	_, _ = MirrorWrite(MirrorDir(), diary)
	return c.JSON(http.StatusCreated, diary)
}

// HandleUpdate handles PUT /api/v1/research/diaries/:id.
func HandleUpdate(c echo.Context) error {
	return updateWithDB(c, nil)
}

func updateWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261209-421")
	defer rc.Close()
	logger := rc.GetLogger()

	id, err := parseIDParam(c)
	if err != nil || id <= 0 {
		logger.Warn("invalid research diary id on update", "loc", "MID-20261211-19", "id", c.Param("id"))
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid diary ID (MID-20261211-19)"})
	}

	var input DiaryInput
	if err := c.Bind(&input); err != nil {
		logger.Warn("invalid research diary update payload", "loc", "MID-20261211-25", "err", err)
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid request payload (MID-20261211-25)"})
	}
	if strings.TrimSpace(input.Title) == "" {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Title is required (MID-20261211-28)"})
	}

	input.DiaryType = normalizeDiaryType(input.DiaryType)
	if !validCodePattern.MatchString(input.DiaryType) {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid type code (MID-20261211-33)"})
	}
	input.Action = normalizeAction(input.Action)
	if !validCodePattern.MatchString(input.Action) {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid action code (MID-20261211-37)"})
	}
	input.Status = normalizeStatus(input.Status)
	if input.Status != "" && !validCodePattern.MatchString(input.Status) {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid status code (MID-20261212-03)"})
	}
	input.DocumentID = strings.TrimSpace(input.DocumentID)
	if input.DocumentID != "" && !validDocIDPattern.MatchString(input.DocumentID) {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid document ID format (MID-20261211-41)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-47")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-47)"})
	}

	if imgsDir := ImagesDir(); imgsDir != "" {
		if rewritten, ierr := ExtractAndStoreImages(input.Content, imgsDir); ierr != nil {
			logger.Error("failed to extract embedded images on update", "loc", "MID-20261211-62", "id", id, "err", ierr)
			return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to store embedded images (MID-20261211-62)"})
		} else {
			input.Content = rewritten
		}
	}

	if len(input.Topics) > 0 {
		resolvedTopics, terr := resolveTopicsForSave(c, db, authenticatedUserID(rc), input.Topics)
		if terr != nil {
			logger.Error("failed to resolve or propose agent doc topics on update", "loc", "MID-20261215-63", "id", id, "err", terr)
			return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to resolve canonical topics (MID-20261215-63)"})
		}
		input.Topics = resolvedTopics
	}

	prev, _ := Get(c.Request().Context(), db, id)
	diary, err := Update(c.Request().Context(), db, id, input)
	if errors.Is(err, ErrNotFound) {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Research diary not found (MID-20261211-52)"})
	}
	if errors.Is(err, ErrUnknownStatus) {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Unknown status (MID-20261212-04)"})
	}
	if errors.Is(err, ErrDuplicateDocumentID) {
		logger.Warn("duplicate research diary document_id on update", "loc", "MID-20261211-56", "id", id, "document_id", input.DocumentID)
		return c.JSON(http.StatusConflict, errorResponse{Error: "Document ID already exists (MID-20261211-56)"})
	}
	if err != nil {
		logger.Error("failed to update research diary", "loc", "MID-20261211-60", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to update research diary (MID-20261211-60)"})
	}

	userID := authenticatedUserID(rc)
	if userID != "" {
		_ = DeleteAutosave(c.Request().Context(), db, diary.ID, userID)
	}
	authorDiary := []ResearchDiary{*diary}
	populateAuthorNames(rc, authorDiary)
	diary.UserName = authorDiary[0].UserName
	_, _ = RecordVersion(c.Request().Context(), db, diary, "page", userID)
	dir := MirrorDir()
	if prev != nil && RelPath(prev) != RelPath(diary) {
		MirrorDelete(dir, prev)
	}
	_, _ = MirrorWrite(dir, diary)
	logger.Info("updated research diary", "id", diary.ID, "document_id", diary.DocumentID)
	return c.JSON(http.StatusOK, diary)
}

// HandleDelete handles DELETE /api/v1/research/diaries/:id.
func HandleDelete(c echo.Context) error {
	return deleteWithDB(c, nil)
}

func deleteWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261209-422")
	defer rc.Close()
	logger := rc.GetLogger()

	id, err := parseIDParam(c)
	if err != nil || id <= 0 {
		logger.Warn("invalid research diary id on delete", "loc", "MID-20261211-83", "id", c.Param("id"))
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid diary ID (MID-20261211-83)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-89")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-89)"})
	}

	prev, _ := Get(c.Request().Context(), db, id)
	err = Delete(c.Request().Context(), db, id)
	if errors.Is(err, ErrNotFound) {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Research diary not found (MID-20261211-94)"})
	}
	if err != nil {
		logger.Error("failed to delete research diary", "loc", "MID-20261211-98", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to delete research diary (MID-20261211-98)"})
	}

	if prev != nil {
		MirrorDelete(MirrorDir(), prev)
	}
	logger.Info("deleted research diary", "id", id)
	return c.JSON(http.StatusOK, map[string]bool{"deleted": true})
}

// HandleListTypes handles GET /api/v1/research/diaries/types.
func HandleListTypes(c echo.Context) error {
	return listTypesWithDB(c, nil)
}

func listTypesWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-430")
	defer rc.Close()
	logger := rc.GetLogger()

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-18")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-18)"})
	}

	types, err := ListTypes(c.Request().Context(), db)
	if err != nil {
		logger.Error("failed to list diary types", "loc", "MID-20261211-24", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to list diary types (MID-20261211-24)"})
	}

	return c.JSON(http.StatusOK, types)
}

// HandleCreateType handles POST /api/v1/research/diaries/types.
func HandleCreateType(c echo.Context) error {
	return createTypeWithDB(c, nil)
}

func createTypeWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-431")
	defer rc.Close()
	logger := rc.GetLogger()

	var req createOptionRequest
	if err := c.Bind(&req); err != nil {
		logger.Warn("invalid create diary type payload", "loc", "MID-20261211-43", "err", err)
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid request payload (MID-20261211-43)"})
	}

	label := strings.TrimSpace(req.Label)
	code := NormalizeCode(req.Code)
	if code == "" && label != "" {
		code = NormalizeCode(label)
	}
	if label == "" {
		label = code
	}
	if !validCodePattern.MatchString(code) {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Type code must use lowercase letters, digits, hyphens, or underscores (MID-20261211-55)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-61")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-61)"})
	}

	opt, err := CreateType(c.Request().Context(), db, code, label)
	if errors.Is(err, ErrDuplicateOption) {
		return c.JSON(http.StatusConflict, errorResponse{Error: "Type code already exists (MID-20261211-66)"})
	}
	if err != nil {
		logger.Error("failed to create diary type", "loc", "MID-20261211-70", "code", code, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to create diary type (MID-20261211-70)"})
	}

	logger.Info("created diary type", "code", opt.Code, "label", opt.Label)
	return c.JSON(http.StatusCreated, opt)
}

// HandleListActions handles GET /api/v1/research/diaries/actions.
func HandleListActions(c echo.Context) error {
	return listActionsWithDB(c, nil)
}

func listActionsWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-432")
	defer rc.Close()
	logger := rc.GetLogger()

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-90")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-90)"})
	}

	actions, err := ListActions(c.Request().Context(), db)
	if err != nil {
		logger.Error("failed to list diary actions", "loc", "MID-20261211-96", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to list diary actions (MID-20261211-96)"})
	}

	return c.JSON(http.StatusOK, actions)
}

// HandleCreateAction handles POST /api/v1/research/diaries/actions.
func HandleCreateAction(c echo.Context) error {
	return createActionWithDB(c, nil)
}

func createActionWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-433")
	defer rc.Close()
	logger := rc.GetLogger()

	var req createOptionRequest
	if err := c.Bind(&req); err != nil {
		logger.Warn("invalid create diary action payload", "loc", "MID-20261211-15", "err", err)
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid request payload (MID-20261211-15)"})
	}

	label := strings.TrimSpace(req.Label)
	code := NormalizeCode(req.Code)
	if code == "" && label != "" {
		code = NormalizeCode(label)
	}
	if label == "" {
		label = code
	}
	if !validCodePattern.MatchString(code) {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Action code must use lowercase letters, digits, hyphens, or underscores (MID-20261211-27)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-33")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-33)"})
	}

	opt, err := CreateAction(c.Request().Context(), db, code, label)
	if errors.Is(err, ErrDuplicateOption) {
		return c.JSON(http.StatusConflict, errorResponse{Error: "Action code already exists (MID-20261211-38)"})
	}
	if err != nil {
		logger.Error("failed to create diary action", "loc", "MID-20261211-42", "code", code, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to create diary action (MID-20261211-42)"})
	}

	logger.Info("created diary action", "code", opt.Code, "label", opt.Label)
	return c.JSON(http.StatusCreated, opt)
}

// HandleNextDocumentID handles GET /api/v1/research/diaries/next-doc-id.
func HandleNextDocumentID(c echo.Context) error {
	return nextDocumentIDWithDB(c, nil)
}

func nextDocumentIDWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-434")
	defer rc.Close()
	logger := rc.GetLogger()

	dateStr := strings.TrimSpace(c.QueryParam("date"))
	if dateStr == "" {
		dateStr = time.Now().Format("20060102")
	}
	if !validDatePattern.MatchString(dateStr) {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Date must be in YYYYMMDD format (MID-20261211-64)"})
	}

	typeCode := normalizeDiaryType(c.QueryParam("type_code"))
	if !validCodePattern.MatchString(typeCode) {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid type code (MID-20261211-69)"})
	}

	var excludeID int64
	if rawExclude := strings.TrimSpace(c.QueryParam("exclude_id")); rawExclude != "" {
		parsed, err := strconv.ParseInt(rawExclude, 10, 64)
		if err != nil || parsed < 0 {
			return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid exclude_id (MID-20261211-76)"})
		}
		excludeID = parsed
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-84")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-84)"})
	}

	res, err := NextDocumentID(c.Request().Context(), db, dateStr, typeCode, excludeID)
	if err != nil {
		logger.Error("failed to compute next document id", "loc", "MID-20261211-90", "date", dateStr, "type_code", typeCode, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to compute next document ID (MID-20261211-90)"})
	}

	return c.JSON(http.StatusOK, res)
}
