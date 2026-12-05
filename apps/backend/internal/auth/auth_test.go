package auth

import (
	"testing"
	"time"
)

func TestValidateUsername(t *testing.T) {
	valid := []string{"sijan", "a_b1", "abc", "a" + "b1234567890123456789012345678"} // 30 chars
	for _, u := range valid {
		if _, err := ValidateUsername(u); err != nil {
			t.Errorf("ValidateUsername(%q) should be valid: %v", u, err)
		}
	}
	invalid := []string{
		"", "ab", "1abc", "a-b", "a b", "a.b",
		"a" + "b12345678901234567890123456789", // 31 chars
		"admin", "support", "system", "vabobd", "root", "official",
	}
	for _, u := range invalid {
		if _, err := ValidateUsername(u); err == nil {
			t.Errorf("ValidateUsername(%q) should be invalid", u)
		}
	}
	if got, _ := ValidateUsername("Sijan_1"); got != "sijan_1" {
		t.Errorf("expected lowercase normalisation, got %q", got)
	}
}

func TestPasswordHashAndVerify(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	ok, err := VerifyPassword("correct horse battery staple", hash)
	if err != nil || !ok {
		t.Fatalf("valid password did not verify: ok=%v err=%v", ok, err)
	}
	ok, _ = VerifyPassword("wrong password", hash)
	if ok {
		t.Fatal("wrong password verified")
	}
}

func TestAccessTokenRoundTrip(t *testing.T) {
	secret := "test-secret-not-for-prod"
	token, err := NewAccessToken(secret, "00000000-0000-7000-0000-000000000001", 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	id, err := ParseAccessToken(secret, token)
	if err != nil {
		t.Fatal(err)
	}
	if id.String() != "00000000-0000-7000-0000-000000000001" {
		t.Fatalf("unexpected user id %s", id)
	}
	if _, err := ParseAccessToken("wrong-secret", token); err == nil {
		t.Fatal("token verified with wrong secret")
	}
	expired, err := NewAccessToken(secret, "00000000-0000-7000-0000-000000000001", -time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseAccessToken(secret, expired); err == nil {
		t.Fatal("expired token accepted")
	}
}
