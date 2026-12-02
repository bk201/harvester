package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/host"
)

func (s *Server) getDisks(w http.ResponseWriter, _ *http.Request) {
	all, installed, err := s.deps.ListDisks()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	withHarvester := map[string]bool{}
	for _, d := range installed {
		withHarvester[d.Path] = true
	}
	disks := make([]v1.Disk, 0, len(all))
	for _, d := range all {
		disks = append(disks, v1.Disk{Path: d.Path, Text: d.Text, HasHarvester: withHarvester[d.Path]})
	}
	writeJSON(w, http.StatusOK, disks)
}

func (s *Server) getNICs(w http.ResponseWriter, _ *http.Request) {
	nics, err := s.deps.ListNICs()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, nics)
}

// startOperation runs fn in the background as an operation of the kind and
// publishes its state.
func (s *Server) startOperation(kind string, fn func() (any, error)) v1.Operation {
	s.mu.Lock()
	s.opSeq++
	op := &v1.Operation{ID: fmt.Sprintf("%s-%d", kind, s.opSeq), Kind: kind, Phase: v1.OperationRunning}
	s.ops[op.ID] = op
	started := *op
	s.events.publish(v1.Event{Type: v1.EventOperation, Operation: &started})
	s.mu.Unlock()

	go func() {
		result, err := fn()
		s.mu.Lock()
		defer s.mu.Unlock()
		if err != nil {
			op.Phase = v1.OperationFailed
			op.Error = err.Error()
		} else {
			op.Phase = v1.OperationSucceeded
			if result != nil {
				if data, err := json.Marshal(result); err == nil {
					op.Result = data
				}
			}
		}
		done := *op
		s.events.publish(v1.Event{Type: v1.EventOperation, Operation: &done})
	}()
	return started
}

// postApplyNetwork applies the management network of the draft config to
// the live system.
func (s *Server) postApplyNetwork(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	network := s.cfg.ManagementInterface
	// The interfaces are resolved in place; keep the draft as it is.
	network.Interfaces = slices.Clone(network.Interfaces)
	hostname := s.cfg.OS.Hostname
	ipv6 := s.cfg.Install.IsIPv6Enabled()
	s.mu.Unlock()
	op := s.startOperation(v1.OperationApplyNetwork, func() (any, error) {
		return nil, s.deps.ApplyNetwork(network, hostname, ipv6)
	})
	writeJSON(w, http.StatusAccepted, op)
}

func (s *Server) postCheckNTP(w http.ResponseWriter, r *http.Request) {
	var req v1.CheckNTPRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	op := s.startOperation(v1.OperationCheckNTP, func() (any, error) {
		return nil, s.deps.CheckNTP(req.Servers)
	})
	writeJSON(w, http.StatusAccepted, op)
}

func (s *Server) postVIPDHCP(w http.ResponseWriter, r *http.Request) {
	var req v1.VIPDHCPRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Interface == "" {
		s.mu.Lock()
		req.Interface = host.ManagementInterfaceName(s.cfg.ManagementInterface)
		s.mu.Unlock()
	}
	op := s.startOperation(v1.OperationVIPDHCP, func() (any, error) {
		vip, err := s.deps.VIPThroughDHCP(req.Interface, req.HwAddr)
		if err != nil {
			return nil, err
		}
		return v1.VIPDHCPResult{VIP: vip.IPv4Addr, HwAddr: vip.HwAddr}, nil
	})
	writeJSON(w, http.StatusAccepted, op)
}

func (s *Server) getOperation(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	op, ok := s.ops[r.PathValue("id")]
	var cp v1.Operation
	if ok {
		cp = *op
	}
	s.mu.Unlock()
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("no such operation"))
		return
	}
	writeJSON(w, http.StatusOK, cp)
}

func (s *Server) getOperationEvents(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.serveEvents(w, r, func(e v1.Event) bool {
		return e.Type == v1.EventOperation && e.Operation.ID == id
	})
}
