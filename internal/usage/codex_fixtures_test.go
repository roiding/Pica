package usage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeCodexCall(t *testing.T, path, id, session, source, responseID, model, effort string, at time.Time, input, output int) {
	t.Helper()
	var sourceJSON json.RawMessage
	if err := json.Unmarshal([]byte(source), &sourceJSON); err != nil {
		t.Fatal(err)
	}
	lines := []any{
		map[string]any{"timestamp": "2026-09-30T10:00:00Z", "type": "session_meta", "payload": map[string]any{"id": id, "session_id": session, "source": sourceJSON}},
		map[string]any{"timestamp": at.Add(-time.Second).Format(time.RFC3339Nano), "type": "turn_context", "payload": map[string]any{"turn_id": "turn-" + responseID, "model": model, "effort": effort}},
		map[string]any{"timestamp": at.Format(time.RFC3339Nano), "type": "token_usage_record", "payload": map[string]any{
			"response_id": responseID, "session_id": session, "thread_id": id, "turn_id": "turn-" + responseID,
			"usage": map[string]int{"input_tokens": input, "cached_input_tokens": 0, "cache_write_input_tokens": 0, "output_tokens": output, "reasoning_output_tokens": 0, "total_tokens": input + output},
		}},
	}
	var data []byte
	for _, line := range lines {
		b, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, b...)
		data = append(data, '\n')
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}
