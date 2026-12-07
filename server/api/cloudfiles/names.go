package cloudfiles

import (
	"net/http"

	"github.com/chendingplano/deepdoc/server/api/cloudfiles/syncrules"
)

// The naming rules live in syncrules, shared with the Cloud File driver. These wrappers turn a
// broken rule into the package's apiError; codes, texts and LOCs come from syncrules.

// ValidateName checks one file or folder name against the naming rules.
func ValidateName(name string, maxChars int) *apiError {
	return nameError(syncrules.ValidateName(name, maxChars))
}

// ValidatePathLength checks the length of a path inside Cloud Files or a shared root.
func ValidatePathLength(p string, maxChars int) *apiError {
	return nameError(syncrules.ValidatePathLength(p, maxChars))
}

func nameError(e *syncrules.NameError) *apiError {
	if e == nil {
		return nil
	}
	return fail(http.StatusBadRequest, e.Code, e.Msg, e.Loc, e.Params...)
}

// sameName reports whether two names are the same ignoring capitals.
func sameName(a, b string) bool { return syncrules.SameName(a, b) }
