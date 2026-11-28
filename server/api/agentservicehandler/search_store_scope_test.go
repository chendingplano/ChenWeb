package agentservicehandler

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestAgentStoreSelectors(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   ToolInput
		want []string
		err  error
	}{
		{"union", ToolInput{KnowledgeStoreIDs: []string{"Research"}, Subjects: []string{"safety"}}, []string{"3", "8"}, nil},
		{"explicit denied", ToolInput{KnowledgeStoreIDs: []string{"Secret"}}, nil, ErrKnowledgeAccessDenied},
		{"unknown subject", ToolInput{Subjects: []string{"typo"}}, nil, ErrInvalidToolInput},
		{"only denied subject", ToolInput{Subjects: []string{"private"}}, nil, ErrKnowledgeAccessDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, _ := sqlmock.New()
			defer db.Close()
			mock.ExpectQuery(`FROM kb.knowledge_stores`).WillReturnRows(sqlmock.NewRows([]string{"id", "name", "subject", "status"}).AddRow("3", "Research", "Safety", "active").AddRow("8", "Manuals", "Safety", "active").AddRow("9", "Secret", "Safety", "active").AddRow("10", "Other", "private", "active"))
			got, err := NewSQLKnowledgeToolBackend(db).ResolveSearchStores(context.Background(), RunCapabilityClaims{KnowledgeStoreIDs: []string{"3", "8"}}, tc.in, func(string) bool { return true })
			if !errors.Is(err, tc.err) || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v %v; want %v %v", got, err, tc.want, tc.err)
			}
		})
	}
}

func TestAgentSubjectSkipsRevokedGrant(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	mock.ExpectQuery(`FROM kb.knowledge_stores`).WillReturnRows(sqlmock.NewRows([]string{"id", "name", "subject", "status"}).AddRow("3", "Research", "Safety", "active").AddRow("8", "Revoked", "Safety", "active"))
	got, err := NewSQLKnowledgeToolBackend(db).ResolveSearchStores(context.Background(), RunCapabilityClaims{KnowledgeStoreIDs: []string{"3", "8"}}, ToolInput{Subjects: []string{"Safety"}}, func(id string) bool { return id == "3" })
	if err != nil || !reflect.DeepEqual(got, []string{"3"}) {
		t.Fatalf("got=%v err=%v", got, err)
	}
}
