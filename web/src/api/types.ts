// SPDX-License-Identifier: AGPL-3.0-only
// Types of the DisplayLab REST API and event stream (internal/api,
// internal/model, internal/measurement, internal/reference).

export interface XYZ {
  X: number;
  Y: number;
  Z: number;
}

export interface XY {
  X: number;
  Y: number;
}

export type Role = "admin" | "device";
export type Transport = "loopback" | "lan-https" | "lan-http-insecure";

export interface Me {
  role: Role;
  name: string;
  csrfToken: string;
  transport: Transport;
  insecure: boolean;
}

export type SessionState = "created" | "running" | "paused" | "completed" | "aborted" | "failed";

export const terminalStates: readonly SessionState[] = ["completed", "aborted", "failed"];

export interface PlanStep {
  index: number;
  role: "step" | "drift_check";
  level: number;
}

export interface Plan {
  kind: string;
  points: number;
  windowPercent: number;
  bitDepth: number;
  steps: PlanStep[];
  analysis: { observer: string; whitePoint: string; standard: string };
}

export interface SessionContext {
  simulated: boolean;
  signalPath: string;
  meter: { kind: string; model: string; simulated: boolean; lowSignalY: number };
  generator: { kind: string; model: string; simulated: boolean; signalPath: string };
  simulator?: { profile: string; seed: number };
  software: string;
  createdBy: string;
}

export interface Session {
  id: string;
  name: string;
  kind: string;
  simulated: boolean;
  state: SessionState;
  stateReason: string;
  plan: Plan;
  context: SessionContext;
  createdAt: string;
  updatedAt: string;
}

export interface Transition {
  at: string;
  /** Empty for the first transition (the session's creation). */
  from: SessionState | "";
  to: SessionState;
  reason: string;
}

export interface Flags {
  unstable: boolean;
  lowSignal: boolean;
  noisy: boolean;
}

export interface Measurement {
  id: number;
  sessionId: string;
  stepIndex: number;
  role: "step" | "drift_check";
  pattern: { id: number; rgb: [number, number, number]; bitDepth: number; code: [number, number, number] };
  simulated: boolean;
  xyz: XYZ;
  stdDev: XYZ;
  n: number;
  flags: Flags;
  stabilization: { duration: string; readings: number; timedOut: boolean; ackAttempts: number; stepAttempt: number };
  startedAt: string;
  completedAt: string;
}

export interface StepResult {
  level: number;
  measuredY: number;
  targetY: number;
  luminanceErrorPct: number | null;
  deltaE2000: number;
  lowSignal: boolean;
  xy: XY | null;
  deltaUVPrime: number | null;
  cct: number | null;
  duv: number | null;
  cctInRange: boolean;
  rgbBalancePct: [number, number, number] | null;
  pointGamma: number | null;
}

export interface GrayscaleResult {
  engine: string;
  algorithmVersion: string;
  params: { observer: string; whitePoint: string; standard: string };
  whiteY: number;
  blackY: number;
  lowSignalY: number;
  steps: StepResult[];
  summary: {
    averageDeltaE2000: number;
    maxDeltaE2000: number;
    maxDeltaUVPrime: number | null;
    averageGamma: number | null;
  };
}

export interface DriftReport {
  initialY: number;
  finalY: number;
  deltaYPct: number;
  deltaUVPrime: number | null;
  elapsedSeconds: number;
}

export interface Report {
  sessionId: string;
  simulated: boolean;
  complete: boolean;
  reference: GrayscaleResult | null;
  drift: DriftReport | null;
  notes: string[];
}

export interface SessionDetail {
  session: Session;
  measurements: Measurement[];
  transitions: Transition[];
  report: Report;
  active: boolean;
  simulator: { patternId: number; idle: boolean; meterConnected: boolean; readings: number } | null;
  /** Current step and latest reading while the session runs. */
  live: { sessionId: string; step: StepEvent | null; reading: ReadingEvent | null } | null;
}

export type LANMode = "https-local-ca" | "https-cert" | "http-insecure";

export interface LANStatus {
  enabled: boolean;
  mode?: LANMode;
  address?: string;
  port?: number;
  url?: string;
  insecure: boolean;
  hostnames?: string[];
  caFingerprint?: string;
  caDownloadUrl?: string;
  enabledAt?: string;
  idleTimeout?: string;
  lastActivity?: string;
  connectedClients: number;
  disabledReason?: string;
  candidates?: string[];
}

export interface LANRequest {
  enabled: boolean;
  mode: LANMode;
  address: string;
  port: number;
  certFile?: string;
  keyFile?: string;
  hostname?: string;
  acknowledgeInsecure: boolean;
  idleTimeout: string;
}

export interface Status {
  version: string;
  time: string;
  activeSessionId: string;
  simulatorProfiles: string[];
  hardwareSupported: boolean;
  epoch: string;
  seq: number;
  lan?: LANStatus;
}

export interface Pairing {
  url: string;
  expiresAt: string;
  qrSvg: string;
  insecure: boolean;
  caUrl?: string;
  caQrSvg?: string;
  caFingerprint?: string;
}

export interface Device {
  id: string;
  name: string;
  createdAt: string;
  lastSeenAt: string | null;
  revokedAt: string | null;
}

export interface GrayscaleRequest {
  name: string;
  points: 10 | 20;
  windowPercent: number;
  bitDepth: number;
  simulator: { profile: string; seed: number };
  start: boolean;
}

// Event payloads (internal/measurement/engine.go).

export interface SessionEvent {
  id: string;
  name: string;
  state: SessionState;
  stateReason: string;
  simulated: boolean;
  updatedAt: string;
}

export interface StepEvent {
  sessionId: string;
  stepIndex: number;
  steps: number;
  role: "step" | "drift_check";
  level: number;
  patternId: number;
  /** Repetitions of the step so far, from 0. */
  attempt: number;
  simulated: boolean;
}

export interface ReadingEvent {
  sessionId: string;
  stepIndex: number;
  level: number;
  patternId: number;
  phase: "stabilize" | "final";
  seq: number;
  xyz: XYZ;
  xy: XY | null;
  deltaUVPrime: number | null;
  rgbBalancePct: [number, number, number] | null;
  simulated: boolean;
  end: string;
}

export interface WarningEvent {
  sessionId: string;
  stepIndex: number;
  message: string;
}

export interface BusEvent {
  seq: number;
  time: string;
  type: string;
  data: unknown;
}

export interface WSMessage {
  type: "hello" | "event" | "keepalive";
  epoch?: string;
  seq: number;
  resync: boolean;
  event?: BusEvent;
}

export interface APIErrorBody {
  error: { code: string; message: string };
}
