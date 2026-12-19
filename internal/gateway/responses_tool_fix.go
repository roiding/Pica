package gateway

import (
	"encoding/json"
	"slices"
	"strings"
)

// toolCallItem is a Responses input item that makes a tool call, and
// toolResultItem one that answers a call.
func toolCallItem(t string) bool {
	switch t {
	case "function_call", "custom_tool_call", "tool_search_call":
		return true
	}
	return false
}

func toolResultItem(t string) bool {
	switch t {
	case "function_call_output", "custom_tool_call_output", "tool_search_output":
		return true
	}
	return false
}

func joinToolRuns(body []byte) []byte {
	if !bodyHas(body, `_call"`) {
		return body
	}
	var q map[string]json.RawMessage
	if decodeJSONView(body, &q) != nil {
		return body
	}
	input, isList := inputList(q["input"])
	if !isList {
		return body
	}
	type item struct {
		Type   string `json:"type"`
		Role   string `json:"role"`
		CallID string `json:"call_id"`
	}
	items := make([]item, len(input))
	for i, raw := range input {
		if decodeJSONView(raw, &items[i]) != nil {
			items[i] = item{}
		}
	}
	result := func(it item) bool { return it.CallID != "" && strings.HasSuffix(it.Type, "_output") }
	// answeredLater[i]: the call at i has a result after it
	answeredLater := make([]bool, len(input))
	ahead := map[string]bool{}
	for i := len(items) - 1; i >= 0; i-- {
		switch it := items[i]; {
		case result(it):
			ahead[it.CallID] = true
		case it.CallID != "":
			answeredLater[i] = ahead[it.CallID]
		}
	}
	modelsOwn := func(it item) bool {
		return it.Type == "reasoning" || it.Type == "message" && it.Role == "assistant" ||
			strings.HasSuffix(it.Type, "_call")
	}
	out := make([]json.RawMessage, 0, len(input))
	kinds := make([]item, 0, len(input)) // what each item of out is
	var held []json.RawMessage
	moved := false
	// open: calls of the run in progress whose result is still ahead;
	// answering: a result of the run has come; first: where in out the
	// run's first call is
	open := map[string]bool{}
	answering := false
	first := 0
	for i, raw := range input {
		it := items[i]
		switch {
		case result(it):
			if open[it.CallID] {
				delete(open, it.CallID)
				answering = true
			}
		case it.CallID != "":
			if answeredLater[i] {
				if len(open) == 0 {
					first = len(out)
				}
				open[it.CallID] = true
			}
		case len(open) > 0 && (answering || !modelsOwn(it)):
			held, moved = append(held, raw), true
			continue
		case len(open) > 0 && it.Type == "message":
			// the model's text between its calls goes ahead of the
			// first, the reasoning it follows with it
			from := len(out)
			for from > first && kinds[from-1].Type == "reasoning" {
				from--
			}
			seg := append(append([]json.RawMessage(nil), out[from:]...), raw)
			segKinds := append(append([]item(nil), kinds[from:]...), it)
			out = slices.Insert(out[:from], first, seg...)
			kinds = slices.Insert(kinds[:from], first, segKinds...)
			first += len(seg)
			moved = true
			continue
		}
		out = append(out, raw)
		kinds = append(kinds, it)
		if len(open) == 0 {
			out = append(out, held...)
			kinds = append(kinds, make([]item, len(held))...)
			held, answering = nil, false
		}
	}
	out = append(out, held...)
	if !moved {
		return body
	}
	q["input"], _ = marshalPlain(out)
	encoded, err := marshalPlain(q)
	if err != nil {
		return body
	}
	return encoded
}

func orphanedToolOutputs(body []byte) []byte {
	var q map[string]json.RawMessage
	if decodeJSONView(body, &q) != nil {
		return body
	}
	input, isList := inputList(q["input"])
	if !isList {
		return body
	}
	changed := false
	out := make([]json.RawMessage, 0, len(input))
	var pending []json.RawMessage
	inCalls, hadResults := false, false
	flush := func() {
		out = append(out, pending...)
		pending = nil
	}
	for _, raw := range input {
		var item struct {
			Type   string          `json:"type"`
			CallID string          `json:"call_id"`
			Output json.RawMessage `json:"output"`
		}
		if decodeJSONView(raw, &item) != nil {
			flush()
			inCalls = false
			out = append(out, raw)
			continue
		}
		isOutput := item.Type == "function_call_output" || item.Type == "custom_tool_call_output"
		if !isOutput || item.CallID != "" {
			switch item.Type {
			case "function_call", "custom_tool_call", "tool_search_call":
				if hadResults {
					flush()
				}
				inCalls, hadResults = true, false
			case "function_call_output", "custom_tool_call_output", "tool_search_output":
				// Keep a run of tool results directly after its calls.
				hadResults = true
			default:
				flush()
				inCalls = false
			}
			out = append(out, raw)
			continue
		}
		// a recording is told of in the text: a Chat upstream's user
		// message takes no audio from magpie (chat.go's File)
		text, images, _ := toolOutput(item.Output)
		content := []map[string]any{}
		if text != "" {
			content = append(content, map[string]any{"type": "input_text", "text": text})
		}
		for _, image := range images {
			content = append(content, map[string]any{"type": "input_image", "detail": responsesDetail(image.Detail), "image_url": dataURL(image)})
		}
		if len(content) == 0 {
			content = append(content, map[string]any{"type": "input_text", "text": "Tool result received."})
		}
		message, _ := marshalPlain(map[string]any{"type": "message", "role": "user", "content": content})
		if inCalls {
			// Chat rejects a user message between tool_calls and results,
			// including between the results of parallel calls.
			pending = append(pending, message)
		} else {
			out = append(out, message)
		}
		changed = true
	}
	flush()
	if !changed {
		return body
	}
	q["input"], _ = marshalPlain(out)
	encoded, err := marshalPlain(q)
	if err != nil {
		return body
	}
	return encoded
}

func pairToolItems(body []byte) []byte {
	if !bodyHas(body, `_call"`) {
		return body
	}
	var q map[string]json.RawMessage
	if decodeJSONView(body, &q) != nil {
		return body
	}
	input, isList := inputList(q["input"])
	if !isList {
		return body
	}
	type item struct {
		Type   string `json:"type"`
		CallID string `json:"call_id"`
	}
	items := make([]item, len(input))
	for i, raw := range input {
		if decodeJSONView(raw, &items[i]) != nil {
			items[i] = item{}
		}
	}
	// resultOf is the kind of result a call of type t is answered by, ""
	// for an item that isn't such a call
	resultOf := func(t string) string {
		switch t {
		case "function_call":
			return "function_call_output"
		case "custom_tool_call":
			return "custom_tool_call_output"
		}
		return ""
	}
	isResult := func(t string) bool { return t == "function_call_output" || t == "custom_tool_call_output" }
	// later[i]: a result after the call at i names its id; spare: the
	// results, by id, that no call before them names
	later := make([]bool, len(items))
	after := map[string]bool{}
	for i := len(items) - 1; i >= 0; i-- {
		switch it := items[i]; {
		case it.CallID == "":
		case isResult(it.Type):
			after[it.CallID] = true
		case resultOf(it.Type) != "":
			later[i] = after[it.CallID]
		}
	}
	called := map[string]bool{}
	spare := map[string][]int{}
	owed := map[int]json.RawMessage{} // a call's index → the result it takes
	moved := map[int]bool{}           // results that go after their call
	for i, it := range items {
		switch {
		case it.CallID == "":
		case isResult(it.Type):
			if !called[it.CallID] {
				spare[it.CallID] = append(spare[it.CallID], i)
			}
		case resultOf(it.Type) != "":
			called[it.CallID] = true
			if later[i] {
				continue
			}
			kind := resultOf(it.Type)
			taken := -1
			for _, r := range spare[it.CallID] {
				if !moved[r] && items[r].Type == kind {
					taken = r
				}
			}
			if taken >= 0 {
				moved[taken] = true
				owed[i] = input[taken]
				continue
			}
			owed[i], _ = marshalPlain(map[string]any{"type": kind, "call_id": it.CallID, "output": interruptedTool})
		}
	}
	if len(owed) == 0 {
		return body
	}
	exchange := func(t string) bool {
		return toolCallItem(t) || toolResultItem(t)
	}
	// runEnds: no item of the exchange comes next, a moved result left out
	runEnds := func(i int) bool {
		for j := i + 1; j < len(items); j++ {
			if !moved[j] {
				return !exchange(items[j].Type)
			}
		}
		return true
	}
	out := make([]json.RawMessage, 0, len(input)+len(owed))
	var due []json.RawMessage // results owed by the run in progress
	for i, raw := range input {
		if moved[i] {
			continue
		}
		out = append(out, raw)
		if r, ok := owed[i]; ok {
			due = append(due, r)
		}
		if len(due) > 0 && exchange(items[i].Type) && runEnds(i) {
			out = append(out, due...)
			due = nil
		}
	}
	q["input"], _ = marshalPlain(out)
	encoded, err := marshalPlain(q)
	if err != nil {
		return body
	}
	return encoded
}
