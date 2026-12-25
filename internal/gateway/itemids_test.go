package gateway

import (
	"testing"
)

// An upstream whose ids agree, as OpenAI's do, goes through byte for byte.
func TestItemIDsThatAgreeGoAsTheyCame(t *testing.T) {
	stream := sse(
		`data: {"type":"response.created","response":{"id":"r1"}}`,
		`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}`,
		`data: {"type":"response.output_text.delta","output_index":0,"item_id":"msg_1","content_index":0,"delta":"a <b> & c"}`,
		`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"a <b> & c"}]}}`,
		`data: {"type":"response.completed","response":{"id":"r1","output":[{"type":"message","id":"msg_1"}],"usage":{"input_tokens":1.0}}}`,
	)
	var got []byte
	tidy := &idTidy{}
	for i := 0; i < len(stream); i += 7 {
		got = append(got, tidy.write([]byte(stream[i:min(i+7, len(stream))]))...)
	}
	got = append(got, tidy.flush()...)
	if string(got) != stream {
		t.Errorf("changed:\n%s\nwant:\n%s", got, stream)
	}
}
