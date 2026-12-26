package gemini

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/alfaXphoori/AgentTrack/internal/linereader"
	"github.com/alfaXphoori/AgentTrack/internal/watch"
)

// Neither transcript names the folder the session runs in; both tools keep it
// in files beside the transcripts.

// sessionWorkspace returns the folder the session at path belongs to, or ""
// when it is not recorded.
func sessionWorkspace(path string) string {
	if filepath.Base(path) == "transcript.jsonl" {
		// <root>/brain/<uuid>/.system_generated/logs/transcript.jsonl
		session := filepath.Dir(filepath.Dir(filepath.Dir(path)))
		return agyWorkspace(filepath.Dir(filepath.Dir(session)), filepath.Base(session))
	}
	// Gemini CLI: ~/.gemini/tmp/<project>/chats/session-*.jsonl, with the
	// folder in <project>/.project_root.
	data, err := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(path)), ".project_root"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// agyWorkspace looks an Antigravity conversation up in the files under root
// (~/.gemini/antigravity-cli) that name its folder:
//
//   - history.jsonl has every prompt typed, but a conversation's first prompt
//     is written without its ID;
//   - cache/last_conversations.json has the latest conversation per folder,
//     written along with the history;
//   - cache/conversation_metadata.json has nearly all conversations, but is
//     refreshed later than the other two.
func agyWorkspace(root, id string) string {
	if ws := agyHistoryWorkspace(filepath.Join(root, "history.jsonl"), id); ws != "" {
		return ws
	}

	var last map[string]string // folder -> conversation ID
	readJSON(filepath.Join(root, "cache", "last_conversations.json"), &last)
	for ws, conversation := range last {
		if conversation == id {
			return ws
		}
	}

	var meta struct {
		Conversations map[string]struct {
			Summary struct {
				WorkspaceURIs []string
			} `json:"summary"`
		} `json:"conversations"`
	}
	readJSON(filepath.Join(root, "cache", "conversation_metadata.json"), &meta)
	if uris := meta.Conversations[id].Summary.WorkspaceURIs; len(uris) > 0 {
		return watch.FileURIPath(uris[0])
	}
	return ""
}

// agyHistoryWorkspace returns the folder of the conversation's latest prompt,
// since a conversation can be continued from another folder.
func agyHistoryWorkspace(path, id string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	var ws string
	for raw := range linereader.New(f, 0, 0).Lines(path) {
		var l struct {
			Workspace      string `json:"workspace"`
			ConversationID string `json:"conversationId"`
		}
		if json.Unmarshal(raw, &l) == nil && l.ConversationID == id && l.Workspace != "" {
			ws = l.Workspace
		}
	}
	return ws
}

// readJSON fills v from a JSON file and leaves it as it is when the file is
// missing or unreadable.
func readJSON(path string, v any) {
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, v)
	}
}
