package cloudfiles

import (
	"context"
	"testing"
)

// A deleted PDF is previewed as it is, other kinds are refused, and the trash listing says each
// file's kind so the Explorer can pick its preview.
func TestTrashPreview(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	f.write(t, f.shared("plan/a.pdf"), "%PDF-1.4 test")
	f.write(t, f.shared("plan/b.md"), "b")
	for _, p := range []string{"plan/a.pdf", "plan/b.md"} {
		ok(t, f.s.Delete(ctx, owner, sharedLoc(f, p)))
	}
	trash, err := f.s.Trash(ctx, owner)
	ok(t, err)
	byName := map[string]TrashView{}
	for _, v := range trash {
		byName[v.Name] = v
	}
	if byName["a.pdf"].Kind != "pdf" || byName["b.md"].Kind != "markdown" {
		t.Fatalf("kinds: %+v", trash)
	}
	res, err := f.s.TrashPDF(ctx, owner, byName["a.pdf"].ID)
	ok(t, err)
	if res.Temporary || res.Path == "" {
		t.Fatalf("pdf result %+v", res)
	}
	_, err = f.s.TrashPDF(ctx, owner, byName["b.md"].ID)
	wantStatus(t, err, 400, "no_pdf")
	_, err = f.s.TrashPDF(ctx, bob, byName["a.pdf"].ID)
	wantStatus(t, err, 404, "not_found")
}
