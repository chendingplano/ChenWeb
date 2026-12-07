package harnessfrontend

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/chendingplano/shared/go/api/ApiTypes"
)

// TurnTracker hears what each Chat turn does with files: when it runs, for whom, and which files
// its write tools name. The file service uses it to say which session made a change its folder
// watch finds (openspec cloud-file-sync-service, design 11b). A WorkspaceResolver that also
// implements TurnTracker is used as one.
type TurnTracker interface {
	StartTurn(ctx context.Context, user *ApiTypes.UserInfo, assistant, cwd string) TrackedTurn
}

// TrackedTurn is one running turn. End is called once, however the turn ends.
type TrackedTurn interface {
	SetSession(sessionID string)
	Wrote(paths []string)
	End()
}

// writeTools are the tool names, lower-cased, that write files: Claude Code's Write, Edit,
// MultiEdit and NotebookEdit, Codex's file changes (shown as Edit), Pi's write and edit, and the
// usual names of other agents. A shell command's writes cannot be read from its call.
var writeTools = map[string]bool{"write": true, "edit": true, "multiedit": true, "notebookedit": true, "write_file": true,
	"edit_file": true, "create_file": true, "str_replace_based_edit_tool": true}

// writtenPaths returns the files a write tool call names, made absolute against the turn's folder.
func writtenPaths(name string, input json.RawMessage, cwd string) []string {
	if !writeTools[strings.ToLower(name)] || len(input) == 0 {
		return nil
	}
	var in struct {
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
		Path         string `json:"path"`
		Changes      []struct {
			Path string `json:"path"`
		} `json:"changes"`
	}
	if json.Unmarshal(input, &in) != nil {
		return nil
	}
	raw := []string{in.FilePath, in.NotebookPath}
	if len(in.Changes) > 0 {
		for _, c := range in.Changes {
			raw = append(raw, c.Path)
		}
	} else {
		raw = append(raw, in.Path)
	}
	out := []string{}
	for _, p := range raw {
		if p == "" {
			continue
		}
		if !filepath.IsAbs(p) {
			if cwd == "" {
				continue // relative to the gateway's own folder, which is not known here
			}
			p = filepath.Join(cwd, p)
		}
		out = append(out, filepath.Clean(p))
	}
	return out
}

// noTurn is the tracker's turn when nothing tracks turns.
type noTurn struct{}

func (noTurn) SetSession(string) {}
func (noTurn) Wrote([]string)    {}
func (noTurn) End()              {}
