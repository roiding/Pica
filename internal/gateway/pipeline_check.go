package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// Pipelines magpie serves besides chat, each of which Settings › Models
// can check with one real call (EV_John_Liu on X).
const (
	PipelineImage         = "image"
	PipelineTranscription = "transcription"
	PipelineSpeech        = "speech"
)

// Pipelines lists them in the order Settings shows them.
var Pipelines = []string{PipelineImage, PipelineTranscription, PipelineSpeech}

// CheckAgent is the agent a check's calls are counted for, so Usage and
// Routing name them apart from an agent's own.
const CheckAgent = "check"

// PipelineCheck is what one check found. Unset is that nothing is set up
// to serve the pipeline, which isn't a failure of anything set up.
type PipelineCheck struct {
	Kind   string `json:"kind"`
	OK     bool   `json:"ok"`
	Unset  bool   `json:"unset,omitempty"`
	Model  string `json:"model,omitempty"`
	Status int    `json:"status,omitempty"`
	Millis int64  `json:"ms"`
	Error  string `json:"error,omitempty"`
}

// FirstServing is the first model of kind's API (catalog.ServesSpeech,
// catalog.ServesTranscription) a provider that is on lists, in the
// Providers order, as provider/model, which the gateway resolves to that
// provider; "" when none does. It is what Settings › Models › Speech's
// Automatic takes (audioModel). A model the user disabled is passed over.
//
// One unticked in its provider's editor (provider.HiddenAPIModels) is
// passed over too, as Images' Automatic passes over a hidden image model.
func FirstServing(kind string) string {
	ref := ""
	servingEach(kind, func(r string) bool {
		pid, id, _ := strings.Cut(r, "/")
		if p, err := provider.Find(pid); err == nil && p.APIModelHidden(id) {
			return true
		}
		ref = r
		return false
	})
	return ref
}

// ServingAll is every model of kind's API FirstServing takes from, in its
// order, each once: what Settings › Models › Speech offers.
func ServingAll(kind string) []string {
	var refs []string
	servingEach(kind, func(r string) bool {
		if !slices.Contains(refs, r) {
			refs = append(refs, r)
		}
		return true
	})
	return refs
}

// servingEach calls fn with each model of kind's API a provider that is
// on lists, in FirstServing's order, until fn says to stop.
func servingEach(kind string, fn func(ref string) bool) {
	off := provider.DisabledModels()
	for _, p := range provider.All() {
		if !p.On() || p.DecideOnly() || p.ServesNone() {
			continue
		}
		var ids []string
		// judged by what the user said of it first (provider.ServesOf)
		for _, id := range p.Models {
			if p.ServesOf(id) == kind {
				ids = append(ids, id)
			}
		}
		// A plugin's own list, of every account it is signed in to, in
		// its order: its audio-only models (WorkBuddy's workbuddy-tts,
		// workbuddy-transcribe) are in no chat list (#7969). A model is
		// judged by what the plugin says it gives, then by its id
		// (provider.PluginServing, #8663), and listed by the user's local
		// id.
		if p.IsPlugin() {
			if pp, ok := provider.PluginOf(p.ID); ok {
				for _, m := range pp.Models {
					if local := p.ListedModelID(m.ID); p.ServesOf(local) == kind {
						ids = append(ids, local)
					}
				}
			}
		}
		for _, m := range catalog.LiveServing(p.ID, kind) {
			ids = append(ids, m.ID)
		}
		for _, m := range provider.KeptListing(p).Available {
			if p.ServesOf(m.ID) == kind {
				ids = append(ids, m.ID)
			}
		}
		for _, m := range p.PlanRetrieval(kind) {
			ids = append(ids, m.ID)
		}
		if kind == catalog.ServesTranscription && !p.ListsOff() && p.TranscribesCodex() {
			ids = append(ids, p.ListedModelID(provider.CodexTranscriber))
		}
		for _, id := range ids {
			if !slices.ContainsFunc(off, func(pat string) bool { return provider.DisabledBy(pat, p.ID, id) }) {
				if !fn(p.ID + "/" + id) {
					return
				}
			}
		}
	}
}

// CheckPipeline makes the smallest real call kind's pipeline serves, as an
// agent would through this gateway: a one-dot drawing, a second of silence
// to transcribe, a word to speak, one web search. It costs the user what
// that call costs, so it is made only when they ask.
func (s *Server) CheckPipeline(ctx context.Context, kind string) PipelineCheck {
	c := PipelineCheck{Kind: kind}
	start := time.Now()
	switch kind {
	case PipelineImage:
		m, ok := drawer()
		if !ok {
			c.Unset, c.Error = true, "No model draws images"
			return c
		}
		c.Model = m
		body := map[string]any{"prompt": "a dot", "n": 1}
		if strings.Contains(m, "gpt-image") {
			body["quality"] = "low"
		}
		b, _ := json.Marshal(body)
		s.checkCall(ctx, &c, "/v1/images/generations", "application/json", b)
	case PipelineTranscription, PipelineSpeech:
		api := catalog.ServesTranscription
		if kind == PipelineSpeech {
			api = catalog.ServesSpeech
		}
		ref, ok := audioModel(api)
		if !ok {
			c.Unset = true
			c.Error = "No provider lists a speech-to-text model"
			if kind == PipelineSpeech {
				c.Error = "No provider lists a text-to-speech model"
			}
			if AudioOff(api) {
				c.Error = "Speech to text is off"
				if kind == PipelineSpeech {
					c.Error = "Text to speech is off"
				}
			}
			return c
		}
		c.Model = ref
		model := ref
		if kind == PipelineSpeech {
			b, _ := json.Marshal(map[string]any{"model": model, "input": "Hi.", "voice": "alloy"})
			s.checkCall(ctx, &c, "/v1/audio/speech", "application/json", b)
			break
		}
		var form bytes.Buffer
		w := multipart.NewWriter(&form)
		_ = w.WriteField("model", model)
		f, _ := w.CreateFormFile("file", "silence.wav")
		_, _ = f.Write(silentWAV(time.Second))
		_ = w.Close()
		s.checkCall(ctx, &c, "/v1/audio/transcriptions", w.FormDataContentType(), form.Bytes())
	default:
		c.Error = "no such pipeline: " + kind
		return c
	}
	c.Millis = time.Since(start).Milliseconds()
	return c
}

// checkCall posts body to the gateway's own route, as CheckAgent, and
// reads the answer into c: ok on a 200 with a body, else the vendor's
// error in its words.
func (s *Server) checkCall(ctx context.Context, c *PipelineCheck, path, ctype string, body []byte) {
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, URL()+path, bytes.NewReader(body))
	req.RemoteAddr = "127.0.0.1:0"
	req.Header.Set("Content-Type", ctype)
	req.Header.Set("Authorization", "Bearer "+TokenFor(CheckAgent))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	c.Status = rec.Code
	b := rec.Body.Bytes()
	if rec.Code == http.StatusOK && len(b) > 0 {
		c.OK = true
		return
	}
	if rec.Code == http.StatusOK {
		c.Error = "the answer was empty"
		return
	}
	c.Error = provider.APIError(b, http.StatusText(rec.Code))
}

// silentWAV is d of silence as a 16 kHz mono 16-bit WAV file.
func silentWAV(d time.Duration) []byte {
	const rate = 16000
	return pcmWAV(make([]byte, int(d.Seconds()*rate)*2), rate)
}
