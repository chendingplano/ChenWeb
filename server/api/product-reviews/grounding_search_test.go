package productreviews

import (
	"context"
	"testing"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	"github.com/chendingplano/shared/go/api/ApiTypes"
)

// A signed-in user's request must carry that user into LLM usage events, so the
// grounding search embedding is recorded with a user_id.
func TestWithGroundingUserTagsSignedInUser(t *testing.T) {
	ctx := withGroundingUser(context.Background(), &ApiTypes.UserInfo{UserId: "user-1"})
	if got := docprocessing.LLMUserIDFromContext(ctx); got != "user-1" {
		t.Fatalf("user on context = %q, want %q", got, "user-1")
	}
}

// An anonymous request leaves the context untouched, so no user is invented.
func TestWithGroundingUserAnonymousLeavesContext(t *testing.T) {
	ctx := withGroundingUser(context.Background(), nil)
	if got := docprocessing.LLMUserIDFromContext(ctx); got != "" {
		t.Fatalf("user on context = %q, want empty", got)
	}
}
