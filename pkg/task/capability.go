package task

import "strings"

// Capability is a kind=value pair that a worker advertises or a task requires,
// e.g. {Kind: "harness", Value: "claude"} or {Kind: "os", Value: "linux"}.
type Capability struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// String renders the capability as "kind=value".
func (c Capability) String() string { return c.Kind + "=" + c.Value }

// ParseCapability parses a single "kind=value" pair.
func ParseCapability(s string) (Capability, bool) {
	k, v, ok := strings.Cut(s, "=")
	k, v = strings.TrimSpace(k), strings.TrimSpace(v)
	if !ok || k == "" || v == "" {
		return Capability{}, false
	}
	return Capability{Kind: k, Value: v}, true
}

// ParseCapabilities parses a comma-separated list of "kind=value" pairs,
// skipping anything malformed.
func ParseCapabilities(s string) []Capability {
	var out []Capability
	for _, part := range strings.Split(s, ",") {
		if c, ok := ParseCapability(part); ok {
			out = append(out, c)
		}
	}
	return out
}

// CapabilitySet is a set of capabilities for fast membership checks.
type CapabilitySet map[Capability]struct{}

// NewCapabilitySet builds a set from a slice of capabilities.
func NewCapabilitySet(caps []Capability) CapabilitySet {
	set := make(CapabilitySet, len(caps))
	for _, c := range caps {
		set[c] = struct{}{}
	}
	return set
}

// Has reports whether the set contains the capability.
func (s CapabilitySet) Has(c Capability) bool {
	_, ok := s[c]
	return ok
}

// Missing returns the required capabilities that are not present in the set.
// A worker may run a task only when this is empty.
func (s CapabilitySet) Missing(required []Capability) []Capability {
	var missing []Capability
	for _, c := range required {
		if !s.Has(c) {
			missing = append(missing, c)
		}
	}
	return missing
}
