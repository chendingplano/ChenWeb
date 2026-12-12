package researchdiary

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// StoreDir returns the configured AGENT_DOC_STORE_DIR environment variable, or "" if unset.
func StoreDir() string {
	return strings.TrimSpace(os.Getenv("AGENT_DOC_STORE_DIR"))
}

// MirrorDir returns the disk directory for mirrored agent doc Markdown files,
// or "" if AGENT_DOC_STORE_DIR is not configured.
func MirrorDir() string {
	storeDir := StoreDir()
	if storeDir == "" {
		return ""
	}
	return filepath.Join(storeDir, "research", "agent_docs")
}

func slugifyFilename(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		case r == '-' || r == '_' || r == ' ' || r == '/':
			if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
		}
		if b.Len() >= 64 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

// Filename returns the deterministic Markdown filename for a diary entry:
// <document_id>-<title-slug>.md (or diary-<id>-<title-slug>.md when document_id is empty).
func Filename(d *ResearchDiary) string {
	if d == nil {
		return ""
	}
	base := fmt.Sprintf("diary-%d", d.ID)
	if docID := strings.TrimSpace(d.DocumentID); docID != "" {
		safe := strings.ReplaceAll(docID, "/", "-")
		safe = strings.ReplaceAll(safe, "\\", "-")
		base = safe
	}
	if slug := slugifyFilename(d.Title); slug != "" {
		return base + "-" + slug + ".md"
	}
	return base + ".md"
}

func yamlQuote(s string) string {
	return strconv.Quote(s)
}

func yamlUnquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if u, err := strconv.Unquote(s); err == nil {
			return u
		}
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	return s
}

// RenderMarkdown renders a ResearchDiary as a Markdown document with YAML frontmatter.
func RenderMarkdown(d *ResearchDiary) string {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "id: %d\n", d.ID)
	fmt.Fprintf(&b, "document_id: %s\n", yamlQuote(d.DocumentID))
	fmt.Fprintf(&b, "title: %s\n", yamlQuote(d.Title))
	fmt.Fprintf(&b, "diary_type: %s\n", yamlQuote(d.DiaryType))
	fmt.Fprintf(&b, "action: %s\n", yamlQuote(d.Action))
	fmt.Fprintf(&b, "summary: %s\n", yamlQuote(d.Summary))
	if len(d.Keywords) > 0 {
		quoted := make([]string, len(d.Keywords))
		for i, k := range d.Keywords {
			quoted[i] = yamlQuote(k)
		}
		fmt.Fprintf(&b, "keywords: [%s]\n", strings.Join(quoted, ", "))
	} else {
		b.WriteString("keywords: []\n")
	}
	if d.UserName != "" {
		fmt.Fprintf(&b, "author: %s\n", yamlQuote(d.UserName))
	} else if d.UserID != "" {
		fmt.Fprintf(&b, "author: %s\n", yamlQuote(d.UserID))
	}
	if !d.UpdatedAt.IsZero() {
		fmt.Fprintf(&b, "updated_at: %s\n", yamlQuote(d.UpdatedAt.UTC().Format(time.RFC3339)))
	}
	b.WriteString("---\n\n")
	b.WriteString(d.Content)
	if d.Content != "" && !strings.HasSuffix(d.Content, "\n") {
		b.WriteString("\n")
	}
	return b.String()
}

// RenderAutosaveMarkdown renders a DiaryAutosave as Markdown with YAML frontmatter.
func RenderAutosaveMarkdown(a *DiaryAutosave) string {
	return RenderMarkdown(&ResearchDiary{
		ID:         a.DiaryID,
		UserID:     a.UserID,
		Title:      a.Title,
		Summary:    a.Summary,
		Keywords:   a.Keywords,
		Content:    a.Content,
		DiaryType:  a.DiaryType,
		Action:     a.Action,
		DocumentID: a.DocumentID,
		UpdatedAt:  a.UpdatedAt,
	})
}

// RenderVersionMarkdown renders a DiaryVersion as Markdown with YAML frontmatter.
func RenderVersionMarkdown(v *DiaryVersion) string {
	return RenderMarkdown(&ResearchDiary{
		ID:         v.DiaryID,
		UserID:     v.UserID,
		UserName:   v.UserName,
		Title:      v.Title,
		Summary:    v.Summary,
		Keywords:   v.Keywords,
		Content:    v.Content,
		DiaryType:  v.DiaryType,
		Action:     v.Action,
		DocumentID: v.DocumentID,
		UpdatedAt:  v.CreatedAt,
	})
}

// ParseMarkdown parses a Markdown document (with optional YAML frontmatter) into a DiaryInput,
// falling back to existing fields when omitted from frontmatter.
func ParseMarkdown(text string, existing *ResearchDiary) DiaryInput {
	in := DiaryInput{}
	if existing != nil {
		in = DiaryInput{
			Title:      existing.Title,
			Summary:    existing.Summary,
			Keywords:   append([]string(nil), existing.Keywords...),
			Content:    existing.Content,
			DiaryType:  existing.DiaryType,
			Action:     existing.Action,
			DocumentID: existing.DocumentID,
		}
	}

	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		in.Content = strings.TrimSuffix(normalized, "\n")
		return in
	}

	rest := normalized[len("---\n"):]
	idx := strings.Index(rest, "\n---\n")
	endLen := len("\n---\n")
	if idx < 0 {
		if strings.HasSuffix(rest, "\n---") {
			idx = len(rest) - len("\n---")
			endLen = len("\n---")
		} else {
			in.Content = strings.TrimSuffix(normalized, "\n")
			return in
		}
	}

	fm := rest[:idx]
	body := rest[idx+endLen:]
	body = strings.TrimPrefix(body, "\n")
	body = strings.TrimSuffix(body, "\n")
	in.Content = body

	for _, line := range strings.Split(fm, "\n") {
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:colon])
		val := strings.TrimSpace(line[colon+1:])
		switch key {
		case "title":
			if u := yamlUnquote(val); u != "" {
				in.Title = u
			}
		case "summary":
			in.Summary = yamlUnquote(val)
		case "diary_type":
			if u := yamlUnquote(val); u != "" {
				in.DiaryType = u
			}
		case "action":
			if u := yamlUnquote(val); u != "" {
				in.Action = u
			}
		case "document_id":
			in.DocumentID = yamlUnquote(val)
		case "keywords":
			in.Keywords = parseYAMLStringList(val)
		}
	}
	return in
}

func parseYAMLStringList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "[") || !strings.HasSuffix(raw, "]") {
		if raw == "" {
			return []string{}
		}
		return []string{yamlUnquote(raw)}
	}
	inner := strings.TrimSpace(raw[1 : len(raw)-1])
	if inner == "" {
		return []string{}
	}
	out := []string{}
	var cur strings.Builder
	inQuote := false
	escaped := false
	for i := 0; i < len(inner); i++ {
		ch := inner[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' && inQuote {
			cur.WriteByte(ch)
			escaped = true
			continue
		}
		if ch == '"' {
			inQuote = !inQuote
			cur.WriteByte(ch)
			continue
		}
		if ch == ',' && !inQuote {
			if s := yamlUnquote(cur.String()); s != "" {
				out = append(out, s)
			}
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if s := yamlUnquote(cur.String()); s != "" {
		out = append(out, s)
	}
	return out
}

// MirrorWrite writes a diary entry to dir as a Markdown file. Returns the written file path.
// If dir is empty, it is a no-op and returns ("", nil).
func MirrorWrite(dir string, d *ResearchDiary) (string, error) {
	if dir == "" || d == nil {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := Filename(d)
	target := filepath.Join(dir, name)
	content := RenderMarkdown(d)

	tmp, err := os.CreateTemp(dir, ".diary-mirror-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	if !d.UpdatedAt.IsZero() {
		_ = os.Chtimes(tmpPath, d.UpdatedAt, d.UpdatedAt)
	}
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return target, nil
}

// MirrorDelete removes a diary entry's mirrored Markdown file from dir.
func MirrorDelete(dir string, d *ResearchDiary) {
	if dir == "" || d == nil {
		return
	}
	name := Filename(d)
	if name == "" {
		return
	}
	_ = os.Remove(filepath.Join(dir, name))
}

// SyncAllMirror ensures every diary in DB is materialized in dir and removes stale .md files.
func SyncAllMirror(ctx context.Context, db *sql.DB, dir string) ([]ResearchDiary, error) {
	diaries, err := List(ctx, db, "")
	if err != nil {
		return nil, err
	}
	if dir == "" {
		return diaries, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return diaries, err
	}
	wanted := make(map[string]struct{}, len(diaries))
	for i := range diaries {
		name := Filename(&diaries[i])
		wanted[name] = struct{}{}
		_, _ = MirrorWrite(dir, &diaries[i])
	}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			if _, ok := wanted[e.Name()]; !ok {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	return diaries, nil
}

// ResolveByFilename finds the diary whose mirrored filename matches name.
func ResolveByFilename(ctx context.Context, db *sql.DB, name string) (*ResearchDiary, error) {
	diaries, err := List(ctx, db, "")
	if err != nil {
		return nil, err
	}
	for i := range diaries {
		if Filename(&diaries[i]) == name {
			return &diaries[i], nil
		}
	}
	return nil, ErrNotFound
}
