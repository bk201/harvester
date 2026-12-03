package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sirupsen/logrus"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
)

// The web installer serves the installer to browsers over HTTPS. The
// console turns it on; browsers sign in with a code that only the console
// shows, and get a session cookie.

const (
	sessionCookie = "harvester-installer-session"
	// codeAlphabet leaves out characters that are easy to mix up.
	codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	codeLength   = 8
	// maxTriesPerMinute is how many wrong codes a client may send a
	// minute; maxFailures wrong codes in all replace the code.
	maxTriesPerMinute = 5
	maxFailures       = 10
)

// ErrNoAddress is returned when the web installer has no address to
// listen on.
var ErrNoAddress = errors.New("this machine has no network address yet; set up the network first, or boot with ip=dhcp")

// remote is the web installer.
type remote struct {
	mu          sync.Mutex
	srv         *http.Server
	code        string
	fingerprint string
	since       time.Time
	client      string
	sessions    map[string]bool
	tries       map[string][]time.Time
	failures    int
}

// remoteStatus returns the state of the web installer.
func (s *Server) remoteStatus() v1.Remote {
	r := &s.remote
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.srv == nil {
		return v1.Remote{}
	}
	since := r.since
	return v1.Remote{Enabled: true, URLs: s.remoteURLs(), Code: formatCode(r.code), Fingerprint: r.fingerprint,
		Client: r.client, Since: &since}
}

func (s *Server) remoteURLs() []string {
	ips, err := s.deps.Addresses()
	if err != nil {
		return nil
	}
	urls := make([]string, 0, len(ips))
	for _, ip := range ips {
		host := ip.String()
		if s.deps.WebPort != 443 {
			host = net.JoinHostPort(host, strconv.Itoa(s.deps.WebPort))
		} else if ip.To4() == nil {
			host = "[" + host + "]"
		}
		urls = append(urls, "https://"+host)
	}
	return urls
}

// EnableRemote starts the web installer, if it is not running.
func (s *Server) EnableRemote() (v1.Remote, error) {
	r := &s.remote
	r.mu.Lock()
	if r.srv != nil {
		r.mu.Unlock()
		return s.remoteStatus(), nil
	}
	ips, err := s.deps.Addresses()
	if err != nil {
		r.mu.Unlock()
		return v1.Remote{}, err
	}
	if len(ips) == 0 {
		r.mu.Unlock()
		return v1.Remote{}, ErrNoAddress
	}
	cert, fingerprint, err := selfSignedCert(ips)
	if err != nil {
		r.mu.Unlock()
		return v1.Remote{}, err
	}
	// All addresses, so the web installer keeps working when the network
	// page changes the address.
	l, err := tls.Listen("tcp", fmt.Sprintf(":%d", s.deps.WebPort), &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	})
	if err != nil {
		r.mu.Unlock()
		return v1.Remote{}, err
	}
	code, err := newCode()
	if err != nil {
		l.Close() //nolint:errcheck
		r.mu.Unlock()
		return v1.Remote{}, err
	}
	ctx := s.runCtx
	if ctx == nil {
		ctx = context.Background()
	}
	r.srv = &http.Server{
		Handler:           s.RemoteHandler(),
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	r.code, r.fingerprint, r.since = code, fingerprint, s.deps.Now()
	r.client, r.sessions, r.tries, r.failures = "", map[string]bool{}, map[string][]time.Time{}, 0
	srv := r.srv
	r.mu.Unlock()

	go func() {
		if err := srv.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logrus.Errorf("web installer: %v", err)
		}
	}()
	status := s.remoteStatus()
	logrus.Infof("web installer: started on %s", strings.Join(status.URLs, ", "))
	return status, nil
}

// DisableRemote stops the web installer and signs every browser out.
func (s *Server) DisableRemote() {
	r := &s.remote
	r.mu.Lock()
	srv := r.srv
	r.srv, r.sessions = nil, nil
	r.mu.Unlock()
	if srv != nil {
		srv.Close() //nolint:errcheck
		logrus.Info("web installer: stopped")
	}
}

// RemoteHandler is the handler of the web installer: the web client, the
// sign-in, and the API for signed-in browsers.
func (s *Server) RemoteHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /web/login", s.postSignIn)
	mux.HandleFunc("POST /web/logout", s.postSignOut)
	mux.Handle("/v1/", s.requireSession(s.apiMux()))
	mux.Handle("/", webFiles(s.deps.WebAssets))
	return s.logRequests(securityHeaders(mux))
}

// clientIP is the address of the client, without the port.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) postSignIn(w http.ResponseWriter, r *http.Request) {
	var req v1.SignInRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	ip := clientIP(r)
	rs := &s.remote
	rs.mu.Lock()
	if rs.srv == nil {
		rs.mu.Unlock()
		writeError(w, http.StatusServiceUnavailable, errors.New("the web installer is stopped"))
		return
	}
	now := s.deps.Now()
	recent := rs.tries[ip][:0]
	for _, t := range rs.tries[ip] {
		if now.Sub(t) < time.Minute {
			recent = append(recent, t)
		}
	}
	rs.tries[ip] = recent
	if len(recent) >= maxTriesPerMinute {
		rs.mu.Unlock()
		logrus.Warnf("web installer: too many sign-in tries from %s", ip)
		writeError(w, http.StatusTooManyRequests, errors.New("too many tries; wait a minute"))
		return
	}
	if subtle.ConstantTimeCompare([]byte(normalizeCode(req.Code)), []byte(rs.code)) != 1 {
		rs.tries[ip] = append(rs.tries[ip], now)
		rs.failures++
		if rs.failures >= maxFailures {
			if code, err := newCode(); err == nil {
				rs.code, rs.failures = code, 0
				logrus.Warn("web installer: too many wrong codes; the code was replaced")
			}
		}
		rs.mu.Unlock()
		logrus.Warnf("web installer: wrong code from %s", ip)
		writeError(w, http.StatusUnauthorized, errors.New("wrong code"))
		return
	}
	id, err := newToken()
	if err != nil {
		rs.mu.Unlock()
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	rs.sessions[id] = true
	rs.client = ip
	rs.mu.Unlock()

	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: id, Path: "/", HttpOnly: true, Secure: true,
		SameSite: http.SameSiteStrictMode})
	// Signing in moves control to the browser.
	lease, err := s.takeLease("browser at " + ip)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	logrus.Infof("web installer: sign-in from %s", ip)
	writeJSON(w, http.StatusOK, lease)
}

func (s *Server) postSignOut(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.remote.mu.Lock()
		delete(s.remote.sessions, c.Value)
		s.remote.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1, HttpOnly: true, Secure: true,
		SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
}

// requireSession lets only signed-in browsers through.
func (s *Server) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		s.remote.mu.Lock()
		ok := err == nil && s.remote.sessions[c.Value]
		s.remote.mu.Unlock()
		if !ok {
			writeError(w, http.StatusUnauthorized, errors.New("sign in with the code shown on the console"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// securityHeaders keeps the web client from being framed or loading
// anything from elsewhere.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// webFiles serves the web client; paths that are not files get its
// index page, which routes them.
func webFiles(assets fs.FS) http.Handler {
	if assets == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "The web installer is not included in this build.", http.StatusNotFound)
		})
	}
	files := http.FileServerFS(assets)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			name = "index.html"
		}
		if _, err := fs.Stat(assets, name); err != nil {
			r.URL.Path = "/"
		}
		files.ServeHTTP(w, r)
	})
}

func newCode() (string, error) {
	b := make([]byte, codeLength)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = codeAlphabet[int(b[i])%len(codeAlphabet)]
	}
	return string(b), nil
}

// formatCode shows a code in two groups, like K7QM-3PXD.
func formatCode(code string) string {
	if len(code) != codeLength {
		return code
	}
	return code[:4] + "-" + code[4:]
}

// normalizeCode reads a code as typed: any case, with or without the dash
// and spaces.
func normalizeCode(code string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' {
			return -1
		}
		return r
	}, strings.ToUpper(strings.TrimSpace(code)))
}

// selfSignedCert returns a certificate for the addresses and the hostname,
// and its SHA-256 fingerprint.
func selfSignedCert(ips []net.IP) (tls.Certificate, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return tls.Certificate{}, "", err
	}
	hostname, _ := os.Hostname()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Harvester installer"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(30 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  ips,
	}
	if hostname != "" {
		tmpl.DNSNames = []string{hostname}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	sum := sha256.Sum256(der)
	pairs := make([]string, len(sum))
	for i, b := range sum {
		pairs[i] = fmt.Sprintf("%02X", b)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, strings.Join(pairs, ":"), nil
}

func (s *Server) getRemote(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.remoteStatus())
}

func (s *Server) postRemote(w http.ResponseWriter, _ *http.Request) {
	status, err := s.EnableRemote()
	if errors.Is(err, ErrNoAddress) {
		writeError(w, http.StatusConflict, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) deleteRemote(w http.ResponseWriter, _ *http.Request) {
	s.DisableRemote()
	w.WriteHeader(http.StatusNoContent)
}
