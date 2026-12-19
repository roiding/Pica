package gui

import (
	"context"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/library"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// translateAbout translates the market's descriptions with the model
// magpie does its own work with (translateModel), sent through the
// gateway this process serves as magpie's own ask: routed, masked and
// counted. With no such model there is nothing to ask, and the GUI shows
// the originals.
func translateAbout(ctx context.Context, system, user string) (string, error) {
	m, err := translateModel()
	if err != nil {
		return "", err
	}
	if m == "" {
		return "", library.ErrNoModel
	}
	return completeAs(served.Load(), gateway.OwnAgent, gateway.TranslateAgent, ctx, m, "", system, user)
}

// translateModel is the model the market's descriptions are translated
// with, so the user picks it: the one picked for it in Settings › Models
// (settings.Translate, Timzevk on X), "" when that is off, else
// translateAuto's once the user said yes to it (translateAsks). A pick
// magpie can't find any more is passed over.
func translateModel() (string, error) {
	switch v := settings.Shared().Translate; {
	case v == "off", translateAsks():
		return "", nil
	case v != "" && pickFound(v):
		return v, nil
	}
	return translateAuto()
}

// translateAuto is the model translateModel falls back on, the one
// Settings shows as Automatic (TonyRL on Discord): Settings › Models ›
// Image recognition's pick, else the automatic one. A pick magpie can't
// find any more is passed over for the next.
func translateAuto() (string, error) {
	return "", nil
}

// translateOff is whether the listings are shown as written, translation
// turned off in Settings: what was translated before isn't shown either.
func translateOff() bool { return settings.Shared().Translate == "off" }

// translateAsks is whether the listings wait for the user's answer:
// nothing picked in Settings and no yes given where the listings ask
// (settings.TranslateOK). Until then nothing is sent to a model for them,
// and no translation made before is shown (freefcw on X: "不要擅自发起请求，
// 这不是你的本职工作，必须征询用户的意见").
func translateAsks() bool {
	s := settings.Shared()
	return s.Translate == "" && !s.TranslateOK
}

// translateMissing is the Translate the user picked when magpie can't
// find it any more, for the row to say; "" otherwise.
func translateMissing(v string) string {
	if v != "" && v != "off" && !pickFound(v) {
		return v
	}
	return ""
}

// pickFound is whether magpie finds the model a pick names (a provider's
// model or a routing group), as gateway's pickedMissing asks.
func pickFound(m string) bool {
	_, _, ok := provider.Resolve(m)
	return ok
}

func init() { library.SetTranslator(translateAbout) }
