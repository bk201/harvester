package server

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/sirupsen/logrus"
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

	if req.Takeover {
		lease, err := s.takeLease(req.Holder)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, lease)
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
		s.publishLeaseLocked()
	}
	writeJSON(w, http.StatusOK, v1.Lease{Holder: current.holder, Token: current.token, ExpiresAt: current.expires})
}

func (s *Server) deleteLease(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if current := s.activeLease(); current != nil && r.Header.Get(v1.LeaseHeader) == current.token {
		s.lease = nil
		s.publishLeaseLocked()
	}
	w.WriteHeader(http.StatusNoContent)
}

// takeLease gives the lease to the holder, taking it from the client that
// held it.
func (s *Server) takeLease(holder string) (v1.Lease, error) {
	token, err := newToken()
	if err != nil {
		return v1.Lease{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if current := s.activeLease(); current != nil && current.holder != holder {
		logrus.Infof("lease: %s takes control from %s", holder, current.holder)
	}
	s.lease = &lease{holder: holder, token: token, expires: s.deps.Now().Add(leaseTTL)}
	s.publishLeaseLocked()
	return v1.Lease{Holder: holder, Token: token, ExpiresAt: s.lease.expires}, nil
}

// publishLeaseLocked tells clients who holds the lease, without the token.
func (s *Server) publishLeaseLocked() {
	var lease v1.Lease
	if s.lease != nil {
		lease = v1.Lease{Holder: s.lease.holder, ExpiresAt: s.lease.expires}
	}
	s.events.publish(v1.Event{Type: v1.EventLease, Lease: &lease})
}

// getSessionEvents streams who holds the lease.
func (s *Server) getSessionEvents(w http.ResponseWriter, r *http.Request) {
	s.serveEvents(w, r, eventTypes(v1.EventLease))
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
