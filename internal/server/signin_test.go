package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSigninCodes(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	c := newSigninCodes()
	c.now = func() time.Time { return now }

	code, err := c.issue()
	if err != nil || len(code) != 32 {
		t.Fatalf("issue: %q, %v", code, err)
	}
	if c.redeem("") || c.redeem("nope") || c.redeem(code[:31]) {
		t.Error("a wrong code was accepted")
	}
	if !c.redeem(code) {
		t.Fatal("a fresh code was rejected")
	}
	if c.redeem(code) {
		t.Error("a code worked twice")
	}

	late, _ := c.issue()
	now = now.Add(signinCodeTTL)
	if c.redeem(late) {
		t.Error("an expired code was accepted")
	}
	c.issue() // drops the expired ones
	if len(c.codes) != 1 {
		t.Errorf("expired codes kept: %d", len(c.codes))
	}
}

func TestSigninHandlers(t *testing.T) {
	s := &Server{token: "s3cret", signin: newSigninCodes()}

	w := httptest.NewRecorder()
	s.handleSigninCode(w, httptest.NewRequest("POST", "/api/signin-code", nil))
	var issued struct{ Code string }
	if err := json.NewDecoder(w.Body).Decode(&issued); err != nil || issued.Code == "" {
		t.Fatalf("signin-code: %d %v", w.Code, err)
	}

	signin := func(code string) (int, string) {
		w := httptest.NewRecorder()
		s.handleSignin(w, httptest.NewRequest("POST", "/api/signin", strings.NewReader(`{"code":"`+code+`"}`)))
		var body struct{ Token string }
		_ = json.NewDecoder(w.Body).Decode(&body)
		return w.Code, body.Token
	}
	if code, tok := signin("wrong"); code != http.StatusUnauthorized || tok != "" {
		t.Errorf("wrong code: %d %q", code, tok)
	}
	if code, tok := signin(issued.Code); code != http.StatusOK || tok != "s3cret" {
		t.Errorf("good code: %d %q", code, tok)
	}
	if code, tok := signin(issued.Code); code != http.StatusUnauthorized || tok != "" {
		t.Errorf("reused code: %d %q", code, tok)
	}
}
