package cloudfiles

import (
	"context"
	"os"
	"strings"
	"testing"
)

// watcherWrite writes a shared file on disk and records it as the folder watch would.
func (f *syncFixture) watcherWrite(t *testing.T, rel, body string) SyncEvent {
	t.Helper()
	ctx := context.Background()
	f.write(t, f.shared(rel), body)
	f.s.recordPut(ctx, f.sharedRoot, rel, false, f.shared(rel), "", SourceWatcher)
	ev, _ := f.sync.FileEvents(ctx, f.sharedRoot.ID, rel, 0, 1)
	if len(ev) == 0 {
		t.Fatalf("nothing recorded for %s", rel)
	}
	return ev[0]
}

func TestChangesFoundOnDiskAreAttributedToChatSessions(t *testing.T) {
	f := newLockFixture(t)
	ctx := context.Background()
	f.s.UserNames = func(_ context.Context, ids []string) map[string]string {
		out := map[string]string{}
		for _, id := range ids {
			out[id] = strings.ToUpper(id)
		}
		return out
	}
	f.scan(ctx)

	// No session is working: the change came from outside SemOS.
	e := f.watcherWrite(t, "plan/a.md", "outside")
	if e.Source != SourceWatcher || e.Attribution != AttributionUnknown || !strings.Contains(e.Reason, "outside SemOS") {
		t.Fatalf("no session: %+v", e)
	}

	// Bob's turn names the file in a write tool: exact.
	bobTurn := f.s.StartTurn(ctx, bob, "claude-code")
	bobTurn.SetSession("bob-session")
	bobTurn.Wrote([]string{f.shared("plan/a.md")})
	e = f.watcherWrite(t, "plan/a.md", "bob's assistant")
	if e.Source != SourceAssistant || e.UserID != bob.UserID || e.Assistant != "claude-code" || e.SessionID != "bob-session" || e.Attribution != AttributionExact {
		t.Fatalf("exact: %+v", e)
	}
	// No write tool named plan/b.md, but Bob's is the only session that may write there: likely.
	e = f.watcherWrite(t, "plan/b.md", "by shell")
	if e.UserID != bob.UserID || e.Attribution != AttributionLikely {
		t.Fatalf("likely: %+v", e)
	}
	// The owner's session works there too: not known, both named.
	ownerTurn := f.s.StartTurn(ctx, owner, "codex")
	e = f.watcherWrite(t, "plan/b.md", "by someone's shell")
	if e.Source != SourceWatcher || e.Attribution != AttributionUnknown || !strings.Contains(e.Reason, "U-BOB (claude-code)") || !strings.Contains(e.Reason, "U-OWNER (codex)") {
		t.Fatalf("unknown: %+v", e)
	}
	// Alice may only view the folder, so her session is never a candidate.
	f.s.StartTurn(ctx, alice, "pi")
	if e = f.watcherWrite(t, "plan/a.md", "again"); e.UserID != bob.UserID || e.Attribution != AttributionExact {
		t.Fatalf("exact with others working: %+v", e)
	}

	// Bob locks a.md: his own session's change is not marked; the owner's is.
	_, err := f.s.LockFile(ctx, bob, sharedLoc(f, "plan/a.md"), 0)
	ok(t, err)
	if e = f.watcherWrite(t, "plan/a.md", "bob under his lock"); e.LockedBy != "" {
		t.Fatalf("holder's own session marked: %+v", e)
	}
	bobTurn.End()
	ownerTurn.Wrote([]string{f.shared("plan/a.md")})
	f.clock = f.clock.Add(2 * attributionSlack) // Bob's write and turn are now too long ago
	ownerTurn.Wrote([]string{f.shared("plan/a.md")})
	if e = f.watcherWrite(t, "plan/a.md", "owner over bob's lock"); e.UserID != owner.UserID || e.Attribution != AttributionExact || e.LockedBy != bob.UserID {
		t.Fatalf("changed while locked: %+v", e)
	}
	// The holder sees it in their own history.
	mine, aerr := f.s.UserHistory(ctx, bob, 0, 1)
	ok(t, aerr)
	if mine.Events[0].LockedBy != bob.UserID || mine.Events[0].Mine || mine.Events[0].SessionID != "" {
		t.Fatalf("bob's history shows %+v", mine.Events[0])
	}
}

// A rename on disk becomes a rename, not a delete and a new file: by the watch and by the scan.
func TestRenamesOnDiskKeepTheFileTogether(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	_ = os.MkdirAll(f.cloud(alice, ""), 0o755)
	f.startWatcher(t)
	f.write(t, f.cloud(alice, "notes/a.md"), "content")
	f.waitChanges(t, "put:notes put:notes/a.md")
	if err := os.Rename(f.cloud(alice, "notes/a.md"), f.cloud(alice, "notes/b.md")); err != nil {
		t.Fatal(err)
	}
	f.waitChanges(t, "put:notes put:notes/a.md move:notes/b.md<notes/a.md")
	if err := os.Rename(f.cloud(alice, "notes"), f.cloud(alice, "kept")); err != nil {
		t.Fatal(err)
	}
	f.waitChanges(t, "put:notes put:notes/a.md move:notes/b.md<notes/a.md move:kept<notes")
	page, err := f.s.FileHistory(ctx, alice, cloudLoc("kept/b.md"), 0, 0)
	ok(t, err)
	got := []string{}
	for _, e := range page.Events {
		got = append(got, e.Kind+":"+e.Path+"<"+e.OldPath)
	}
	if strings.Join(got, " ") != "rename:kept<notes rename:notes/b.md<notes/a.md create:notes/a.md<" {
		t.Fatalf("history = %v", got)
	}
	vs, _ := f.store.ListVersions(ctx, f.userRoot.ID, alice.UserID+"/kept/b.md")
	if len(vs) == 0 {
		t.Fatal("the versions did not follow the renames")
	}
}

func TestReconcileScanFindsRenames(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	f.write(t, f.cloud(alice, "x/one.md"), "same")
	f.scan(ctx)
	if err := os.Rename(f.cloud(alice, "x/one.md"), f.cloud(alice, "x/two.md")); err != nil {
		t.Fatal(err)
	}
	f.write(t, f.cloud(alice, "x/gone.md"), "will go")
	f.scan(ctx)
	_ = os.Remove(f.cloud(alice, "x/gone.md"))
	f.scan(ctx)
	page, err := f.s.FileHistory(ctx, alice, cloudLoc("x/two.md"), 0, 0)
	ok(t, err)
	if historyKinds(page) != "rename/watcher create/watcher" {
		t.Fatalf("history = %q", historyKinds(page))
	}
	gone, err := f.s.FileHistory(ctx, alice, cloudLoc("x/gone.md"), 0, 0)
	ok(t, err)
	if historyKinds(gone) != "delete/watcher create/watcher" {
		t.Fatalf("gone history = %q", historyKinds(gone))
	}
}
