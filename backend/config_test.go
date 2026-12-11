package main

import "testing"

func TestRegistrationAllowed(t *testing.T) {
	t.Setenv("MINIPOD_REGISTRATION_ALLOWLIST", "")
	if !registrationAllowed("anyone@example.com") {
		t.Fatal("signup should be open when allowlist is empty")
	}

	t.Setenv("MINIPOD_REGISTRATION_ALLOWLIST", " Cahyo@Example.com , aria@example.com")
	if !registrationAllowed("cahyo@example.com") {
		t.Fatal("listed email was rejected")
	}
	if registrationAllowed("stranger@example.com") {
		t.Fatal("unlisted email was allowed")
	}
}
