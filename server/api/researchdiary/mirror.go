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

// TypeSubdir returns the disk subdirectory name for a diary_type code.
// Known irregular plurals (e.g. "diary" -> "diaries") are mapped explicitly;
// other type codes are pluralized by appending "s" unless already ending in "s".
func TypeSubdir(diaryType string) string {
	t := strings.ToLower(strings.TrimSpace(diaryType))
	t = strings.ReplaceAll(t, "/", "-")
	t = strings.ReplaceAll(t, "\\", "-")
	if t == "" || t == "diary" {
		return "diaries"
	}
	if strings.HasSuffix(t, "s") {
		return t
	}
	return t + "s"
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

// RelPath returns the relative path of a diary entry within the agent_docs mirror directory:
// <type_subdir>/<filename> (using forward slashes).
func RelPath(d *ResearchDiary) string {
	if d == nil {
		return ""
	}
	return TypeSubdir(d.DiaryType) + "/" + Filename(d)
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
	if d.Status != "" {
		fmt.Fprintf(&b, "status: %s\n", yamlQuote(d.Status))
	}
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
	if len(d.Topics) > 0 {
		quoted := make([]string, 0, len(d.Topics))
		for _, t := range d.Topics {
			label := strings.TrimSpace(t.Label)
			if label == "" {
				label = strings.TrimSpace(t.TermID)
			}
			if label != "" {
				quoted = append(quoted, yamlQuote(label))
			}
		}
		fmt.Fprintf(&b, "topics: [%s]\n", strings.Join(quoted, ", "))
	} else {
		b.WriteString("topics: []\n")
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
		Topics:     a.Topics,
		Content:    a.Content,
		DiaryType:  a.DiaryType,
		Action:     a.Action,
		Status:     a.Status,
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
		Topics:     v.Topics,
		Content:    v.Content,
		DiaryType:  v.DiaryType,
		Action:     v.Action,
		Status:     v.Status,
		DocumentID: v.DocumentID,
		UpdatedAt:  v.CreatedAt,
	})
}

// ParseMarkdown parses a Markdown document (with optional YAML frontmatter) into a DiaryInput,
// falling back to existing fields when omitted from frontmatter.
func ParseMarkdown(text string, existing *ResearchDiary) DiaryInput {
	in := DiaryInput{}
	existingTopicsByLabel := make(map[string]DiaryTopic)
	if existing != nil {
		in = DiaryInput{
			Title:      existing.Title,
			Summary:    existing.Summary,
			Keywords:   append([]string(nil), existing.Keywords...),
			Topics:     append([]DiaryTopic(nil), existing.Topics...),
			Content:    existing.Content,
			DiaryType:  existing.DiaryType,
			Action:     existing.Action,
			Status:     existing.Status,
			DocumentID: existing.DocumentID,
		}
		for _, t := range existing.Topics {
			if key := strings.ToLower(strings.TrimSpace(t.Label)); key != "" {
				existingTopicsByLabel[key] = t
			}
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
		case "status":
			in.Status = yamlUnquote(val)
		case "action":
			if u := yamlUnquote(val); u != "" {
				in.Action = u
			}
		case "document_id":
			in.DocumentID = yamlUnquote(val)
		case "keywords":
			in.Keywords = parseYAMLStringList(val)
		case "topics":
			labels := parseYAMLStringList(val)
			topics := make([]DiaryTopic, 0, len(labels))
			for _, label := range labels {
				if prev, ok := existingTopicsByLabel[strings.ToLower(strings.TrimSpace(label))]; ok {
					topics = append(topics, prev)
				} else {
					topics = append(topics, DiaryTopic{Label: label})
				}
			}
			in.Topics = topics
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

// MirrorWrite writes a diary entry to dir/<type_subdir>/<filename> as a Markdown file.
// Returns the written file path. If dir is empty, it is a no-op and returns ("", nil).
func MirrorWrite(dir string, d *ResearchDiary) (string, error) {
	if dir == "" || d == nil {
		return "", nil
	}
	subDir := filepath.Join(dir, TypeSubdir(d.DiaryType))
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		return "", err
	}
	name := Filename(d)
	target := filepath.Join(subDir, name)
	content := RenderMarkdown(d)

	tmp, err := os.CreateTemp(subDir, ".diary-mirror-*")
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

// MirrorDelete removes a diary entry's mirrored Markdown file from dir/<type_subdir>/<filename>.
func MirrorDelete(dir string, d *ResearchDiary) {
	if dir == "" || d == nil {
		return
	}
	name := Filename(d)
	if name == "" {
		return
	}
	_ = os.Remove(filepath.Join(dir, TypeSubdir(d.DiaryType), name))
}

// SyncAllMirror ensures every diary in DB is materialized in dir/<type_subdir>/
// and removes stale .md files (including legacy flat .md files in dir root).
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
		rel := RelPath(&diaries[i])
		wanted[rel] = struct{}{}
		_, _ = MirrorWrite(dir, &diaries[i])
	}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				subName := e.Name()
				subPath := filepath.Join(dir, subName)
				subEntries, serr := os.ReadDir(subPath)
				if serr != nil {
					continue
				}
				for _, se := range subEntries {
					if se.IsDir() || !strings.HasSuffix(se.Name(), ".md") {
						continue
					}
					rel := subName + "/" + se.Name()
					if _, ok := wanted[rel]; !ok {
						_ = os.Remove(filepath.Join(subPath, se.Name()))
					}
				}
				_ = os.Remove(subPath) // remove if now empty
				continue
			}
			if strings.HasSuffix(e.Name(), ".md") {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	return diaries, nil
}

// ResolveByFilename finds the diary whose mirrored relative path (<type_subdir>/<filename>)
// or bare filename (<filename>) matches name.
func ResolveByFilename(ctx context.Context, db *sql.DB, name string) (*ResearchDiary, error) {
	name = strings.Trim(filepath.ToSlash(strings.TrimSpace(name)), "/")
	if name == "" {
		return nil, ErrNotFound
	}
	diaries, err := List(ctx, db, "")
	if err != nil {
		return nil, err
	}
	for i := range diaries {
		if RelPath(&diaries[i]) == name || Filename(&diaries[i]) == name {
			return &diaries[i], nil
		}
	}
	return nil, ErrNotFound
}
