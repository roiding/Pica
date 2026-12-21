package plugin

import (
	"bytes"
	"encoding/json"

	"github.com/yetone/magpie/internal/catalog"
)

// UnmarshalJSON reads a model row leniently for its optional peak metadata:
// malformed, unknown or invalid peak data is dropped instead of failing the
// whole provider list, while every other field is read as before.
func (m *Model) UnmarshalJSON(b []byte) error {
	type plain Model
	var raw struct {
		*plain
		Peak json.RawMessage `json:"peak"`
	}
	raw.plain = (*plain)(m)
	m.Peak = nil
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	m.Peak = nil
	if len(raw.Peak) > 0 && !bytes.Equal(bytes.TrimSpace(raw.Peak), []byte("null")) {
		m.Peak = catalog.ParsePeakSchedule(raw.Peak)
	}
	return nil
}
