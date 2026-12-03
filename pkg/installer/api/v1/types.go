// Package v1 defines the types of version 1 of the installer API, served by
// `harvester-installer serve` on a Unix socket. Requests and responses are
// JSON; event streams use Server-Sent Events whose data is an Event.
package v1

import (
	"encoding/json"
	"time"
)

// LeaseHeader carries the lease token on requests that change the session.
const LeaseHeader = "X-Installer-Lease"

// Modes of the installer.
const (
	ModeInstall   = "install"
	ModeDashboard = "dashboard"
)

// System describes the installer and what it is doing.
type System struct {
	// Mode is ModeInstall or ModeDashboard.
	Mode    string `json:"mode"`
	Version string `json:"version"`
	// AlreadyInstalled is true when Harvester is installed and only needs
	// to be configured.
	AlreadyInstalled bool `json:"alreadyInstalled"`
	// InstallModeOnly is true when only the binaries are installed.
	InstallModeOnly bool `json:"installModeOnly"`
	// Automatic is true when the install was started from the boot config.
	Automatic         bool     `json:"automatic"`
	PreflightWarnings []string `json:"preflightWarnings,omitempty"`
	// Console is the first console, for example tty1 or ttyS0.
	Console string `json:"console"`
}

// LeaseRequest asks for the controller lease, or renews it when Token is
// the current lease token.
type LeaseRequest struct {
	Holder string `json:"holder"`
	Token  string `json:"token,omitempty"`
	// Takeover takes the lease from its holder, for example to take control
	// back from a browser.
	Takeover bool `json:"takeover,omitempty"`
}

// Lease is the controller lease. Only its holder may change the session.
type Lease struct {
	Holder    string    `json:"holder"`
	Token     string    `json:"token,omitempty"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// Remote is the state of the web installer, which serves the installer to
// browsers over HTTPS. Only the local socket sees it, as it holds the
// sign-in code.
type Remote struct {
	Enabled bool `json:"enabled"`
	// URLs are where browsers reach the web installer.
	URLs []string `json:"urls,omitempty"`
	// Code signs a browser in.
	Code string `json:"code,omitempty"`
	// Fingerprint is the SHA-256 fingerprint of the self-signed
	// certificate, to compare with the one the browser shows.
	Fingerprint string `json:"fingerprint,omitempty"`
	// Client is the address of the last browser that signed in.
	Client string     `json:"client,omitempty"`
	Since  *time.Time `json:"since,omitempty"`
}

// SignInRequest signs a browser in to the web installer.
type SignInRequest struct {
	Code string `json:"code"`
}

// PreflightAck accepts or rejects the preflight warnings.
type PreflightAck struct {
	Ack bool `json:"ack"`
}

// Disk is a disk that the installer can use.
type Disk struct {
	// Path is the device path, for example /dev/sda.
	Path string `json:"path"`
	// Text is the name and size, for example "sda 500G".
	Text string `json:"text"`
	// HasHarvester is true when the disk holds a Harvester installation.
	HasHarvester bool `json:"hasHarvester"`
}

// NIC states.
const (
	NICStateUp        = "up"
	NICStateDown      = "down"
	NICStateLowerDown = "lowerDown"
	NICStateNotFound  = "notFound"
)

// NIC is a network interface that can be used for the management network.
type NIC struct {
	Name   string `json:"name"`
	HwAddr string `json:"hwAddr"`
	State  string `json:"state"`
}

// ValidationResult is the result of validating the config.
type ValidationResult struct {
	Valid bool   `json:"valid"`
	Error string `json:"error,omitempty"`
}

// Install phases.
const (
	InstallIdle      = "idle"
	InstallRunning   = "running"
	InstallSucceeded = "succeeded"
	InstallFailed    = "failed"
)

// InstallStatus is the state of the install.
type InstallStatus struct {
	Phase      string     `json:"phase"`
	Error      string     `json:"error,omitempty"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	// RebootPending is true after a successful install while the system
	// waits to reboot; the reboot can still be cancelled.
	RebootPending   bool `json:"rebootPending,omitempty"`
	RebootCancelled bool `json:"rebootCancelled,omitempty"`
	// RebootAt is when the pending reboot happens.
	RebootAt *time.Time `json:"rebootAt,omitempty"`
	// Stages are the stages of the install, in order, and Stage the
	// current one.
	Stages []string `json:"stages,omitempty"`
	Stage  string   `json:"stage,omitempty"`
	// Progress is the overall progress in percent.
	Progress int `json:"progress"`
}

// Operation kinds.
const (
	OperationApplyNetwork = "apply-network"
	OperationCheckNTP     = "check-ntp"
	OperationVIPDHCP      = "vip-dhcp"
)

// Operation phases.
const (
	OperationRunning   = "running"
	OperationSucceeded = "succeeded"
	OperationFailed    = "failed"
)

// Operation is a long-running change to the live system, started by a
// wizard step.
type Operation struct {
	ID     string          `json:"id"`
	Kind   string          `json:"kind"`
	Phase  string          `json:"phase"`
	Error  string          `json:"error,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
}

// CheckNTPRequest asks to check NTP servers.
type CheckNTPRequest struct {
	Servers []string `json:"servers"`
}

// VIPDHCPRequest asks for a VIP through DHCP. Interface defaults to the
// management interface of the config.
type VIPDHCPRequest struct {
	Interface string `json:"interface,omitempty"`
	HwAddr    string `json:"hwAddr,omitempty"`
}

// VIPDHCPResult is the result of a vip-dhcp operation.
type VIPDHCPResult struct {
	VIP    string `json:"vip"`
	HwAddr string `json:"hwAddr"`
}

// Dashboard is what the console of an installed node shows.
type Dashboard struct {
	// ManagementURL is empty while the VIP is not known.
	ManagementURL string    `json:"managementURL"`
	Hostname      string    `json:"hostname"`
	Address       string    `json:"address"`
	ClusterStatus string    `json:"clusterStatus"`
	NodeStatus    string    `json:"nodeStatus"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

// UnlockRequest asks to unlock the console shell with the admin password.
type UnlockRequest struct {
	Password string `json:"password"`
}

// UnlockResponse says whether the password was correct.
type UnlockResponse struct {
	OK bool `json:"ok"`
}

// Event types.
const (
	EventLog       = "log"
	EventInstall   = "install"
	EventOperation = "operation"
	EventDashboard = "dashboard"
	// EventLease tells who holds the lease; it never carries the token.
	EventLease = "lease"
)

// Event is an entry of an event stream. ID increases by one for each event
// of the server; a client that reconnects sends the last ID it saw in the
// Last-Event-ID header and gets the events after it.
type Event struct {
	ID        int64          `json:"id"`
	Type      string         `json:"type"`
	Line      string         `json:"line,omitempty"`
	Install   *InstallStatus `json:"install,omitempty"`
	Operation *Operation     `json:"operation,omitempty"`
	Dashboard *Dashboard     `json:"dashboard,omitempty"`
	Lease     *Lease         `json:"lease,omitempty"`
}

// Error is the body of an error response.
type Error struct {
	Error string `json:"error"`
}

// Kinds of wizard fields.
const (
	FieldText        = "text"
	FieldPassword    = "password"
	FieldSelect      = "select"
	FieldMultiSelect = "multiselect"
)

// WizardOption is a choice of a select or multiselect field.
type WizardOption struct {
	Value string `json:"value"`
	Text  string `json:"text"`
	// Detail is secondary text shown in a column next to Text, for example
	// the MAC address and state of a NIC or the model of a disk.
	Detail string `json:"detail,omitempty"`
	// Description explains the option; clients show it under the option.
	Description string `json:"description,omitempty"`
}

// WizardField is a field of a wizard step.
type WizardField struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
	// Value is the current value; a multiselect value lists the selected
	// option values separated by commas. Password values are never sent.
	Value   string         `json:"value,omitempty"`
	Options []WizardOption `json:"options,omitempty"`
	// Preview is true when changing the field can change the step, so the
	// client asks for a preview.
	Preview bool `json:"preview,omitempty"`
	// Section is a heading shown above this field, starting a group of
	// fields within the step.
	Section string `json:"section,omitempty"`
	// Help is a short hint shown while the field has the focus.
	Help string `json:"help,omitempty"`
	// Placeholder is shown in an empty text field.
	Placeholder string `json:"placeholder,omitempty"`
	// Under is the ID of a select field of the same step; the field is
	// shown under that field's chosen option, as part of it.
	Under string `json:"under,omitempty"`
}

// WizardStep is a step of the install wizard.
type WizardStep struct {
	ID string `json:"id"`
	// Name is a short name of the step, for a list of the steps.
	Name   string        `json:"name,omitempty"`
	Title  string        `json:"title"`
	Note   string        `json:"note,omitempty"`
	Fields []WizardField `json:"fields,omitempty"`
	// Warnings are problems the user should know about before going on,
	// for example from the hardware checks; clients show them as warnings.
	Warnings []string `json:"warnings,omitempty"`
	// Summary is read-only content shown before the fields, for example
	// the choices of the other steps on the confirmation step.
	Summary []SummarySection `json:"summary,omitempty"`
}

// SummarySection is a titled list of labelled values.
type SummarySection struct {
	Title string        `json:"title"`
	Items []SummaryItem `json:"items,omitempty"`
}

// SummaryItem is a labelled value of a summary section.
type SummaryItem struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// Wizard is the ordered list of steps for the current choices. It changes
// as the choices change, for example with the install mode.
type Wizard struct {
	Steps []WizardStep `json:"steps"`
}

// WizardSubmit is the values of a step, by field ID.
type WizardSubmit struct {
	Values map[string]string `json:"values"`
	// Preview returns the step as it would be with the values, without
	// checking or applying them.
	Preview bool `json:"preview,omitempty"`
}

// WizardResult is the answer to a step submit.
type WizardResult struct {
	// Errors are field errors by field ID; the key "" is an error of the
	// step.
	Errors map[string]string `json:"errors,omitempty"`
	// Operation is set when the step changes the live system in the
	// background; the step is done when the operation succeeds.
	Operation *Operation `json:"operation,omitempty"`
	// Next is the step after this one, or "" after the last step.
	Next string `json:"next,omitempty"`
	// Step is the step itself, for a preview.
	Step *WizardStep `json:"step,omitempty"`
}

// OperationWizardStep is the kind of the operation of a wizard step.
const OperationWizardStep = "wizard-step"

// StepInstall is the step after the confirmation: the install runs.
const StepInstall = "install"
