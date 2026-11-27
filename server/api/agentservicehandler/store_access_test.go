package agentservicehandler

import (
	"testing"

	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
)

// A grant alone does not offer a store to an agent run: the user's roles must also be on the
// store's access-role list (openspec knowledge-store-membership).
func TestStoresAllowedByRoleNeedsRoleAndGrant(t *testing.T) {
	previous := appconfig.AppConfig.System.AccessRoles
	appconfig.AppConfig.System.AccessRoles = []string{"admin", "k_engineer"}
	t.Cleanup(func() { appconfig.AppConfig.System.AccessRoles = previous })

	stores := []GrantedKnowledgeStore{
		{ID: "7", Name: "Research", AccessRole: []string{"k_engineer"}},
		{ID: "8", Name: "Customer A", AccessRole: []string{"admin"}},
		{ID: "9", Name: "Unset"},                           // access roles never set
		{ID: "10", Name: "Closed", AccessRole: []string{}}, // empty list: no one
	}
	got := storesAllowedByRole(stores, []string{"k_engineer"})
	if len(got) != 1 || got[0].ID != "7" {
		t.Fatalf("stores = %+v, want only store 7", got)
	}
}
