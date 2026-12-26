package gemini

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

// loggedWorkspace logs one turn of r's session and returns its folder.
func loggedWorkspace(t *testing.T, r *geminiRun) string {
	t.Helper()
	r.idle()
	r.src.Process(r.path)
	if len(r.logged) != 1 {
		t.Fatalf("logged %d turns, want 1", len(r.logged))
	}
	return r.logged[0].Workspace
}

func TestGeminiWorkspace(t *testing.T) {
	for _, tc := range []struct{ name, root, want string }{
		{"folder recorded", "/work/My Project", "/work/My Project"},
		{"ends with a newline", "/work/app\n", "/work/app"},
		{"not recorded", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newGeminiRun(t, false)
			if tc.root != "" {
				writeFile(t, filepath.Join(r.home, ".gemini", "tmp", "projhash", ".project_root"), tc.root)
			}
			r.add(gUser("u", "", "q"), gModel("a", "", "m", "ok"))
			if got := loggedWorkspace(t, r); got != tc.want {
				t.Fatalf("workspace %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAntigravityWorkspace(t *testing.T) {
	const (
		history = "history.jsonl"
		last    = "cache/last_conversations.json"
		meta    = "cache/conversation_metadata.json"
	)
	metadata := `{"conversations":{
		"other":{"summary":{"WorkspaceURIs":["file:///work/other"]}},
		"uuid-1":{"summary":{"WorkspaceURIs":["file:///work/from%20metadata","file:///work/second"]}}}}`
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"latest prompt in the history wins", map[string]string{
			history: `{"workspace":"/work/old","conversationId":"uuid-1"}
not json
{"workspace":"/work/new","conversationId":"uuid-1"}
{"workspace":"/work/other","conversationId":"other"}
`,
			last: `{"/work/last":"uuid-1"}`,
			meta: metadata,
		}, "/work/new"},
		{"first prompt has no ID in the history", map[string]string{
			history: `{"workspace":"/work/app"}` + "\n",
			last:    `{"/work/other":"other","/work/app":"uuid-1"}`,
			meta:    `{"conversations":{}}`,
		}, "/work/app"},
		{"metadata only", map[string]string{meta: metadata}, filepath.FromSlash("/work/from metadata")},
		{"internal conversation has no summary", map[string]string{
			meta: `{"conversations":{"uuid-1":{"is_internal":true}}}`,
		}, ""},
		{"damaged files", map[string]string{history: "{", last: "[", meta: "{"}, ""},
		{"no files", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newGeminiRun(t, true)
			for name, content := range tc.files {
				writeFile(t, filepath.Join(r.home, ".gemini", "antigravity-cli", filepath.FromSlash(name)), content)
			}
			r.add(`{"source":"USER_EXPLICIT","content":"q"}`, `{"source":"MODEL","content":"ok"}`)
			if got := loggedWorkspace(t, r); got != tc.want {
				t.Fatalf("workspace %q, want %q", got, tc.want)
			}
		})
	}
}
