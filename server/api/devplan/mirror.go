package devplan

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
)

// MirrorDir returns the disk directory for mirrored development plan Markdown files,
// or "" if [cloud_files] store_dir is not configured.
func MirrorDir() string {
	storeDir := strings.TrimSpace(appconfig.GetCloudFilesConfig().StoreDir)
	if storeDir == "" {
		return ""
	}
	return filepath.Join(storeDir, "research", "dev-plans")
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

// Filename returns the deterministic Markdown filename for a development plan.
func Filename(p *DevPlan) string {
	if p == nil {
		return ""
	}
	slug := slugifyFilename(p.Name)
	if slug == "" {
		slug = slugifyFilename(p.Title)
	}
	if slug != "" {
		return fmt.Sprintf("plan-%d-%s.md", p.ID, slug)
	}
	return fmt.Sprintf("plan-%d.md", p.ID)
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

// RenderMarkdown renders a DevPlan as a Markdown document with YAML frontmatter.
func RenderMarkdown(p *DevPlan) string {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "id: %d\n", p.ID)
	fmt.Fprintf(&b, "name: %s\n", yamlQuote(p.Name))
	fmt.Fprintf(&b, "title: %s\n", yamlQuote(p.Title))
	fmt.Fprintf(&b, "subtitle: %s\n", yamlQuote(p.Subtitle))
	fmt.Fprintf(&b, "plan_type: %s\n", yamlQuote(p.PlanType))
	fmt.Fprintf(&b, "category: %s\n", yamlQuote(p.Category))
	fmt.Fprintf(&b, "priority: %s\n", yamlQuote(p.Priority))
	fmt.Fprintf(&b, "status: %s\n", yamlQuote(p.Status))
	fmt.Fprintf(&b, "source: %s\n", yamlQuote(p.Source))
	fmt.Fprintf(&b, "semos_url: %s\n", yamlQuote(p.SemosURL))
	fmt.Fprintf(&b, "creator: %s\n", yamlQuote(p.Creator))
	if !p.UpdatedAt.IsZero() {
		fmt.Fprintf(&b, "updated_at: %s\n", yamlQuote(p.UpdatedAt.UTC().Format(time.RFC3339)))
	}
	b.WriteString("---\n\n")
	b.WriteString(p.Description)
	if p.Description != "" && !strings.HasSuffix(p.Description, "\n") {
		b.WriteString("\n")
	}
	return b.String()
}

// RenderAutosaveMarkdown renders a DevPlanAutosave as Markdown with YAML frontmatter.
func RenderAutosaveMarkdown(a *DevPlanAutosave) string {
	return RenderMarkdown(&DevPlan{
		ID:          a.DevPlanID,
		Name:        a.Name,
		Title:       a.Title,
		Subtitle:    a.Subtitle,
		PlanType:    a.PlanType,
		Category:    a.Category,
		Description: a.Description,
		Priority:    a.Priority,
		Source:      a.Source,
		Status:      a.Status,
		SemosURL:    a.SemosURL,
		Creator:     a.Creator,
		UpdatedAt:   a.UpdatedAt,
	})
}

// RenderVersionMarkdown renders a DevPlanVersion as Markdown with YAML frontmatter.
func RenderVersionMarkdown(v *DevPlanVersion) string {
	return RenderMarkdown(&DevPlan{
		ID:          v.DevPlanID,
		Name:        v.Name,
		Title:       v.Title,
		Subtitle:    v.Subtitle,
		PlanType:    v.PlanType,
		Category:    v.Category,
		Description: v.Description,
		Priority:    v.Priority,
		Source:      v.Source,
		Status:      v.Status,
		SemosURL:    v.SemosURL,
		Creator:     v.Creator,
		UpdatedAt:   v.CreatedAt,
	})
}

// ParseMarkdown parses a Markdown document (with optional YAML frontmatter) into a DevPlanInput,
// falling back to existing fields when omitted from frontmatter.
func ParseMarkdown(text string, existing *DevPlan) DevPlanInput {
	in := DevPlanInput{}
	if existing != nil {
		in = DevPlanInput{
			Name:        existing.Name,
			Title:       existing.Title,
			Subtitle:    existing.Subtitle,
			PlanType:    existing.PlanType,
			Category:    existing.Category,
			Description: existing.Description,
			Priority:    existing.Priority,
			Source:      existing.Source,
			Status:      existing.Status,
			SemosURL:    existing.SemosURL,
			Creator:     existing.Creator,
		}
	}

	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		in.Description = strings.TrimSuffix(normalized, "\n")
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
			in.Description = strings.TrimSuffix(normalized, "\n")
			return in
		}
	}

	fm := rest[:idx]
	body := rest[idx+endLen:]
	body = strings.TrimPrefix(body, "\n")
	body = strings.TrimSuffix(body, "\n")
	in.Description = body

	for _, line := range strings.Split(fm, "\n") {
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:colon])
		val := strings.TrimSpace(line[colon+1:])
		switch key {
		case "name":
			if u := yamlUnquote(val); u != "" {
				in.Name = u
			}
		case "title":
			if u := yamlUnquote(val); u != "" {
				in.Title = u
			}
		case "subtitle":
			in.Subtitle = yamlUnquote(val)
		case "plan_type":
			if u := yamlUnquote(val); u != "" {
				in.PlanType = u
			}
		case "category":
			in.Category = yamlUnquote(val)
		case "priority":
			if u := yamlUnquote(val); u != "" {
				in.Priority = u
			}
		case "status":
			if u := yamlUnquote(val); u != "" {
				in.Status = u
			}
		case "source":
			in.Source = yamlUnquote(val)
		case "semos_url":
			in.SemosURL = yamlUnquote(val)
		case "creator":
			if u := yamlUnquote(val); u != "" {
				in.Creator = u
			}
		}
	}
	return in
}

// MirrorWrite writes a development plan to dir as a Markdown file. Returns the written file path.
func MirrorWrite(dir string, p *DevPlan) (string, error) {
	if dir == "" || p == nil {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := Filename(p)
	target := filepath.Join(dir, name)
	content := RenderMarkdown(p)

	tmp, err := os.CreateTemp(dir, ".devplan-mirror-*")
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
	if !p.UpdatedAt.IsZero() {
		_ = os.Chtimes(tmpPath, p.UpdatedAt, p.UpdatedAt)
	}
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return target, nil
}

// MirrorDelete removes a development plan's mirrored Markdown file from dir.
func MirrorDelete(dir string, p *DevPlan) {
	if dir == "" || p == nil {
		return
	}
	name := Filename(p)
	if name == "" {
		return
	}
	_ = os.Remove(filepath.Join(dir, name))
}

// SyncAllMirror ensures every development plan in DB is materialized in dir and removes stale .md files.
func SyncAllMirror(ctx context.Context, db *sql.DB, dir string) ([]DevPlan, error) {
	plans, err := List(ctx, db, "", "", "")
	if err != nil {
		return nil, err
	}
	if dir == "" {
		return plans, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return plans, err
	}
	wanted := make(map[string]struct{}, len(plans))
	for i := range plans {
		name := Filename(&plans[i])
		wanted[name] = struct{}{}
		_, _ = MirrorWrite(dir, &plans[i])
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
	return plans, nil
}

// ResolveByFilename finds the development plan whose mirrored filename matches name.
func ResolveByFilename(ctx context.Context, db *sql.DB, name string) (*DevPlan, error) {
	if strings.HasPrefix(name, "plan-") && strings.HasSuffix(name, ".md") {
		rest := strings.TrimSuffix(strings.TrimPrefix(name, "plan-"), ".md")
		idStr := rest
		if dash := strings.IndexByte(rest, '-'); dash > 0 {
			idStr = rest[:dash]
		}
		if id, err := strconv.ParseInt(idStr, 10, 64); err == nil && id > 0 {
			p, err := Get(ctx, db, id)
			if err == nil {
				return p, nil
			}
		}
	}
	plans, err := List(ctx, db, "", "", "")
	if err != nil {
		return nil, err
	}
	for i := range plans {
		if Filename(&plans[i]) == name {
			return &plans[i], nil
		}
	}
	return nil, ErrNotFound
}
