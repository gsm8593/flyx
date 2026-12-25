package security

import (
	"strings"
	"testing"
)

func TestHashPasswordProducesBcrypt(t *testing.T) {
	hash, err := HashPassword("NONPRODUCTION-fixture-password-4739")
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}
	if len(hash) < 50 || !strings.HasPrefix(hash, "$2") {
		t.Fatalf("expected bcrypt hash, got %q", hash)
	}
	if ok, legacy := VerifyPassword(hash, "NONPRODUCTION-fixture-password-4739"); !ok || legacy {
		t.Fatalf("VerifyPassword() = (%v,%v), want (true,false)", ok, legacy)
	}
}

func TestVerifyPasswordAcceptsLegacyMD5(t *testing.T) {
	if ok, legacy := VerifyPassword("cb63e09c79666775f4aa3aba8be83032", "NONPRODUCTION-fixture-password-4739"); !ok || !legacy {
		t.Fatalf("VerifyPassword() = (%v,%v), want (true,true)", ok, legacy)
	}
}

func TestIsLegacyPasswordHash(t *testing.T) {
	if !IsLegacyPasswordHash("cb63e09c79666775f4aa3aba8be83032") {
		t.Fatal("expected 32-char hex MD5 hash to be legacy")
	}
	hash, err := HashPassword("NONPRODUCTION-fixture-password-4739")
	if err != nil {
		t.Fatalf("HashPassword() error = %v", err)
	}
	if IsLegacyPasswordHash(hash) {
		t.Fatalf("expected bcrypt hash not to be legacy: %q", hash)
	}
}
