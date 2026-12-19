package gateway

import "strings"

func agentSummaryReq(req *Request) bool {
	if len(req.Messages) == 0 {
		return false
	}
	last := req.Messages[len(req.Messages)-1]
	if last.Role != "user" || len(last.Parts) == 0 || last.Parts[len(last.Parts)-1].Kind != Text {
		return false
	}
	ask := strings.TrimSpace(last.Parts[len(last.Parts)-1].Text)
	return strings.HasPrefix(ask, "Describe your ") && strings.Contains(ask, " in 3-5 words")
}
