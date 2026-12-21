package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

type speechPickVendor struct {
	sp *speaker
	sc *scribe
}

// speechPickUp serves speech and transcription with two vendors. "a"
// comes first, so Automatic takes its models; picks of "b" tell a pick
// apart from Automatic. Only the retained selection contract is
// exercised here.
func speechPickUp(t *testing.T) (*Server, *speechPickVendor, *speechPickVendor) {
	t.Helper()
	fresh(t)
	vendors := []*speechPickVendor{{}, {}}
	for i, tc := range []struct {
		id, tts, stt string
	}{
		{"a", "tts-1", "whisper-1"},
		{"b", "gpt-4o-mini-tts", "gpt-4o-transcribe"},
	} {
		v := vendors[i]
		v.sp = &speaker{more: make(chan struct{})}
		v.sc = &scribe{}
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/audio/speech" {
				v.sp.ServeHTTP(w, r)
				return
			}
			v.sc.ServeHTTP(w, r)
		}))
		t.Cleanup(up.Close)
		if err := provider.Save(provider.Provider{ID: tc.id, Name: strings.ToUpper(tc.id), Chat: up.URL + "/v1", Key: "key", Models: []string{tc.tts, tc.stt}}); err != nil {
			t.Fatal(err)
		}
	}
	return New(), vendors[0], vendors[1]
}

// pickSpeech is the Settings › Models › Speech pick shared by the
// retained request paths.
func pickSpeech(t *testing.T, stt, tts string) {
	t.Helper()
	st := settings.Load()
	st.SpeechToText, st.TextToSpeech = stt, tts
	if err := settings.Save(st); err != nil {
		t.Fatal(err)
	}
}

func speechModelsSent(t *testing.T, sp *speaker) []string {
	t.Helper()
	bodies, _ := sp.got()
	var models []string
	for _, body := range bodies {
		var sent struct {
			Model string `json:"model"`
		}
		if err := json.Unmarshal(body, &sent); err != nil {
			t.Fatalf("speech body %s: %v", body, err)
		}
		models = append(models, sent.Model)
	}
	return models
}

func transcriptionModelsSent(t *testing.T, sc *scribe) []string {
	t.Helper()
	forms, types := sc.got("/v1/audio/transcriptions")
	var models []string
	for i := range forms {
		vals, _ := formOf(t, types[i], forms[i])
		models = append(models, vals["model"])
	}
	return models
}

// Automatic is the first serving model of each API. A pick is used by a
// /v1/audio request that names no model; a request that names one is
// served as named.
func TestSpeechPickSelectsNoModelSpeech(t *testing.T) {
	s, a, b := speechPickUp(t)
	if got := AudioModel(catalog.ServesSpeech); got != "a/tts-1" {
		t.Fatalf("Automatic's text to speech: %q", got)
	}
	if got := AudioModel(catalog.ServesTranscription); got != "a/whisper-1" {
		t.Fatalf("Automatic's speech to text: %q", got)
	}
	pickSpeech(t, "b/gpt-4o-transcribe", "b/gpt-4o-mini-tts")
	if got := AudioModel(catalog.ServesSpeech); got != "b/gpt-4o-mini-tts" {
		t.Fatalf("picked text to speech: %q", got)
	}
	if got := AudioModel(catalog.ServesTranscription); got != "b/gpt-4o-transcribe" {
		t.Fatalf("picked speech to text: %q", got)
	}
	if code, _, body := postSpeech(t, s, "/v1/audio/speech", `{"input":"Hi.","voice":"alloy"}`); code != 200 {
		t.Fatalf("/v1/audio/speech with no model: %d %s", code, body)
	}
	if code, _, body := postSpeech(t, s, "/v1/audio/speech", `{"model":"a/tts-1","input":"Hi.","voice":"alloy"}`); code != 200 {
		t.Fatalf("a named model: %d %s", code, body)
	}
	form, ctype := audioFormBody(t, "response_format", "json")
	if code, _, body := postAudio(t, s, "/v1/audio/transcriptions", ctype, form); code != 200 {
		t.Fatalf("/v1/audio/transcriptions with no model: %d %s", code, body)
	}
	form, ctype = audioFormBody(t, "model", "a/whisper-1", "response_format", "json")
	if code, _, body := postAudio(t, s, "/v1/audio/transcriptions", ctype, form); code != 200 {
		t.Fatalf("a/whisper-1 named: %d %s", code, body)
	}
	if got := speechModelsSent(t, b.sp); strings.Join(got, ",") != "gpt-4o-mini-tts" {
		t.Fatalf("the pick was sent %v", got)
	}
	if got := speechModelsSent(t, a.sp); strings.Join(got, ",") != "tts-1" {
		t.Fatalf("the named model was sent %v", got)
	}
	if got := transcriptionModelsSent(t, b.sc); strings.Join(got, ",") != "gpt-4o-transcribe" {
		t.Fatalf("the picked transcription model was sent %v", got)
	}
	if got := transcriptionModelsSent(t, a.sc); strings.Join(got, ",") != "whisper-1" {
		t.Fatalf("the named transcription model was sent %v", got)
	}
}

// A pick that resolves is not missing. One no provider that is on serves
// is reported and Automatic serves in its place, including when it is
// disabled. A pick of the other API's model does not resolve either.
func TestSpeechPickMissingFallsBackToAutomatic(t *testing.T) {
	speechPickUp(t)
	pickSpeech(t, "gone/whisper-9", "b/gpt-4o-mini-tts")
	if got := AudioMissing(catalog.ServesTranscription); got != "gone/whisper-9" {
		t.Fatalf("missing pick: %q", got)
	}
	if got := AudioModel(catalog.ServesTranscription); got != "a/whisper-1" {
		t.Fatalf("Automatic in its place: %q", got)
	}
	if got := AudioMissing(catalog.ServesSpeech); got != "" {
		t.Fatalf("a resolving pick was reported missing: %q", got)
	}
	if got := AudioMissingOf(catalog.ServesSpeech, "a/whisper-1"); got != "a/whisper-1" {
		t.Fatalf("a transcription model as speech: %q", got)
	}
	if err := provider.SetDisabledModels([]string{"b/gpt-4o-mini-tts"}); err != nil {
		t.Fatal(err)
	}
	if got := AudioMissing(catalog.ServesSpeech); got != "b/gpt-4o-mini-tts" {
		t.Fatalf("a disabled pick: %q", got)
	}
	if got := AudioModel(catalog.ServesSpeech); got != "a/tts-1" {
		t.Fatalf("Automatic after a disabled pick: %q", got)
	}
}

// "off" leaves the API without a model; a request naming one is still
// served. audioUnset says which setting turned it off.
func TestSpeechPickOffAndUnset(t *testing.T) {
	s, _, _ := speechPickUp(t)
	pickSpeech(t, "off", "off")
	if !AudioOff(catalog.ServesSpeech) || !AudioOff(catalog.ServesTranscription) {
		t.Fatal("off wasn't read from the setting")
	}
	if got := AudioModel(catalog.ServesSpeech); got != "" {
		t.Fatalf("speech off, yet picked %q", got)
	}
	if got := AudioMissing(catalog.ServesSpeech); got != "" {
		t.Fatalf("off was reported missing: %q", got)
	}
	if got := audioUnset(catalog.ServesSpeech, "name a model"); !strings.Contains(got, "text to speech is off") {
		t.Fatalf("speech unset: %q", got)
	}
	if got := audioUnset(catalog.ServesTranscription, "name a model"); !strings.Contains(got, "speech to text is off") {
		t.Fatalf("transcription unset: %q", got)
	}
	if code, _, body := postSpeech(t, s, "/v1/audio/speech", `{"input":"Hi.","voice":"alloy"}`); code != 400 || !strings.Contains(string(body), "text to speech is off") {
		t.Fatalf("no model while off: %d %s", code, body)
	}
	if code, _, body := postSpeech(t, s, "/v1/audio/speech", `{"model":"a/tts-1","input":"Hi.","voice":"alloy"}`); code != 200 {
		t.Fatalf("a named model while off: %d %s", code, body)
	}
}

// A routing group with a member that serves the API can be picked; one
// without such a member is missing. An API that ignores its members is
// not served by the group.
func TestSpeechPickGroup(t *testing.T) {
	_, _, _ = speechPickUp(t)
	if err := provider.SaveGroup(provider.Group{ID: "voices", Name: "Voices", Members: []string{"a/tts-1"}}); err != nil {
		t.Fatal(err)
	}
	if !AudioGroup(catalog.ServesSpeech, "group/voices") {
		t.Fatal("the group serves text to speech")
	}
	if err := provider.SaveGroup(provider.Group{ID: "empty", Name: "Empty", Members: []string{"a/chat-model"}}); err != nil {
		t.Fatal(err)
	}
	if AudioGroup(catalog.ServesSpeech, "group/empty") {
		t.Fatal("a group with no speech member serves speech")
	}
	pickSpeech(t, "group/voices", "group/voices")
	if got := AudioMissing(catalog.ServesSpeech); got != "" {
		t.Fatalf("a serving group was missing: %q", got)
	}
	if got := AudioModel(catalog.ServesSpeech); got != "group/voices" {
		t.Fatalf("a serving group wasn't picked: %q", got)
	}
	if got := AudioMissingOf(catalog.ServesSpeech, "group/empty"); got != "group/empty" {
		t.Fatalf("an empty group was accepted: %q", got)
	}
	if got := AudioMissingOf(catalog.ServesTranscription, "group/voices"); got != "group/voices" {
		t.Fatalf("a speech-only group was accepted for transcription: %q", got)
	}
}

// Quick check makes its call through the Speech pick, and says an off API
// without asking a vendor.
func TestSpeechPickQuickCheck(t *testing.T) {
	s, _, b := speechPickUp(t)
	pickSpeech(t, "b/gpt-4o-transcribe", "b/gpt-4o-mini-tts")
	if c := s.CheckPipeline(context.Background(), PipelineSpeech); !c.OK || c.Model != "b/gpt-4o-mini-tts" {
		t.Fatalf("check text to speech: %+v", c)
	}
	if c := s.CheckPipeline(context.Background(), PipelineTranscription); !c.OK || c.Model != "b/gpt-4o-transcribe" {
		t.Fatalf("check speech to text: %+v", c)
	}
	if got := speechModelsSent(t, b.sp); strings.Join(got, ",") != "gpt-4o-mini-tts" {
		t.Fatalf("check text to speech sent %v", got)
	}
	if got := transcriptionModelsSent(t, b.sc); strings.Join(got, ",") != "gpt-4o-transcribe" {
		t.Fatalf("check speech to text sent %v", got)
	}
	pickSpeech(t, "off", "off")
	if c := s.CheckPipeline(context.Background(), PipelineSpeech); c.OK || !c.Unset || c.Error != "Text to speech is off" {
		t.Fatalf("check text to speech off: %+v", c)
	}
	if c := s.CheckPipeline(context.Background(), PipelineTranscription); c.OK || !c.Unset || c.Error != "Speech to text is off" {
		t.Fatalf("check speech to text off: %+v", c)
	}
	if got := speechModelsSent(t, b.sp); len(got) != 1 {
		t.Fatalf("off check called a speech vendor: %v", got)
	}
	if got := transcriptionModelsSent(t, b.sc); len(got) != 1 {
		t.Fatalf("off check called a transcription vendor: %v", got)
	}
}
