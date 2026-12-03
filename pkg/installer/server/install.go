package server

import (
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/sirupsen/logrus"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/engine"
)

// rebootDelay is how long cos-installer-shutdown waits before rebooting.
const rebootDelay = 5 * time.Second

// ErrInstallStarted is returned when an install was already started.
var ErrInstallStarted = errors.New("the install was already started")

// StartInstall starts the install on a copy of the draft config. automatic
// is true when the boot config asked for it.
func (s *Server) StartInstall(automatic bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.install.Phase != v1.InstallIdle {
		return ErrInstallStarted
	}
	cfg, err := s.cfg.DeepCopy()
	if err != nil {
		return err
	}

	opts := s.state.RunOptions()
	opts.ListDisks = s.diskPaths
	opts.WipeDisks = s.wipeDisks
	opts.OnInstalled = s.onInstalled

	now := s.deps.Now()
	s.automatic = automatic
	progress := &engine.Progress{}
	s.install = v1.InstallStatus{Phase: v1.InstallRunning, StartedAt: &now,
		Stages: engine.InstallStages, Stage: progress.Stage()}
	s.publishInstallLocked()

	out := engine.OutputFunc(func(line string) {
		s.events.publish(v1.Event{Type: v1.EventLog, Line: line})
		if progress.Observe(line) {
			s.mu.Lock()
			s.install.Stage = progress.Stage()
			s.install.Progress = progress.Percent()
			s.publishInstallLocked()
			s.mu.Unlock()
		}
	})
	go func() {
		s.finishInstall(s.deps.Run(out, cfg, opts))
	}()
	return nil
}

// onInstalled is called by the engine after a successful install, before
// the reboot, with a function that cancels the reboot.
func (s *Server) onInstalled(cancelReboot func()) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancel = cancelReboot
	s.install.RebootPending = true
	// cos-installer-shutdown reboots after 5 seconds.
	rebootAt := s.deps.Now().Add(rebootDelay)
	s.install.RebootAt = &rebootAt
	s.install.Progress = 100
	s.publishInstallLocked()
	return nil
}

func (s *Server) finishInstall(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.deps.Now()
	s.install.FinishedAt = &now
	s.install.RebootPending = false
	s.install.RebootAt = nil
	switch {
	case err == nil:
		s.install.Phase = v1.InstallSucceeded
		s.install.Progress = 100
	case s.install.RebootCancelled:
		// Cancelling the reboot stops the shutdown command, after a
		// successful install.
		s.install.Phase = v1.InstallSucceeded
	default:
		s.install.Phase = v1.InstallFailed
		s.install.Error = err.Error()
		logrus.Errorf("install failed: %v", err)
	}
	s.cancel = nil
	s.publishInstallLocked()
}

func (s *Server) publishInstallLocked() {
	status := s.install
	s.events.publish(v1.Event{Type: v1.EventInstall, Install: &status})
}

func (s *Server) postInstall(w http.ResponseWriter, _ *http.Request) {
	if err := s.StartInstall(false); err != nil {
		if errors.Is(err, ErrInstallStarted) {
			writeError(w, http.StatusConflict, err)
			return
		}
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.getInstall(w, nil)
}

func (s *Server) getInstall(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	status := s.install
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) getInstallEvents(w http.ResponseWriter, r *http.Request) {
	s.serveEvents(w, r, eventTypes(v1.EventLog, v1.EventInstall))
}

func (s *Server) postCancelReboot(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel == nil {
		writeError(w, http.StatusConflict, errors.New("no reboot is pending"))
		return
	}
	logrus.Info("Auto-reboot cancelled")
	s.install.RebootCancelled = true
	s.cancel()
	s.publishInstallLocked()
	writeJSON(w, http.StatusOK, s.install)
}

// diskPaths returns the paths of all disks, for the validator.
func (s *Server) diskPaths() ([]string, error) {
	all, _, err := s.deps.ListDisks()
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(all))
	for _, d := range all {
		paths = append(paths, d.Path)
	}
	return paths, nil
}

// wipeDisks returns the disks with a Harvester installation other than the
// installation and data disks, which install.wipeAllDisks wipes.
func (s *Server) wipeDisks(cfg *config.HarvesterConfig) []string {
	_, installed, err := s.deps.ListDisks()
	if err != nil {
		logrus.Errorf("failed to list disks to wipe: %v", err)
		return nil
	}
	var paths []string
	for _, d := range installed {
		if d.Path != cfg.Install.Device && d.Path != cfg.Install.DataDisk && !slices.Contains(paths, d.Path) {
			paths = append(paths, d.Path)
		}
	}
	return paths
}
