package auth

import "testing"

func TestSessionTokenAndCSRFHelpers(t *testing.T) {
	token, digest, err := NewSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	if len(token) < 40 || digest == "" || digest == token {
		t.Fatalf("unexpected token material: token_length=%d digest=%q", len(token), digest)
	}
	if HashSessionToken(token) != digest {
		t.Fatal("session digest is not stable")
	}
	csrf := CSRFToken(token)
	if csrf == "" || !VerifyCSRF(token, csrf) {
		t.Fatal("derived CSRF token did not verify")
	}
	if VerifyCSRF(token, csrf+"x") || VerifyCSRF("different-session", csrf) || VerifyCSRF(token, "") {
		t.Fatal("invalid CSRF token unexpectedly verified")
	}
}
