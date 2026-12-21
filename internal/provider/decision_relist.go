package provider

// OpenRouter's decision models are a list of the same kind as a provider's
// own: Pica fetches it for the provider (decideListDue), the user picks
// nothing in it, and it was fetched once. A model OpenRouter added later
// (baseten/elephant-1, 10-21) was missing from a list fetched before, so a
// classifier picked by hand as baseten/elephant-1:free was taken for a
// chat model and refused 400 "is a decisions model … Use the
// /api/alpha/decisions endpoint instead" (coeo91 on Discord, 11-26). The
// Pica serving the gateway asks that list again once it is
// decideListAge old, without reading or polling any retired built-in
// account's model list.

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/probelog"
)

var (
	decisionListFirst = 2 * time.Minute
	decisionListEvery = time.Hour
	decideListAge     = 6 * time.Hour
)

// KeepDecisionListsFresh is the gateway's own loop for decision-model
// lists: it looks after decisionListFirst and then every
// decisionListEvery, asking OpenRouter again once a fetched list is
// decideListAge old. It does not touch any signed-in account's model list.
func KeepDecisionListsFresh(ctx context.Context) {
	t := time.NewTimer(decisionListFirst)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		relistDecisions(ctx, time.Now())
		t.Reset(decisionListEvery)
	}
}

// relistDecisions fetches OpenRouter's list of decision models again for
// each provider at OpenRouter whose list of them is older than
// decideListAge at now, and answers the ids it asked. One not fetched yet
// is FetchNew's (decideListDue); one switched off isn't asked; a fetch that
// fails keeps the list there was, and is tried at the next look.
func relistDecisions(ctx context.Context, now time.Time) []string {
	var asked []string
	for _, p := range All() {
		if !p.On() || !p.Decides() {
			continue
		}
		id := p.ID
		switch {
		case p.DecideOnly() && HostOf(strings.TrimSpace(p.ModelsURL)) == "openrouter.ai":
		case openRouterDecisions(p.Decide) == "":
			continue
		case !p.DecideOnly():
			id = decisionsID(p.ID)
		}
		_, at, ok := catalog.LiveShared(id)
		if !ok || now.Sub(at) < decideListAge {
			continue
		}
		if ctx.Err() != nil {
			return asked
		}
		asked = append(asked, p.ID)
		fctx, cancel := context.WithTimeout(ctx, time.Minute)
		ms, err := p.fetchDecide(p.ownRequests(p.Via(fctx), probelog.KindList))
		cancel()
		if err != nil {
			log.Printf("%s: fetching its decision models again failed: %s (the last list stays)", p.ID, err)
			continue
		}
		log.Printf("%s: fetched its decision models again, %d models", p.ID, len(ms))
	}
	return asked
}
