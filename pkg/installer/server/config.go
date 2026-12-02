package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	jsonpatch "gopkg.in/evanphx/json-patch.v4"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
)

func (s *Server) getConfig(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	cfg, err := sanitizedCopy(s.cfg)
	s.mu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// patchConfig applies a JSON merge patch (RFC 7386) to the draft config.
// Masked secrets in the patch keep their current value, so a client can
// send back the config it read.
func (s *Server) patchConfig(w http.ResponseWriter, r *http.Request) {
	patch, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := json.Marshal(s.cfg)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	merged, err := jsonpatch.MergePatch(current, patch)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid merge patch: %w", err))
		return
	}
	next := config.NewHarvesterConfig()
	dec := json.NewDecoder(bytes.NewReader(merged))
	dec.DisallowUnknownFields()
	if err := dec.Decode(next); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid config: %w", err))
		return
	}
	keepMaskedSecrets(next, s.cfg)
	s.cfg = next

	cfg, err := sanitizedCopy(s.cfg)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// validateConfig checks the draft config as it is. The install completes
// the config first (for example from a remote config), so a config can
// still fail at install time.
func (s *Server) validateConfig(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	cfg, err := s.cfg.DeepCopy()
	alreadyInstalled := s.state.AlreadyInstalled
	s.mu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result := v1.ValidationResult{Valid: true}
	if err := s.deps.Validate(cfg, s.diskPaths, alreadyInstalled); err != nil {
		result = v1.ValidationResult{Error: err.Error()}
	}
	writeJSON(w, http.StatusOK, result)
}

// sanitizedCopy returns a copy of cfg with the token and passwords masked.
func sanitizedCopy(cfg *config.HarvesterConfig) (*config.HarvesterConfig, error) {
	c, err := cfg.DeepCopy()
	if err != nil {
		return nil, err
	}
	mask := func(v *string) {
		if *v != "" {
			*v = config.SanitizeMask
		}
	}
	mask(&c.Token)
	mask(&c.OS.Password)
	for i := range c.Webhooks {
		mask(&c.Webhooks[i].BasicAuth.Password)
	}
	return c, nil
}

// keepMaskedSecrets restores the secrets of next that still hold the mask
// from prev.
func keepMaskedSecrets(next, prev *config.HarvesterConfig) {
	keep := func(v *string, old string) {
		if *v == config.SanitizeMask {
			*v = old
		}
	}
	keep(&next.Token, prev.Token)
	keep(&next.OS.Password, prev.OS.Password)
	for i := range next.Webhooks {
		old := ""
		if i < len(prev.Webhooks) {
			old = prev.Webhooks[i].BasicAuth.Password
		}
		keep(&next.Webhooks[i].BasicAuth.Password, old)
	}
}
