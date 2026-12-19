package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	toml "github.com/pelletier/go-toml/v2/unstable"
	"github.com/tidwall/jsonc"
	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/provider"
	"gopkg.in/yaml.v3"
)

// Pica and Magpie use the same provider name in a client, so ownership is
// kept in Pica's own config folder, never in the shared stash. The record
// holds the exact files from before Pica's first successful connect and
// the bytes after it; Pica's disconnect restores the originals only when
// those files still match its own wiring.
const ownershipFile = "agent-ownership.json"

type agentOwnership struct {
	Owner          string            `json:"owner"`
	PreviousOwner  string            `json:"previousOwner,omitempty"`
	Path           string            `json:"path,omitempty"`
	Files          map[string][]byte `json:"files,omitempty"`
	Wired          map[string][]byte `json:"wired,omitempty"`
	EndpointBefore string            `json:"endpointBefore,omitempty"`
	EndpointWired  string            `json:"endpointWired,omitempty"`
	// Ready says the user switched a foreign-owned client by hand.
	Ready bool `json:"ready,omitempty"`
}

func ownershipAgentPath(a *Agent) string {
	if a == nil || a.Path == "" {
		return ""
	}
	path, err := filepath.Abs(a.Path)
	if err != nil {
		return filepath.Clean(a.Path)
	}
	path = filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return filepath.Clean(resolved)
	}
	return path
}

func ownershipEntry(a *Agent) agentOwnership {
	if a == nil || a.ID == "" {
		return agentOwnership{}
	}
	entry := ownershipLoad()[a.ID]
	if entry.Path == "" || entry.Path != ownershipAgentPath(a) {
		return agentOwnership{}
	}
	return entry
}

var ownershipMu sync.Mutex

// ownershipDir is Pica's own config folder, not the client's and never
// Magpie's stash. A var so tests can use a sandbox folder.
var ownershipDir = func() string { return filepath.Dir(provider.Path()) }

func ownershipPath() string {
	dir := ownershipDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, ownershipFile)
}

func ownershipLoad() map[string]agentOwnership {
	out := map[string]agentOwnership{}
	p := ownershipPath()
	if p == "" {
		return out
	}
	b, err := os.ReadFile(p)
	if err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

func ownershipSave(m map[string]agentOwnership) {
	p := ownershipPath()
	if p == "" {
		return
	}
	ownershipMu.Lock()
	defer ownershipMu.Unlock()
	b, _ := json.MarshalIndent(m, "", "  ")
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	_ = edit.WriteAtomic(p, b)
}

// configFiles are the files snapshotted for an agent: its main config and
// a sibling settings.json/models.json that Pi-like agents write beside it.
func (a *Agent) configFiles() []string {
	if a.Path == "" || strings.EqualFold(filepath.Ext(a.Path), ".sqlite") || strings.EqualFold(filepath.Ext(a.Path), ".db") {
		return nil
	}
	paths := []string{a.Path}
	dir := filepath.Dir(a.Path)
	for _, name := range []string{"settings.json", "models.json"} {
		p := filepath.Join(dir, name)
		if p != a.Path {
			if b, err := os.ReadFile(p); err == nil && json.Valid(b) {
				paths = append(paths, p)
			}
		}
	}
	return paths
}

func ownershipSnapshot(paths []string) (files, wired map[string][]byte) {
	files, wired = map[string][]byte{}, map[string][]byte{}
	for _, path := range paths {
		if b, err := os.ReadFile(path); err == nil {
			files[path] = b
			wired[path] = b
		}
	}
	return
}

func cloneSnapshot(files map[string][]byte) map[string][]byte {
	cloned := make(map[string][]byte, len(files))
	for path, contents := range files {
		cloned[path] = append([]byte(nil), contents...)
	}
	return cloned
}

// markOwned records a successful Pica connect. before is the snapshot
// taken before that connect wrote anything.
func (a *Agent) markOwned(before map[string][]byte) {
	if a.ID == "" || ownershipPath() == "" {
		return
	}
	m := ownershipLoad()
	entry, held := m[a.ID]
	path := ownershipAgentPath(a)
	if held && entry.Path == path && entry.Owner == "pica" {
		entry = refreshOwnedEntry(entry, before, snapshotFiles(a.configFiles()))
		m[a.ID] = entry
		ownershipSave(m)
		return
	}
	// A connect that was first refused because another gateway owned the
	// client left its exact originals here. Use those, not the config as
	// it reads after the user switched it by hand.
	var endpointBefore string
	previousOwner := ""
	if held && entry.Path == path && entry.Owner == "foreign" {
		before = entry.Files
		endpointBefore = entry.EndpointBefore
		previousOwner = entry.Owner
	}
	paths := a.configFiles()
	_, after := ownershipSnapshot(paths)
	for path := range after {
		if _, ok := before[path]; !ok {
			before[path] = nil
		}
	}
	endpointWired := ""
	if a.ForeignEndpoint != nil {
		endpointWired = a.ForeignEndpoint()
	}
	m[a.ID] = agentOwnership{Owner: "pica", PreviousOwner: previousOwner, Path: path, Files: before, Wired: after, EndpointBefore: endpointBefore, EndpointWired: endpointWired, Ready: true}
	ownershipSave(m)
}

func (a *Agent) beginOwnership(before map[string][]byte) func(bool) {
	if a.ID == "" || ownershipPath() == "" || !a.handWired() {
		return func(bool) {}
	}
	m := ownershipLoad()
	previous, existed := m[a.ID]
	path := ownershipAgentPath(a)
	if existed && previous.Path == path && previous.Owner == "pica" {
		return func(bool) {}
	}
	files := cloneSnapshot(before)
	wired := cloneSnapshot(before)
	entry := agentOwnership{Owner: "pica", Path: path, Files: files, Wired: wired}
	if existed && previous.Path == path && previous.Owner == "foreign" {
		entry.PreviousOwner = "foreign"
		entry.Files = cloneSnapshot(previous.Files)
		for file, contents := range before {
			previousContents, hadPrevious := previous.Files[file]
			if !hadPrevious || !bytes.Equal(previousContents, contents) {
				entry.Files[file] = mergeForeignSwitch(previousContents, contents, file)
			}
		}
		entry.EndpointBefore = previous.EndpointBefore
	}
	m[a.ID] = entry
	ownershipSave(m)
	return func(success bool) {
		if success {
			return
		}
		current := ownershipLoad()
		if current[a.ID].Path != path || current[a.ID].Owner != "pica" || current[a.ID].Files == nil {
			return
		}
		if existed {
			current[a.ID] = previous
		} else {
			delete(current, a.ID)
		}
		ownershipSave(current)
	}
}

// refreshOwned updates the wired snapshot after Pica rewrote a config,
// keeping changes the user made before or after Pica's write apart from
// what Pica itself set.
func (a *Agent) refreshOwned(before, after map[string][]byte) {
	if a.ID == "" || ownershipPath() == "" {
		return
	}
	m := ownershipLoad()
	entry, held := m[a.ID]
	if !held || entry.Path != ownershipAgentPath(a) || entry.Owner != "pica" {
		return
	}
	m[a.ID] = refreshOwnedEntry(entry, before, after)
	if a.ForeignEndpoint != nil {
		entry := m[a.ID]
		entry.EndpointWired = a.ForeignEndpoint()
		m[a.ID] = entry
	}
	ownershipSave(m)
}

// refreshOwnedEntry applies the changes Pica made between before and after
// to the last wired snapshot, without folding unrelated user edits into it.
func refreshOwnedEntry(entry agentOwnership, before, after map[string][]byte) agentOwnership {
	if entry.Files == nil {
		entry.Files = map[string][]byte{}
	}
	if entry.Wired == nil {
		entry.Wired = map[string][]byte{}
	}
	paths := map[string]bool{}
	for p := range entry.Wired {
		paths[p] = true
	}
	for p := range before {
		paths[p] = true
	}
	for p := range after {
		paths[p] = true
	}
	for p := range paths {
		old, hadOld := entry.Wired[p]
		pre, hadPre := before[p]
		post, hadPost := after[p]
		if !hadPost {
			if hadPre {
				entry.Wired[p] = nil
				if _, ok := entry.Files[p]; !ok {
					entry.Files[p] = nil
				}
			}
			continue
		}
		if _, ok := entry.Files[p]; !ok {
			entry.Files[p] = nil
		}
		switch {
		case !hadPre:
			entry.Wired[p] = post
		case bytes.Equal(pre, post):
			// Pica did not change this file; keep the last wiring so a
			// user's own edit stays a difference from it.
			if hadOld {
				entry.Wired[p] = old
			}
		case hadOld && bytes.Equal(pre, old):
			entry.Wired[p] = post
		case hadOld:
			if merged, ok := mergeWired(old, pre, post, p); ok {
				entry.Wired[p] = merged
			}
		default:
			entry.Wired[p] = post
		}
	}
	return entry
}

// mergeWired folds Pica's change (pre to post) into the last wired snapshot,
// leaving values the user changed in pre out of the new snapshot so a
// later disconnect still sees them as the user's.
func mergeWired(base, pre, post []byte, path string) ([]byte, bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json", ".jsonc":
		return mergeWiredJSON(base, pre, post)
	case ".toml":
		return mergeWiredTOML(base, pre, post)
	default:
		return base, true
	}
}

type missingWired struct{}

var wiredMissing any = missingWired{}

func mergeWiredJSON(base, pre, post []byte) ([]byte, bool) {
	decode := func(raw []byte) (any, bool) {
		if raw == nil {
			return nil, false
		}
		var value any
		d := json.NewDecoder(bytes.NewReader(jsonc.ToJSON(edit.TrimBOM(raw))))
		d.UseNumber()
		if d.Decode(&value) != nil {
			return nil, false
		}
		return value, true
	}
	after, afterOK := decode(pre)
	now, nowOK := decode(post)
	if !afterOK || !nowOK {
		return base, false
	}
	was, wasOK := decode(base)
	if !wasOK {
		was = map[string]any{}
	}
	merged := mergeWiredValue(was, after, now)
	if reflect.DeepEqual(merged, now) {
		return post, true
	}
	out, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return base, false
	}
	return append(out, '\n'), true
}

func mergeWiredValue(base, pre, post any) any {
	if reflect.DeepEqual(pre, post) {
		return base
	}
	if reflect.DeepEqual(base, pre) {
		return post
	}
	if reflect.DeepEqual(base, post) {
		return base
	}
	bm, bOK := base.(map[string]any)
	pm, pOK := pre.(map[string]any)
	qm, qOK := post.(map[string]any)
	if !bOK || !pOK || !qOK {
		return post
	}
	keys := map[string]bool{}
	for k := range bm {
		keys[k] = true
	}
	for k := range pm {
		keys[k] = true
	}
	for k := range qm {
		keys[k] = true
	}
	out := map[string]any{}
	for k := range keys {
		b, bok := bm[k]
		if !bok {
			b = wiredMissing
		}
		p, pok := pm[k]
		if !pok {
			p = wiredMissing
		}
		q, qok := qm[k]
		if !qok {
			q = wiredMissing
		}
		v := mergeWiredValue(b, p, q)
		if _, missing := v.(missingWired); !missing {
			out[k] = v
		}
	}
	return out
}

func mergeWiredTOML(base, pre, post []byte) ([]byte, bool) {
	was, wasOK := ownedTOMLValues(base)
	if !wasOK {
		was = map[string]string{}
	}
	before, beforeOK := ownedTOMLValues(pre)
	after, afterOK := ownedTOMLValues(post)
	if !beforeOK || !afterOK {
		return base, false
	}
	keys := map[string]bool{}
	for k := range was {
		keys[k] = true
	}
	for k := range before {
		keys[k] = true
	}
	for k := range after {
		keys[k] = true
	}
	merged := map[string]string{}
	for k := range keys {
		b, bok := was[k]
		p, pok := before[k]
		q, qok := after[k]
		switch {
		case pok == qok && (!pok || p == q):
			if bok {
				merged[k] = b
			}
		case bok == pok && (!bok || b == p):
			if qok {
				merged[k] = q
			}
		case bok && qok && b == q:
			merged[k] = b
		default:
			if qok {
				merged[k] = q
			}
		}
	}
	var out strings.Builder
	for k, v := range merged {
		out.WriteString(tomlQuotedPath(k))
		out.WriteString(" = ")
		out.WriteString(v)
		out.WriteByte('\n')
	}
	return []byte(out.String()), true
}

func tomlQuotedPath(escaped string) string {
	var parts []string
	var b strings.Builder
	for i := 0; i < len(escaped); i++ {
		c := escaped[i]
		if c == '\\' && i+1 < len(escaped) {
			i++
			b.WriteByte(escaped[i])
			continue
		}
		if c == '.' {
			parts = append(parts, b.String())
			b.Reset()
			continue
		}
		b.WriteByte(c)
	}
	parts = append(parts, b.String())
	for i, p := range parts {
		parts[i] = strconv.Quote(p)
	}
	return strings.Join(parts, ".")
}

// MarkReady records that the user switched a foreign-owned client by
// hand. It writes only Pica's ownership record, never the client's config.
func (a *Agent) MarkReady() {
	if a.ID == "" || ownershipPath() == "" {
		return
	}
	m := ownershipLoad()
	entry, held := m[a.ID]
	if held && entry.Path == ownershipAgentPath(a) && entry.Owner == "foreign" {
		entry.Ready = true
		m[a.ID] = entry
		ownershipSave(m)
	}
}

// unmarkOwned forgets Pica's claim after a successful disconnect.
func (a *Agent) unmarkOwned() {
	if a.ID == "" || ownershipPath() == "" {
		return
	}
	m := ownershipLoad()
	if entry, ok := m[a.ID]; !ok || entry.Path != ownershipAgentPath(a) {
		return
	}
	delete(m, a.ID)
	ownershipSave(m)
}

func (a *Agent) restoreBeforePica() error {
	if a.ID == "" || ownershipPath() == "" {
		return nil
	}
	entry := ownershipEntry(a)
	if entry.Owner != "pica" {
		return nil
	}
	for path, was := range entry.Files {
		now, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			now, err = nil, nil
		}
		if err != nil {
			return err
		}
		wired, known := entry.Wired[path]
		if !known {
			continue
		}
		var restored []byte
		var ok bool
		switch strings.ToLower(filepath.Ext(path)) {
		case ".json":
			restored, ok = mergeOwnedJSON(now, wired, was)
		case ".toml":
			if a.ID == "codex" {
				restored, ok = mergeOwnedCodexTOML(now, wired, was)
			} else {
				restored, ok = mergeOwnedTOML(now, wired, was)
			}
		default:
			if bytes.Equal(now, wired) {
				restored, ok = was, true
			}
		}
		if !ok || bytes.Equal(restored, now) {
			continue
		}
		if restored == nil {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
		} else if err := edit.WriteAtomic(path, restored); err != nil {
			return err
		}
	}
	return nil
}

func (a *Agent) finishOwnershipAfterDisconnect() {
	if a.ID == "" || ownershipPath() == "" {
		return
	}
	m := ownershipLoad()
	entry, ok := m[a.ID]
	if !ok || entry.Path != ownershipAgentPath(a) || entry.Owner != "pica" {
		return
	}
	if entry.PreviousOwner == "foreign" {
		entry.Owner = "foreign"
		entry.PreviousOwner = ""
		entry.Wired = entry.Files
		entry.Ready = false
		m[a.ID] = entry
		ownershipSave(m)
		return
	}
	if a.ID == "codex" {
		files := snapshotFiles(a.configFiles())
		if hasForeignGatewayEndpoint(files) {
			entry.Owner = "foreign"
			entry.PreviousOwner = ""
			entry.Files = files
			entry.Wired = files
			entry.Ready = false
			if a.ForeignEndpoint != nil {
				entry.EndpointBefore = a.ForeignEndpoint()
			}
			m[a.ID] = entry
			ownershipSave(m)
			return
		}
		entry.Wired = files
		if a.ForeignEndpoint != nil {
			entry.EndpointWired = a.ForeignEndpoint()
		}
		m[a.ID] = entry
		ownershipSave(m)
		return
	}
	delete(m, a.ID)
	ownershipSave(m)
}

// tomlPath spells a key path for edit.SetTOML, escaping a dot or quote in a
// key so it stays one part of the path.
func tomlPath(parts []string) string {
	escaped := make([]string, len(parts))
	for i, p := range parts {
		escaped[i] = strings.ReplaceAll(strings.ReplaceAll(p, `\`, `\\`), ".", `\.`)
	}
	return strings.Join(escaped, ".")
}

// tableHasKey says whether path now names an ordinary table or array table,
// whole or through a key part of the user's. Pica must not turn such a table
// back into a scalar when a key it wrote is missing after Disconnect.
func tableHasKey(raw []byte, path string) bool {
	parts := strings.Split(strings.ReplaceAll(path, `\.`, "\x00"), ".")
	for i := range parts {
		parts[i] = strings.ReplaceAll(parts[i], "\x00", ".")
	}
	var p toml.Parser
	p.Reset(edit.TrimBOM(raw))
	if !p.NextExpression() {
		return false
	}
	var table []string
	for {
		expr := p.Expression()
		switch expr.Kind {
		case toml.Table, toml.ArrayTable:
			table = nil
			it := expr.Key()
			for it.Next() {
				table = append(table, unquoteTOMLKey(string(it.Node().Data)))
			}
			if slices.Equal(table, parts) {
				return true
			}
		case toml.KeyValue:
			it := expr.Key()
			for it.Next() {
				key := unquoteTOMLKey(string(it.Node().Data))
				if len(table) > 0 && slices.Equal(table, parts[:min(len(parts), len(table))]) && key == parts[len(table)] && len(parts) > len(table) {
					return true
				}
			}
		}
		if !p.NextExpression() {
			return false
		}
	}
}

// ownedTOMLValues is a scalar's value as it parses, keyed by its full dotted
// path. A quoted key part is taken as one part, and a table's keys are kept
// under that table. Only scalars matter: whole tables of the user's are not
// what Pica's connect writes.
func ownedTOMLValues(raw []byte) (map[string]string, bool) {
	out := map[string]string{}
	var p toml.Parser
	p.Reset(edit.TrimBOM(raw))
	if !p.NextExpression() {
		return out, p.Error() == nil
	}
	var table []string
	for {
		expr := p.Expression()
		switch expr.Kind {
		case toml.Table, toml.ArrayTable:
			table = nil
			it := expr.Key()
			for it.Next() {
				table = append(table, unquoteTOMLKey(string(it.Node().Data)))
			}
		case toml.KeyValue:
			value := expr.Value()
			if value == nil {
				if !p.NextExpression() {
					break
				}
				continue
			}
			path := append([]string(nil), table...)
			it := expr.Key()
			for it.Next() {
				path = append(path, unquoteTOMLKey(string(it.Node().Data)))
			}
			collectOwnedTOMLValue(out, path, value)
		}
		if !p.NextExpression() {
			break
		}
	}
	return out, p.Error() == nil
}

func collectOwnedTOMLValue(out map[string]string, path []string, value *toml.Node) {
	if value == nil {
		return
	}
	rendered, ok := ownedTOMLValue(value)
	if ok {
		out[tomlPath(path)] = rendered
	}
}

func ownedTOMLValue(value *toml.Node) (string, bool) {
	if value == nil {
		return "", false
	}
	switch value.Kind {
	case toml.String:
		return strconv.Quote(string(value.Data)), true
	case toml.Array:
		var values []string
		children := value.Children()
		for children.Next() {
			child := children.Node()
			if child.Kind == toml.Comment {
				continue
			}
			rendered, ok := ownedTOMLValue(child)
			if !ok {
				return "", false
			}
			values = append(values, rendered)
		}
		return "[" + strings.Join(values, ", ") + "]", true
	case toml.InlineTable:
		var values []string
		children := value.Children()
		for children.Next() {
			child := children.Node()
			if child.Kind != toml.KeyValue {
				continue
			}
			key := child.Key()
			var parts []string
			for key.Next() {
				parts = append(parts, unquoteTOMLKey(string(key.Node().Data)))
			}
			rendered, ok := ownedTOMLValue(child.Value())
			if !ok {
				return "", false
			}
			values = append(values, tomlQuotedPath(strings.Join(parts, "."))+" = "+rendered)
		}
		return "{ " + strings.Join(values, ", ") + " }", true
	default:
		if len(value.Data) == 0 {
			return "", false
		}
		return string(value.Data), true
	}
}

func unquoteTOMLKey(key string) string {
	if len(key) > 1 && key[0] == '"' {
		if unquoted, err := strconv.Unquote(key); err == nil {
			return unquoted
		}
	}
	if len(key) > 1 && key[0] == '\'' {
		return key[1 : len(key)-1]
	}
	return key
}

// mergeOwnedTOML puts Pica's TOML scalars back where the config still has
// what Pica wrote, or where Disconnect already took it out. A scalar the
// user changed afterwards stays; a table of the user's is not turned into
// Pica's table by a value Pica left in a child. The edit runs through the
// same key-path writer the agents use, so comments and formatting stay.
func mergeOwnedTOML(now, wired, before []byte) ([]byte, bool) {
	return mergeOwnedTOMLWithRetained(now, wired, before, nil)
}

func mergeOwnedCodexTOML(now, wired, before []byte) ([]byte, bool) {
	return mergeOwnedTOMLWithRetained(now, wired, before, retainedCodexProviderFields(wired))
}

func retainedCodexProviderFields(wired []byte) map[string]bool {
	values, ok := ownedTOMLValues(wired)
	if !ok {
		return nil
	}
	retained := map[string]bool{}
	for path, value := range values {
		if strings.HasPrefix(path, "model_providers.magpie.") && (strings.HasSuffix(path, ".http_headers") || strings.HasSuffix(path, ".capabilities")) && strings.Contains(value, "magpie") {
			retained[path] = true
		}
	}
	return retained
}

func mergeOwnedTOMLWithRetained(now, wired, before []byte, retainedKeys map[string]bool) ([]byte, bool) {
	current, currentOK := ownedTOMLValues(now)
	after, afterOK := ownedTOMLValues(wired)
	if !currentOK || !afterOK {
		return nil, false
	}
	original := map[string]string{}
	if len(before) > 0 {
		var ok bool
		original, ok = ownedTOMLValues(before)
		if !ok {
			return nil, false
		}
	}
	var puts []edit.KV
	for path, wire := range after {
		was, wiredOK := original[path]
		beforeOK := wiredOK
		if retainedKeys[path] && !beforeOK {
			continue
		}
		if wiredOK && beforeOK && wire == was {
			continue
		}
		cur, currentOK := current[path]
		if !currentOK || cur == wire {
			if beforeOK {
				puts = append(puts, edit.KV{Path: path, Value: edit.TOMLText{Text: was}})
			} else {
				puts = append(puts, edit.KV{Path: path, Value: nil})
			}
			continue
		}
		// Disconnect may already have taken the key out. Put the original
		// back only where doing so cannot turn a table of the user's into
		// Pica's scalar or Pica's table.
		if !beforeOK || was == cur {
			continue
		}
		if tableHasKey(now, path) {
			continue
		}
		puts = append(puts, edit.KV{Path: path, Value: edit.TOMLText{Text: was}})
	}
	if len(puts) == 0 {
		return now, true
	}
	if len(before) == 0 {
		return nil, true
	}
	path, err := os.CreateTemp("", "pica-owned-toml-*.toml")
	if err != nil {
		return nil, false
	}
	name := path.Name()
	defer os.Remove(name)
	if _, err := path.Write(now); err != nil {
		path.Close()
		return nil, false
	}
	if err := path.Close(); err != nil {
		return nil, false
	}
	if err := edit.SetTOML(name, puts...); err != nil {
		return nil, false
	}
	out, err := os.ReadFile(name)
	if err != nil {
		return nil, false
	}
	return out, true
}

// mergeOwnedJSON restores what Pica changed, including keys Disconnect has
// already taken out, and leaves changes the user made after the connect.
func mergeOwnedJSON(now, wired, before []byte) ([]byte, bool) {
	decode := func(raw []byte) (any, bool) {
		if raw == nil {
			return nil, false
		}
		var value any
		d := json.NewDecoder(strings.NewReader(string(raw)))
		d.UseNumber()
		if d.Decode(&value) != nil {
			return nil, false
		}
		return value, true
	}
	current, currentOK := decode(now)
	after, afterOK := decode(wired)
	original, originalOK := decode(before)
	if !currentOK || !afterOK {
		return nil, false
	}
	if reflect.DeepEqual(after, original) {
		return now, true
	}
	restored, _, changed := restoreOwnedValue(current, currentOK, after, afterOK, original, originalOK)
	if !changed {
		return now, true
	}
	if originalOK && reflect.DeepEqual(restored, original) {
		return append([]byte(nil), before...), true
	}
	if !originalOK {
		return nil, true
	}
	out, err := json.MarshalIndent(restored, "", "  ")
	if err != nil {
		return nil, false
	}
	return append(out, '\n'), true
}

func mergeForeignSwitch(before, switched []byte, path string) []byte {
	if strings.ToLower(filepath.Ext(path)) != ".json" && strings.ToLower(filepath.Ext(path)) != ".jsonc" {
		return append([]byte(nil), switched...)
	}
	decode := func(raw []byte) (any, bool) {
		if raw == nil {
			return nil, false
		}
		var value any
		decoder := json.NewDecoder(bytes.NewReader(jsonc.ToJSON(edit.TrimBOM(raw))))
		decoder.UseNumber()
		if decoder.Decode(&value) != nil {
			return nil, false
		}
		return value, true
	}
	was, wasOK := decode(before)
	now, nowOK := decode(switched)
	if !nowOK || !wasOK {
		return append([]byte(nil), switched...)
	}
	merged := mergeForeignValues(was, now)
	encoded, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return append([]byte(nil), switched...)
	}
	return append(encoded, '\n')
}

func mergeForeignValues(before, switched any) any {
	beforeMap, beforeOK := before.(map[string]any)
	switchedMap, switchedOK := switched.(map[string]any)
	if !beforeOK || !switchedOK {
		return switched
	}
	merged := make(map[string]any, len(beforeMap)+len(switchedMap))
	for key, old := range beforeMap {
		if current, ok := switchedMap[key]; ok {
			merged[key] = mergeForeignValues(old, current)
		} else {
			merged[key] = old
		}
	}
	for key, current := range switchedMap {
		if _, ok := beforeMap[key]; !ok {
			merged[key] = current
		}
	}
	return merged
}

// restoreOwnedValue puts back original where current still holds Pica's
// value or where Disconnect took that value away. A value the user changed
// to something else stays. The bools say whether each side was present.
func restoreOwnedValue(current any, currentOK bool, wired any, wiredOK bool, before any, beforeOK bool) (any, bool, bool) {
	if wiredOK == beforeOK && reflect.DeepEqual(wired, before) {
		return current, currentOK, false
	}
	if wiredOK {
		if currentOK && reflect.DeepEqual(current, wired) || !currentOK {
			return before, beforeOK, true
		}
	} else if beforeOK && !currentOK {
		return before, true, true
	}
	currentMap, currentIsMap := current.(map[string]any)
	wiredMap, wiredIsMap := wired.(map[string]any)
	beforeMap, beforeIsMap := before.(map[string]any)
	if currentOK && wiredOK && beforeOK && currentIsMap && wiredIsMap && beforeIsMap {
		out := map[string]any{}
		changed := false
		keys := map[string]bool{}
		for key := range currentMap {
			keys[key] = true
		}
		for key := range wiredMap {
			keys[key] = true
		}
		for key := range beforeMap {
			keys[key] = true
		}
		for key := range keys {
			cur, curOK := currentMap[key]
			wire, wireOK := wiredMap[key]
			was, wasOK := beforeMap[key]
			value, ok, sub := restoreOwnedValue(cur, curOK, wire, wireOK, was, wasOK)
			if sub {
				changed = true
			}
			if ok {
				out[key] = value
			}
		}
		return out, true, changed
	}
	return current, currentOK, false
}

// ForeignOwnedError is the prompt an agent already on another gateway
// gets: the caller writes nothing and the user switches by hand.
type ForeignOwnedError struct {
	ID       string `json:"id"`
	Agent    string `json:"agent"`
	Endpoint string `json:"endpoint"`
}

func (e *ForeignOwnedError) Error() string {
	return fmt.Sprintf("%s is already connected to another gateway; switch it by hand before connecting it to Pica", e.Agent)
}

// foreignOwner reports whether a's config names a gateway other than
// this one. The generic "magpie" provider name is not an identity: the
// endpoint is. Reusing sameGateway keeps localhost/127.0.0.1 equivalence
// and avoids a second address parser.
func foreignOwner(a *Agent) *ForeignOwnedError {
	if a == nil || a.Path == "" {
		return nil
	}
	entry := ownershipEntry(a)
	var endpoints []string
	for _, path := range a.configFiles() {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		endpoints = append(endpoints, configGatewayEndpoints(b, path)...)
	}
	// Gemini CLI keeps its gateway in a sibling .env rather than settings.json.
	endpoints = append(endpoints, agentEnvGatewayEndpoints(a)...)
	for _, endpoint := range endpoints {
		if ownsGatewayEndpoint(endpoint) || entry.Owner == "pica" && endpointOwnedBy(endpoint, entry.Wired) {
			continue
		}
		if entry.Owner == "" && a.manualProviderUnused() {
			continue
		}
		if parsed, err := url.Parse(endpoint); err == nil && parsed.Scheme != "" && parsed.Host != "" {
			if entry.Owner == "foreign" && entry.Ready && endpointOwnedBy(endpoint, entry.Files) {
				continue
			}
			rememberForeign(a)
			return &ForeignOwnedError{ID: a.ID, Agent: a.Name, Endpoint: parsed.Scheme + "://" + parsed.Host}
		}
	}
	if a.ForeignEndpoint != nil {
		endpoint := strings.TrimSpace(a.ForeignEndpoint())
		if endpoint != "" && !ownsGatewayEndpoint(endpoint) && !(entry.Owner == "pica" && endpointMatchesSaved(endpoint, entry.EndpointWired)) && !(entry.Owner == "foreign" && entry.Ready && endpointMatchesSaved(endpoint, entry.EndpointBefore)) {
			if parsed, err := url.Parse(endpoint); err == nil && parsed.Scheme != "" && parsed.Host != "" {
				rememberForeign(a)
				return &ForeignOwnedError{ID: a.ID, Agent: a.Name, Endpoint: parsed.Scheme + "://" + parsed.Host}
			}
		}
	}
	return nil
}

// configGatewayEndpoints reads the endpoints a config names for magpie or
// dial from the parsed file, never every URL in it. A user's relay or an
// unrelated URL elsewhere in the same file is not another gateway.
func configGatewayEndpoints(raw []byte, path string) []string {
	root, ok := decodeConfigValue(raw, path)
	if !ok {
		return nil
	}
	var out []string
	walkGatewayEndpoints(root, false, false, &out)
	return out
}

func decodeConfigValue(raw []byte, path string) (any, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".toml":
		var v any
		if edit.UnmarshalTOML(raw, &v) != nil {
			return nil, false
		}
		return v, true
	case ".yaml", ".yml":
		var v any
		if yaml.Unmarshal(raw, &v) != nil {
			return nil, false
		}
		return v, true
	case ".json", ".jsonc":
		var v any
		if json.Unmarshal(jsonc.ToJSON(edit.TrimBOM(raw)), &v) != nil {
			return nil, false
		}
		return v, true
	}
	trimmed := bytes.TrimSpace(edit.TrimBOM(raw))
	if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
		var v any
		if json.Unmarshal(jsonc.ToJSON(trimmed), &v) == nil {
			return v, true
		}
	}
	var v any
	if edit.UnmarshalTOML(raw, &v) == nil {
		return v, true
	}
	if yaml.Unmarshal(raw, &v) == nil {
		return v, true
	}
	return nil, false
}

func walkGatewayEndpoints(v any, underMagpie, inherited bool, out *[]string) {
	switch x := v.(type) {
	case map[string]any:
		objMagpie := inherited || mapGatewayIdentity(x)
		for k, child := range x {
			if s, ok := child.(string); ok && endpointKey(k) && isHTTPURL(s) {
				if underMagpie || objMagpie || codexGatewayPath(k, s) || gatewayEnvEndpoint(k) {
					*out = append(*out, strings.ToLower(strings.TrimSpace(s)))
				}
				continue
			}
			childUnder := underMagpie
			childInherited := objMagpie
			switch {
			case gatewayIdentity(k):
				childUnder = true
			case providerContainerKey(k):
				childInherited = false
			}
			walkGatewayEndpoints(child, childUnder, childInherited, out)
		}
	case []any:
		for _, child := range x {
			walkGatewayEndpoints(child, underMagpie, inherited, out)
		}
	}
}

func gatewayEnvEndpoint(k string) bool {
	switch strings.ToLower(strings.TrimSpace(k)) {
	case "anthropic_base_url", "google_gemini_base_url":
		return true
	}
	return false
}

func agentEnvGatewayEndpoints(a *Agent) []string {
	if a == nil || a.Path == "" {
		return nil
	}
	kind, _, _ := strings.Cut(a.ID, "@wsl:")
	kind, _, _ = strings.Cut(kind, "#")
	if kind != "gemini" {
		return nil
	}
	envPath := filepath.Join(filepath.Dir(a.Path), ".env")
	endpoint, ok := edit.GetEnvFile(envPath, "GOOGLE_GEMINI_BASE_URL")
	if !ok || !isHTTPURL(endpoint) {
		return nil
	}
	return []string{strings.ToLower(strings.TrimSpace(endpoint))}
}

func mapGatewayIdentity(m map[string]any) bool {
	hasEndpoint := false
	for k := range m {
		if endpointKey(k) {
			hasEndpoint = true
			break
		}
	}
	if !hasEndpoint {
		return false
	}
	for k, v := range m {
		switch strings.ToLower(k) {
		case "provider", "provider_id", "providerid", "model_provider", "modelprovider", "name", "id":
			if s, ok := v.(string); ok && gatewayIdentity(s) {
				return true
			}
		}
	}
	return false
}

func gatewayIdentity(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, id := range []string{magpieID, legacyID} {
		if s == id || strings.HasPrefix(s, id+"/") || strings.HasPrefix(s, id+"-") || strings.HasPrefix(s, id+"_") {
			return true
		}
	}
	return false
}

func providerContainerKey(k string) bool {
	switch strings.ToLower(k) {
	case "provider", "providers", "model_providers", "instances", "endpoints":
		return true
	}
	return false
}

func endpointKey(k string) bool {
	n := strings.NewReplacer("_", "", "-", "", ".", "").Replace(strings.ToLower(k))
	switch n {
	case "url", "endpoint", "baseurl", "apibase", "apiurl", "baseapiurl", "gatewayurl":
		return true
	}
	return strings.HasSuffix(n, "baseurl") || strings.HasSuffix(n, "apiurl") || strings.HasSuffix(n, "endpointurl")
}

func isHTTPURL(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || strings.Contains(s, "{{") || strings.ContainsAny(s, " \t\n\r") {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) && u.Host != ""
}

// codexGatewayPath recognizes Codex joined to a magpie by openai_base_url
// alone, where the file may name no magpie provider at all.
func codexGatewayPath(key, raw string) bool {
	if !strings.EqualFold(key, "openai_base_url") {
		return false
	}
	u, err := url.Parse(strings.ToLower(strings.TrimSpace(raw)))
	return err == nil && strings.HasSuffix(strings.TrimRight(u.Path, "/"), gateway.CodexPath)
}

// syncOwned runs an agent's catalog sync and refreshes Pica's wired
// snapshot for what the sync wrote, leaving user edits outside it.
func (a *Agent) syncOwned() error {
	if a.Sync == nil {
		return nil
	}
	if a.Disconnected() {
		return nil
	}
	if foreign := foreignOwner(a); foreign != nil {
		warnForeign(a)
		return foreign
	}
	before := snapshotFiles(a.configFiles())
	err := synced(a.Sync)
	if err == nil {
		a.refreshOwned(before, snapshotFiles(a.configFiles()))
	}
	return err
}

func (a *Agent) manualProviderUnused() bool {
	if !a.handWired() || a.Spelled == nil {
		return false
	}
	for _, field := range a.Fields {
		if a.Spelled(field.Get()) {
			return false
		}
	}
	return true
}

func endpointOwnedBy(endpoint string, files map[string][]byte) bool {
	for path, contents := range files {
		for _, saved := range configGatewayEndpoints(contents, path) {
			if endpointMatchesSaved(endpoint, saved) {
				return true
			}
		}
	}
	return false
}

func hasForeignGatewayEndpoint(files map[string][]byte) bool {
	for path, contents := range files {
		for _, endpoint := range configGatewayEndpoints(contents, path) {
			if !ownsGatewayEndpoint(endpoint) {
				return true
			}
		}
	}
	return false
}

func endpointMatchesSaved(endpoint, saved string) bool {
	saved = strings.TrimRight(strings.TrimSpace(saved), "/")
	return saved != "" && (sameGateway(endpoint, saved) || chainsToGateway(endpoint, saved) || chainsToGateway(endpoint, saved+"/v1"))
}

func ownsGatewayEndpoint(endpoint string) bool {
	if codexAtGateway(endpoint) {
		return true
	}
	own := append([]string{gateway.URL(), gateway.PublicURL()}, gateway.LANURLs()...)
	for _, base := range own {
		base = strings.TrimRight(base, "/")
		if sameGateway(endpoint, base) || sameGateway(endpoint, base+"/v1") || chainsToGateway(endpoint, base) || chainsToGateway(endpoint, base+"/v1") {
			return true
		}
	}
	return false
}

// ForeignOwner reports an agent config connected to another gateway.
func ForeignOwner(a *Agent) *ForeignOwnedError { return foreignOwner(a) }

// rememberForeign keeps the exact config a refused connect found, in
// Pica's own folder. It writes no client file.
func rememberForeign(a *Agent) {
	if a.ID == "" || ownershipPath() == "" {
		return
	}
	paths := a.configFiles()
	m := ownershipLoad()
	if entry, held := m[a.ID]; held && entry.Path == ownershipAgentPath(a) {
		return
	}
	endpoint := ""
	if a.ForeignEndpoint != nil {
		endpoint = a.ForeignEndpoint()
	}
	m[a.ID] = agentOwnership{Owner: "foreign", Path: ownershipAgentPath(a), Files: snapshotFiles(paths), EndpointBefore: endpoint}
	ownershipSave(m)
}

func snapshotFiles(paths []string) map[string][]byte {
	before, _ := ownershipSnapshot(paths)
	return before
}

func endpointsIn(text string) []string {
	var out []string
	for i := 0; i+3 < len(text); i++ {
		if text[i] != 'h' || text[i+1] != 't' || text[i+2] != 't' || text[i+3] != 'p' {
			continue
		}
		j := strings.IndexAny(text[i:], " \t\n\r\"'`,;)")
		if j < 0 {
			j = len(text) - i
		}
		s := text[i : i+j]
		if !strings.Contains(s, "://") || strings.Contains(s, "\\") || strings.Contains(s, "{{") {
			continue
		}
		out = append(out, s)
	}
	return out
}

func foreignOwned(err error) bool {
	var foreign *ForeignOwnedError
	return errors.As(err, &foreign)
}

var warnedForeign = map[string]bool{}
var warnedForeignMu sync.Mutex

func warnForeign(a *Agent) {
	if a == nil {
		return
	}
	warnedForeignMu.Lock()
	defer warnedForeignMu.Unlock()
	if warnedForeign[a.ID] {
		return
	}
	warnedForeign[a.ID] = true
	log.Printf("agent: %s is connected to another gateway at %s; switch it by hand before connecting it to Pica", a.Name, a.Path)
}
