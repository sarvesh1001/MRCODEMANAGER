package auth

import "testing"

func TestArgon2idPasswordHashAndVerify(t *testing.T) {
	h1, err := HashPassword("Store@1234")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	h2, err := HashPassword("Store@1234")
	if err != nil {
		t.Fatalf("HashPassword 2: %v", err)
	}
	if h1 == h2 {
		t.Fatal("expected random salts to produce distinct hashes")
	}

	ok, err := VerifyPassword("Store@1234", h1)
	if err != nil || !ok {
		t.Fatalf("expected valid password to verify: ok=%v err=%v", ok, err)
	}

	okWrong, err := VerifyPassword("WrongPass1", h1)
	if err != nil || okWrong {
		t.Fatalf("expected wrong password to fail: ok=%v err=%v", okWrong, err)
	}

	if _, err := HashPassword("short"); err == nil {
		t.Fatal("expected short password to fail validation")
	}
}
