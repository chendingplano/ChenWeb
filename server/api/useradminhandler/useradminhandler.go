package useradminhandler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/chendingplano/shared/go/api/auth"
	"github.com/labstack/echo/v4"
)

type listUsersResponse struct {
	Status       string               `json:"status"`
	Users        []*ApiTypes.UserInfo `json:"users"`
	Scope        string               `json:"scope"`
	CanManageAll bool                 `json:"can_manage_all"`
}

type roleCatalogEntry struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Status      string `json:"status"`
}

type updateUserRequest struct {
	FirstName string   `json:"first_name"`
	LastName  string   `json:"last_name"`
	Status    string   `json:"status"`
	Admin     bool     `json:"admin"`
	Roles     []string `json:"roles"`
}

var defaultRoleCatalog = []roleCatalogEntry{
	{Key: "admin", Label: "Administrator", Description: "Full administrative access.", Status: "active"},
	{Key: "root", Label: "Root", Description: "Reserved role; not intended for active use yet.", Status: "reserved"},
	{Key: "guest", Label: "Guest", Description: "Limited guest access.", Status: "active"},
	{Key: "dev", Label: "Developer", Description: "Engineering and development workflows.", Status: "active"},
	{Key: "k_engineer", Label: "Knowledge Engineer", Description: "Knowledge-system and taxonomy operations.", Status: "active"},
	{Key: "trial", Label: "Trial", Description: "Trial user access.", Status: "active"},
}

func getRoleCatalog() []roleCatalogEntry {
	roleKeys := appconfig.GetAccessRoles(roleCatalogKeys(defaultRoleCatalog))
	defaultByKey := make(map[string]roleCatalogEntry, len(defaultRoleCatalog))
	for _, role := range defaultRoleCatalog {
		defaultByKey[role.Key] = role
	}

	catalog := make([]roleCatalogEntry, 0, len(roleKeys))
	for _, key := range roleKeys {
		if role, ok := defaultByKey[key]; ok {
			catalog = append(catalog, role)
			continue
		}
		catalog = append(catalog, roleCatalogEntry{
			Key:         key,
			Label:       roleLabelFromKey(key),
			Description: "Project-configured access role.",
			Status:      "active",
		})
	}
	return catalog
}

func roleCatalogKeys(catalog []roleCatalogEntry) []string {
	keys := make([]string, 0, len(catalog))
	for _, role := range catalog {
		keys = append(keys, role.Key)
	}
	return keys
}

func roleLabelFromKey(key string) string {
	parts := strings.FieldsFunc(strings.TrimSpace(key), func(r rune) bool {
		return r == '_' || r == '-' || r == ' '
	})
	for i, part := range parts {
		part = strings.ToLower(part)
		if part == "" {
			continue
		}
		parts[i] = strings.ToUpper(part[:1]) + part[1:]
	}
	return strings.Join(parts, " ")
}

func requireAdmin(c echo.Context, loc string) (*ApiTypes.UserInfo, ApiTypes.RequestContext, error) {
	rc := EchoFactory.NewFromEcho(c, loc)
	currentUser := rc.IsAuthenticated()
	if currentUser == nil {
		return nil, rc, c.JSON(http.StatusUnauthorized, map[string]string{
			"error": "Authentication required",
			"loc":   "CWB_USR_010",
		})
	}

	if !currentUser.Admin && !currentUser.IsOwner && !slices.Contains(currentUser.Roles, "admin") {
		return nil, rc, c.JSON(http.StatusForbidden, map[string]string{
			"error": "Admin access required",
			"loc":   "CWB_USR_018",
		})
	}

	return currentUser, rc, nil
}

func requireAuthenticatedUser(c echo.Context, loc string) (*ApiTypes.UserInfo, ApiTypes.RequestContext, error) {
	rc := EchoFactory.NewFromEcho(c, loc)
	currentUser := rc.IsAuthenticated()
	if currentUser == nil {
		return nil, rc, c.JSON(http.StatusUnauthorized, map[string]string{
			"error": "Authentication required",
			"loc":   "CWB_USR_010",
		})
	}
	return currentUser, rc, nil
}

func canManageAllUsers(user *ApiTypes.UserInfo) bool {
	if user == nil {
		return false
	}
	if user.Admin || user.IsOwner {
		return true
	}
	for _, role := range user.Roles {
		role = strings.ToLower(strings.TrimSpace(role))
		if role == "admin" || role == "root" {
			return true
		}
	}
	return false
}

func userManagementStatus(user *ApiTypes.UserInfo) string {
	if user == nil {
		return "active"
	}
	if containsRole(user.Roles, "trial") {
		return "trial"
	}
	if strings.TrimSpace(strings.ToLower(user.UserStatus)) == "inactive" {
		return "inactive"
	}
	return "active"
}

func containsRole(roles []string, target string) bool {
	target = strings.ToLower(strings.TrimSpace(target))
	for _, role := range roles {
		if strings.ToLower(strings.TrimSpace(role)) == target {
			return true
		}
	}
	return false
}

func normalizeRoleKey(key string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(key)), " ", "_")
}

func isValidRoleStatus(status string) bool {
	return status == "active" || status == "reserved" || status == "disabled"
}

func ensureRolesSeeded(db *sql.DB) error {
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM kb.roles`).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	for _, role := range getRoleCatalog() {
		if _, err := db.Exec(
			`INSERT INTO kb.roles (key, label, description, status) VALUES ($1, $2, $3, $4) ON CONFLICT (key) DO NOTHING`,
			role.Key, role.Label, role.Description, role.Status,
		); err != nil {
			return err
		}
	}
	return nil
}

func listRolesFromDB(db *sql.DB) ([]roleCatalogEntry, error) {
	if err := ensureRolesSeeded(db); err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT key, label, description, status FROM kb.roles ORDER BY created_at DESC, key ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	roles := make([]roleCatalogEntry, 0)
	for rows.Next() {
		var r roleCatalogEntry
		if err := rows.Scan(&r.Key, &r.Label, &r.Description, &r.Status); err != nil {
			return nil, err
		}
		roles = append(roles, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return roles, nil
}

func ListRoles(c echo.Context) error {
	_, rc, err := requireAuthenticatedUser(c, "CWB_USR_001R")
	if err != nil {
		defer rc.Close()
		return err
	}
	defer rc.Close()
	logger := rc.GetLogger()

	if ApiTypes.SharedDBHandle == nil {
		return c.JSON(http.StatusOK, map[string]interface{}{
			"status": "ok",
			"roles":  getRoleCatalog(),
		})
	}

	roles, err := listRolesFromDB(ApiTypes.SharedDBHandle)
	if err != nil {
		logger.Error("failed to list roles from database", "error", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to retrieve roles (CWB_USR_002R)",
			"loc":   "CWB_USR_002R",
		})
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"status": "ok",
		"roles":  roles,
	})
}

func CreateRole(c echo.Context) error {
	currentUser, rc, err := requireAuthenticatedUser(c, "CWB_USR_003R")
	if err != nil {
		defer rc.Close()
		return err
	}
	defer rc.Close()
	logger := rc.GetLogger()

	if !canManageAllUsers(currentUser) {
		return c.JSON(http.StatusForbidden, map[string]string{
			"error": "Administrator privileges are required to manage roles (CWB_USR_004R)",
			"loc":   "CWB_USR_004R",
		})
	}

	var req roleCatalogEntry
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Invalid request payload (CWB_USR_005R)",
			"loc":   "CWB_USR_005R",
		})
	}

	req.Key = normalizeRoleKey(req.Key)
	req.Label = strings.TrimSpace(req.Label)
	req.Description = strings.TrimSpace(req.Description)
	if req.Status == "" {
		req.Status = "active"
	}
	if req.Key == "" || req.Label == "" || !isValidRoleStatus(req.Status) {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Role key, label, and valid status are required (CWB_USR_006R)",
			"loc":   "CWB_USR_006R",
		})
	}

	if ApiTypes.SharedDBHandle == nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Database handle is not initialized (CWB_USR_007R)",
			"loc":   "CWB_USR_007R",
		})
	}

	if err := ensureRolesSeeded(ApiTypes.SharedDBHandle); err != nil {
		logger.Error("failed to seed roles", "error", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to initialize roles (CWB_USR_008R)",
			"loc":   "CWB_USR_008R",
		})
	}

	var exists bool
	if err := ApiTypes.SharedDBHandle.QueryRow(`SELECT EXISTS(SELECT 1 FROM kb.roles WHERE key = $1)`, req.Key).Scan(&exists); err != nil {
		logger.Error("failed to check role existence", "key", req.Key, "error", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to create role (CWB_USR_009R)",
			"loc":   "CWB_USR_009R",
		})
	}
	if exists {
		return c.JSON(http.StatusConflict, map[string]string{
			"error": "Role already exists (CWB_USR_010R)",
			"loc":   "CWB_USR_010R",
		})
	}

	if _, err := ApiTypes.SharedDBHandle.Exec(
		`INSERT INTO kb.roles (key, label, description, status) VALUES ($1, $2, $3, $4)`,
		req.Key, req.Label, req.Description, req.Status,
	); err != nil {
		logger.Error("failed to insert role", "key", req.Key, "error", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to create role (CWB_USR_011R)",
			"loc":   "CWB_USR_011R",
		})
	}

	return c.JSON(http.StatusCreated, map[string]interface{}{
		"status": "ok",
		"role":   req,
	})
}

func UpdateRole(c echo.Context) error {
	currentUser, rc, err := requireAuthenticatedUser(c, "CWB_USR_012R")
	if err != nil {
		defer rc.Close()
		return err
	}
	defer rc.Close()
	logger := rc.GetLogger()

	if !canManageAllUsers(currentUser) {
		return c.JSON(http.StatusForbidden, map[string]string{
			"error": "Administrator privileges are required to manage roles (CWB_USR_013R)",
			"loc":   "CWB_USR_013R",
		})
	}

	targetKey := normalizeRoleKey(c.Param("key"))
	if targetKey == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Role key is required (CWB_USR_014R)",
			"loc":   "CWB_USR_014R",
		})
	}

	var req roleCatalogEntry
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Invalid request payload (CWB_USR_015R)",
			"loc":   "CWB_USR_015R",
		})
	}

	req.Key = normalizeRoleKey(req.Key)
	if req.Key == "" {
		req.Key = targetKey
	}
	req.Label = strings.TrimSpace(req.Label)
	req.Description = strings.TrimSpace(req.Description)
	if req.Status == "" {
		req.Status = "active"
	}
	if req.Label == "" || !isValidRoleStatus(req.Status) {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Role label and valid status are required (CWB_USR_016R)",
			"loc":   "CWB_USR_016R",
		})
	}

	if ApiTypes.SharedDBHandle == nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Database handle is not initialized (CWB_USR_017R)",
			"loc":   "CWB_USR_017R",
		})
	}

	res, err := ApiTypes.SharedDBHandle.Exec(
		`UPDATE kb.roles SET key = $1, label = $2, description = $3, status = $4, updated_at = NOW() WHERE key = $5`,
		req.Key, req.Label, req.Description, req.Status, targetKey,
	)
	if err != nil {
		logger.Error("failed to update role", "target_key", targetKey, "new_key", req.Key, "error", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to update role (CWB_USR_018R)",
			"loc":   "CWB_USR_018R",
		})
	}
	affected, err := res.RowsAffected()
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		logger.Error("failed to check updated rows", "target_key", targetKey, "error", err)
	}
	if affected == 0 {
		return c.JSON(http.StatusNotFound, map[string]string{
			"error": "Role not found (CWB_USR_019R)",
			"loc":   "CWB_USR_019R",
		})
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"status": "ok",
		"role":   req,
	})
}

func DeleteRole(c echo.Context) error {
	currentUser, rc, err := requireAuthenticatedUser(c, "CWB_USR_020R")
	if err != nil {
		defer rc.Close()
		return err
	}
	defer rc.Close()
	logger := rc.GetLogger()

	if !canManageAllUsers(currentUser) {
		return c.JSON(http.StatusForbidden, map[string]string{
			"error": "Administrator privileges are required to manage roles (CWB_USR_021R)",
			"loc":   "CWB_USR_021R",
		})
	}

	targetKey := normalizeRoleKey(c.Param("key"))
	if targetKey == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Role key is required (CWB_USR_022R)",
			"loc":   "CWB_USR_022R",
		})
	}

	if ApiTypes.SharedDBHandle == nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Database handle is not initialized (CWB_USR_023R)",
			"loc":   "CWB_USR_023R",
		})
	}

	res, err := ApiTypes.SharedDBHandle.Exec(`DELETE FROM kb.roles WHERE key = $1`, targetKey)
	if err != nil {
		logger.Error("failed to delete role", "key", targetKey, "error", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to delete role (CWB_USR_024R)",
			"loc":   "CWB_USR_024R",
		})
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return c.JSON(http.StatusNotFound, map[string]string{
			"error": "Role not found (CWB_USR_025R)",
			"loc":   "CWB_USR_025R",
		})
	}

	return c.JSON(http.StatusOK, map[string]string{
		"status": "ok",
	})
}

func ListUsers(c echo.Context) error {
	currentUser, rc, err := requireAuthenticatedUser(c, "CWB_USR_001")
	if err != nil {
		defer rc.Close()
		return err
	}
	defer rc.Close()
	logger := rc.GetLogger()
	canManageAll := canManageAllUsers(currentUser)

	if !canManageAll {
		user, err := auth.KratosGetIdentityByID(logger, currentUser.UserId)
		if err != nil {
			logger.Warn("failed to reload self identity for self-scoped user management", "identity_id", currentUser.UserId, "error", err)
			user = currentUser
		}
		return c.JSON(http.StatusOK, listUsersResponse{
			Status:       "ok",
			Users:        []*ApiTypes.UserInfo{user},
			Scope:        "self",
			CanManageAll: false,
		})
	}

	users, err := auth.KratosListAllIdentities(logger)
	if err != nil {
		logger.Error("failed to list kratos users", "error", err)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to retrieve users",
			"loc":   "CWB_USR_026",
		})
	}

	return c.JSON(http.StatusOK, listUsersResponse{
		Status:       "ok",
		Users:        users,
		Scope:        "all",
		CanManageAll: true,
	})
}

func UpdateUser(c echo.Context) error {
	currentUser, rc, err := requireAuthenticatedUser(c, "CWB_USR_030")
	if err != nil {
		defer rc.Close()
		return err
	}
	defer rc.Close()
	logger := rc.GetLogger()
	canManageAll := canManageAllUsers(currentUser)

	targetID := strings.TrimSpace(c.Param("id"))
	if targetID == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "User id is required",
			"loc":   "CWB_USR_039",
		})
	}

	var req updateUserRequest
	if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Invalid request body",
			"loc":   "CWB_USR_047",
		})
	}

	status := strings.ToLower(strings.TrimSpace(req.Status))
	if status == "" {
		status = "active"
	}
	if status != "active" && status != "inactive" && status != "trial" {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "status must be active, inactive, or trial",
			"loc":   "CWB_USR_064",
		})
	}

	existingUser, err := auth.KratosGetIdentityByID(logger, targetID)
	if err != nil {
		return c.JSON(http.StatusNotFound, map[string]string{
			"error": "User not found",
			"loc":   "CWB_USR_072",
		})
	}

	if !canManageAll && currentUser.UserId != targetID {
		return c.JSON(http.StatusForbidden, map[string]string{
			"error": "You may only manage your own account",
			"loc":   "CWB_USR_077",
		})
	}

	if !canManageAll {
		req.Admin = existingUser.Admin
		req.Roles = append([]string(nil), existingUser.Roles...)
		status = userManagementStatus(existingUser)
	}

	roles := normalizeRoles(req.Roles, req.Admin)
	switch status {
	case "trial":
		if !slices.Contains(roles, "trial") {
			roles = append(roles, "trial")
		}
	case "active":
		roles = removeRole(roles, "trial")
	}

	identityState := status
	if status == "trial" {
		identityState = "active"
	}

	if existingUser.IsOwner && !req.Admin {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Owner accounts must remain admin-enabled",
			"loc":   "CWB_USR_091",
		})
	}

	if currentUser.UserId == targetID && !req.Admin {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "You cannot remove your own admin access",
			"loc":   "CWB_USR_099",
		})
	}

	if err := auth.KratosUpdateIdentity(logger, existingUser.UserId, auth.KratosIdentityUpdate{
		Traits: map[string]interface{}{
			"name": map[string]interface{}{
				"first": strings.TrimSpace(req.FirstName),
				"last":  strings.TrimSpace(req.LastName),
			},
		},
		MetadataPublic: map[string]interface{}{
			"admin": req.Admin,
			"roles": roles,
		},
		State: &identityState,
	}); err != nil {
		logger.Error("failed to update kratos user", "error", err, "user_id", targetID)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to update user",
			"loc":   "CWB_USR_117",
		})
	}

	updatedUser, err := auth.KratosGetIdentityByID(logger, targetID)
	if err != nil {
		logger.Error("failed to load updated kratos user", "error", err, "user_id", targetID)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "User updated but could not be reloaded",
			"loc":   "CWB_USR_126",
		})
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"status": "ok",
		"user":   updatedUser,
	})
}

func DeleteUser(c echo.Context) error {
	currentUser, rc, err := requireAuthenticatedUser(c, "CWB_USR_140")
	if err != nil {
		defer rc.Close()
		return err
	}
	defer rc.Close()
	logger := rc.GetLogger()
	if !canManageAllUsers(currentUser) {
		return c.JSON(http.StatusForbidden, map[string]string{
			"error": "Admin or root access required",
			"loc":   "CWB_USR_141",
		})
	}

	targetID := strings.TrimSpace(c.Param("id"))
	if targetID == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "User id is required",
			"loc":   "CWB_USR_149",
		})
	}
	if currentUser.UserId == targetID {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "You cannot delete your own account",
			"loc":   "CWB_USR_156",
		})
	}

	existingUser, err := auth.KratosGetIdentityByID(logger, targetID)
	if err != nil {
		return c.JSON(http.StatusNotFound, map[string]string{
			"error": "User not found",
			"loc":   "CWB_USR_164",
		})
	}
	if existingUser.IsOwner {
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Owner accounts cannot be deleted",
			"loc":   "CWB_USR_171",
		})
	}

	if err := auth.KratosDeleteIdentity(logger, existingUser.UserId); err != nil {
		logger.Error("failed to delete kratos user", "error", err, "user_id", targetID)
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to delete user",
			"loc":   "CWB_USR_179",
		})
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"status":  "ok",
		"deleted": true,
		"id":      targetID,
	})
}

func normalizeRoles(roles []string, admin bool) []string {
	seen := make(map[string]struct{}, len(roles)+1)
	normalized := make([]string, 0, len(roles)+1)
	for _, role := range roles {
		role = strings.ToLower(strings.TrimSpace(role))
		if role == "" {
			continue
		}
		if _, ok := seen[role]; ok {
			continue
		}
		seen[role] = struct{}{}
		normalized = append(normalized, role)
	}
	if admin {
		if _, ok := seen["admin"]; !ok {
			normalized = append([]string{"admin"}, normalized...)
		}
	} else {
		normalized = removeRole(normalized, "admin")
	}
	return normalized
}

func removeRole(roles []string, target string) []string {
	filtered := make([]string, 0, len(roles))
	for _, role := range roles {
		if role == target {
			continue
		}
		filtered = append(filtered, role)
	}
	return filtered
}
