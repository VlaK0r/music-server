package auth

import "testing"

func TestHashPasswordAndVerify(t *testing.T) {
	password := "correct horse battery staple 2026"
	encoded, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(encoded, password) {
		t.Fatal("correct password did not verify")
	}
	if VerifyPassword(encoded, "incorrect password") {
		t.Fatal("incorrect password verified")
	}
	if VerifyPassword(encoded, "") {
		t.Fatal("empty password verified")
	}
}

func TestHashPasswordRejectsShortPasswords(t *testing.T) {
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("expected short password to be rejected")
	}
}

func TestVerifyPasswordRejectsMalformedAndExpensiveHashes(t *testing.T) {
	for _, encoded := range []string{
		"",
		"$argon2id$v=19$m=999999999,t=3,p=2$YWJjZGVmZ2hpamtsbW5vcA$YWJjZGVmZ2hpamtsbW5vcHFyc3R1dnd4eXo",
		"$argon2i$v=19$m=65536,t=3,p=2$YWJjZGVmZ2hpamtsbW5vcA$YWJjZGVmZ2hpamtsbW5vcHFyc3R1dnd4eXo",
	} {
		if VerifyPassword(encoded, "password") {
			t.Errorf("malformed or expensive hash unexpectedly verified: %q", encoded)
		}
	}
}
