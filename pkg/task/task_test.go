package task

import "testing"

func TestRoutingKey(t *testing.T) {
	cases := []struct {
		name string
		task Task
		want string
	}{
		{"full", Task{ClientID: "acme", Specialty: "frontend", System: "webapp"}, "acme.frontend.webapp"},
		{"empty segments", Task{}, "_._._"},
		{"partial", Task{ClientID: "acme"}, "acme._._"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.task.RoutingKey(); got != c.want {
				t.Fatalf("RoutingKey() = %q, want %q", got, c.want)
			}
		})
	}
}

func TestParseCapabilities(t *testing.T) {
	caps := ParseCapabilities("os=linux, harness=claude, bad, =x, k=")
	if len(caps) != 2 {
		t.Fatalf("expected 2 valid capabilities, got %d: %v", len(caps), caps)
	}
	if caps[0] != (Capability{Kind: "os", Value: "linux"}) {
		t.Errorf("first capability = %v", caps[0])
	}
	if caps[1] != (Capability{Kind: "harness", Value: "claude"}) {
		t.Errorf("second capability = %v", caps[1])
	}
}

func TestCapabilitySetMissing(t *testing.T) {
	set := NewCapabilitySet([]Capability{{Kind: "harness", Value: "claude"}, {Kind: "os", Value: "linux"}})

	missing := set.Missing([]Capability{{Kind: "harness", Value: "claude"}, {Kind: "os", Value: "windows"}})
	if len(missing) != 1 || missing[0] != (Capability{Kind: "os", Value: "windows"}) {
		t.Fatalf("Missing() = %v, want [os=windows]", missing)
	}

	if m := set.Missing([]Capability{{Kind: "harness", Value: "claude"}}); len(m) != 0 {
		t.Fatalf("expected nothing missing, got %v", m)
	}
}
