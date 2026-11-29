package config

import (
	"fmt"
	"strings"
)

// SignupMode tells who can make an account on the instance.
type SignupMode string

const (
	// SignupOpen lets each email sign up.
	SignupOpen SignupMode = "open"
	// SignupAllowlist lets only the listed emails and domains sign up.
	SignupAllowlist SignupMode = "allowlist"
	// SignupClosed lets nobody sign up.
	SignupClosed SignupMode = "closed"
)

// SignupPolicy decides who can sign up without a join link. The first user
// of an empty instance and a person with a valid join link can always sign
// up; the caller checks these cases.
type SignupPolicy struct {
	Mode    SignupMode
	Emails  []string // lower-case
	Domains []string // lower-case, without "@"
}

// ParseSignupPolicy reads the policy from the values of COTASK_SIGNUP,
// COTASK_ALLOWED_EMAILS and COTASK_ALLOWED_EMAIL_DOMAINS. An empty mode is
// allowlist.
func ParseSignupPolicy(mode, emails, domains string) (SignupPolicy, error) {
	p := SignupPolicy{
		Mode:    SignupMode(strings.ToLower(strings.TrimSpace(mode))),
		Emails:  splitLower(emails),
		Domains: splitLower(domains),
	}
	for i, d := range p.Domains {
		p.Domains[i] = strings.TrimPrefix(d, "@")
	}
	switch p.Mode {
	case "":
		p.Mode = SignupAllowlist
	case SignupOpen, SignupAllowlist, SignupClosed:
	default:
		return SignupPolicy{}, fmt.Errorf("COTASK_SIGNUP must be open, allowlist or closed, not %q", mode)
	}
	return p, nil
}

// Allows reports whether the email can sign up under the policy. The zero
// policy is allowlist with an empty list: it allows nobody.
func (p SignupPolicy) Allows(email string) bool {
	email = strings.ToLower(strings.TrimSpace(email))
	switch p.Mode {
	case SignupOpen:
		return true
	case SignupClosed:
		return false
	}
	for _, e := range p.Emails {
		if e == email {
			return true
		}
	}
	at := strings.LastIndexByte(email, '@')
	if at < 0 {
		return false
	}
	domain := email[at+1:]
	for _, d := range p.Domains {
		if d == domain {
			return true
		}
	}
	return false
}

// EffectiveMode is the mode that clients see. The zero policy is allowlist.
func (p SignupPolicy) EffectiveMode() SignupMode {
	if p.Mode == "" {
		return SignupAllowlist
	}
	return p.Mode
}

func splitLower(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.ToLower(strings.TrimSpace(part)); part != "" {
			out = append(out, part)
		}
	}
	return out
}
