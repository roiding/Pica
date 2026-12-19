package gateway

import (
	"bytes"
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/testenv"
)

// Settings › Models' check of each pipeline (EV_John_Liu on X) makes one
// real call through the provider set up for it, and says ok, or what the
// vendor said.

func TestCheckImageDrawsOneDot(t *testing.T) {
	s, e := easeled(t)
	st := settings.Load()
	st.ImageGen = "art/gpt-image-1"
	if err := settings.Save(st); err != nil {
		t.Fatal(err)
	}
	c := s.CheckPipeline(context.Background(), PipelineImage)
	if !c.OK || c.Model != "art/gpt-image-1" || c.Status != 200 || c.Error != "" {
		t.Fatalf("%+v", c)
	}
	sent := e.got("/v1/images/generations")
	if len(sent) != 1 || !strings.Contains(sent[0], `"prompt":"a dot"`) || !strings.Contains(sent[0], `"n":1`) || !strings.Contains(sent[0], `"quality":"low"`) {
		t.Fatalf("vendor was sent %v", sent)
	}
	st.ImageGen = "off"
	settings.Save(st)
	if c := s.CheckPipeline(context.Background(), PipelineImage); c.OK || !c.Unset || c.Error != "No model draws images" || len(e.got("/v1/images/generations")) != 1 {
		t.Fatalf("off: %+v", c)
	}
}

func TestCheckSpeechSaysAWord(t *testing.T) {
	s, sp := speakerUp(t)
	c := s.CheckPipeline(context.Background(), PipelineSpeech)
	if !c.OK || c.Model != "voice/gpt-4o-mini-tts" || c.Status != 200 {
		t.Fatalf("%+v", c)
	}
	sent, _ := sp.got()
	if len(sent) != 1 || !bytes.Contains(sent[0], []byte(`"model":"gpt-4o-mini-tts"`)) || !bytes.Contains(sent[0], []byte(`"input":"Hi."`)) || !bytes.Contains(sent[0], []byte(`"voice":"alloy"`)) {
		t.Fatalf("vendor was sent %q", sent)
	}
}

// The vendor's refusal comes back in its own words.
func TestCheckSpeechSaysTheVendorsError(t *testing.T) {
	fresh(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		io.WriteString(w, `{"error":{"message":"voice alloy isn't one of this model's"}}`)
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "voice", Name: "Voice", Chat: up.URL + "/v1", Key: "key", Models: []string{"tts-1"}}); err != nil {
		t.Fatal(err)
	}
	c := New().CheckPipeline(context.Background(), PipelineSpeech)
	if c.OK || c.Unset || c.Status != 400 || !strings.Contains(c.Error, "voice alloy isn't one of this model's") {
		t.Fatalf("%+v", c)
	}
}

func TestCheckTranscriptionSendsASecondOfSilence(t *testing.T) {
	s, sc := scribed(t)
	c := s.CheckPipeline(context.Background(), PipelineTranscription)
	if !c.OK || c.Model != "ears/whisper-1" || c.Status != 200 {
		t.Fatalf("%+v", c)
	}
	sent, types := sc.got("/v1/audio/transcriptions")
	if len(sent) != 1 || !strings.HasPrefix(types[0], "multipart/form-data") {
		t.Fatalf("vendor was sent %d %v", len(sent), types)
	}
	_, params, err := mime.ParseMediaType(types[0])
	if err != nil {
		t.Fatal(err)
	}
	form, err := multipart.NewReader(bytes.NewReader(sent[0]), params["boundary"]).ReadForm(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer form.RemoveAll()
	if models := form.Value["model"]; len(models) != 1 || models[0] != "whisper-1" {
		t.Fatalf("vendor was sent model %q", models)
	}
	files := form.File["file"]
	if len(files) != 1 || files[0].Filename != "silence.wav" {
		t.Fatalf("vendor was sent files %+v", files)
	}
	f, err := files[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	audio, err := io.ReadAll(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(audio, []byte("RIFF")) || len(audio) != 44+32000 {
		t.Fatalf("vendor was sent %d bytes, want a one-second 16 kHz WAV", len(audio))
	}
	if n := len(silentWAV(1e9)); n != 44+32000 {
		t.Errorf("a second of 16 kHz 16-bit mono is %d bytes", n)
	}
}

// With no provider for a pipeline the check says so, as unset, and calls
// nothing.
func TestCheckUnsetPipelines(t *testing.T) {
	fresh(t)
	if err := provider.Save(provider.Provider{ID: "chat", Name: "Chat", Chat: "http://127.0.0.1:1/v1", Key: "key", Models: []string{"gpt-5"}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	for _, k := range []string{PipelineTranscription, PipelineSpeech} {
		if c := s.CheckPipeline(context.Background(), k); c.OK || !c.Unset || c.Error == "" || c.Status != 0 {
			t.Errorf("%s: %+v", k, c)
		}
	}
}

// A disabled model is none a check takes.
func TestCheckSkipsADisabledModel(t *testing.T) {
	speakerUp(t)
	if err := provider.SetDisabledModels([]string{"voice/gpt-4o-mini-tts"}); err != nil {
		t.Fatal(err)
	}
	if got := FirstServing("speech"); got != "" {
		t.Fatalf("a disabled model was taken: %q", got)
	}
}

func TestFirstServingFindsPluginDeclaredAudioModels(t *testing.T) {
	p := pluginWithAudioModels(t)
	for _, tc := range []struct{ kind, model string }{
		{"speech", "workbuddy-tts"},
		{"transcription", "workbuddy-transcribe"},
	} {
		if got := FirstServing(tc.kind); got != p+"/"+tc.model {
			t.Errorf("FirstServing(%q) = %q, want plugin-declared %s", tc.kind, got, tc.model)
		}
	}
}

func TestFirstServingSkipsPluginAudioModelsWhenOffNoneOrDisabled(t *testing.T) {
	p := pluginWithAudioModels(t)
	if err := provider.SetOff(p, true); err != nil {
		t.Fatal(err)
	}
	if got := FirstServing("speech"); got != "" {
		t.Fatalf("switched-off plugin served %q", got)
	}
	if err := provider.SetOff(p, false); err != nil {
		t.Fatal(err)
	}
	entry, err := provider.Find(p)
	if err != nil {
		t.Fatal(err)
	}
	entry.NoModels = true
	if err := provider.Save(*entry); err != nil {
		t.Fatal(err)
	}
	if got := FirstServing("speech"); got != "" {
		t.Fatalf("Select none plugin served %q", got)
	}
	entry.NoModels = false
	if err := provider.Save(*entry); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetDisabledModels([]string{p + "/workbuddy-tts", p + "/workbuddy-transcribe", p + "/workbuddy-tts-other"}); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"speech", "transcription"} {
		if got := FirstServing(kind); got != "" {
			t.Errorf("disabled %s model served %q", kind, got)
		}
	}
}

func TestFirstServingPutsPickedPluginAudioModelFirst(t *testing.T) {
	p := pluginWithAudioModels(t)
	entry, err := provider.Find(p)
	if err != nil {
		t.Fatal(err)
	}
	entry.Models = []string{"workbuddy-tts-other"}
	if err := provider.Save(*entry); err != nil {
		t.Fatal(err)
	}
	if got := FirstServing("speech"); got != p+"/workbuddy-tts-other" {
		t.Fatalf("FirstServing(speech) = %q, want the picked plugin model", got)
	}
}

func TestFirstServingKeepsPickedMixedOutputModelInChat(t *testing.T) {
	pid := pluginWithAudioModels(t)
	p, err := provider.Find(pid)
	if err != nil {
		t.Fatal(err)
	}
	p.Models = []string{"workbuddy-tts-alt"}
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	want := []string{pid + "/workbuddy-tts", pid + "/workbuddy-tts-other"}
	if got := ServingAll("speech"); !slices.Equal(got, want) {
		t.Errorf("speech models = %v, want only audio-only models %v", got, want)
	}
	for _, m := range p.Available() {
		if m.ID == "workbuddy-tts-alt" {
			if !slices.Equal(m.OutputModalities, []string{"text", "audio"}) {
				t.Fatalf("mixed-output chat model's capabilities = %v", m.OutputModalities)
			}
			return
		}
	}
	t.Fatal("the mixed-output model left the chat list")
}

func TestFirstServingKeepsProviderOrderAndSkipsAudioChatModels(t *testing.T) {
	p := pluginWithAudioModels(t)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Chat: "http://127.0.0.1:1/v1", Key: "key", Models: []string{"tts-1"}}); err != nil {
		t.Fatal(err)
	}
	if got := FirstServing("speech"); got != "relay/tts-1" {
		t.Fatalf("provider order = %q, want the earlier configured provider", got)
	}
	if err := provider.Delete("relay"); err != nil {
		t.Fatal(err)
	}
	if got := FirstServing("speech"); got != p+"/workbuddy-tts" {
		t.Fatalf("ordinary audio chat model was selected: %q", got)
	}
	if got := FirstServing("transcription"); got != p+"/workbuddy-transcribe" {
		t.Fatalf("ordinary audio input chat model was selected: %q", got)
	}
}

func TestFirstServingDoesNotClassifyAudioChatModalitiesAsPipelines(t *testing.T) {
	pluginWithAudioChatModelsOnly(t)
	for _, kind := range []string{"speech", "transcription"} {
		if got := FirstServing(kind); got != "" {
			t.Errorf("audio-capable chat model incorrectly serves %s: %q", kind, got)
		}
	}
}

func TestFirstServingFindsPluginModelFromAnotherOnAccount(t *testing.T) {
	p := pluginWithAudioModels(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := plugin.APIKey(ctx, "fakeco", 0, nil, "audio-key-2", plugin.NewAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetDisabledModels([]string{p + "/workbuddy-tts", p + "/workbuddy-tts-other"}); err != nil {
		t.Fatal(err)
	}
	if got := FirstServing("speech"); got != p+"/workbuddy-tts-second" {
		t.Fatalf("second account's speech model = %q, want %s/workbuddy-tts-second", got, p)
	}
}

func TestFirstServingUsesPluginModelAlias(t *testing.T) {
	p := pluginWithAudioModels(t)
	entry, err := provider.Find(p)
	if err != nil {
		t.Fatal(err)
	}
	entry.Models = []string{"workbuddy-tts-other"}
	if err := provider.Save(*entry); err != nil {
		t.Fatal(err)
	}
	if _, _, err := provider.SetModelID(p+"/workbuddy-tts-other", "my-read-aloud"); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetDisabledModels([]string{p + "/workbuddy-tts"}); err != nil {
		t.Fatal(err)
	}
	if got := FirstServing("speech"); got != p+"/my-read-aloud" {
		t.Fatalf("FirstServing(speech) = %q, want the plugin model's local id", got)
	}
}

func pluginWithAudioModels(t *testing.T) string {
	t.Helper()
	bun := testenv.Bun(t)
	fresh(t)
	t.Setenv("MAGPIE_BUN", bun)
	t.Setenv("FAKE_PIPELINES", "1")
	t.Cleanup(plugin.Settle)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	abs, err := filepath.Abs("../plugin/testdata/fake/index.js")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Add(ctx, abs); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.APIKey(ctx, "fakeco", 0, nil, "audio-key", plugin.NewAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Find("fakeco"); err != nil {
		t.Fatal(err)
	}
	return "fakeco"
}

func pluginWithAudioChatModelsOnly(t *testing.T) string {
	t.Helper()
	bun := testenv.Bun(t)
	fresh(t)
	t.Setenv("MAGPIE_BUN", bun)
	t.Setenv("FAKE_PIPELINES", "1")
	t.Setenv("FAKE_AUDIO_CHAT_ONLY", "1")
	t.Cleanup(plugin.Settle)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	abs, err := filepath.Abs("../plugin/testdata/fake/index.js")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Add(ctx, abs); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.APIKey(ctx, "fakeco", 0, nil, "audio-key", plugin.NewAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Find("fakeco"); err != nil {
		t.Fatal(err)
	}
	return "fakeco"
}
