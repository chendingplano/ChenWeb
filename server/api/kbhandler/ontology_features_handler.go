package kbhandler

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	ontologyfeatures "github.com/chendingplano/deepdoc/server/api/ontology/features"
	"github.com/chendingplano/deepdoc/server/api/pageconfighandler"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

var featureValidRoles = []string{"admin", "owner", "k_engineer", "ontology_curator", "editor", "developer", "researcher", "member", "user"}

var newOntologyFeatureStore = func() *ontologyfeatures.Store {
	return ontologyfeatures.NewStore(ApiTypes.ProjectDBHandle)
}

func resolveFeatureTenantID(c echo.Context, bodyTenant string) string {
	for _, cand := range []string{
		strings.TrimSpace(bodyTenant),
		strings.TrimSpace(c.QueryParam("tenant_id")),
		strings.TrimSpace(c.Request().Header.Get("X-Tenant-ID")),
	} {
		if cand != "" {
			return cand
		}
	}
	return ontologyfeatures.DefaultTenant
}

// canManageFeatureVocab mirrors Agent Doc write access control: users authorized to
// create/modify/delete Agent Docs (research-diary in kb.page_config) can add/edit/delete
// custom feature statuses, types, and subtypes (Confirmed Decision #3 in 20261212-01-rqmt).
func canManageFeatureVocab(ctx context.Context, user *ApiTypes.UserInfo) bool {
	if user == nil {
		return false
	}
	if user.Admin {
		return true
	}
	return pageconfighandler.CanAccessEntry(ctx, ApiTypes.ProjectDBHandle, "development", "research-diary", user.Roles, featureValidRoles)
}

func resolveUserDisplayName(rc ApiTypes.RequestContext, cache map[string]string, userID string) string {
	id := strings.TrimSpace(userID)
	if id == "" {
		return ""
	}
	if name, ok := cache[id]; ok {
		return name
	}
	var name string
	if u, ok := rc.GetUserInfoByUserID(id); ok && u != nil {
		name = strings.TrimSpace(u.FirstName + " " + u.LastName)
		if name == "" {
			name = strings.TrimSpace(u.UserName)
		}
		if name == "" {
			name = strings.TrimSpace(u.Email)
		}
	}
	cache[id] = name
	return name
}

func hydrateFeatureUserNames(rc ApiTypes.RequestContext, items []ontologyfeatures.Feature) {
	cache := map[string]string{}
	for i := range items {
		items[i].CreatorName = resolveUserDisplayName(rc, cache, items[i].CreatorID)
		items[i].OwnerName = resolveUserDisplayName(rc, cache, items[i].OwnerID)
	}
}

func hydrateDetailUserNames(rc ApiTypes.RequestContext, detail *ontologyfeatures.FeatureDetail) {
	if detail == nil {
		return
	}
	cache := map[string]string{}
	detail.CreatorName = resolveUserDisplayName(rc, cache, detail.CreatorID)
	detail.OwnerName = resolveUserDisplayName(rc, cache, detail.OwnerID)
	for i := range detail.Children {
		detail.Children[i].CreatorName = resolveUserDisplayName(rc, cache, detail.Children[i].CreatorID)
		detail.Children[i].OwnerName = resolveUserDisplayName(rc, cache, detail.Children[i].OwnerID)
	}
	for i := range detail.History {
		detail.History[i].ActorName = resolveUserDisplayName(rc, cache, detail.History[i].ActorID)
	}
}

func featureErrorStatus(err error) int {
	switch {
	case errors.Is(err, ontologyfeatures.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, ontologyfeatures.ErrInvalidInput):
		return http.StatusBadRequest
	case errors.Is(err, ontologyfeatures.ErrDuplicate),
		errors.Is(err, ontologyfeatures.ErrCycleDetected),
		errors.Is(err, ontologyfeatures.ErrProtectedRecord):
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}

// ListOntologyFeatures handles GET /api/v1/kb/ontology/features.
func ListOntologyFeatures(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-501")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-16)"})
	}

	limit, _ := strconv.Atoi(c.QueryParam("limit"))
	offset, _ := strconv.Atoi(c.QueryParam("offset"))
	incAb := strings.EqualFold(c.QueryParam("include_abandoned"), "true") || c.QueryParam("include_abandoned") == "1"

	store := newOntologyFeatureStore()
	items, total, err := store.ListFeatures(c.Request().Context(), ontologyfeatures.ListFeaturesFilter{
		TenantID:         resolveFeatureTenantID(c, ""),
		Search:           c.QueryParam("search"),
		Status:           c.QueryParam("status"),
		PhaseGroup:       c.QueryParam("phase_group"),
		FeatureType:      c.QueryParam("feature_type"),
		FeatureSubtype:   c.QueryParam("feature_subtype"),
		TargetApp:        c.QueryParam("target_app"),
		Keyword:          c.QueryParam("keyword"),
		CreatorID:        c.QueryParam("creator_id"),
		OwnerID:          c.QueryParam("owner_id"),
		ParentFeatureID:  c.QueryParam("parent_feature_id"),
		IncludeAbandoned: incAb,
		Limit:            limit,
		Offset:           offset,
	})
	if err != nil {
		logger.Error("list ontology features failed", "loc", "MID-20261212-41", "error", err)
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: "failed to list features (MID-20261212-42)"})
	}
	hydrateFeatureUserNames(rc, items)
	return c.JSON(http.StatusOK, map[string]interface{}{
		"status": true,
		"items":  items,
		"total":  total,
	})
}

// CreateOntologyFeature handles POST /api/v1/kb/ontology/features.
func CreateOntologyFeature(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-502")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-59)"})
	}

	var in ontologyfeatures.CreateFeatureInput
	if err := c.Bind(&in); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid feature payload (MID-20261212-64)"})
	}
	in.TenantID = resolveFeatureTenantID(c, in.TenantID)
	in.ActorID = strings.TrimSpace(user.UserId)
	in.ActorSource = "ui"

	store := newOntologyFeatureStore()
	feat, err := store.CreateFeature(c.Request().Context(), in)
	if err != nil {
		logger.Error("create ontology feature failed", "loc", "MID-20261212-73", "error", err)
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	list := []ontologyfeatures.Feature{*feat}
	hydrateFeatureUserNames(rc, list)
	return c.JSON(http.StatusCreated, map[string]interface{}{
		"status":  true,
		"feature": list[0],
	})
}

// GetOntologyFeature handles GET /api/v1/kb/ontology/features/:feature_id.
func GetOntologyFeature(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-503")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-91)"})
	}

	store := newOntologyFeatureStore()
	detail, err := store.GetFeature(c.Request().Context(), resolveFeatureTenantID(c, ""), c.Param("feature_id"))
	if err != nil {
		logger.Warn("get ontology feature failed", "loc", "MID-20261212-97", "feature_id", c.Param("feature_id"), "error", err)
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	hydrateDetailUserNames(rc, detail)
	return c.JSON(http.StatusOK, map[string]interface{}{
		"status":  true,
		"feature": detail,
	})
}

// UpdateOntologyFeature handles PATCH /api/v1/kb/ontology/features/:feature_id.
func UpdateOntologyFeature(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-504")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-15)"})
	}

	var in ontologyfeatures.UpdateFeatureInput
	if err := c.Bind(&in); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid feature update payload (MID-20261212-20)"})
	}
	in.ActorID = strings.TrimSpace(user.UserId)
	in.ActorSource = "ui"

	store := newOntologyFeatureStore()
	feat, err := store.UpdateFeature(c.Request().Context(), resolveFeatureTenantID(c, ""), c.Param("feature_id"), in)
	if err != nil {
		logger.Error("update ontology feature failed", "loc", "MID-20261212-28", "feature_id", c.Param("feature_id"), "error", err)
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	list := []ontologyfeatures.Feature{*feat}
	hydrateFeatureUserNames(rc, list)
	return c.JSON(http.StatusOK, map[string]interface{}{
		"status":  true,
		"feature": list[0],
	})
}

// DeleteOntologyFeature handles DELETE /api/v1/kb/ontology/features/:feature_id.
func DeleteOntologyFeature(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-505")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-46)"})
	}
	if !canManageFeatureVocab(c.Request().Context(), user) && !isTopicCurator(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "permission denied to delete feature (MID-20261212-49)"})
	}

	store := newOntologyFeatureStore()
	if err := store.SoftDeleteFeature(c.Request().Context(), resolveFeatureTenantID(c, ""), c.Param("feature_id"), user.UserId, "ui"); err != nil {
		logger.Error("delete ontology feature failed", "loc", "MID-20261212-54", "feature_id", c.Param("feature_id"), "error", err)
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"status": true})
}

// MergeOntologyFeature handles POST /api/v1/kb/ontology/features/:feature_id/merge.
func MergeOntologyFeature(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-506")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-68)"})
	}
	if !canManageFeatureVocab(c.Request().Context(), user) && !isTopicCurator(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "permission denied to merge features (MID-20261212-71)"})
	}
	var body struct {
		TargetFeatureID string `json:"target_feature_id"`
		Reason          string `json:"reason"`
	}
	if err := c.Bind(&body); err != nil || strings.TrimSpace(body.TargetFeatureID) == "" {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "target_feature_id is required (MID-20261212-78)"})
	}

	store := newOntologyFeatureStore()
	detail, err := store.MergeFeature(c.Request().Context(), resolveFeatureTenantID(c, ""), c.Param("feature_id"), body.TargetFeatureID, user.UserId, "ui", body.Reason)
	if err != nil {
		logger.Error("merge ontology feature failed", "loc", "MID-20261212-84", "error", err)
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	hydrateDetailUserNames(rc, detail)
	return c.JSON(http.StatusOK, map[string]interface{}{"status": true, "feature": detail})
}

// AddOntologyFeatureDocument handles POST /api/v1/kb/ontology/features/:feature_id/documents.
func AddOntologyFeatureDocument(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-507")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-97)"})
	}
	var body struct {
		DocKind string `json:"doc_kind"`
		DocRef  string `json:"doc_ref"`
		DocRole string `json:"doc_role"`
		Notes   string `json:"notes"`
	}
	if err := c.Bind(&body); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid document link payload (MID-20261212-06)"})
	}
	store := newOntologyFeatureStore()
	link, err := store.AddDocumentLink(c.Request().Context(), resolveFeatureTenantID(c, ""), c.Param("feature_id"), body.DocKind, body.DocRef, body.DocRole, body.Notes, user.UserId)
	if err != nil {
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusCreated, map[string]interface{}{"status": true, "document": link})
}

// DeleteOntologyFeatureDocument handles DELETE /api/v1/kb/ontology/features/:feature_id/documents/:link_id.
func DeleteOntologyFeatureDocument(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-508")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-22)"})
	}
	linkID, err := strconv.ParseInt(c.Param("link_id"), 10, 64)
	if err != nil || linkID <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid link_id (MID-20261212-26)"})
	}
	store := newOntologyFeatureStore()
	if err := store.DeleteDocumentLink(c.Request().Context(), resolveFeatureTenantID(c, ""), c.Param("feature_id"), linkID, user.UserId); err != nil {
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"status": true})
}

// AddOntologyFeatureModule handles POST /api/v1/kb/ontology/features/:feature_id/modules.
func AddOntologyFeatureModule(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-509")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-42)"})
	}
	var body struct {
		ModuleID     string `json:"module_id"`
		RelationRole string `json:"relation_role"`
		Notes        string `json:"notes"`
	}
	if err := c.Bind(&body); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid module link payload (MID-20261212-50)"})
	}
	store := newOntologyFeatureStore()
	link, err := store.AddModuleLink(c.Request().Context(), resolveFeatureTenantID(c, ""), c.Param("feature_id"), body.ModuleID, body.RelationRole, body.Notes, user.UserId)
	if err != nil {
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusCreated, map[string]interface{}{"status": true, "module": link})
}

// DeleteOntologyFeatureModule handles DELETE /api/v1/kb/ontology/features/:feature_id/modules/:link_id.
func DeleteOntologyFeatureModule(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-510")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-66)"})
	}
	linkID, err := strconv.ParseInt(c.Param("link_id"), 10, 64)
	if err != nil || linkID <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid link_id (MID-20261212-70)"})
	}
	store := newOntologyFeatureStore()
	if err := store.DeleteModuleLink(c.Request().Context(), resolveFeatureTenantID(c, ""), c.Param("feature_id"), linkID, user.UserId); err != nil {
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"status": true})
}

// AddOntologyFeatureRelation handles POST /api/v1/kb/ontology/features/:feature_id/relations.
func AddOntologyFeatureRelation(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-511")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-86)"})
	}
	var body struct {
		TargetFeatureID string `json:"target_feature_id"`
		RelationType    string `json:"relation_type"`
		Notes           string `json:"notes"`
	}
	if err := c.Bind(&body); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid relation payload (MID-20261212-94)"})
	}
	store := newOntologyFeatureStore()
	rel, err := store.AddRelation(c.Request().Context(), resolveFeatureTenantID(c, ""), c.Param("feature_id"), body.TargetFeatureID, body.RelationType, body.Notes, user.UserId)
	if err != nil {
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusCreated, map[string]interface{}{"status": true, "relation": rel})
}

// DeleteOntologyFeatureRelation handles DELETE /api/v1/kb/ontology/features/:feature_id/relations/:rel_id.
func DeleteOntologyFeatureRelation(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-512")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-10)"})
	}
	relID, err := strconv.ParseInt(c.Param("rel_id"), 10, 64)
	if err != nil || relID <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid rel_id (MID-20261212-14)"})
	}
	store := newOntologyFeatureStore()
	if err := store.DeleteRelation(c.Request().Context(), resolveFeatureTenantID(c, ""), c.Param("feature_id"), relID, user.UserId); err != nil {
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"status": true})
}

// ListOntologyFeatureHistory handles GET /api/v1/kb/ontology/features/:feature_id/history.
func ListOntologyFeatureHistory(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-513")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-30)"})
	}
	limit, _ := strconv.Atoi(c.QueryParam("limit"))
	store := newOntologyFeatureStore()
	items, err := store.ListHistory(c.Request().Context(), resolveFeatureTenantID(c, ""), c.Param("feature_id"), limit)
	if err != nil {
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	cache := map[string]string{}
	for i := range items {
		items[i].ActorName = resolveUserDisplayName(rc, cache, items[i].ActorID)
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"status": true, "items": items})
}

// ListOntologyFeaturesByDocument handles GET /api/v1/kb/ontology/features/by-document/:doc_kind/:doc_ref.
func ListOntologyFeaturesByDocument(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-514")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-51)"})
	}
	store := newOntologyFeatureStore()
	items, err := store.ListFeaturesByDocument(c.Request().Context(), resolveFeatureTenantID(c, ""), c.Param("doc_kind"), c.Param("doc_ref"))
	if err != nil {
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	hydrateFeatureUserNames(rc, items)
	return c.JSON(http.StatusOK, map[string]interface{}{"status": true, "items": items})
}

// ListOntologyFeaturesByModule handles GET /api/v1/kb/ontology/features/by-module/:module_id.
func ListOntologyFeaturesByModule(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-515")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-69)"})
	}
	store := newOntologyFeatureStore()
	items, err := store.ListFeaturesByModule(c.Request().Context(), resolveFeatureTenantID(c, ""), c.Param("module_id"))
	if err != nil {
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	hydrateFeatureUserNames(rc, items)
	return c.JSON(http.StatusOK, map[string]interface{}{"status": true, "items": items})
}

// --- Vocabulary handlers (Statuses, Types, Subtypes) ---

func ListOntologyFeatureStatuses(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-516")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-88)"})
	}
	store := newOntologyFeatureStore()
	items, err := store.ListStatuses(c.Request().Context(), resolveFeatureTenantID(c, ""))
	if err != nil {
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]interface{}{
		"status":     true,
		"items":      items,
		"can_manage": canManageFeatureVocab(c.Request().Context(), user),
	})
}

func CreateOntologyFeatureStatus(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-517")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-07)"})
	}
	if !canManageFeatureVocab(c.Request().Context(), user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "not authorized to manage feature statuses (MID-20261212-10)"})
	}
	var in ontologyfeatures.FeatureStatus
	if err := c.Bind(&in); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid status payload (MID-20261212-14)"})
	}
	in.CreatedBy = user.UserId
	store := newOntologyFeatureStore()
	out, err := store.CreateStatus(c.Request().Context(), resolveFeatureTenantID(c, in.TenantID), in)
	if err != nil {
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusCreated, map[string]interface{}{"status": true, "item": out})
}

func UpdateOntologyFeatureStatus(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-518")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-30)"})
	}
	if !canManageFeatureVocab(c.Request().Context(), user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "not authorized to manage feature statuses (MID-20261212-33)"})
	}
	var in ontologyfeatures.FeatureStatus
	if err := c.Bind(&in); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid status payload (MID-20261212-37)"})
	}
	store := newOntologyFeatureStore()
	out, err := store.UpdateStatus(c.Request().Context(), resolveFeatureTenantID(c, in.TenantID), c.Param("code"), in)
	if err != nil {
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"status": true, "item": out})
}

func DeleteOntologyFeatureStatus(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-519")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-52)"})
	}
	if !canManageFeatureVocab(c.Request().Context(), user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "not authorized to manage feature statuses (MID-20261212-55)"})
	}
	store := newOntologyFeatureStore()
	if err := store.DeleteStatus(c.Request().Context(), resolveFeatureTenantID(c, ""), c.Param("code")); err != nil {
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"status": true})
}

func ListOntologyFeatureTypes(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-520")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-70)"})
	}
	store := newOntologyFeatureStore()
	items, err := store.ListTypes(c.Request().Context(), resolveFeatureTenantID(c, ""))
	if err != nil {
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]interface{}{
		"status":     true,
		"items":      items,
		"can_manage": canManageFeatureVocab(c.Request().Context(), user),
	})
}

func CreateOntologyFeatureType(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-521")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-89)"})
	}
	if !canManageFeatureVocab(c.Request().Context(), user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "not authorized to manage feature types (MID-20261212-92)"})
	}
	var in ontologyfeatures.FeatureType
	if err := c.Bind(&in); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid type payload (MID-20261212-96)"})
	}
	in.CreatedBy = user.UserId
	store := newOntologyFeatureStore()
	out, err := store.CreateType(c.Request().Context(), resolveFeatureTenantID(c, in.TenantID), in)
	if err != nil {
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusCreated, map[string]interface{}{"status": true, "item": out})
}

func DeleteOntologyFeatureType(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-522")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-12)"})
	}
	if !canManageFeatureVocab(c.Request().Context(), user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "not authorized to manage feature types (MID-20261212-15)"})
	}
	store := newOntologyFeatureStore()
	if err := store.DeleteType(c.Request().Context(), resolveFeatureTenantID(c, ""), c.Param("code")); err != nil {
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"status": true})
}

func CreateOntologyFeatureSubtype(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-523")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-30)"})
	}
	if !canManageFeatureVocab(c.Request().Context(), user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "not authorized to manage feature subtypes (MID-20261212-33)"})
	}
	var in ontologyfeatures.FeatureSubtype
	if err := c.Bind(&in); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid subtype payload (MID-20261212-37)"})
	}
	in.CreatedBy = user.UserId
	store := newOntologyFeatureStore()
	out, err := store.CreateSubtype(c.Request().Context(), resolveFeatureTenantID(c, in.TenantID), c.Param("code"), in)
	if err != nil {
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusCreated, map[string]interface{}{"status": true, "item": out})
}

func DeleteOntologyFeatureSubtype(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-524")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261212-53)"})
	}
	if !canManageFeatureVocab(c.Request().Context(), user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "not authorized to manage feature subtypes (MID-20261212-56)"})
	}
	store := newOntologyFeatureStore()
	if err := store.DeleteSubtype(c.Request().Context(), resolveFeatureTenantID(c, ""), c.Param("code"), c.Param("subcode")); err != nil {
		return c.JSON(featureErrorStatus(err), errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"status": true})
}
