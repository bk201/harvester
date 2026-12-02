package server

import (
	"errors"
	"net/http"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/session"
)

// snapshot returns copies of the draft config and the state, so a step can
// be checked without holding the lock.
func (s *Server) snapshot() (*config.HarvesterConfig, *session.State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.cfg.DeepCopy()
	if err != nil {
		return nil, nil, err
	}
	state := *s.state
	return cfg, &state, nil
}

func (s *Server) getWizard(w http.ResponseWriter, _ *http.Request) {
	cfg, state, err := s.snapshot()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	wizard := v1.Wizard{}
	for _, id := range s.wizard.Steps(cfg, state) {
		step, err := s.wizard.Step(cfg, state, id)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		wizard.Steps = append(wizard.Steps, *step)
	}
	writeJSON(w, http.StatusOK, wizard)
}

func (s *Server) getWizardStep(w http.ResponseWriter, r *http.Request) {
	cfg, state, err := s.snapshot()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	step, err := s.wizard.Step(cfg, state, r.PathValue("step"))
	if err != nil {
		writeStepError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, step)
}

// postWizardStep checks the values of a step and applies them. Steps that
// change the live system for a while do it in an operation; the step is
// done when it succeeds, and its result holds the next step.
func (s *Server) postWizardStep(w http.ResponseWriter, r *http.Request) {
	var req v1.WizardSubmit
	if !decodeJSON(w, r, &req) {
		return
	}
	id := r.PathValue("step")
	cfg, state, err := s.snapshot()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	if req.Preview {
		step, err := s.wizard.Preview(cfg, state, id, req.Values)
		if err != nil {
			writeStepError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, v1.WizardResult{Step: step})
		return
	}

	sub, err := s.wizard.Submit(cfg, state, id, req.Values)
	if err != nil {
		writeStepError(w, err)
		return
	}
	if len(sub.Errors) > 0 {
		writeJSON(w, http.StatusOK, v1.WizardResult{Errors: sub.Errors})
		return
	}
	if sub.Async {
		op := s.startOperation(v1.OperationWizardStep, func() (any, error) {
			next, err := s.runStep(id, sub)
			if err != nil {
				return nil, err
			}
			return v1.WizardResult{Next: next}, nil
		})
		writeJSON(w, http.StatusOK, v1.WizardResult{Operation: &op})
		return
	}
	next, err := s.runStep(id, sub)
	if err != nil {
		writeJSON(w, http.StatusOK, v1.WizardResult{Errors: map[string]string{"": err.Error()}})
		return
	}
	writeJSON(w, http.StatusOK, v1.WizardResult{Next: next})
}

// runStep makes the changes of a step and commits them. It returns the
// next step; after the confirmation the install starts.
func (s *Server) runStep(id string, sub *session.Submission) (string, error) {
	commit, err := sub.Run()
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	commit(s.cfg, s.state)
	next := s.wizard.Next(s.cfg, s.state, id)
	s.mu.Unlock()

	if id == session.StepConfirm {
		if err := s.StartInstall(false); err != nil {
			return "", err
		}
		return v1.StepInstall, nil
	}
	return next, nil
}

func writeStepError(w http.ResponseWriter, err error) {
	if errors.Is(err, session.ErrUnknownStep) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeError(w, http.StatusInternalServerError, err)
}
