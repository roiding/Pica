package gateway

import "testing"

// Anthropic's 404 for a model the account may not call, as the gateway
// writes Claude Code's words and as the API answers a key, rests the
// model alone; a 404 of another kind that says "may not exist" doesn't.
func TestAnthropicModelNoAccessIsTheModels(t *testing.T) {
	for _, body := range []string{
		`{"type":"error","error":{"type":"not_found_error","message":"There's an issue with the selected model (claude-mythos-5-2). It may not exist or you may not have access to it. Run --model to pick a different model."}}`,
		`{"type":"error","error":{"type":"not_found_error","message":"model: claude-mythos-5-2"},"request_id":"req_011"}`,
	} {
		if !modelRefused(404, []byte(body)) {
			t.Errorf("not the model's: %s", body)
		}
	}
	for _, body := range []string{
		`{"error":{"code":404,"message":"Permission 'aiplatform.endpoints.predict' denied on resource (or it may not exist).","status":"NOT_FOUND"}}`,
		`{"type":"error","error":{"type":"not_found_error","message":"Not found"}}`,
	} {
		if modelRefused(404, []byte(body)) {
			t.Errorf("read as the model's: %s", body)
		}
	}
}
