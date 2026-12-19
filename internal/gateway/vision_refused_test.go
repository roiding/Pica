package gateway

import "testing"

// deepseekImageRefusal is DeepSeek's own 400 for an image sent to a model
// that takes text only, as a relay serving DeepSeek-V4.1-Flash passes it on.
const deepseekImageRefusal = `{"error":{"message":"Failed to deserialize the JSON body into the target type: messages[0]: unknown variant ` + "`image_url`" + `, expected ` + "`text`" + ` at line 1 column 162","type":"invalid_request_error","param":null,"code":"invalid_request_error"}}`

// catpawImageRefusal is the CatPaw plugin's own 400 for a request carrying
// an image (catpaw 0.2.8, index.mjs): its conversation prompt is text, so
// it refuses rather than drop the picture.
const catpawImageRefusal = `{"error":{"message":"this provider cannot take images through the text-only conversation prompt (refused rather than silently dropped)"}}`

// imageRefused is what lets a group try the next member when an upstream
// turns away the image it was sent, not any other bad request.
func TestImageRefused(t *testing.T) {
	yes := []string{
		deepseekImageRefusal,
		catpawImageRefusal,
		`{"error":{"message":"Failed to deserialize the JSON body into the target type: input[0].content[1]: unknown variant ` + "`input_image`" + `"}}`,
		`{"error":{"message":"Invalid content type. image_url is only supported by certain models.","type":"invalid_request_error"}}`,
		`{"error":{"message":"No endpoints found that support image input","code":404}}`,
		`{"object":"error","message":"Qwen3-32B is not a multimodal model","type":"BadRequestError"}`,
		`{"error":{"message":"This model does not support image input"}}`,
		`{"error":{"message":"Image input is not supported for this model"}}`,
		`{"error":{"message":"当前模型不支持图片输入"}}`,
		// SiliconFlow's 20041, as TeleAgent passed it on (Masiluna on Discord)
		`{"code":20041,"message":"The model is not a VLM (Vision Language Model). Please use text-only prompts.","data":null}`,
	}
	for _, b := range yes {
		for _, status := range []int{400, 415, 422} {
			if !imageRefused(status, []byte(b)) {
				t.Errorf("%d not read as an image refused: %s", status, b)
			}
		}
	}
	no := []string{
		`{"error":{"message":"Failed to deserialize the JSON body into the target type: tools[0]: unknown variant ` + "`custom`" + `"}}`,
		`{"error":{"message":"You exceeded your current quota"}}`,
		`{"error":{"message":"prompt is too long"}}`,
		`{"error":{"message":"Insufficient balance"}}`,
	}
	for _, b := range no {
		if imageRefused(400, []byte(b)) {
			t.Errorf("read as an image refused: %s", b)
		}
	}
	for _, status := range []int{401, 404, 429, 500} {
		if imageRefused(status, []byte(deepseekImageRefusal)) {
			t.Errorf("%d read as an image refused", status)
		}
	}
}

func TestCatPawRefusalIsAnImageRefused(t *testing.T) {
	if !imageRefused(400, []byte(catpawImageRefusal)) {
		t.Fatal("CatPaw's refusal is not read as an image refused")
	}
}
