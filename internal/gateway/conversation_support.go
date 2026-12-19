package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/redact"
	"github.com/yetone/magpie/internal/sessions"
)

const conversationBodyMax = 8 << 20

func withGatewaySession(w http.ResponseWriter, r *http.Request) {
	if id := sessionOf(r.Header); id != "" {
		w.Header().Set(SessionHeader, id)
	}
}

type conversationWriter struct {
	*captureResponseWriter
	status int
}

func (w *conversationWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func conversationOutput(proto provider.Protocol, output []byte) ([]sessions.Part, bool) {
	trim := bytes.TrimSpace(output)
	if json.Valid(trim) {
		parts, err := conversationJSON(proto, trim)
		return parts, err != nil
	}
	if len(trim) == 0 || !bytes.Contains(trim, []byte("data:")) {
		return []sessions.Part{}, false
	}
	var parts []sessions.Part
	ended := false
	cut := false
	err := readSSE(bytes.NewReader(output), func(_, data string) error {
		if strings.TrimSpace(data) == "[DONE]" {
			ended = true
			return nil
		}
		if !json.Valid([]byte(data)) {
			cut = true
			return nil
		}
		return decoder(proto)(data, func(e Event) {
			if e.Kind == KStop {
				ended = true
			}
			switch e.Kind {
			case KText:
				parts = append(parts, sessions.Part{Role: "assistant", Kind: "text", Text: e.Text})
			case KThink:
				parts = append(parts, sessions.Part{Role: "assistant", Kind: "thinking", Text: e.Text})
			}
		})
	})
	return parts, cut || err != nil || !ended
}

func conversationJSON(proto provider.Protocol, body []byte) ([]sessions.Part, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	var request []byte
	switch proto {
	case provider.Chat:
		var choices []struct {
			Message json.RawMessage `json:"message"`
		}
		if err := json.Unmarshal(raw["choices"], &choices); err != nil {
			return nil, err
		}
		var messages []json.RawMessage
		for _, c := range choices {
			messages = append(messages, c.Message)
		}
		request, _ = json.Marshal(map[string]any{"messages": messages})
	case provider.Responses:
		request, _ = json.Marshal(map[string]any{"input": raw["output"]})
	case provider.Gemini:
		var c collector
		if err := decoder(proto)(string(body), c.add); err != nil {
			return nil, err
		}
		return replyParts(c.finish().Parts), nil
	default:
		request, _ = json.Marshal(map[string]any{"messages": []any{map[string]any{"role": "assistant", "content": raw["content"]}}})
	}
	q, err := parse(proto, request)
	if err != nil {
		return nil, err
	}
	var parts []sessions.Part
	for _, m := range q.Messages {
		parts = append(parts, replyParts(m.Parts)...)
	}
	return parts, nil
}

func replyParts(parts []Part) []sessions.Part {
	out := []sessions.Part{}
	for _, p := range parts {
		q := sessions.Part{Role: "assistant", Text: p.Text, Kind: string(p.Kind), Name: p.Name}
		switch p.Kind {
		case ToolCall:
			q.Kind, q.Text = "tool_use", string(redact.ScrubJSON(p.Args))
		case ToolResult:
			q.Role, q.Text = "tool", p.Text
			if len(p.Images) > 0 {
				q.Text += "\n[image]"
			}
		case Image:
			q.Text = "[image]"
		case File:
			q.Kind, q.Text = "context", attachmentText(p)
		case Search:
			q.Kind, q.Name = "tool_use", "web_search"
			for _, h := range p.Hits {
				q.Text += "\n" + h.Title + " " + h.URL
			}
		}
		if q.Text != "" {
			out = append(out, q)
		}
	}
	return out
}
