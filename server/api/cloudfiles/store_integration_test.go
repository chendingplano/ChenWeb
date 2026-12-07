package cloudfiles

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
	_ "github.com/lib/pq"
)

// TestSQLStoreAgainstPostgres runs the file service on the real tables. It runs only with
// CLOUDFILES_TEST_PG=1 and the database given by the standard PG* variables; it makes its own
// shared root and removes every row it made. It never touches existing roots or users.
func TestSQLStoreAgainstPostgres(t *testing.T) {
	if os.Getenv("CLOUDFILES_TEST_PG") != "1" {
		t.Skip("CLOUDFILES_TEST_PG=1 not set")
	}
	db, err := sql.Open("postgres", "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	// Cleanups run last-registered first: the database closes after the rows are removed.
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	if err := db.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	store := SQLStore{DB: func() *sql.DB { return db }}
	base := t.TempDir()
	folder, storeDir := filepath.Join(base, "shared"), filepath.Join(base, "store")
	for _, d := range []string{folder, storeDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	suffix := randomHex(4)
	owner := Caller{UserID: "it-owner-" + suffix, ValidRoles: []string{"it-role-" + suffix}}
	member := Caller{UserID: "it-member-" + suffix, Roles: []string{"IT-ROLE-" + suffix}, ValidRoles: owner.ValidRoles}
	root, err := store.CreateRoot(ctx, Root{Name: "it-shared-" + suffix, Folder: folder, Kind: "shared", CreatedBy: "it"}, owner.UserID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(`DELETE FROM kb.file_root_dirs WHERE id = $1`, root.ID) })

	s := &Service{Store: store, Settings: func() Settings {
		return Settings{
			Explorer: appconfig.ExplorerConfigSection{Hide: appconfig.DefaultExplorerHide, PreviewMaxMB: 1, EditMaxMB: 2, UploadMaxMB: 10, ConvertTimeoutSeconds: 30, DraftSeconds: 2},
			Files: appconfig.CloudFilesConfigSection{StoreDir: storeDir, NameMaxChars: 80, PathMaxChars: 200, TrashDays: 30,
				VersionWindowMinutes: 10, VersionDays: 30, VersionMax: 2},
		}
	}}
	top := Location{Space: "shared", RootID: root.ID}
	at := func(p string) Location { return Location{Space: "shared", RootID: root.ID, Path: p} }

	// The first owner shares a folder with a role, case-insensitively.
	_, aerr := s.MakeFolder(ctx, owner, top, "Specs")
	ok(t, aerr)
	_, aerr = s.AddGrant(ctx, owner, at("Specs"), "role", "it-role-"+suffix, "edit", true)
	ok(t, aerr)
	entries, aerr := s.SharedTop(ctx, member)
	ok(t, aerr)
	if len(entries) != 1 || entries[0].Name != "Specs" || entries[0].Level != "edit" {
		t.Fatalf("member's shared top = %+v", entries)
	}

	// Upload, edit with a draft, sync three times: versions are recorded and pruned to two.
	_, aerr = s.Upload(ctx, member, at("Specs"), "plan.md", strings.NewReader("v1"), false)
	ok(t, aerr)
	_, aerr = s.SaveDraft(ctx, member, at("Specs/plan.md"), "draft", fingerprintBytes([]byte("v1")), "w1", false)
	ok(t, aerr)
	drafts, err := store.DraftPaths(ctx, member.UserID, root.ID, "Specs")
	if err != nil || !drafts["Specs/plan.md"] {
		t.Fatalf("draft paths = %v, %v", drafts, err)
	}
	fp := fingerprintBytes([]byte("v1"))
	for _, text := range []string{"v2", "v3", "v4"} {
		res, serr := s.Sync(ctx, member, at("Specs/plan.md"), text, fp, "normal")
		ok(t, serr)
		fp = res.Fingerprint
	}
	if d, _ := s.GetDraft(ctx, member, at("Specs/plan.md")); d != nil {
		t.Fatal("the draft was not removed by the sync")
	}
	vs, aerr := s.Versions(ctx, member, at("Specs/plan.md"))
	ok(t, aerr)
	if len(vs) != 4 {
		t.Fatalf("versions before pruning = %d", len(vs))
	}
	ok(t, s.KeepVersion(ctx, member, vs[3].ID, true))
	if _, err := store.PruneVersions(ctx, s.now().AddDate(0, 0, -30), 2); err != nil {
		t.Fatal(err)
	}
	vs, _ = s.Versions(ctx, member, at("Specs/plan.md"))
	if len(vs) != 3 || !vs[2].Kept || !vs[0].Newest {
		t.Fatalf("after pruning, versions = %+v", vs)
	}
	fps, _ := store.Fingerprints(ctx, root.ID)
	if !fps[fp] {
		t.Fatal("fingerprints miss the newest version")
	}

	// Rename the folder: the role grant and the versions follow.
	_, aerr = s.Rename(ctx, owner, at("Specs"), "Specifications")
	ok(t, aerr)
	vs, aerr = s.Versions(ctx, member, at("Specifications/plan.md"))
	ok(t, aerr)
	if len(vs) != 3 {
		t.Fatalf("versions after the rename = %d", len(vs))
	}
	// A device's version keeps its device (openspec cloud-file-sync-service).
	dv, derr := store.InsertVersion(ctx, Version{RootID: root.ID, Path: "Specifications/plan.md", Fingerprint: vs[0].Fingerprint, Size: 1, Source: "device", UserID: member.UserID, DeviceID: 42})
	if derr != nil {
		t.Fatal(derr)
	}
	if newest, found, _ := store.NewestVersion(ctx, root.ID, "Specifications/plan.md"); !found || newest.ID != dv.ID || newest.DeviceID != 42 {
		t.Fatalf("device version = %+v", newest)
	}
	if v, _, _ := store.GetVersion(ctx, vs[0].ID); v.DeviceID != 0 {
		t.Fatalf("explorer version has device %d", v.DeviceID)
	}

	// Delete and restore through the trash.
	ok(t, s.Delete(ctx, member, at("Specifications/plan.md")))
	items, aerr := s.Trash(ctx, member)
	ok(t, aerr)
	if len(items) != 1 || items[0].Location.Path != "Specifications/plan.md" {
		t.Fatalf("trash = %+v", items)
	}
	_, aerr = s.Restore(ctx, member, items[0].ID)
	ok(t, aerr)
	if got, _ := os.ReadFile(filepath.Join(folder, "Specifications", "plan.md")); string(got) != "v4" {
		t.Fatalf("restored content = %q", got)
	}

	// Grants: the last owner stays; a removed role grant takes access away.
	grants, aerr := s.Grants(ctx, owner, at("Specifications"))
	ok(t, aerr)
	var roleGrant *GrantView
	for i := range grants {
		if grants[i].PrincipalType == "role" {
			roleGrant = &grants[i]
		}
	}
	if roleGrant == nil {
		t.Fatalf("grants = %+v", grants)
	}
	_, aerr = s.RemoveGrant(ctx, owner, roleGrant.ID)
	ok(t, aerr)
	if entries, _ := s.SharedTop(ctx, member); len(entries) != 0 {
		t.Fatalf("member still sees %+v", entries)
	}
	topGrants, _ := store.GrantsForRoot(ctx, root.ID)
	_, aerr = s.RemoveGrant(ctx, owner, topGrants[0].ID)
	wantCode(t, aerr, "last_owner")

	// Records under a path are removed together; expired trash is found by date.
	if err := store.DeletePathRecords(ctx, root.ID, "Specifications"); err != nil {
		t.Fatal(err)
	}
	if vs, _ := store.ListVersions(ctx, root.ID, "Specifications/plan.md"); len(vs) != 0 {
		t.Fatalf("versions left = %d", len(vs))
	}
	if expired, err := store.ExpiredTrash(ctx, s.now().AddDate(1, 0, 0)); err != nil {
		t.Fatal(err)
	} else {
		for _, item := range expired {
			if item.RootID == root.ID {
				t.Fatalf("restored item still in the trash table: %+v", item)
			}
		}
	}
}
