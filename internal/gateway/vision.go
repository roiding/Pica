package gateway

import (
	"fmt"
	"net/http"

	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/provider"
)

// textOnlyNote tells the user why a request with an image was turned away
// and where a vision-capable model can be marked as taking images.
func textOnlyNote(p provider.Provider, model string, group string) string {
	if group != "" {
		return fmt.Sprintf("; no model in the group %s is marked as taking images: turn on Accepts images for one that does, in its provider's Model settings in magpie", group)
	}
	name := p.Name
	if name == "" {
		name = p.ID
	}
	if v, ok := provider.ImageOverride(p.ID, model); ok && !v {
		return fmt.Sprintf("; Accepts images is turned off for it in magpie, in Providers → %s → Model settings", name)
	}
	return fmt.Sprintf("; %s's model list marks it as not taking images: if it does, turn on Accepts images for it in magpie, in Providers → %s → Model settings", name, name)
}

// imageRefusedWords are how a vendor turns away an image its model can't
// take: DeepSeek's 400 "Failed to deserialize the JSON body into the
// target type: messages[0]: unknown variant `image_url`, expected `text`"
// (and Responses' input_image, Messages' image, so spelt), OpenAI's
// "image_url is only supported by certain models", OpenRouter's "No
// endpoints found that support image input", vLLM's "is not a multimodal
// model", SiliconFlow's 20041 "The model is not a VLM (Vision Language
// Model)" (TeleAgent passes it on, Masiluna on Discord), and the plain
// "does not support image input" / "image input is not supported" /
// "不支持图片" of the rest.
var imageRefusedWords = lazyre.New("(?i)unknown variant [`'\"\\\\]*(?:image_url|input_image|image)\\b|image_url is only supported by certain models|no endpoints found that support image|not a multi-?modal model|not an? (?:vlm|vision[- ]language model)\\b|(?:does not|doesn't|do not|don't|cannot|can't|unable to) (?:support|accept|process|handle|take|read) (?:the )?(?:image|images|vision|multi-?modal)|\\b(?:image|images|vision|multi-?modal|image_url|input_image)(?: (?:input|inputs|content|parts?))? (?:is |are )?(?:not supported|unsupported|not enabled|not allowed)|不支持(?:图片|图像|多模态|视觉|识图)")

// imageRefused says a failure was the model turning the request's image
// away, so routing can try an image-capable candidate instead.
func imageRefused(status int, body []byte) bool {
	switch status {
	case http.StatusBadRequest, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
	default:
		return false
	}
	return imageRefusedWords.Match(wordsOf(body))
}

// refuseSight records that pid's model turned an image away, so later
// requests avoid it when another candidate can take the image.
func (s *Server) refuseSight(pid, model string) { s.blind.Store(pid+"/"+model, true) }

// sightRefused is whether pid's model turned an image away (refuseSight).
func (s *Server) sightRefused(pid, model string) bool {
	_, ok := s.blind.Load(pid + "/" + model)
	return ok
}
