package agentservicehandler

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// ResolveSearchStores accepts IDs or exact names, plus case-insensitive subjects.
// Explicit ungranted stores fail; subject expansion skips them. The service rechecks grants.
func (b *SQLKnowledgeToolBackend) ResolveSearchStores(ctx context.Context, claims RunCapabilityClaims, in ToolInput, canSearch func(string) bool) ([]string, error) {
	rows, err := b.DB.QueryContext(ctx, `SELECT id::text, name, COALESCE(subject,''), status FROM kb.knowledge_stores ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type store struct{ id, name, subject, status string }
	var stores []store
	for rows.Next() {
		var s store
		if err := rows.Scan(&s.id, &s.name, &s.subject, &s.status); err != nil {
			return nil, err
		}
		stores = append(stores, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	selectors := append([]string(nil), in.KnowledgeStoreIDs...)
	if strings.TrimSpace(in.KnowledgeStoreID) != "" {
		selectors = append(selectors, in.KnowledgeStoreID)
	}
	ids := []string{}
	add := func(id string) {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	for _, value := range selectors {
		value = strings.TrimSpace(value)
		matches := []store{}
		for _, s := range stores {
			if s.id == value || s.name == value {
				matches = append(matches, s)
			}
		}
		if value == "" || len(matches) != 1 {
			return nil, fmt.Errorf("%w: unknown or ambiguous knowledge store %q", ErrInvalidToolInput, value)
		}
		s := matches[0]
		if s.status != "active" {
			return nil, ErrInvalidToolInput
		}
		if !slices.Contains(claims.KnowledgeStoreIDs, s.id) || !canSearch(s.id) {
			return nil, ErrKnowledgeAccessDenied
		}
		add(s.id)
	}
	for _, subject := range in.Subjects {
		subject = strings.TrimSpace(subject)
		found := false
		for _, s := range stores {
			if subject != "" && strings.EqualFold(strings.TrimSpace(s.subject), subject) {
				found = true
				if s.status == "active" && slices.Contains(claims.KnowledgeStoreIDs, s.id) && canSearch(s.id) {
					add(s.id)
				}
			}
		}
		if !found {
			return nil, fmt.Errorf("%w: unknown subject %q", ErrInvalidToolInput, subject)
		}
	}
	if len(ids) == 0 {
		return nil, ErrKnowledgeAccessDenied
	}
	return ids, nil
}
