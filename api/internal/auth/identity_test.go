package auth

import "testing"

func TestIdentityAdmin(t *testing.T) {
	admin := &Identity{Roles: []string{"admin"}}
	if !admin.IsAdmin() {
		t.Fatal("admin role should be admin")
	}
	if !admin.CanAccessClient("any-client") {
		t.Fatal("admin should access any client")
	}
}

func TestIdentityMember(t *testing.T) {
	m := &Identity{Roles: []string{"member"}, Clients: []string{"acme"}}
	if m.IsAdmin() {
		t.Fatal("member is not admin")
	}
	if !m.CanAccessClient("acme") {
		t.Fatal("member should access their own client")
	}
	if m.CanAccessClient("globex") {
		t.Fatal("member must not access another client")
	}
	if !m.HasRole("member") || m.HasRole("admin") {
		t.Fatal("HasRole mismatch")
	}
}

func TestIdentityNoClients(t *testing.T) {
	m := &Identity{Roles: []string{"member"}}
	if m.CanAccessClient("acme") {
		t.Fatal("member with no clients should access nothing")
	}
}
