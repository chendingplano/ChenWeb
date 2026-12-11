package kbhandler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	ontologytopics "github.com/chendingplano/deepdoc/server/api/ontology/topics"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

var newOntologyKeywordStore = func() *ontologytopics.Store {
	return ontologytopics.NewKeywordStore(ApiTypes.ProjectDBHandle, docprocessing.EmbedSearchQuery)
}

// ListOntologyKeywords handles GET /api/v1/kb/ontology/keywords.
func ListOntologyKeywords(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-601")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-28)"})
	}

	limit, _ := strconv.Atoi(c.QueryParam("limit"))
	offset, _ := strconv.Atoi(c.QueryParam("offset"))
	var hasCandidates *bool
	if raw := strings.TrimSpace(c.QueryParam("has_candidates")); raw != "" {
		b := strings.EqualFold(raw, "true") || raw == "1"
		hasCandidates = &b
	}

	store := newOntologyKeywordStore()
	items, total, err := store.ListTopics(ontologyRequestContext(c, user), ontologytopics.ListTopicsFilter{
		TenantID:      resolveTopicTenantID(c, ""),
		Status:        strings.TrimSpace(c.QueryParam("status")),
		Source:        strings.TrimSpace(c.QueryParam("source")),
		Search:        strings.TrimSpace(c.QueryParam("search")),
		HasCandidates: hasCandidates,
		SortBy:        strings.TrimSpace(c.QueryParam("sort_by")),
		PreferredLang: strings.TrimSpace(c.QueryParam("lang")),
		Limit:         limit,
		Offset:        offset,
	})
	if err != nil {
		logger.Error("list canonical keywords failed", "loc", "MID-20261211-52", "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to list canonical keywords (MID-20261211-53)"})
	}
	if items == nil {
		items = []ontologytopics.Topic{}
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status":     true,
		"results":    items,
		"total":      total,
		"is_curator": isTopicCurator(user),
		"tenant_id":  resolveTopicTenantID(c, ""),
	})
}

// ResolveOntologyKeyword handles POST /api/v1/kb/ontology/keywords/resolve.
func ResolveOntologyKeyword(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-602")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-74)"})
	}

	var req ontologytopics.ResolveRequest
	if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid resolve keyword request body (MID-20261211-79)"})
	}
	req.TenantID = resolveTopicTenantID(c, req.TenantID)

	store := newOntologyKeywordStore()
	res, err := store.ResolveInteractive(ontologyRequestContext(c, user), req)
	if err != nil {
		logger.Error("resolve canonical keyword failed", "loc", "MID-20261211-86", "query", req.Query, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to resolve canonical keyword (MID-20261211-87)"})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status": true,
		"result": res,
	})
}

// PickOntologyKeywordCandidate handles POST /api/v1/kb/ontology/keywords/pick.
func PickOntologyKeywordCandidate(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-603")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-02)"})
	}

	var req ontologytopics.PickCandidateRequest
	if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid pick keyword request body (MID-20261211-07)"})
	}
	req.TenantID = resolveTopicTenantID(c, req.TenantID)
	req.Actor = topicActorName(user)

	store := newOntologyKeywordStore()
	res, err := store.PickCandidate(ontologyRequestContext(c, user), req)
	if err != nil {
		if errors.Is(err, ontologytopics.ErrTopicNotFound) {
			return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "canonical keyword not found (MID-20261211-16)"})
		}
		if errors.Is(err, ontologytopics.ErrInvalidInput) || errors.Is(err, ontologytopics.ErrIllegalTransition) {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
		}
		logger.Error("pick canonical keyword candidate failed", "loc", "MID-20261211-21", "term_id", req.TermID, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to pick canonical keyword candidate (MID-20261211-22)"})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status":      true,
		"keyword":     res.Topic,
		"alias_added": res.AliasAdded,
	})
}

// CreateOntologyKeyword handles POST /api/v1/kb/ontology/keywords.
func CreateOntologyKeyword(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-604")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-38)"})
	}

	var req ontologytopics.CreateTopicRequest
	if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid create keyword request body (MID-20261211-43)"})
	}
	if req.DirectApprove && !isTopicCurator(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "curator privileges required to create directly as approved (MID-20261211-46)"})
	}
	req.TenantID = resolveTopicTenantID(c, req.TenantID)
	req.Actor = topicActorName(user)
	if strings.TrimSpace(req.Source) == "" {
		req.Source = ontologytopics.SourceManual
	}

	store := newOntologyKeywordStore()
	res, err := store.CreateTopic(ontologyRequestContext(c, user), req)
	if err != nil {
		if errors.Is(err, ontologytopics.ErrInvalidInput) {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
		}
		logger.Error("create canonical keyword failed", "loc", "MID-20261211-60", "label", req.Label, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to create canonical keyword (MID-20261211-61)"})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status":  true,
		"keyword": res.Topic,
		"created": res.Created,
	})
}

// GetOntologyKeyword handles GET /api/v1/kb/ontology/keywords/:term_id.
func GetOntologyKeyword(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-605")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-77)"})
	}

	termID := decodedTermIDParam(c)
	if termID == "" {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "term_id is required (MID-20261211-82)"})
	}

	store := newOntologyKeywordStore()
	kw, err := store.GetTopic(ontologyRequestContext(c, user), resolveTopicTenantID(c, ""), termID, c.QueryParam("lang"))
	if err != nil {
		if errors.Is(err, ontologytopics.ErrTopicNotFound) {
			return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "canonical keyword not found (MID-20261211-89)"})
		}
		logger.Error("get canonical keyword failed", "loc", "MID-20261211-91", "term_id", termID, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to load canonical keyword (MID-20261211-92)"})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status":     true,
		"keyword":    kw,
		"is_curator": isTopicCurator(user),
	})
}

// UpdateOntologyKeyword handles PUT /api/v1/kb/ontology/keywords/:term_id.
func UpdateOntologyKeyword(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-606")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-08)"})
	}

	termID := decodedTermIDParam(c)
	var req ontologytopics.UpdateTopicRequest
	if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid update keyword request body (MID-20261211-14)"})
	}
	req.TenantID = resolveTopicTenantID(c, req.TenantID)
	req.TermID = termID
	req.Actor = topicActorName(user)

	ctx := ontologyRequestContext(c, user)
	store := newOntologyKeywordStore()
	cur, err := store.GetTopic(ctx, req.TenantID, termID, "")
	if err != nil {
		if errors.Is(err, ontologytopics.ErrTopicNotFound) {
			return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "canonical keyword not found (MID-20261211-24)"})
		}
		logger.Error("load keyword before update failed", "loc", "MID-20261211-26", "term_id", termID, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to load canonical keyword (MID-20261211-27)"})
	}
	if cur.Status == ontologytopics.StatusApproved && !isTopicCurator(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "curator privileges required to edit approved keywords (MID-20261211-30)"})
	}

	updated, err := store.UpdateTopic(ctx, req)
	if err != nil {
		if errors.Is(err, ontologytopics.ErrDuplicatePrefLabel) || errors.Is(err, ontologytopics.ErrIllegalTransition) {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
		}
		logger.Error("update canonical keyword failed", "loc", "MID-20261211-38", "term_id", termID, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to update canonical keyword (MID-20261211-39)"})
	}
	return c.JSON(http.StatusOK, map[string]any{"status": true, "keyword": updated})
}

// ApproveOntologyKeyword handles POST /api/v1/kb/ontology/keywords/:term_id/approve.
func ApproveOntologyKeyword(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-607")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-51)"})
	}
	if !isTopicCurator(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "curator privileges required to approve keywords (MID-20261211-54)"})
	}

	termID := decodedTermIDParam(c)
	var req ontologytopics.ApproveTopicRequest
	if c.Request().ContentLength > 0 {
		if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid approve keyword request body (MID-20261211-61)"})
		}
	}
	req.TenantID = resolveTopicTenantID(c, req.TenantID)
	req.TermID = termID
	req.Actor = topicActorName(user)

	store := newOntologyKeywordStore()
	updated, err := store.ApproveTopic(ontologyRequestContext(c, user), req)
	if err != nil {
		if errors.Is(err, ontologytopics.ErrTopicNotFound) {
			return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "canonical keyword not found (MID-20261211-72)"})
		}
		if errors.Is(err, ontologytopics.ErrDuplicatePrefLabel) || errors.Is(err, ontologytopics.ErrIllegalTransition) {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
		}
		logger.Error("approve canonical keyword failed", "loc", "MID-20261211-77", "term_id", termID, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to approve canonical keyword (MID-20261211-78)"})
	}
	return c.JSON(http.StatusOK, map[string]any{"status": true, "keyword": updated})
}

// MergeOntologyKeyword handles POST /api/v1/kb/ontology/keywords/:term_id/merge.
func MergeOntologyKeyword(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-608")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-90)"})
	}
	if !isTopicCurator(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "curator privileges required to merge keywords (MID-20261211-93)"})
	}

	var req ontologytopics.MergeTopicRequest
	if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid merge keyword request body (MID-20261211-98)"})
	}
	req.TenantID = resolveTopicTenantID(c, req.TenantID)
	req.SourceTermID = decodedTermIDParam(c)
	req.Actor = topicActorName(user)

	store := newOntologyKeywordStore()
	target, err := store.MergeTopic(ontologyRequestContext(c, user), req)
	if err != nil {
		if errors.Is(err, ontologytopics.ErrTopicNotFound) {
			return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "source or target canonical keyword not found (MID-20261211-08)"})
		}
		if errors.Is(err, ontologytopics.ErrInvalidInput) || errors.Is(err, ontologytopics.ErrSameMergeTarget) ||
			errors.Is(err, ontologytopics.ErrIllegalTransition) || errors.Is(err, ontologytopics.ErrMergeTargetInactive) {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
		}
		logger.Error("merge canonical keyword failed", "loc", "MID-20261211-14", "source", req.SourceTermID, "target", req.TargetTermID, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to merge canonical keyword (MID-20261211-15)"})
	}
	return c.JSON(http.StatusOK, map[string]any{"status": true, "keyword": target})
}

// RejectOntologyKeyword handles POST /api/v1/kb/ontology/keywords/:term_id/reject.
func RejectOntologyKeyword(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-609")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-27)"})
	}
	if !isTopicCurator(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "curator privileges required to reject or deprecate keywords (MID-20261211-30)"})
	}

	var req ontologytopics.RejectTopicRequest
	if c.Request().ContentLength > 0 {
		if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid reject keyword request body (MID-20261211-36)"})
		}
	}
	req.TenantID = resolveTopicTenantID(c, req.TenantID)
	req.TermID = decodedTermIDParam(c)
	req.Actor = topicActorName(user)

	store := newOntologyKeywordStore()
	updated, err := store.RejectTopic(ontologyRequestContext(c, user), req)
	if err != nil {
		if errors.Is(err, ontologytopics.ErrTopicNotFound) {
			return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "canonical keyword not found (MID-20261211-47)"})
		}
		if errors.Is(err, ontologytopics.ErrInvalidInput) || errors.Is(err, ontologytopics.ErrIllegalTransition) {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
		}
		logger.Error("reject canonical keyword failed", "loc", "MID-20261211-52", "term_id", req.TermID, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to reject canonical keyword (MID-20261211-53)"})
	}
	return c.JSON(http.StatusOK, map[string]any{"status": true, "keyword": updated})
}

// ListOntologyKeywordSemanticAutoLinks handles GET /api/v1/kb/ontology/keywords/semantic-auto-links.
func ListOntologyKeywordSemanticAutoLinks(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-610")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-65)"})
	}

	limit, _ := strconv.Atoi(c.QueryParam("limit"))
	offset, _ := strconv.Atoi(c.QueryParam("offset"))

	store := newOntologyKeywordStore()
	items, total, err := store.ListSemanticAutoLinks(
		ontologyRequestContext(c, user),
		resolveTopicTenantID(c, ""),
		strings.TrimSpace(c.QueryParam("lang")),
		limit,
		offset,
	)
	if err != nil {
		logger.Error("list keyword semantic auto-links failed", "loc", "MID-20261211-80", "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to list keyword semantic auto-links (MID-20261211-81)"})
	}
	if items == nil {
		items = []ontologytopics.SemanticAutoLinkItem{}
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status":  true,
		"results": items,
		"total":   total,
	})
}

// OverrideOntologyKeywordSemanticAutoLink handles POST /api/v1/kb/ontology/keywords/semantic-auto-links/:id/override.
func OverrideOntologyKeywordSemanticAutoLink(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-611")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-99)"})
	}
	if !isTopicCurator(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "curator privileges required to override semantic auto-links (MID-20261211-02)"})
	}

	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "valid assignment id is required (MID-20261211-07)"})
	}

	var req ontologytopics.OverrideSemanticLinkRequest
	if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid override request body (MID-20261211-12)"})
	}
	req.TenantID = resolveTopicTenantID(c, req.TenantID)
	req.AssignmentID = id
	req.Actor = topicActorName(user)

	store := newOntologyKeywordStore()
	if err := store.OverrideSemanticAutoLink(ontologyRequestContext(c, user), req); err != nil {
		if errors.Is(err, ontologytopics.ErrTopicNotFound) {
			return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "semantic auto-link assignment not found (MID-20261211-21)"})
		}
		if errors.Is(err, ontologytopics.ErrInvalidInput) {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
		}
		logger.Error("override keyword semantic auto-link failed", "loc", "MID-20261211-26", "id", id, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to override semantic auto-link (MID-20261211-27)"})
	}
	return c.JSON(http.StatusOK, map[string]any{"status": true})
}
