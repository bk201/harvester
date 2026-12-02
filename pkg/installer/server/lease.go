package server

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
)

// leaseTTL is how long a lease lasts without renewal.
const leaseTTL = 60 * time.Second

// lease lets one client change the session at a time; the others can only
// read and follow events.
type lease struct {
	holder  string
	token   string
	expires time.Time
}

func (s *Server) activeLease() *lease {
	if s.lease != nil && s.deps.Now().Before(s.lease.expires) {
		return s.lease
	}
	return nil
}

func (s *Server) postLease(w http.ResponseWriter, r *http.Request) {
	var req v1.LeaseRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Holder == "" {
		writeError(w, http.StatusBadRequest, errors.New("holder is required"))
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.activeLease()
	switch {
	case current != nil && req.Token == current.token:
		current.expires = s.deps.Now().Add(leaseTTL)
	case current != nil:
		writeError(w, http.StatusConflict, fmt.Errorf("the lease is held by %s until %s", current.holder, current.expires.Format(time.RFC3339)))
		return
	default:
		token, err := newToken()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		s.lease = &lease{holder: req.Holder, token: token, expires: s.deps.Now().Add(leaseTTL)}
		current = s.lease
	}
	writeJSON(w, http.StatusOK, v1.Lease{Holder: current.holder, Token: current.token, ExpiresAt: current.expires})
}

func (s *Server) deleteLease(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if current := s.activeLease(); current != nil && r.Header.Get(v1.LeaseHeader) == current.token {
		s.lease = nil
	}
	w.WriteHeader(http.StatusNoContent)
}

// requireLease only lets the lease holder call next.
func (s *Server) requireLease(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		current := s.activeLease()
		ok := current != nil && r.Header.Get(v1.LeaseHeader) == current.token
		s.mu.Unlock()
		if !ok {
			writeError(w, http.StatusForbidden, fmt.Errorf("this request needs the session lease (POST /v1/session/lease and the %s header)", v1.LeaseHeader))
			return
		}
		next(w, r)
	}
}

func newToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
