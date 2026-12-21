package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"sync"
	"time"
)

// signinCodeTTL is how long a sign-in code works: enough for the browser to
// open the link, short because the link shows in the browser's arguments.
const signinCodeTTL = 60 * time.Second

// signinCodes are one-time codes that sign a browser in. Links carry one
// instead of the token: a browser's arguments are visible to every user of
// the machine (ps, /proc), and a code works once, for a minute. They live in
// memory only.
type signinCodes struct {
	mu    sync.Mutex
	codes map[string]time.Time // code → expiry
	now   func() time.Time
}

func newSigninCodes() *signinCodes {
	return &signinCodes{codes: map[string]time.Time{}, now: time.Now}
}

// issue returns a new code.
func (c *signinCodes) issue() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	code := hex.EncodeToString(buf)
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for k, exp := range c.codes {
		if !now.Before(exp) {
			delete(c.codes, k)
		}
	}
	c.codes[code] = now.Add(signinCodeTTL)
	return code, nil
}

// redeem reports whether code is a live code, and uses it up.
func (c *signinCodes) redeem(code string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	found := ""
	for k, exp := range c.codes { // compared in constant time, not looked up
		if subtle.ConstantTimeCompare([]byte(k), []byte(code)) == 1 && now.Before(exp) {
			found = k
		}
	}
	if found == "" {
		return false
	}
	delete(c.codes, found)
	return true
}

// handleSigninCode gives the CLI (which has the token) a code for a link.
func (s *Server) handleSigninCode(w http.ResponseWriter, r *http.Request) {
	code, err := s.signin.issue()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"code": code})
}

// handleSignin trades a code for the token (the guard lets it through
// without one).
func (s *Server) handleSignin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Code == "" || s.token == "" || !s.signin.redeem(req.Code) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "this sign-in link has expired or was already used: run `laranest open` again"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"token": s.token})
}
