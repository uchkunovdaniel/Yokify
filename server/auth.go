package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"Yokify/publish"
	"Yokify/store"
)

const (
	sessionCookie = "yokify_session"
	sessionLength = 30 * 24 * time.Hour

	minPassword = 8    // characters
	maxPassword = 1024 // bytes, so a huge password can't tie up the hashing
	maxUsername = 64   // characters

	maxFailures = 5           // wrong passwords from one address before it waits
	lockout     = time.Minute // how long it waits
)

// publicRoutes answer without a session: what the sign-in and first-launch
// pages need.
var publicRoutes = map[string]bool{
	"GET /api/auth":           true,
	"POST /api/auth/register": true,
	"POST /api/auth/login":    true,
	"POST /api/auth/logout":   true,
}

// requireLogin answers 401 to API and docs requests without a valid session.
// The UI's files load without one, so the browser can show the sign-in page.
func (s *Server) requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		guarded := strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/docs/")
		if !guarded || publicRoutes[r.Method+" "+r.URL.Path] {
			next.ServeHTTP(w, r)
			return
		}
		if _, err := s.sessionUser(r); err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			http.Error(w, "Sign in first.", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// sessionUser is the account the request's session cookie belongs to, or
// ErrNotFound without a valid one.
func (s *Server) sessionUser(r *http.Request) (store.User, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return store.User{}, store.ErrNotFound
	}
	return s.db.SessionUser(r.Context(), tokenHash(c.Value))
}

// tokenHash is what the database keeps of a session token.
func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

type authResponse struct {
	Registered bool   `json:"registered"`         // the account exists
	Username   string `json:"username,omitempty"` // who is signed in, if anyone
}

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// GetAuth get-auth
// @Summary get-auth
// @Description Whether the account exists yet, and who is signed in. Needs no session.
// @Tags Account
// @Router /api/auth [GET]
func (s *Server) GetAuth(w http.ResponseWriter, r *http.Request) {
	registered, err := s.db.HasUser(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	res := authResponse{Registered: registered}
	if u, err := s.sessionUser(r); err == nil {
		res.Username = u.Username
	}
	writeJSON(w, res, nil)
}

// Register register
// @Summary register
// @Description Creates the owner's account and signs in. It works only on first launch, while there is no account.
// @Description The password is stored as an Argon2id hash with its own random salt.
// @Tags Account
// @Param account body credentials true "username, and a password of 8 characters or more"
// @Router /api/auth/register [POST]
func (s *Server) Register(w http.ResponseWriter, r *http.Request) {
	req, err := readJSON[credentials](w, r)
	if err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if err := validCredentials(req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if registered, err := s.db.HasUser(r.Context()); err != nil || registered {
		accountTaken(w, err)
		return
	}
	hash, err := hashPassword(req.Password)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	u, err := s.db.CreateUser(r.Context(), req.Username, hash)
	if err != nil {
		accountTaken(w, err)
		return
	}
	s.startSession(w, r, u, http.StatusCreated)
}

// accountTaken answers a registration that came after the account was made.
func accountTaken(w http.ResponseWriter, err error) {
	if err != nil && !errors.Is(err, store.ErrAccountExists) {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.Error(w, "The account already exists; sign in instead.", http.StatusConflict)
}

// validCredentials checks a new account's username and password.
func validCredentials(c credentials) error {
	switch {
	case c.Username == "":
		return errors.New("enter a username")
	case utf8.RuneCountInString(c.Username) > maxUsername:
		return fmt.Errorf("the username can be at most %d characters", maxUsername)
	case strings.ContainsFunc(c.Username, unicode.IsControl):
		return errors.New("the username can't contain control characters")
	case utf8.RuneCountInString(c.Password) < minPassword:
		return fmt.Errorf("the password needs at least %d characters", minPassword)
	case len(c.Password) > maxPassword:
		return fmt.Errorf("the password can be at most %d bytes", maxPassword)
	}
	return nil
}

// Login login
// @Summary login
// @Description Signs in with the account's username and password, setting a session cookie for 30 days. After 5
// @Description wrong passwords from one address, it refuses that address for a minute.
// @Tags Account
// @Param account body credentials true "username and password"
// @Router /api/auth/login [POST]
func (s *Server) Login(w http.ResponseWriter, r *http.Request) {
	req, err := readJSON[credentials](w, r)
	if err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}
	ip := clientIP(r)
	if wait := s.logins.wait(ip, time.Now()); wait > 0 {
		http.Error(w, fmt.Sprintf("Too many wrong passwords; try again in %d seconds.", int(wait.Seconds()+0.999)),
			http.StatusTooManyRequests)
		return
	}
	u, err := s.db.GetUser(r.Context())
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, "There is no account yet; create it first.", http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !s.rightPassword(w, u, req) {
		s.logins.fail(ip, time.Now())
		return
	}
	s.logins.succeed(ip)
	_ = s.db.DeleteExpiredSessions(r.Context())
	s.startSession(w, r, u, http.StatusOK)
}

// rightPassword checks the credentials against the account. The password is
// always hashed, so a wrong username takes as long as a wrong password and
// gets the same answer. On a mismatch it answers and reports false.
func (s *Server) rightPassword(w http.ResponseWriter, u store.User, req credentials) bool {
	if len(req.Password) > maxPassword {
		http.Error(w, "Wrong username or password.", http.StatusUnauthorized)
		return false
	}
	ok, err := checkPassword(req.Password, u.PasswordHash)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return false
	}
	sameName := subtle.ConstantTimeCompare([]byte(strings.TrimSpace(req.Username)), []byte(u.Username)) == 1
	if !ok || !sameName {
		http.Error(w, "Wrong username or password.", http.StatusUnauthorized)
		return false
	}
	return true
}

// startSession signs the browser in as u and answers with status.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u store.User, status int) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	expires := time.Now().Add(sessionLength)
	if err := s.db.CreateSession(r.Context(), tokenHash(token), u.ID, expires); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, sessionCookieFor(r, token, expires))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	writeJSON(w, authResponse{Registered: true, Username: u.Username}, nil)
}

// sessionCookieFor is the session cookie. Lax rather than Strict, so coming
// back from GitHub's connect pages keeps the browser signed in.
func sessionCookieFor(r *http.Request, token string, expires time.Time) *http.Cookie {
	return &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", Expires: expires,
		MaxAge: int(time.Until(expires).Seconds()), HttpOnly: true, Secure: secureRequest(r), SameSite: http.SameSiteLaxMode,
	}
}

// Logout logout
// @Summary logout
// @Description Signs this browser out: its session ends and its cookie is cleared.
// @Tags Account
// @Router /api/auth/logout [POST]
func (s *Server) Logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		if err := s.db.DeleteSession(r.Context(), tokenHash(c.Value)); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		Secure: secureRequest(r), SameSite: http.SameSiteLaxMode})
	w.WriteHeader(http.StatusNoContent)
}

// clientIP is the address a request came from, without its port.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// secureRequest reports whether the browser used HTTPS, here or at the
// public-link provider in front of Yōkify.
func secureRequest(r *http.Request) bool {
	v, ok := publish.Visitor(r)
	return r.TLS != nil || ok && v.HTTPS
}

// loginGuard counts wrong passwords by address and makes an address wait
// after too many.
type loginGuard struct {
	mu   sync.Mutex
	byIP map[string]*loginFailures
}

type loginFailures struct {
	count       int
	last        time.Time
	lockedUntil time.Time
}

// wait is how long the address must wait before trying again, 0 if it needn't.
func (g *loginGuard) wait(ip string, now time.Time) time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	if f := g.byIP[ip]; f != nil && now.Before(f.lockedUntil) {
		return f.lockedUntil.Sub(now)
	}
	return 0
}

// fail counts a wrong password. The count starts over once a lockout passes
// without failures.
func (g *loginGuard) fail(ip string, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.byIP == nil {
		g.byIP = map[string]*loginFailures{}
	}
	g.prune(now)
	f := g.byIP[ip]
	if f == nil || now.Sub(f.last) > lockout {
		f = &loginFailures{}
		g.byIP[ip] = f
	}
	f.count++
	f.last = now
	if f.count >= maxFailures {
		f.count = 0
		f.lockedUntil = now.Add(lockout)
	}
}

// succeed forgets the address's wrong passwords.
func (g *loginGuard) succeed(ip string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.byIP, ip)
}

// prune drops the addresses that are neither waiting nor recently wrong, so
// the map stays small. The caller holds mu.
func (g *loginGuard) prune(now time.Time) {
	if len(g.byIP) < 1000 {
		return
	}
	for ip, f := range g.byIP {
		if now.Sub(f.last) > lockout && !now.Before(f.lockedUntil) {
			delete(g.byIP, ip)
		}
	}
}
