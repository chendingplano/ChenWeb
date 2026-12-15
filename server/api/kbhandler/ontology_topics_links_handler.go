package kbhandler

import (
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

var newTopicClickHouseClient = func() *ontologytopics.ClickHouseClient {
	return ontologytopics.NewClickHouseClientFromEnv()
}

func splitCSVParam(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// ListOntologyTopicArtifacts handles GET /api/v1/kb/ontology/topics/:term_id/artifacts.
func ListOntologyTopicArtifacts(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-701")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-40)"})
	}

	termID := decodedTermIDParam(c)
	limit, _ := strconv.Atoi(c.QueryParam("limit"))
	offset, _ := strconv.Atoi(c.QueryParam("offset"))
	maxDepth, _ := strconv.Atoi(c.QueryParam("max_depth"))
	includeNarrower := strings.EqualFold(c.QueryParam("include_narrower"), "true") || c.QueryParam("include_narrower") == "1"

	var minRel *float64
	if raw := strings.TrimSpace(c.QueryParam("min_relevance")); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			minRel = &v
		}
	}
	var inputRecID *int64
	if raw := strings.TrimSpace(c.QueryParam("input_record_id")); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil {
			inputRecID = &v
		}
	}

	store := newOntologyTopicStore()
	res, err := store.ListTopicArtifacts(ontologyRequestContext(c, user), ontologytopics.TopicCollectionFilter{
		TenantID:         resolveTopicTenantID(c, ""),
		CanonicalTopicID: termID,
		ArtifactTypes:    splitCSVParam(c.QueryParam("artifact_type")),
		Role:             strings.TrimSpace(c.QueryParam("role")),
		AssignmentMethod: strings.TrimSpace(c.QueryParam("assignment_method")),
		MinRelevance:     minRel,
		InputRecordID:    inputRecID,
		Status:           strings.TrimSpace(c.QueryParam("status")),
		IncludeNarrower:  includeNarrower,
		MaxDepth:         maxDepth,
		SortBy:           strings.TrimSpace(c.QueryParam("sort_by")),
		PreferredLang:    strings.TrimSpace(c.QueryParam("lang")),
		Limit:            limit,
		Offset:           offset,
	})
	if err != nil {
		logger.Error("list topic artifacts failed", "loc", "MID-20261211-81", "term_id", termID, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to list topic artifacts (MID-20261211-82)"})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status":             true,
		"canonical_topic_id": res.CanonicalTopicID,
		"results":            res.Items,
		"facets":             res.Facets,
		"total":              res.Total,
		"is_curator":         isTopicCurator(user),
	})
}

// ListArtifactCanonicalTopics handles GET /api/v1/kb/ontology/artifacts/:artifact_type/:artifact_id/topics.
func ListArtifactCanonicalTopics(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-702")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-01)"})
	}

	artType := strings.TrimSpace(c.Param("artifact_type"))
	artID := strings.TrimSpace(c.Param("artifact_id"))
	store := newOntologyTopicStore()
	items, err := store.ListArtifactTopics(ontologyRequestContext(c, user), resolveTopicTenantID(c, ""), artType, artID, strings.TrimSpace(c.QueryParam("lang")))
	if err != nil {
		logger.Error("list artifact topics failed", "loc", "MID-20261211-09", "artifact_type", artType, "artifact_id", artID, "error", err)
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status":  true,
		"results": items,
		"total":   len(items),
	})
}

// GetOntologyArtifactDetail handles GET /api/v1/kb/ontology/artifacts/:artifact_type/:artifact_id.
// It returns the fields the Canonical Topics page shows for a linked artifact.
func GetOntologyArtifactDetail(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261215-01")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261215-128)"})
	}

	artType := strings.TrimSpace(c.Param("artifact_type"))
	artID := strings.TrimSpace(c.Param("artifact_id"))
	store := newOntologyTopicStore()
	detail, err := store.GetArtifactDetail(ontologyRequestContext(c, user), resolveTopicTenantID(c, ""), artType, artID)
	if err != nil {
		logger.Error("get artifact detail failed", "loc", "MID-20261215-136", "artifact_type", artType, "artifact_id", artID, "error", err)
		if errors.Is(err, ontologytopics.ErrInvalidInput) {
			return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: err.Error()})
		}
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to load artifact (MID-20261215-140)"})
	}
	logger.Info("artifact detail loaded", "loc", "MID-20261215-142", "artifact_type", artType, "artifact_id", artID, "fields", len(detail.Fields))
	return c.JSON(http.StatusOK, map[string]any{"status": true, "artifact": detail})
}

// AttachArtifactCanonicalTopics handles POST /api/v1/kb/ontology/artifacts/:artifact_type/:artifact_id/topics.
func AttachArtifactCanonicalTopics(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-703")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-26)"})
	}

	var req ontologytopics.AttachArtifactTopicsRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid request body (MID-20261211-31)"})
	}
	req.TenantID = resolveTopicTenantID(c, req.TenantID)
	req.ArtifactType = strings.TrimSpace(c.Param("artifact_type"))
	req.ArtifactID = strings.TrimSpace(c.Param("artifact_id"))
	req.Actor = topicActorName(user)

	store := newOntologyTopicStore()
	items, err := store.AttachArtifactTopics(ontologyRequestContext(c, user), req)
	if err != nil {
		logger.Error("attach artifact topics failed", "loc", "MID-20261211-41", "error", err)
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status":  true,
		"results": items,
		"total":   len(items),
	})
}

// UpdateOntologyTopicArtifactLink handles PATCH /api/v1/kb/ontology/topic-artifact-links/:id.
func UpdateOntologyTopicArtifactLink(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-704")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-57)"})
	}
	if !isTopicCurator(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "curator role required to update topic artifact links (MID-20261211-60)"})
	}

	linkID, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || linkID <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid link id (MID-20261211-65)"})
	}

	var req ontologytopics.UpdateTopicArtifactLinkRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid request body (MID-20261211-70)"})
	}
	req.TenantID = resolveTopicTenantID(c, req.TenantID)
	req.LinkID = linkID
	req.Actor = topicActorName(user)

	store := newOntologyTopicStore()
	updated, err := store.UpdateArtifactLink(ontologyRequestContext(c, user), req)
	if err != nil {
		logger.Error("update topic artifact link failed", "loc", "MID-20261211-79", "link_id", linkID, "error", err)
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status": true,
		"link":   updated,
	})
}

// GetRelatedArtifactsByTopic handles GET /api/v1/kb/ontology/artifacts/:artifact_type/:artifact_id/related-by-topic.
func GetRelatedArtifactsByTopic(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-705")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-94)"})
	}

	artType := strings.TrimSpace(c.Param("artifact_type"))
	artID := strings.TrimSpace(c.Param("artifact_id"))
	limit, _ := strconv.Atoi(c.QueryParam("limit"))
	targetTypes := splitCSVParam(c.QueryParam("target_artifact_type"))

	store := newOntologyTopicStore()
	items, err := store.FindRelatedArtifactsByTopic(
		ontologyRequestContext(c, user),
		resolveTopicTenantID(c, ""),
		artType,
		artID,
		targetTypes,
		strings.TrimSpace(c.QueryParam("lang")),
		limit,
	)
	if err != nil {
		logger.Error("find related artifacts by topic failed", "loc", "MID-20261211-12", "error", err)
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status":  true,
		"results": items,
		"total":   len(items),
	})
}

// ListOntologyTopicRelations handles GET /api/v1/kb/ontology/topics/:term_id/relations.
func ListOntologyTopicRelations(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-706")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-29)"})
	}

	termID := decodedTermIDParam(c)
	limit, _ := strconv.Atoi(c.QueryParam("limit"))
	blended := strings.EqualFold(c.QueryParam("blended"), "true") || c.QueryParam("blended") == "1"

	store := newOntologyTopicStore()
	items, err := store.ListTopicRelations(ontologyRequestContext(c, user), ontologytopics.ListTopicRelationsFilter{
		TenantID:      resolveTopicTenantID(c, ""),
		TermID:        termID,
		Family:        strings.TrimSpace(c.QueryParam("family")),
		Kind:          strings.TrimSpace(c.QueryParam("kind")),
		Status:        strings.TrimSpace(c.QueryParam("status")),
		ContextKey:    strings.TrimSpace(c.QueryParam("context_key")),
		Blended:       blended,
		PreferredLang: strings.TrimSpace(c.QueryParam("lang")),
		Limit:         limit,
	})
	if err != nil {
		logger.Error("list topic relations failed", "loc", "MID-20261211-48", "term_id", termID, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to list topic relations (MID-20261211-49)"})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status":     true,
		"results":    items,
		"total":      len(items),
		"is_curator": isTopicCurator(user),
	})
}

// CreateOntologyTopicRelation handles POST /api/v1/kb/ontology/topics/:term_id/relations.
func CreateOntologyTopicRelation(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-707")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-66)"})
	}
	if !isTopicCurator(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "curator role required to create topic relations (MID-20261211-69)"})
	}

	var req ontologytopics.CreateTopicRelationRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid request body (MID-20261211-74)"})
	}
	req.TenantID = resolveTopicTenantID(c, req.TenantID)
	if strings.TrimSpace(req.SubjectTermID) == "" {
		req.SubjectTermID = decodedTermIDParam(c)
	}
	req.Actor = topicActorName(user)

	store := newOntologyTopicStore()
	rel, err := store.CreateTopicRelation(ontologyRequestContext(c, user), req)
	if err != nil {
		logger.Error("create topic relation failed", "loc", "MID-20261211-85", "error", err)
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusCreated, map[string]any{
		"status":   true,
		"relation": rel,
	})
}

// UpdateOntologyTopicRelation handles PATCH /api/v1/kb/ontology/topic-relations/:id.
func UpdateOntologyTopicRelation(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-708")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-01)"})
	}
	if !isTopicCurator(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "curator role required to update topic relations (MID-20261211-04)"})
	}

	relID, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || relID <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid relation id (MID-20261211-09)"})
	}
	var req ontologytopics.UpdateTopicRelationRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid request body (MID-20261211-13)"})
	}
	req.TenantID = resolveTopicTenantID(c, req.TenantID)
	req.RelationID = relID
	req.Actor = topicActorName(user)

	store := newOntologyTopicStore()
	rel, err := store.UpdateTopicRelation(ontologyRequestContext(c, user), req)
	if err != nil {
		logger.Error("update topic relation failed", "loc", "MID-20261211-22", "relation_id", relID, "error", err)
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status":   true,
		"relation": rel,
	})
}

// DeleteOntologyTopicRelation handles DELETE /api/v1/kb/ontology/topic-relations/:id.
func DeleteOntologyTopicRelation(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-709")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-37)"})
	}
	if !isTopicCurator(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "curator role required to delete topic relations (MID-20261211-40)"})
	}

	relID, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || relID <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid relation id (MID-20261211-45)"})
	}

	store := newOntologyTopicStore()
	if err := store.DeleteTopicRelation(ontologyRequestContext(c, user), resolveTopicTenantID(c, ""), relID); err != nil {
		logger.Error("delete topic relation failed", "loc", "MID-20261211-50", "relation_id", relID, "error", err)
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status": true,
	})
}

// RecomputeOntologyTopicRelations handles POST /api/v1/kb/ontology/topics/recompute-relations.
func RecomputeOntologyTopicRelations(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-710")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-65)"})
	}
	if !isTopicCurator(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "curator role required to recompute topic relations (MID-20261211-68)"})
	}

	var opts ontologytopics.ComputeRelationsOptions
	_ = c.Bind(&opts)
	opts.TenantID = resolveTopicTenantID(c, opts.TenantID)

	store := newOntologyTopicStore()
	report, err := store.RecomputeTopicRelations(ontologyRequestContext(c, user), opts, newTopicClickHouseClient())
	if err != nil {
		logger.Error("recompute topic relations failed", "loc", "MID-20261211-78", "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to recompute topic relations (MID-20261211-79)"})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status": true,
		"report": report,
	})
}

// RecordOntologyTopicEvent handles POST /api/v1/kb/ontology/topics/events (ClickHouse sink).
func RecordOntologyTopicEvent(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-711")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-94)"})
	}

	var body struct {
		TenantID         string `json:"tenant_id"`
		SessionID        string `json:"session_id"`
		CanonicalTopicID string `json:"canonical_topic_id"`
		ArtifactType     string `json:"artifact_type"`
		ArtifactID       string `json:"artifact_id"`
		EventType        string `json:"event_type"`
		DwellMs          int64  `json:"dwell_ms"`
	}
	if err := c.Bind(&body); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid event payload (MID-20261211-08)"})
	}
	if strings.TrimSpace(body.CanonicalTopicID) == "" {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "canonical_topic_id is required (MID-20261211-11)"})
	}

	ch := newTopicClickHouseClient()
	if !ch.Enabled() {
		return c.JSON(http.StatusOK, map[string]any{
			"status":   true,
			"recorded": false,
			"reason":   "ClickHouse endpoint not configured",
		})
	}
	sessionSeed := strings.TrimSpace(body.SessionID)
	if sessionSeed == "" {
		sessionSeed = user.UserId + ":" + time.Now().UTC().Format("2006-01-02-15")
	}
	err := ch.RecordInteractionEvent(c.Request().Context(), ontologytopics.TopicInteractionEvent{
		TenantID:         resolveTopicTenantID(c, body.TenantID),
		SessionHash:      ontologytopics.HashIdentifier(sessionSeed),
		ActorHash:        ontologytopics.HashIdentifier(user.UserId),
		CanonicalTopicID: strings.TrimSpace(body.CanonicalTopicID),
		ArtifactType:     strings.TrimSpace(body.ArtifactType),
		ArtifactID:       strings.TrimSpace(body.ArtifactID),
		EventType:        strings.TrimSpace(body.EventType),
		DwellMs:          body.DwellMs,
		OccurredAt:       time.Now().UTC(),
	})
	if err != nil {
		logger.Warn("record topic interaction event to ClickHouse failed", "loc", "MID-20261211-37", "error", err)
		return c.JSON(http.StatusServiceUnavailable, errorResponse{Status: false, ErrorMsg: "failed to record topic interaction event (MID-20261211-38)"})
	}
	return c.JSON(http.StatusAccepted, map[string]any{
		"status":   true,
		"recorded": true,
	})
}

// LinkRecordArtifactsToTopics handles POST /api/v1/kb/ontology/topics/link-record/:record_id.
func LinkRecordArtifactsToTopics(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-712")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261211-53)"})
	}
	if !isTopicCurator(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "curator role required to link record artifacts (MID-20261211-56)"})
	}
	recID, err := strconv.ParseInt(strings.TrimSpace(c.Param("record_id")), 10, 64)
	if err != nil || recID <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid record_id (MID-20261211-60)"})
	}

	linked, err := docprocessing.LinkArtifactsToTopicsForRecord(
		ontologyRequestContext(c, user),
		ApiTypes.ProjectDBHandle,
		resolveTopicTenantID(c, ""),
		recID,
		logger,
	)
	if err != nil {
		logger.Error("link record artifacts to topics failed", "loc", "MID-20261211-71", "record_id", recID, "error", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to link record artifacts to topics (MID-20261211-72)"})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status":        true,
		"record_id":     recID,
		"links_written": linked,
	})
}
