package config

import "testing"

func TestParseSignupPolicy(t *testing.T) {
	p, err := ParseSignupPolicy("", " Ada@Example.com , ", "@Corp.example, other.example")
	if err != nil {
		t.Fatal(err)
	}
	if p.Mode != SignupAllowlist || len(p.Emails) != 1 || p.Emails[0] != "ada@example.com" ||
		len(p.Domains) != 2 || p.Domains[0] != "corp.example" {
		t.Fatalf("policy: %+v", p)
	}
	if _, err := ParseSignupPolicy("invite", "", ""); err == nil {
		t.Fatal("an unknown mode is accepted")
	}
	if p, _ := ParseSignupPolicy("OPEN", "", ""); p.Mode != SignupOpen {
		t.Fatalf("mode: %q", p.Mode)
	}
}

func TestSignupPolicyAllows(t *testing.T) {
	list := SignupPolicy{Mode: SignupAllowlist, Emails: []string{"ada@example.com"}, Domains: []string{"corp.example"}}
	for _, c := range []struct {
		policy SignupPolicy
		email  string
		want   bool
	}{
		{SignupPolicy{Mode: SignupOpen}, "x@any.example", true},
		{SignupPolicy{Mode: SignupClosed}, "ada@example.com", false},
		{list, "ADA@example.com", true},
		{list, "bob@Corp.Example", true},
		{list, "bob@sub.corp.example", false},
		{list, "bob@example.com", false},
		{list, "corp.example", false},
		{SignupPolicy{}, "ada@example.com", false},
	} {
		if got := c.policy.Allows(c.email); got != c.want {
			t.Errorf("%s under %+v: got %v", c.email, c.policy, got)
		}
	}
}
