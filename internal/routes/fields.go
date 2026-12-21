package routes

import (
	"slices"
	"sync"
)

// Fields asks a strategy for extra fields on every seat it weighs. A
// strategy only receives the fields its routing asked for; a routing with
// no registered Fields keeps the original Seat shape, so an old plugin is
// told nothing new. Registering fields replaces the fields for that
// routing; the remove func from RegisterFields takes its own registration
// away. The gateway reads the winning strategy's field set from
// Strategy.Fields; FieldsFor is the point's own record of what is served.
type Fields struct {
	// Names are the JSON names a strategy receives.
	Names []string
}

var fields = struct {
	sync.RWMutex
	m map[string]Fields
}{m: map[string]Fields{}}

// RegisterFields serves extra seat fields for routing until the returned
// remove func drops them. A routing with no registration keeps the
// original Seat shape. Registering another field set for the same routing
// replaces the first; each remove func leaves the later set in place.
func RegisterFields(routing string, f Fields) (remove func()) {
	f = cloneFields(f)
	fields.Lock()
	fields.m[routing] = f
	fields.Unlock()
	registered := f
	return func() { UnregisterFields(routing, registered) }
}

// FieldsFor is the extra fields a routing asks for.
func FieldsFor(routing string) (Fields, bool) {
	fields.RLock()
	f, ok := fields.m[routing]
	fields.RUnlock()
	return cloneFields(f), ok && len(f.Names) > 0
}

// UnregisterFields removes one routing's declared fields when the
// strategy that asked for them stops serving. Removing a field set none
// else asked for leaves the original seat shape.
func UnregisterFields(routing string, f Fields) {
	fields.Lock()
	if have, ok := fields.m[routing]; ok && sameFields(have, f) {
		delete(fields.m, routing)
	}
	fields.Unlock()
}

func cloneFields(f Fields) Fields {
	f.Names = slices.Clone(f.Names)
	return f
}

func sameFields(a, b Fields) bool {
	return slices.Equal(a.Names, b.Names)
}

// ClearFields forgets every routing's declared fields. It is used by
// tests that swap the global strategy point without a live observer.
func ClearFields() {
	fields.Lock()
	fields.m = map[string]Fields{}
	fields.Unlock()
}
