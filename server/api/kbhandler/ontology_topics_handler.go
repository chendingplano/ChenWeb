package kbhandler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	ontologytopics "github.com/chendingplano/deepdoc/server/api/ontology/topics"
	"github.com/chendingplano/deepdoc/server/api/pageconfighandler"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

var ontologyTopicCuratorRoles = []string{"admin", "owner", "k_engineer", "ontology_curator"}

var newOntologyTopicStore = func() *ontologytopics.Store {
	store := ontologytopics.NewStore(ApiTypes.ProjectDBHandle, docprocessing.EmbedSearchQuery)
	store.RefreshRecord = docprocessing.RefreshTopicLinksTx
	return store
}

func resolveTopicTenantID(c echo.Context, bodyTenant string) string {
	for _, cand := range []string{
		strings.TrimSpace(bodyTenant),
		strings.TrimSpace(c.QueryParam("tenant_id")),
		strings.TrimSpace(c.Request().Header.Get("X-Tenant-ID")),
	} {
		if cand != "" {
			return cand
		}
	}
	return ontologytopics.DefaultTenant
}

func isTopicCurator(user *ApiTypes.UserInfo) bool {
	if user == nil {
		return false
	}
	if user.Admin {
		return true
	}
	return pageconfighandler.RoleAllowed(ontologyTopicCuratorRoles, user.Roles, ontologyTopicCuratorRoles)
}

func decodedTermIDParam(c echo.Context) string {
	raw := strings.TrimSpace(c.Param("term_id"))
	if unescaped, err := url.PathUnescape(raw); err == nil {
		return strings.TrimSpace(unescaped)
	}
	return raw
}

func topicActorName(user *ApiTypes.UserInfo) string {
	if user == nil {
		return ""
	}
	if strings.TrimSpace(user.UserName) != "" {
		return strings.TrimSpace(user.UserName)
	}
	if strings.TrimSpace(user.Email) != "" {
		return strings.TrimSpace(user.Email)
	}
	return strings.TrimSpace(user.UserId)
}

func ontologyRequestContext(c echo.Context, user *ApiTypes.UserInfo) context.Context {
	ctx := c.Request().Context()
	if user == nil {
		return ctx
	}
	return docprocessing.WithLLMUserID(ctx, user.UserId)
}

// ListOntologyTopics handles GET /api/v1/kb/ontology/topics.
func ListOntologyTopics(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-501")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-67)"})
	}

	limit, _ := strconv.Atoi(c.QueryParam("limit"))
	offset, _ := strconv.Atoi(c.QueryParam("offset"))
	var hasCandidates *bool
	if raw := strings.TrimSpace(c.QueryParam("has_candidates")); raw != "" {
		b := strings.EqualFold(raw, "true") || raw == "1"
		hasCandidates = &b
	}

	store := newOntologyTopicStore()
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
		logger.Error("list canonical topics failed", "loc", "MID-20261211-91", "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to list canonical topics (MID-20261211-92)"})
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

// ResolveOntologyTopic handles POST /api/v1/kb/ontology/topics/resolve.
func ResolveOntologyTopic(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-502")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-114)"})
	}

	var req ontologytopics.ResolveRequest
	if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid resolve request body (MID-20261211-119)"})
	}
	req.TenantID = resolveTopicTenantID(c, req.TenantID)

	store := newOntologyTopicStore()
	res, err := store.ResolveInteractive(ontologyRequestContext(c, user), req)
	if err != nil {
		logger.Error("resolve canonical topic failed", "loc", "MID-20261211-126", "query", req.Query, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to resolve canonical topic (MID-20261211-127)"})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status": true,
		"result": res,
	})
}

// PickOntologyTopicCandidate handles POST /api/v1/kb/ontology/topics/pick.
func PickOntologyTopicCandidate(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-503")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-142)"})
	}

	var req ontologytopics.PickCandidateRequest
	if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid pick request body (MID-20261211-147)"})
	}
	req.TenantID = resolveTopicTenantID(c, req.TenantID)
	req.Actor = topicActorName(user)

	store := newOntologyTopicStore()
	res, err := store.PickCandidate(ontologyRequestContext(c, user), req)
	if err != nil {
		if errors.Is(err, ontologytopics.ErrTopicNotFound) {
			return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "canonical topic not found (MID-20261211-156)"})
		}
		if errors.Is(err, ontologytopics.ErrInvalidInput) || errors.Is(err, ontologytopics.ErrIllegalTransition) {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
		}
		logger.Error("pick canonical topic candidate failed", "loc", "MID-20261211-161", "term_id", req.TermID, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to pick canonical topic candidate (MID-20261211-162)"})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status":      true,
		"topic":       res.Topic,
		"alias_added": res.AliasAdded,
	})
}

// CreateOntologyTopic handles POST /api/v1/kb/ontology/topics.
func CreateOntologyTopic(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-504")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-178)"})
	}

	var req ontologytopics.CreateTopicRequest
	if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid create topic request body (MID-20261211-183)"})
	}
	if req.DirectApprove && !isTopicCurator(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "curator privileges required to create directly as approved (MID-20261211-186)"})
	}
	req.TenantID = resolveTopicTenantID(c, req.TenantID)
	req.Actor = topicActorName(user)
	if strings.TrimSpace(req.Source) == "" {
		req.Source = ontologytopics.SourceManual
	}

	store := newOntologyTopicStore()
	res, err := store.CreateTopic(ontologyRequestContext(c, user), req)
	if err != nil {
		if errors.Is(err, ontologytopics.ErrInvalidInput) {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
		}
		logger.Error("create canonical topic failed", "loc", "MID-20261211-200", "label", req.Label, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to create canonical topic (MID-20261211-201)"})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status":  true,
		"topic":   res.Topic,
		"created": res.Created,
	})
}

// GetOntologyTopic handles GET /api/v1/kb/ontology/topics/:term_id.
func GetOntologyTopic(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-505")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-217)"})
	}

	termID := decodedTermIDParam(c)
	if termID == "" {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "term_id is required (MID-20261211-222)"})
	}

	store := newOntologyTopicStore()
	topic, err := store.GetTopic(ontologyRequestContext(c, user), resolveTopicTenantID(c, ""), termID, c.QueryParam("lang"))
	if err != nil {
		if errors.Is(err, ontologytopics.ErrTopicNotFound) {
			return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "canonical topic not found (MID-20261211-229)"})
		}
		logger.Error("get canonical topic failed", "loc", "MID-20261211-231", "term_id", termID, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to load canonical topic (MID-20261211-232)"})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status":     true,
		"topic":      topic,
		"is_curator": isTopicCurator(user),
	})
}

// UpdateOntologyTopic handles PUT /api/v1/kb/ontology/topics/:term_id.
func UpdateOntologyTopic(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-506")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-248)"})
	}

	termID := decodedTermIDParam(c)
	var req ontologytopics.UpdateTopicRequest
	if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid update topic request body (MID-20261211-254)"})
	}
	req.TenantID = resolveTopicTenantID(c, req.TenantID)
	req.TermID = termID
	req.Actor = topicActorName(user)

	ctx := ontologyRequestContext(c, user)
	store := newOntologyTopicStore()
	cur, err := store.GetTopic(ctx, req.TenantID, termID, "")
	if err != nil {
		if errors.Is(err, ontologytopics.ErrTopicNotFound) {
			return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "canonical topic not found (MID-20261211-264)"})
		}
		logger.Error("load topic before update failed", "loc", "MID-20261211-266", "term_id", termID, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to load canonical topic (MID-20261211-267)"})
	}
	if cur.Status == ontologytopics.StatusApproved && !isTopicCurator(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "curator privileges required to edit approved topics (MID-20261211-270)"})
	}

	updated, err := store.UpdateTopic(ctx, req)
	if err != nil {
		if errors.Is(err, ontologytopics.ErrDuplicatePrefLabel) || errors.Is(err, ontologytopics.ErrIllegalTransition) {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
		}
		logger.Error("update canonical topic failed", "loc", "MID-20261211-278", "term_id", termID, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to update canonical topic (MID-20261211-279)"})
	}
	return c.JSON(http.StatusOK, map[string]any{"status": true, "topic": updated})
}

// ApproveOntologyTopic handles POST /api/v1/kb/ontology/topics/:term_id/approve.
func ApproveOntologyTopic(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-507")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-291)"})
	}
	if !isTopicCurator(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "curator privileges required to approve topics (MID-20261211-294)"})
	}

	termID := decodedTermIDParam(c)
	var req ontologytopics.ApproveTopicRequest
	if c.Request().ContentLength > 0 {
		if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid approve topic request body (MID-20261211-301)"})
		}
	}
	req.TenantID = resolveTopicTenantID(c, req.TenantID)
	req.TermID = termID
	req.Actor = topicActorName(user)

	store := newOntologyTopicStore()
	updated, err := store.ApproveTopic(ontologyRequestContext(c, user), req)
	if err != nil {
		if errors.Is(err, ontologytopics.ErrTopicNotFound) {
			return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "canonical topic not found (MID-20261211-312)"})
		}
		if errors.Is(err, ontologytopics.ErrDuplicatePrefLabel) || errors.Is(err, ontologytopics.ErrIllegalTransition) {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
		}
		logger.Error("approve canonical topic failed", "loc", "MID-20261211-317", "term_id", termID, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to approve canonical topic (MID-20261211-318)"})
	}
	return c.JSON(http.StatusOK, map[string]any{"status": true, "topic": updated})
}

// MergeOntologyTopic handles POST /api/v1/kb/ontology/topics/:term_id/merge.
func MergeOntologyTopic(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-508")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-330)"})
	}
	if !isTopicCurator(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "curator privileges required to merge topics (MID-20261211-333)"})
	}

	var req ontologytopics.MergeTopicRequest
	if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid merge topic request body (MID-20261211-338)"})
	}
	req.TenantID = resolveTopicTenantID(c, req.TenantID)
	req.SourceTermID = decodedTermIDParam(c)
	req.Actor = topicActorName(user)

	store := newOntologyTopicStore()
	target, err := store.MergeTopic(ontologyRequestContext(c, user), req)
	if err != nil {
		if errors.Is(err, ontologytopics.ErrTopicNotFound) {
			return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "source or target canonical topic not found (MID-20261211-348)"})
		}
		if errors.Is(err, ontologytopics.ErrInvalidInput) || errors.Is(err, ontologytopics.ErrSameMergeTarget) ||
			errors.Is(err, ontologytopics.ErrIllegalTransition) || errors.Is(err, ontologytopics.ErrMergeTargetInactive) {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
		}
		logger.Error("merge canonical topic failed", "loc", "MID-20261211-354", "source", req.SourceTermID, "target", req.TargetTermID, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to merge canonical topic (MID-20261211-355)"})
	}
	return c.JSON(http.StatusOK, map[string]any{"status": true, "topic": target})
}

// RejectOntologyTopic handles POST /api/v1/kb/ontology/topics/:term_id/reject.
func RejectOntologyTopic(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-509")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-367)"})
	}
	if !isTopicCurator(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "curator privileges required to reject or deprecate topics (MID-20261211-370)"})
	}

	var req ontologytopics.RejectTopicRequest
	if c.Request().ContentLength > 0 {
		if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid reject topic request body (MID-20261211-376)"})
		}
	}
	req.TenantID = resolveTopicTenantID(c, req.TenantID)
	req.TermID = decodedTermIDParam(c)
	req.Actor = topicActorName(user)

	store := newOntologyTopicStore()
	updated, err := store.RejectTopic(ontologyRequestContext(c, user), req)
	if err != nil {
		if errors.Is(err, ontologytopics.ErrTopicNotFound) {
			return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "canonical topic not found (MID-20261211-387)"})
		}
		if errors.Is(err, ontologytopics.ErrInvalidInput) || errors.Is(err, ontologytopics.ErrIllegalTransition) {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
		}
		logger.Error("reject canonical topic failed", "loc", "MID-20261211-392", "term_id", req.TermID, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to reject canonical topic (MID-20261211-393)"})
	}
	return c.JSON(http.StatusOK, map[string]any{"status": true, "topic": updated})
}

// ListOntologyTopicSemanticAutoLinks handles GET /api/v1/kb/ontology/topics/semantic-auto-links.
func ListOntologyTopicSemanticAutoLinks(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-510")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-405)"})
	}

	limit, _ := strconv.Atoi(c.QueryParam("limit"))
	offset, _ := strconv.Atoi(c.QueryParam("offset"))

	store := newOntologyTopicStore()
	items, total, err := store.ListTopicReviews(
		ontologyRequestContext(c, user),
		resolveTopicTenantID(c, ""),
		strings.TrimSpace(c.QueryParam("lang")),
		limit,
		offset, c.QueryParam("filter"),
	)
	if err != nil {
		logger.Error("list semantic auto-links failed", "loc", "MID-20261211-420", "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to list semantic auto-links (MID-20261211-421)"})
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

// OverrideOntologyTopicSemanticAutoLink handles POST /api/v1/kb/ontology/topics/semantic-auto-links/:id/override.
func OverrideOntologyTopicSemanticAutoLink(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-511")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-439)"})
	}
	if !isTopicCurator(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "curator privileges required to override semantic auto-links (MID-20261211-442)"})
	}

	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "valid assignment id is required (MID-20261211-447)"})
	}

	var req ontologytopics.OverrideSemanticLinkRequest
	if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid override request body (MID-20261211-452)"})
	}
	req.TenantID = resolveTopicTenantID(c, req.TenantID)
	req.AssignmentID = id
	req.Actor = topicActorName(user)

	store := newOntologyTopicStore()
	if err := store.OverrideSemanticAutoLink(ontologyRequestContext(c, user), req); err != nil {
		if errors.Is(err, ontologytopics.ErrTopicNotFound) {
			return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "semantic auto-link assignment not found (MID-20261211-461)"})
		}
		if errors.Is(err, ontologytopics.ErrInvalidInput) {
			return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
		}
		logger.Error("override semantic auto-link failed", "loc", "MID-20261211-466", "id", id, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to override semantic auto-link (MID-20261211-467)"})
	}
	return c.JSON(http.StatusOK, map[string]any{"status": true})
}
