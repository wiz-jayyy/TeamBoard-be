package auth

import (
	"testing"
	"time"
)

func TestPasswordHashing(t *testing.T) {
	hash, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !CheckPassword(hash, "correct horse") {
		t.Error("expected the right password to match")
	}
	if CheckPassword(hash, "wrong") {
		t.Error("expected a wrong password not to match")
	}
}

func TestTokenManager(t *testing.T) {
	m := NewTokenManager("a-test-secret-that-is-long-enough!!", time.Minute)

	tok, _, err := m.Issue(42)
	if err != nil {
		t.Fatal(err)
	}
	id, err := m.Parse(tok)
	if err != nil || id != 42 {
		t.Fatalf("Parse = %d, %v; want 42, nil", id, err)
	}

	tests := []struct {
		name  string
		token string
	}{
		{"garbage", "not-a-jwt"},
		{"wrong secret", mustIssue(t, NewTokenManager("another-secret-that-is-long-enough!", time.Minute))},
		{"expired", mustIssue(t, NewTokenManager("a-test-secret-that-is-long-enough!!", -time.Minute))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := m.Parse(tt.token); err == nil {
				t.Error("expected an error")
			}
		})
	}
}

func TestNewTokenHashMatches(t *testing.T) {
	tok, hash, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if HashToken(tok) != hash {
		t.Error("hash of token should equal returned hash")
	}
}

func mustIssue(t *testing.T, m *TokenManager) string {
	t.Helper()
	tok, _, err := m.Issue(1)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}
