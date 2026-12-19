package sessions

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/lastgood"
	"github.com/yetone/magpie/internal/settings"
)

// GatewayHidden keeps the list of gateway identities a user hid. Usage
// records and gateway ids stay; Pica no longer records or restores a
// gateway conversation's text.

var hiddenMu sync.Mutex

func gatewayHiddenPath() string { return filepath.Join(settings.Dir(), "gateway-sessions-hidden.json") }

type hiddenGateway struct {
	Agent string    `json:"agent"`
	ID    string    `json:"id"`
	Last  time.Time `json:"last"`
}

func readHidden() []hiddenGateway {
	var out []hiddenGateway
	b, err := os.ReadFile(gatewayHiddenPath())
	if err == nil {
		json.Unmarshal(b, &out)
	}
	return out
}

func writeHidden(list []hiddenGateway) error {
	if err := lastgood.KeepUnparsed(gatewayHiddenPath(), lastgood.Into[[]hiddenGateway]); err != nil {
		return err
	}
	if len(list) == 0 {
		if err := os.Remove(gatewayHiddenPath()); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(settings.Dir(), 0o700); err != nil {
		return err
	}
	tmp := gatewayHiddenPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, gatewayHiddenPath())
}

// GatewayHidden says whether a gateway identity was hidden up to last.
func GatewayHidden() func(agent, id string, last time.Time) bool {
	hiddenMu.Lock()
	list := readHidden()
	hiddenMu.Unlock()
	return hiddenIn(list)
}

func hiddenIn(list []hiddenGateway) func(agent, id string, last time.Time) bool {
	m := map[string]time.Time{}
	for _, h := range list {
		m[h.Agent+"|"+h.ID] = h.Last
	}
	return func(agent, id string, last time.Time) bool {
		at, ok := m[agent+"|"+id]
		return ok && !last.After(at)
	}
}

// DeleteGateway hides a gateway session's usage projection. The ledger is
// never touched, so Usage's totals stay as they were.
func DeleteGateway(agent, id string, _ string, last time.Time) (Trashed, error) {
	if agent == "" || id == "" {
		return Trashed{}, errors.New("no such session")
	}
	if time.Since(last) < ActiveWindow {
		return Trashed{}, ErrActive
	}
	hiddenMu.Lock()
	defer hiddenMu.Unlock()
	list := readHidden()
	kept := list[:0]
	for _, h := range list {
		if h.Agent != agent || h.ID != id {
			kept = append(kept, h)
		}
	}
	if err := writeHidden(append(kept, hiddenGateway{Agent: agent, ID: id, Last: last})); err != nil {
		return Trashed{}, err
	}
	return Trashed{Agent: agent, ID: id, Last: last, Deleted: time.Now(), Gateway: true, Items: []moved{}}, nil
}

func hideGateway(keys []string, at time.Time) ([]hiddenGateway, error) {
	var add []hiddenGateway
	seen := map[string]bool{}
	for _, k := range keys {
		agent, id, ok := strings.Cut(k, "|")
		if !ok || agent == "" || id == "" || seen[k] {
			continue
		}
		seen[k] = true
		add = append(add, hiddenGateway{Agent: agent, ID: id, Last: at})
	}
	if len(add) == 0 {
		return nil, nil
	}
	hiddenMu.Lock()
	defer hiddenMu.Unlock()
	list := readHidden()
	kept := list[:0]
	for _, h := range list {
		if !seen[h.Agent+"|"+h.ID] {
			kept = append(kept, h)
		}
	}
	if err := writeHidden(append(kept, add...)); err != nil {
		return nil, err
	}
	return add, nil
}

func unhideGateway(hid []hiddenGateway) error {
	if len(hid) == 0 {
		return nil
	}
	mine := map[string]time.Time{}
	for _, h := range hid {
		mine[h.Agent+"|"+h.ID] = h.Last
	}
	hiddenMu.Lock()
	defer hiddenMu.Unlock()
	list := readHidden()
	kept := list[:0]
	for _, h := range list {
		if at, ok := mine[h.Agent+"|"+h.ID]; !ok || !at.Equal(h.Last) {
			kept = append(kept, h)
		}
	}
	if len(kept) == len(list) {
		return nil
	}
	return writeHidden(kept)
}
