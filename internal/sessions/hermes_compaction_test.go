package sessions

import (
	"database/sql"
	"reflect"
	"testing"
)

func TestHermesCompactionUserHandoffIdentity(t *testing.T) {
	root := t.TempDir()
	path := hermesFixture(t, root, "", "handoff", false)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`ALTER TABLE messages ADD COLUMN active INTEGER DEFAULT 1;
	 ALTER TABLE messages ADD COLUMN compacted INTEGER DEFAULT 0;
	 ALTER TABLE messages ADD COLUMN display_kind TEXT;
	 DELETE FROM messages;`)
	if err != nil {
		t.Fatal(err)
	}
	const boundary = "--- END OF CONTEXT SUMMARY — respond to the message below, not the summary above ---"
	carrier := "[CONTEXT SUMMARY]: summary\n" + boundary + "\ncurrent ask"
	standalone := "[CONTEXT SUMMARY]: summary\n" + boundary
	_, err = db.Exec(`INSERT INTO messages (id, session_id, role, content, timestamp, active, compacted, display_kind) VALUES
	 (1, 'handoff', 'user', 'current ask', 100, 0, 1, NULL),
	 (2, 'handoff', 'user', 'later turn', 200, 1, 0, NULL),
	 (3, 'handoff', 'user', ?, 100, 1, 0, 'hidden'),
	 (4, 'handoff', 'user', ?, 100, 0, 1, 'hidden'),
	 (5, 'handoff', 'user', ?, 300, 1, 0, 'hidden')`, carrier, carrier, standalone)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	if err := newHermesDB(db).eachMessage(db, "handoff", func(m hermesMessage) {
		ids = append(ids, m.id)
	}); err != nil {
		t.Fatal(err)
	}
	if want := []int64{3, 2, 5}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("handoff representatives = %v, want %v", ids, want)
	}
}

func TestHermesCompactionEncodedHandoffIdentity(t *testing.T) {
	path := hermesFixture(t, t.TempDir(), "", "encoded-handoff", false)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`ALTER TABLE messages ADD COLUMN active INTEGER DEFAULT 1;
	 ALTER TABLE messages ADD COLUMN compacted INTEGER DEFAULT 0;
	 DELETE FROM messages;`)
	if err != nil {
		t.Fatal(err)
	}
	// Native _encode_content uses Python json.dumps defaults: separators,
	// field order and escaped Unicode all participate in display identity.
	plain := "\x00json:" + `[{"type": "text", "text": "\u5f53\u524d\u95ee\u9898"}, {"type": "image_url", "image_url": {"url": "data:image/png;base64,AA=="}}]`
	carrier := "\x00json:" + `[{"type": "text", "text": "[PRIOR CONTEXT \u2014 for reference only; not a new message]\n\u5f53\u524d\u95ee\u9898"}, {"type": "image_url", "image_url": {"url": "data:image/png;base64,AA=="}}, {"type": "text", "text": "\n[END OF PRIOR CONTEXT \u2014 COMPACTION SUMMARY BELOW]\n[CONTEXT SUMMARY]: summary\n--- END OF CONTEXT SUMMARY \u2014 respond to the message below, not the summary above ---"}]`
	_, err = db.Exec(`INSERT INTO messages (id, session_id, role, content, timestamp, active, compacted) VALUES
	 (1, 'encoded-handoff', 'user', ?, 100, 0, 1),
	 (2, 'encoded-handoff', 'user', ?, 100, 1, 0)`, plain, carrier)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	if err := newHermesDB(db).eachMessage(db, "encoded-handoff", func(m hermesMessage) {
		ids = append(ids, m.id)
	}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ids, []int64{2}) {
		t.Fatalf("encoded handoff representatives = %v, want [2]", ids)
	}
}
