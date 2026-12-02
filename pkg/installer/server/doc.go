// Package server serves the installer API (pkg/installer/api/v1) over
// HTTP, by default on a Unix socket that only root can open. It owns the
// draft config and the session state, runs the operations that change the
// live system and the install, and streams their events. Only the holder
// of the session lease may change the session; other clients can read and
// follow events.
package server
