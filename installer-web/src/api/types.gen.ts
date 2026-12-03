// Code generated from pkg/installer/api/v1 by TestTypeScript. DO NOT EDIT.

export const LeaseHeader = "X-Installer-Lease"

export const ModeInstall = "install"

export const ModeDashboard = "dashboard"

export interface System {
  mode: string
  version: string
  alreadyInstalled: boolean
  installModeOnly: boolean
  automatic: boolean
  preflightWarnings?: string[]
  console: string
}

export interface LeaseRequest {
  holder: string
  token?: string
  takeover?: boolean
}

export interface Lease {
  holder: string
  token?: string
  expiresAt: string
}

export interface Remote {
  enabled: boolean
  urls?: string[]
  code?: string
  fingerprint?: string
  client?: string
  since?: string
}

export interface SignInRequest {
  code: string
}

export interface PreflightAck {
  ack: boolean
}

export interface Disk {
  path: string
  text: string
  hasHarvester: boolean
}

export const NICStateUp = "up"

export const NICStateDown = "down"

export const NICStateLowerDown = "lowerDown"

export const NICStateNotFound = "notFound"

export interface NIC {
  name: string
  hwAddr: string
  state: string
}

export interface ValidationResult {
  valid: boolean
  error?: string
}

export const InstallIdle = "idle"

export const InstallRunning = "running"

export const InstallSucceeded = "succeeded"

export const InstallFailed = "failed"

export interface InstallStatus {
  phase: string
  error?: string
  startedAt?: string
  finishedAt?: string
  rebootPending?: boolean
  rebootCancelled?: boolean
  rebootAt?: string
  stages?: string[]
  stage?: string
  progress: number
}

export const OperationApplyNetwork = "apply-network"

export const OperationCheckNTP = "check-ntp"

export const OperationVIPDHCP = "vip-dhcp"

export const OperationRunning = "running"

export const OperationSucceeded = "succeeded"

export const OperationFailed = "failed"

export interface Operation {
  id: string
  kind: string
  phase: string
  error?: string
  result?: unknown
}

export interface CheckNTPRequest {
  servers: string[]
}

export interface VIPDHCPRequest {
  interface?: string
  hwAddr?: string
}

export interface VIPDHCPResult {
  vip: string
  hwAddr: string
}

export interface Dashboard {
  managementURL: string
  hostname: string
  address: string
  clusterStatus: string
  nodeStatus: string
  updatedAt: string
}

export interface UnlockRequest {
  password: string
}

export interface UnlockResponse {
  ok: boolean
}

export const EventLog = "log"

export const EventInstall = "install"

export const EventOperation = "operation"

export const EventDashboard = "dashboard"

export const EventLease = "lease"

export interface Event {
  id: number
  type: string
  line?: string
  install?: InstallStatus
  operation?: Operation
  dashboard?: Dashboard
  lease?: Lease
}

export interface Error {
  error: string
}

export const FieldText = "text"

export const FieldPassword = "password"

export const FieldSelect = "select"

export const FieldMultiSelect = "multiselect"

export interface WizardOption {
  value: string
  text: string
  detail?: string
  description?: string
}

export interface WizardField {
  id: string
  label: string
  kind: string
  value?: string
  options?: WizardOption[]
  preview?: boolean
  section?: string
  help?: string
  placeholder?: string
  under?: string
}

export interface WizardStep {
  id: string
  name?: string
  title: string
  note?: string
  fields?: WizardField[]
  warnings?: string[]
  summary?: SummarySection[]
}

export interface SummarySection {
  title: string
  items?: SummaryItem[]
}

export interface SummaryItem {
  label: string
  value: string
}

export interface Wizard {
  steps: WizardStep[]
}

export interface WizardSubmit {
  values: Record<string, string>
  preview?: boolean
}

export interface WizardResult {
  errors?: Record<string, string>
  operation?: Operation
  next?: string
  step?: WizardStep
}

export const OperationWizardStep = "wizard-step"

export const StepInstall = "install"
