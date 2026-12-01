// Package cloudfiles is the Chat Explorer's file service (openspec chat-file-explorer): file
// roots, each user's Cloud Files folder, grants on shared folders and files, browsing, previews,
// drafts, versions, the trash and the send-time check of docN lines.
package cloudfiles

import "net/http"

// apiError is a refusal shown to a user. Code and Params let the browser show the message in the
// user's language; Msg is the English text, ending with its message ID (Loc).
type apiError struct {
	Status int               `json:"-"`
	Code   string            `json:"code"`
	Msg    string            `json:"error"`
	Loc    string            `json:"loc"`
	Params map[string]string `json:"params,omitempty"`
}

func (e *apiError) Error() string { return e.Msg }

// HTTPStatus is the status code to answer with; other packages that pass a refusal on use it.
func (e *apiError) HTTPStatus() int { return e.Status }

// fail builds a refusal. loc is the message ID written at the call site; params come in
// key, value pairs.
func fail(status int, code, msg, loc string, params ...string) *apiError {
	e := &apiError{Status: status, Code: code, Msg: msg + " (" + loc + ")", Loc: loc}
	if len(params) > 1 {
		e.Params = map[string]string{}
		for i := 0; i+1 < len(params); i += 2 {
			e.Params[params[i]] = params[i+1]
		}
	}
	return e
}

func badRequest(code, msg, loc string, params ...string) *apiError {
	return fail(http.StatusBadRequest, code, msg, loc, params...)
}
