package cloudfiles

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/chendingplano/deepdoc/server/api/devplan"
	"github.com/chendingplano/deepdoc/server/api/pageconfighandler"
	"github.com/chendingplano/deepdoc/server/api/researchdiary"
)

const (
	ResearchFolderDiary    = "agent_docs"
	ResearchFolderDevPlans = "dev-plans"
)

// ResearchAccess reports which Research document folders the caller may access.
type ResearchAccess struct {
	Diary    bool `json:"diary"`
	DevPlans bool `json:"dev_plans"`
}

// ResearchBridge connects the Chat Explorer's "research" space to the PostgreSQL-backed
// Research Diary and Development Plan stores and their materialized Markdown mirror on disk.
type ResearchBridge interface {
	Access(ctx context.Context, c Caller) ResearchAccess
	List(ctx context.Context, c Caller, rel string) (*Listing, *apiError)
	ResolveFile(ctx context.Context, c Caller, rel string) (diskPath, folder, name string, err *apiError)
	GetDraft(ctx context.Context, c Caller, rel string) (*DraftView, *apiError)
	SaveDraft(ctx context.Context, c Caller, rel, body, baseFP, editorID string) (*DraftView, *apiError)
	DiscardDraft(ctx context.Context, c Caller, rel string) *apiError
	Sync(ctx context.Context, c Caller, rel, body string) (*SyncResult, *apiError)
	ListVersions(ctx context.Context, c Caller, rel string) ([]VersionView, *apiError)
	VersionContent(ctx context.Context, c Caller, folder string, versionID int64) (content, filename string, err *apiError)
	RestoreVersion(ctx context.Context, c Caller, folder string, versionID int64) (*SyncResult, *apiError)
	KeepVersion(ctx context.Context, c Caller, folder string, versionID int64, kept bool) *apiError
	CheckDiskPath(ctx context.Context, c Caller, absPath string) (matched bool, hasDraft bool, loc Location, err *apiError)
	MountDirs(ctx context.Context, c Caller) []Mount
}

// SQLResearchBridge implements ResearchBridge using the project PostgreSQL database and disk mirror.
type SQLResearchBridge struct {
	DB        func() *sql.DB
	StoreDir  func() string
	UserNames func(ctx context.Context, ids []string) map[string]string
}

func (b *SQLResearchBridge) db() *sql.DB {
	if b == nil || b.DB == nil {
		return nil
	}
	return b.DB()
}

func (b *SQLResearchBridge) dir(folder string) string {
	if b == nil || b.StoreDir == nil {
		return ""
	}
	root := strings.TrimSpace(b.StoreDir())
	if root == "" {
		return ""
	}
	if folder == "" {
		return filepath.Join(root, "research")
	}
	return filepath.Join(root, "research", folder)
}

func (b *SQLResearchBridge) names(ctx context.Context, ids []string) map[string]string {
	if b == nil || b.UserNames == nil || len(ids) == 0 {
		return map[string]string{}
	}
	return b.UserNames(ctx, ids)
}

// Access checks kb.page_config (overlay model) for development/research-diary and research-dev-plans.
func (b *SQLResearchBridge) Access(ctx context.Context, c Caller) ResearchAccess {
	db := b.db()
	if db == nil {
		return ResearchAccess{}
	}
	return ResearchAccess{
		Diary:    pageconfighandler.CanAccessEntry(ctx, db, "development", "research-diary", c.Roles, c.ValidRoles),
		DevPlans: pageconfighandler.CanAccessEntry(ctx, db, "development", "research-dev-plans", c.Roles, c.ValidRoles),
	}
}

func splitResearchRel(rel string) (folder, name string) {
	rel = strings.Trim(strings.TrimSpace(rel), "/")
	if rel == "" {
		return "", ""
	}
	parts := strings.SplitN(rel, "/", 2)
	if len(parts) == 1 {
		return parts[0], ""
	}
	return parts[0], parts[1]
}

func (b *SQLResearchBridge) checkFolderAccess(ctx context.Context, c Caller, folder string) *apiError {
	acc := b.Access(ctx, c)
	switch folder {
	case ResearchFolderDiary:
		if !acc.Diary {
			return fail(http.StatusForbidden, "not_allowed", "You do not have access to Research Diary", "MID-20261211-12")
		}
		return nil
	case ResearchFolderDevPlans:
		if !acc.DevPlans {
			return fail(http.StatusForbidden, "not_allowed", "You do not have access to Development Plan", "MID-20261211-17")
		}
		return nil
	default:
		return fail(http.StatusNotFound, "not_found", "This research folder does not exist", "MID-20261211-21")
	}
}

func (b *SQLResearchBridge) List(ctx context.Context, c Caller, rel string) (*Listing, *apiError) {
	db := b.db()
	if db == nil {
		return nil, fail(500, "internal", "Database unavailable", "MID-20261211-28")
	}
	folder, name := splitResearchRel(rel)
	if name != "" && (folder != ResearchFolderDiary || strings.Contains(name, "/")) {
		return nil, badRequest("not_folder", "This item is not a folder", "MID-20261211-32")
	}
	if folder == "" {
		acc := b.Access(ctx, c)
		items := []Item{}
		now := time.Now()
		if acc.Diary {
			dDir := b.dir(ResearchFolderDiary)
			items = append(items, Item{
				Name:          "Agent Docs",
				Path:          ResearchFolderDiary,
				IsFolder:      true,
				Modified:      now,
				CanEdit:       false,
				AssistantPath: assistantPath(dDir, true),
			})
		}
		if acc.DevPlans {
			pDir := b.dir(ResearchFolderDevPlans)
			items = append(items, Item{
				Name:          "Development Plan",
				Path:          ResearchFolderDevPlans,
				IsFolder:      true,
				Modified:      now,
				CanEdit:       false,
				AssistantPath: assistantPath(pDir, true),
			})
		}
		return &Listing{
			Location:      Location{Space: "research", Path: ""},
			Items:         items,
			Total:         len(items),
			Level:         LevelView.String(),
			CanEdit:       false,
			AssistantPath: assistantPath(b.dir(""), true),
		}, nil
	}

	if err := b.checkFolderAccess(ctx, c, folder); err != nil {
		return nil, err
	}
	dir := b.dir(folder)
	if dir == "" {
		return nil, fail(http.StatusServiceUnavailable, "not_set_up", "Agent Docs storage is not set up: AGENT_DOC_STORE_DIR is not set", "MID-20261211-75")
	}
	items := []Item{}

	locPath := folder
	listDir := dir
	switch folder {
	case ResearchFolderDiary:
		diaries, err := researchdiary.SyncAllMirror(ctx, db, dir)
		if err != nil {
			return nil, fail(500, "internal", "Research diaries could not be listed", "MID-20261211-80")
		}
		if name == "" {
			seen := map[string]time.Time{}
			if types, terr := researchdiary.ListTypes(ctx, db); terr == nil {
				for _, t := range types {
					sub := researchdiary.TypeSubdir(t.Code)
					if _, ok := seen[sub]; !ok {
						seen[sub] = time.Time{}
					}
				}
			}
			for i := range diaries {
				sub := researchdiary.TypeSubdir(diaries[i].DiaryType)
				if prev, ok := seen[sub]; !ok || diaries[i].UpdatedAt.After(prev) {
					seen[sub] = diaries[i].UpdatedAt
				}
			}
			now := time.Now()
			for sub, mod := range seen {
				if mod.IsZero() {
					mod = now
				}
				items = append(items, Item{
					Name:          sub,
					Path:          joinRel(ResearchFolderDiary, sub),
					IsFolder:      true,
					Modified:      mod,
					CanEdit:       false,
					AssistantPath: assistantPath(filepath.Join(dir, sub), true),
				})
			}
		} else {
			locPath = joinRel(ResearchFolderDiary, name)
			listDir = filepath.Join(dir, name)
			drafts, _ := researchdiary.AutosavedDiaryIDs(ctx, db, c.UserID)
			for i := range diaries {
				d := &diaries[i]
				if researchdiary.TypeSubdir(d.DiaryType) != name {
					continue
				}
				fname := researchdiary.Filename(d)
				disk := filepath.Join(dir, name, fname)
				size := int64(len(researchdiary.RenderMarkdown(d)))
				if info, serr := os.Stat(disk); serr == nil {
					size = info.Size()
				}
				items = append(items, Item{
					Name:          fname,
					Path:          joinRel(locPath, fname),
					IsFolder:      false,
					Size:          size,
					Modified:      d.UpdatedAt,
					Kind:          "markdown",
					HasDraft:      drafts[d.ID],
					CanEdit:       true,
					AssistantPath: disk,
				})
			}
		}
	case ResearchFolderDevPlans:
		plans, err := devplan.SyncAllMirror(ctx, db, dir)
		if err != nil {
			return nil, fail(500, "internal", "Development plans could not be listed", "MID-20261211-05")
		}
		drafts, _ := devplan.AutosavedPlanIDs(ctx, db, c.UserID)
		for i := range plans {
			p := &plans[i]
			fname := devplan.Filename(p)
			disk := filepath.Join(dir, fname)
			size := int64(len(devplan.RenderMarkdown(p)))
			if info, serr := os.Stat(disk); serr == nil {
				size = info.Size()
			}
			items = append(items, Item{
				Name:          fname,
				Path:          joinRel(ResearchFolderDevPlans, fname),
				IsFolder:      false,
				Size:          size,
				Modified:      p.UpdatedAt,
				Kind:          "markdown",
				HasDraft:      drafts[p.ID],
				CanEdit:       true,
				AssistantPath: disk,
			})
		}
	}

	sort.Slice(items, func(i, j int) bool {
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})
	return &Listing{
		Location:      Location{Space: "research", Path: locPath},
		Items:         items,
		Total:         len(items),
		Level:         LevelEdit.String(),
		CanEdit:       false,
		AssistantPath: assistantPath(listDir, true),
	}, nil
}

func (b *SQLResearchBridge) ResolveFile(ctx context.Context, c Caller, rel string) (string, string, string, *apiError) {
	db := b.db()
	if db == nil {
		return "", "", "", fail(500, "internal", "Database unavailable", "MID-20261211-48")
	}
	folder, name := splitResearchRel(rel)
	if err := b.checkFolderAccess(ctx, c, folder); err != nil {
		return "", "", "", err
	}
	if name == "" || strings.Count(name, "/") > 1 || (folder != ResearchFolderDiary && strings.Contains(name, "/")) || (folder == ResearchFolderDiary && !strings.Contains(name, "/") && !strings.HasSuffix(name, ".md")) {
		return "", "", "", badRequest("not_file", "This item is a folder", "MID-20261211-55")
	}
	dir := b.dir(folder)
	if dir == "" {
		return "", "", "", fail(http.StatusServiceUnavailable, "not_set_up", "Agent Docs storage is not set up: AGENT_DOC_STORE_DIR is not set", "MID-20261211-60")
	}
	switch folder {
	case ResearchFolderDiary:
		d, err := researchdiary.ResolveByFilename(ctx, db, name)
		if errors.Is(err, researchdiary.ErrNotFound) {
			return "", "", "", fail(http.StatusNotFound, "not_found", "This diary does not exist", "MID-20261211-62")
		}
		if err != nil {
			return "", "", "", fail(500, "internal", "The diary could not be read", "MID-20261211-65")
		}
		disk, werr := researchdiary.MirrorWrite(dir, d)
		if werr != nil {
			return "", "", "", fail(500, "internal", "The diary file could not be materialized", "MID-20261211-69")
		}
		return disk, folder, name, nil
	case ResearchFolderDevPlans:
		p, err := devplan.ResolveByFilename(ctx, db, name)
		if errors.Is(err, devplan.ErrNotFound) {
			return "", "", "", fail(http.StatusNotFound, "not_found", "This development plan does not exist", "MID-20261211-75")
		}
		if err != nil {
			return "", "", "", fail(500, "internal", "The development plan could not be read", "MID-20261211-78")
		}
		disk, werr := devplan.MirrorWrite(dir, p)
		if werr != nil {
			return "", "", "", fail(500, "internal", "The development plan file could not be materialized", "MID-20261211-82")
		}
		return disk, folder, name, nil
	default:
		return "", "", "", fail(http.StatusNotFound, "not_found", "This research folder does not exist", "MID-20261211-86")
	}
}

func (b *SQLResearchBridge) GetDraft(ctx context.Context, c Caller, rel string) (*DraftView, *apiError) {
	db := b.db()
	if db == nil {
		return nil, fail(500, "internal", "Database unavailable", "MID-20261211-93")
	}
	folder, name := splitResearchRel(rel)
	if err := b.checkFolderAccess(ctx, c, folder); err != nil {
		return nil, err
	}
	switch folder {
	case ResearchFolderDiary:
		d, err := researchdiary.ResolveByFilename(ctx, db, name)
		if err != nil {
			return nil, nil
		}
		a, err := researchdiary.GetAutosave(ctx, db, d.ID, c.UserID)
		if err != nil {
			return nil, fail(500, "internal", "Your draft could not be read", "MID-20261211-06")
		}
		if a == nil {
			return nil, nil
		}
		fp := fingerprintBytes([]byte(researchdiary.RenderMarkdown(d)))
		return &DraftView{
			Body:            researchdiary.RenderAutosaveMarkdown(a),
			BaseFingerprint: fp,
			EditorID:        "research-autosave",
			UpdatedAt:       a.UpdatedAt,
			FileExists:      true,
		}, nil
	case ResearchFolderDevPlans:
		p, err := devplan.ResolveByFilename(ctx, db, name)
		if err != nil {
			return nil, nil
		}
		a, err := devplan.GetAutosave(ctx, db, p.ID, c.UserID)
		if err != nil {
			return nil, fail(500, "internal", "Your draft could not be read", "MID-20261211-26")
		}
		if a == nil {
			return nil, nil
		}
		fp := fingerprintBytes([]byte(devplan.RenderMarkdown(p)))
		return &DraftView{
			Body:            devplan.RenderAutosaveMarkdown(a),
			BaseFingerprint: fp,
			EditorID:        "research-autosave",
			UpdatedAt:       a.UpdatedAt,
			FileExists:      true,
		}, nil
	default:
		return nil, fail(http.StatusNotFound, "not_found", "This research folder does not exist", "MID-20261211-40")
	}
}

func (b *SQLResearchBridge) SaveDraft(ctx context.Context, c Caller, rel, body, baseFP, editorID string) (*DraftView, *apiError) {
	db := b.db()
	if db == nil {
		return nil, fail(500, "internal", "Database unavailable", "MID-20261211-47")
	}
	folder, name := splitResearchRel(rel)
	if err := b.checkFolderAccess(ctx, c, folder); err != nil {
		return nil, err
	}
	switch folder {
	case ResearchFolderDiary:
		d, err := researchdiary.ResolveByFilename(ctx, db, name)
		if errors.Is(err, researchdiary.ErrNotFound) {
			return nil, fail(http.StatusNotFound, "not_found", "This diary does not exist", "MID-20261211-56")
		}
		if err != nil {
			return nil, fail(500, "internal", "The diary could not be read", "MID-20261211-59")
		}
		in := researchdiary.ParseMarkdown(body, d)
		if imgsDir := researchdiary.ImagesDir(); imgsDir != "" {
			if rewritten, ierr := researchdiary.ExtractAndStoreImages(in.Content, imgsDir); ierr == nil {
				in.Content = rewritten
			}
		}
		a, err := researchdiary.UpsertAutosave(ctx, db, d.ID, c.UserID, in)
		if err != nil {
			return nil, fail(500, "internal", "Your draft could not be saved", "MID-20261211-64")
		}
		return &DraftView{
			Body:            body,
			BaseFingerprint: baseFP,
			EditorID:        editorID,
			UpdatedAt:       a.UpdatedAt,
			FileExists:      true,
		}, nil
	case ResearchFolderDevPlans:
		p, err := devplan.ResolveByFilename(ctx, db, name)
		if errors.Is(err, devplan.ErrNotFound) {
			return nil, fail(http.StatusNotFound, "not_found", "This development plan does not exist", "MID-20261211-76")
		}
		if err != nil {
			return nil, fail(500, "internal", "The development plan could not be read", "MID-20261211-79")
		}
		in := devplan.ParseMarkdown(body, p)
		a, err := devplan.UpsertAutosave(ctx, db, p.ID, c.UserID, in)
		if err != nil {
			return nil, fail(500, "internal", "Your draft could not be saved", "MID-20261211-84")
		}
		return &DraftView{
			Body:            body,
			BaseFingerprint: baseFP,
			EditorID:        editorID,
			UpdatedAt:       a.UpdatedAt,
			FileExists:      true,
		}, nil
	default:
		return nil, fail(http.StatusNotFound, "not_found", "This research folder does not exist", "MID-20261211-94")
	}
}

func (b *SQLResearchBridge) DiscardDraft(ctx context.Context, c Caller, rel string) *apiError {
	db := b.db()
	if db == nil {
		return fail(500, "internal", "Database unavailable", "MID-20261211-01")
	}
	folder, name := splitResearchRel(rel)
	if err := b.checkFolderAccess(ctx, c, folder); err != nil {
		return err
	}
	switch folder {
	case ResearchFolderDiary:
		d, err := researchdiary.ResolveByFilename(ctx, db, name)
		if err != nil {
			return nil
		}
		if err := researchdiary.DeleteAutosave(ctx, db, d.ID, c.UserID); err != nil {
			return fail(500, "internal", "Your draft could not be removed", "MID-20261211-14")
		}
		return nil
	case ResearchFolderDevPlans:
		p, err := devplan.ResolveByFilename(ctx, db, name)
		if err != nil {
			return nil
		}
		if err := devplan.DeleteAutosave(ctx, db, p.ID, c.UserID); err != nil {
			return fail(500, "internal", "Your draft could not be removed", "MID-20261211-24")
		}
		return nil
	default:
		return fail(http.StatusNotFound, "not_found", "This research folder does not exist", "MID-20261211-28")
	}
}

func (b *SQLResearchBridge) Sync(ctx context.Context, c Caller, rel, body string) (*SyncResult, *apiError) {
	db := b.db()
	if db == nil {
		return nil, fail(500, "internal", "Database unavailable", "MID-20261211-35")
	}
	folder, name := splitResearchRel(rel)
	if err := b.checkFolderAccess(ctx, c, folder); err != nil {
		return nil, err
	}
	dir := b.dir(folder)
	switch folder {
	case ResearchFolderDiary:
		d, err := researchdiary.ResolveByFilename(ctx, db, name)
		if errors.Is(err, researchdiary.ErrNotFound) {
			return nil, fail(http.StatusNotFound, "not_found", "This diary does not exist", "MID-20261211-45")
		}
		if err != nil {
			return nil, fail(500, "internal", "The diary could not be read", "MID-20261211-48")
		}
		in := researchdiary.ParseMarkdown(body, d)
		if imgsDir := researchdiary.ImagesDir(); imgsDir != "" {
			if rewritten, ierr := researchdiary.ExtractAndStoreImages(in.Content, imgsDir); ierr == nil {
				in.Content = rewritten
			}
		}
		updated, err := researchdiary.Update(ctx, db, d.ID, in)
		if errors.Is(err, researchdiary.ErrDuplicateDocumentID) {
			return nil, fail(http.StatusConflict, "name_taken", "Document ID already exists", "MID-20261211-53")
		}
		if err != nil {
			return nil, fail(500, "internal", "The diary could not be saved", "MID-20261211-56")
		}
		_ = researchdiary.DeleteAutosave(ctx, db, updated.ID, c.UserID)
		ver, _ := researchdiary.RecordVersion(ctx, db, updated, "explorer", c.UserID)
		if researchdiary.RelPath(d) != researchdiary.RelPath(updated) {
			researchdiary.MirrorDelete(dir, d)
		}
		_, _ = researchdiary.MirrorWrite(dir, updated)
		md := researchdiary.RenderMarkdown(updated)
		var vid int64
		if ver != nil {
			vid = ver.ID
		}
		return &SyncResult{
			Fingerprint: fingerprintBytes([]byte(md)),
			VersionID:   vid,
			Location:    Location{Space: "research", Path: joinRel(ResearchFolderDiary, researchdiary.RelPath(updated))},
		}, nil
	case ResearchFolderDevPlans:
		p, err := devplan.ResolveByFilename(ctx, db, name)
		if errors.Is(err, devplan.ErrNotFound) {
			return nil, fail(http.StatusNotFound, "not_found", "This development plan does not exist", "MID-20261211-75")
		}
		if err != nil {
			return nil, fail(500, "internal", "The development plan could not be read", "MID-20261211-78")
		}
		in := devplan.ParseMarkdown(body, p)
		updated, err := devplan.Update(ctx, db, p.ID, c.UserID, in)
		if err != nil {
			return nil, fail(500, "internal", "The development plan could not be saved", "MID-20261211-83")
		}
		_ = devplan.DeleteAutosave(ctx, db, updated.ID, c.UserID)
		ver, _ := devplan.RecordVersion(ctx, db, updated, "explorer", c.UserID)
		if devplan.Filename(p) != devplan.Filename(updated) {
			devplan.MirrorDelete(dir, p)
		}
		_, _ = devplan.MirrorWrite(dir, updated)
		md := devplan.RenderMarkdown(updated)
		var vid int64
		if ver != nil {
			vid = ver.ID
		}
		return &SyncResult{
			Fingerprint: fingerprintBytes([]byte(md)),
			VersionID:   vid,
			Location:    Location{Space: "research", Path: joinRel(ResearchFolderDevPlans, devplan.Filename(updated))},
		}, nil
	default:
		return nil, fail(http.StatusNotFound, "not_found", "This research folder does not exist", "MID-20261211-01")
	}
}

func (b *SQLResearchBridge) ListVersions(ctx context.Context, c Caller, rel string) ([]VersionView, *apiError) {
	db := b.db()
	if db == nil {
		return nil, fail(500, "internal", "Database unavailable", "MID-20261211-08")
	}
	folder, name := splitResearchRel(rel)
	if err := b.checkFolderAccess(ctx, c, folder); err != nil {
		return nil, err
	}
	switch folder {
	case ResearchFolderDiary:
		d, err := researchdiary.ResolveByFilename(ctx, db, name)
		if errors.Is(err, researchdiary.ErrNotFound) {
			return nil, fail(http.StatusNotFound, "not_found", "This diary does not exist", "MID-20261211-18")
		}
		if err != nil {
			return nil, fail(500, "internal", "The diary could not be read", "MID-20261211-21")
		}
		vs, err := researchdiary.ListVersions(ctx, db, d.ID)
		if err != nil {
			return nil, fail(500, "internal", "The versions could not be read", "MID-20261211-25")
		}
		ids := make([]string, 0, len(vs))
		for _, v := range vs {
			if v.UserID != "" {
				ids = append(ids, v.UserID)
			}
		}
		userNames := b.names(ctx, ids)
		out := make([]VersionView, 0, len(vs))
		for i, v := range vs {
			src := v.Source
			if src == "page" {
				src = "explorer"
			}
			out = append(out, VersionView{
				Version: Version{
					ID:        v.ID,
					Path:      rel,
					Size:      v.Size,
					Source:    src,
					UserID:    v.UserID,
					Kept:      v.Kept,
					CreatedAt: v.CreatedAt,
					UpdatedAt: v.CreatedAt,
				},
				UserName: userNames[v.UserID],
				Newest:   i == 0,
			})
		}
		return out, nil
	case ResearchFolderDevPlans:
		p, err := devplan.ResolveByFilename(ctx, db, name)
		if errors.Is(err, devplan.ErrNotFound) {
			return nil, fail(http.StatusNotFound, "not_found", "This development plan does not exist", "MID-20261211-58")
		}
		if err != nil {
			return nil, fail(500, "internal", "The development plan could not be read", "MID-20261211-61")
		}
		vs, err := devplan.ListVersions(ctx, db, p.ID)
		if err != nil {
			return nil, fail(500, "internal", "The versions could not be read", "MID-20261211-65")
		}
		ids := make([]string, 0, len(vs))
		for _, v := range vs {
			if v.UserID != "" {
				ids = append(ids, v.UserID)
			}
		}
		userNames := b.names(ctx, ids)
		out := make([]VersionView, 0, len(vs))
		for i, v := range vs {
			src := v.ChangeSource
			if src == "page" {
				src = "explorer"
			}
			out = append(out, VersionView{
				Version: Version{
					ID:        v.ID,
					Path:      rel,
					Size:      v.Size,
					Source:    src,
					UserID:    v.UserID,
					Kept:      v.Kept,
					CreatedAt: v.CreatedAt,
					UpdatedAt: v.CreatedAt,
				},
				UserName: userNames[v.UserID],
				Newest:   i == 0,
			})
		}
		return out, nil
	default:
		return nil, fail(http.StatusNotFound, "not_found", "This research folder does not exist", "MID-20261211-95")
	}
}

func (b *SQLResearchBridge) VersionContent(ctx context.Context, c Caller, folder string, versionID int64) (string, string, *apiError) {
	db := b.db()
	if db == nil {
		return "", "", fail(500, "internal", "Database unavailable", "MID-20261211-02")
	}
	if err := b.checkFolderAccess(ctx, c, folder); err != nil {
		return "", "", err
	}
	switch folder {
	case ResearchFolderDiary:
		v, err := researchdiary.GetVersion(ctx, db, versionID)
		if errors.Is(err, researchdiary.ErrVersionNotFound) {
			return "", "", fail(http.StatusNotFound, "not_found", "This version does not exist", "MID-20261211-11")
		}
		if err != nil {
			return "", "", fail(500, "internal", "The version could not be read", "MID-20261211-14")
		}
		fname := researchdiary.Filename(&researchdiary.ResearchDiary{ID: v.DiaryID, DocumentID: v.DocumentID, Title: v.Title})
		return researchdiary.RenderVersionMarkdown(v), fname, nil
	case ResearchFolderDevPlans:
		v, err := devplan.GetVersion(ctx, db, versionID)
		if errors.Is(err, devplan.ErrVersionNotFound) {
			return "", "", fail(http.StatusNotFound, "not_found", "This version does not exist", "MID-20261211-22")
		}
		if err != nil {
			return "", "", fail(500, "internal", "The version could not be read", "MID-20261211-25")
		}
		fname := devplan.Filename(&devplan.DevPlan{ID: v.DevPlanID, Name: v.Name, Title: v.Title})
		return devplan.RenderVersionMarkdown(v), fname, nil
	default:
		return "", "", fail(http.StatusNotFound, "not_found", "This research folder does not exist", "MID-20261211-31")
	}
}

func (b *SQLResearchBridge) RestoreVersion(ctx context.Context, c Caller, folder string, versionID int64) (*SyncResult, *apiError) {
	db := b.db()
	if db == nil {
		return nil, fail(500, "internal", "Database unavailable", "MID-20261211-38")
	}
	if err := b.checkFolderAccess(ctx, c, folder); err != nil {
		return nil, err
	}
	dir := b.dir(folder)
	switch folder {
	case ResearchFolderDiary:
		v, err := researchdiary.GetVersion(ctx, db, versionID)
		if errors.Is(err, researchdiary.ErrVersionNotFound) {
			return nil, fail(http.StatusNotFound, "not_found", "This version does not exist", "MID-20261212-69")
		}
		if err != nil {
			return nil, fail(500, "internal", "The version could not be restored", "MID-20261212-72")
		}
		prev, _ := researchdiary.Get(ctx, db, v.DiaryID)
		updated, newVer, err := researchdiary.RestoreVersion(ctx, db, versionID, c.UserID)
		if errors.Is(err, researchdiary.ErrVersionNotFound) {
			return nil, fail(http.StatusNotFound, "not_found", "This version does not exist", "MID-20261212-77")
		}
		if err != nil {
			return nil, fail(500, "internal", "The version could not be restored", "MID-20261212-80")
		}
		if prev != nil && researchdiary.RelPath(prev) != researchdiary.RelPath(updated) {
			researchdiary.MirrorDelete(dir, prev)
		}
		_, _ = researchdiary.MirrorWrite(dir, updated)
		var vid int64
		if newVer != nil {
			vid = newVer.ID
		}
		md := researchdiary.RenderMarkdown(updated)
		return &SyncResult{
			Fingerprint: fingerprintBytes([]byte(md)),
			VersionID:   vid,
			Location:    Location{Space: "research", Path: joinRel(ResearchFolderDiary, researchdiary.RelPath(updated))},
		}, nil
	case ResearchFolderDevPlans:
		updated, newVer, err := devplan.RestoreVersion(ctx, db, versionID, c.UserID)
		if errors.Is(err, devplan.ErrVersionNotFound) {
			return nil, fail(http.StatusNotFound, "not_found", "This version does not exist", "MID-20261211-66")
		}
		if err != nil {
			return nil, fail(500, "internal", "The version could not be restored", "MID-20261211-69")
		}
		_, _ = devplan.MirrorWrite(dir, updated)
		var vid int64
		if newVer != nil {
			vid = newVer.ID
		}
		md := devplan.RenderMarkdown(updated)
		return &SyncResult{
			Fingerprint: fingerprintBytes([]byte(md)),
			VersionID:   vid,
			Location:    Location{Space: "research", Path: joinRel(ResearchFolderDevPlans, devplan.Filename(updated))},
		}, nil
	default:
		return nil, fail(http.StatusNotFound, "not_found", "This research folder does not exist", "MID-20261211-83")
	}
}

func (b *SQLResearchBridge) KeepVersion(ctx context.Context, c Caller, folder string, versionID int64, kept bool) *apiError {
	db := b.db()
	if db == nil {
		return fail(500, "internal", "Database unavailable", "MID-20261211-90")
	}
	if err := b.checkFolderAccess(ctx, c, folder); err != nil {
		return err
	}
	switch folder {
	case ResearchFolderDiary:
		if _, err := researchdiary.KeepVersion(ctx, db, versionID, kept); errors.Is(err, researchdiary.ErrVersionNotFound) {
			return fail(http.StatusNotFound, "not_found", "This version does not exist", "MID-20261211-98")
		} else if err != nil {
			return fail(500, "internal", "The version could not be changed", "MID-20261211-00")
		}
		return nil
	case ResearchFolderDevPlans:
		if _, err := devplan.KeepVersion(ctx, db, versionID, kept); errors.Is(err, devplan.ErrVersionNotFound) {
			return fail(http.StatusNotFound, "not_found", "This version does not exist", "MID-20261211-06")
		} else if err != nil {
			return fail(500, "internal", "The version could not be changed", "MID-20261211-08")
		}
		return nil
	default:
		return fail(http.StatusNotFound, "not_found", "This research folder does not exist", "MID-20261211-12")
	}
}

func (b *SQLResearchBridge) CheckDiskPath(ctx context.Context, c Caller, absPath string) (bool, bool, Location, *apiError) {
	base := b.dir("")
	if base == "" {
		return false, false, Location{}, nil
	}
	rel, err := filepath.Rel(base, absPath)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false, false, Location{}, nil
	}
	rel = filepath.ToSlash(rel)
	if rel == "." {
		rel = ""
	}
	folder, name := splitResearchRel(rel)
	if folder == "" {
		acc := b.Access(ctx, c)
		if !acc.Diary && !acc.DevPlans {
			return true, false, Location{}, fail(http.StatusForbidden, "not_allowed", "You do not have access to Research documents", "MID-20261211-31")
		}
		return true, false, Location{Space: "research", Path: ""}, nil
	}
	if aerr := b.checkFolderAccess(ctx, c, folder); aerr != nil {
		return true, false, Location{}, aerr
	}
	loc := Location{Space: "research", Path: rel}
	if name == "" {
		return true, false, loc, nil
	}
	draft, _ := b.GetDraft(ctx, c, rel)
	return true, draft != nil, loc, nil
}

// MountDirs returns read-only container mounts for the Research folders the caller may access.
func (b *SQLResearchBridge) MountDirs(ctx context.Context, c Caller) []Mount {
	acc := b.Access(ctx, c)
	mounts := []Mount{}
	if acc.Diary {
		d := b.dir(ResearchFolderDiary)
		if d != "" {
			_ = os.MkdirAll(d, 0o755)
			mounts = append(mounts, Mount{Path: d, RW: false, Name: "Research / Agent Docs", Level: LevelView, Shared: true})
		}
		if imgDir := researchdiary.ImagesDir(); imgDir != "" {
			_ = os.MkdirAll(imgDir, 0o755)
			mounts = append(mounts, Mount{Path: imgDir, RW: false, Name: "Research / Agent Doc Images", Level: LevelView, Shared: true})
		}
	}
	if acc.DevPlans {
		d := b.dir(ResearchFolderDevPlans)
		if d != "" {
			_ = os.MkdirAll(d, 0o755)
			mounts = append(mounts, Mount{Path: d, RW: false, Name: "Research / Development Plan", Level: LevelView, Shared: true})
		}
	}
	return mounts
}
