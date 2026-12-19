package sessions

import (
	"os"
	"path/filepath"
	"testing"
)

const (
	clineMain = "1790503200000_ab12c"
	qoderID   = "11111111-aaaa-4bbb-8ccc-000000000001"
)

// setupAgents is setup with ZCode's database made and dsh's, Cline's,
// Qoder's, Grok Build's, WorkBuddy's and CodeBuddy Code's sessions put in the
// home folder, where each keeps them.
func setupAgents(t *testing.T) (home string) {
	claude, _ := setup(t)
	home = filepath.Join(filepath.Dir(claude), "home")
	copyTree(t, "testdata/dsh", filepath.Join(home, ".dsh"))
	copyTree(t, "testdata/cline", filepath.Join(home, ".cline", "data"))
	copyTree(t, "testdata/qoder", filepath.Join(home, ".qoder"))
	copyTree(t, "testdata/qoder-cn", filepath.Join(home, ".qoder-cn"))
	copyTree(t, "testdata/grok", filepath.Join(home, ".grok"))
	copyTree(t, "testdata/workbuddy", filepath.Join(home, ".workbuddy"))
	copyTree(t, "testdata/codebuddy", filepath.Join(home, ".codebuddy"))
	copyTree(t, "testdata/omp", filepath.Join(home, ".omp"))
	zcMakeDB(t, filepath.Join(home, ".zcode", "cli", "db", "db.sqlite"))
	return
}

// zcMakeDB makes a ZCode database: OpenCode's tables, the session's with
// title_source, a message's model modelId or modelID, its tokens the AI
// SDK's.
func zcMakeDB(t *testing.T, path string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	db := ocMakeEmpty(t, path, "title_source text")
	for _, s := range []struct{ id, parent, title, source string }{
		{"ses_zcA", "", "Port the parser to Go", "ai"},
		{"ses_zcB", "ses_zcA", "Subagent", "ai"},
		{"ses_zcC", "", "New session", "default"},
	} {
		var parent any
		if s.parent != "" {
			parent = s.parent
		}
		if _, err := db.Exec("INSERT INTO session (id, project_id, parent_id, slug, directory, title, title_source, version, time_created, time_updated) VALUES (?, 'p', ?, 's', '/work/zc', ?, ?, '0.16.9', 1790496000000, 1790496000000)",
			s.id, parent, s.title, s.source); err != nil {
			t.Fatal(err)
		}
	}
	// the first user message ZCode's own, a reminder; the second typed
	ocInsert(t, db, "ses_zcA", "msg_z1", 1790496001000, 1790496001000, `{"id":"msg_z1","role":"user","time":{"created":1790496001000},"semantics":{"origin":"system_reminder"}}`)
	ocInsert(t, db, "ses_zcA", "msg_z2", 1790496002000, 1790496002000, `{"id":"msg_z2","role":"user","time":{"created":1790496002000},"semantics":{"origin":"real_user"}}`)
	ocInsert(t, db, "ses_zcA", "msg_z3", 1790496003000, 1790496030000, `{"id":"msg_z3","role":"assistant","modelId":"glm-5.1","providerID":"magpie","tokens":{"total":1540,"input":1500,"output":40,"reasoning":10,"cache":{"read":1000,"write":200}},"time":{"created":1790496003000,"completed":1790496030000}}`)
	ocInsert(t, db, "ses_zcB", "msg_z4", 1790496010000, 1790496020000, `{"id":"msg_z4","role":"assistant","modelID":"glm-5.1-air","tokens":{"input":50,"output":5,"reasoning":0,"cache":{"read":0,"write":0}},"time":{"created":1790496010000,"completed":1790496020000}}`)
	ocInsert(t, db, "ses_zcC", "msg_z5", 1790496100000, 1790496110000, `{"id":"msg_z5","role":"assistant","modelId":"glm-5.1","tokens":{"input":10,"output":1,"reasoning":0,"cache":{"read":0,"write":0}},"time":{"created":1790496100000,"completed":1790496110000}}`)
	for _, p := range [][3]string{
		{"prt_z1", "msg_z1", "Remember the house rules"},
		{"prt_z2", "msg_z2", "Port the   parser"},
	} {
		if _, err := db.Exec("INSERT INTO part VALUES (?, ?, 'ses_zcA', 0, 0, ?)", p[0], p[1], `{"type":"text","text":"`+p[2]+`"}`); err != nil {
			t.Fatal(err)
		}
	}
}

func count(ss []Session, agent string) int {
	n := 0
	for _, s := range ss {
		if s.Agent == agent {
			n++
		}
	}
	return n
}
