// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

/** Operational domain mode for the workspace. */
export type AppMode = 'bpo' | 'sales' | 'clinical' | 'travel';

/** Primary view in the application shell. */
export type AppView = 'workspace' | 'campaigns' | 'infrastructure';

/** Language direction supported by the UI. */
export type TextDirection = 'ltr' | 'rtl';

/** Actor responsible for a timeline event or audit entry. */
export type ActorType = 'HUMAN' | 'AI_BOT' | 'CO_PILOT';

/** Case or patient encounter workflow status. */
export type CaseStatus = 'open' | 'pending' | 'pending_customer' | 'resolved';

/** List filter preset including status and account risk/renewal cohorts. */
export type CaseListFilter =
  | 'all'
  | 'open'
  | 'pending_customer'
  | 'at_risk'
  | 'renewal_30d';

/** Composer note classification. */
export type NoteKind = 'reply' | 'internal' | 'handoff' | 'side_conversation';

/** SLA health state for BPO or clinical triage. */
export type SlaState = 'ok' | 'paused' | 'breach';

/** Enterprise account metadata attached to BPO/clinical organizations. */
export interface AccountMeta {
  accountId: string;
  orgName: string;
  arrCents: number;
  mrrCents: number;
  renewalDate: string;
  healthScore: number;
}

/** Grounded RAG source citation for AI Co-Pilot suggestions. */
export interface RagCitation {
  id: string;
  sourceTitle: string;
  section: string;
  snippet: string;
}

/** Human-in-the-loop (HITL) action awaiting operator approval. */
export interface PendingApproval {
  id: string;
  actionLabel: string;
  summary: string;
  proposedReply: string;
  status: 'pending' | 'approved' | 'rejected';
}

/** Structured booking or callback slot proposed by AI Co-Pilot. */
export interface BookingProposal {
  id: string;
  title: string;
  date: string;
  timeSlot: string;
  channel: string;
  confirmed: boolean;
}

/** Snapshot of prior record state so 1-click undo can revert mutations. */
export interface UndoSnapshot {
  previousStatus?: CaseStatus;
  previousApprovalStatus?: 'pending' | 'approved' | 'rejected';
  previousBookingConfirmed?: boolean;
}

/** Chronological event inside a case or patient record. */
export interface TimelineEvent {
  id: string;
  timestamp: string;
  actor: ActorType;
  noteKind?: NoteKind;
  summary: string;
  detail: string;
  reversible: boolean;
  undone?: boolean;
  undoSnapshot?: UndoSnapshot;
}

/** Minimal FHIR R4 clinical metadata attached in clinical mode. */
export interface FhirSummary {
  resourceType: 'Patient' | 'Encounter';
  mrn: string;
  encounterStatus: string;
  conditionCode: string;
  allergies: string;
  criticalValue?: string;
}

/** Flight segment inside a GDS Passenger Name Record (PNR). */
export interface PnrSegment {
  flightNumber: string;
  origin: string;
  destination: string;
  departureUtc: string;
  arrivalUtc: string;
  cabin: string;
  status: 'confirmed' | 'delayed' | 'cancelled' | 'rebooked';
}

/** Travel GDS PNR summary and EU261 disruption metadata. */
export interface PnrSummary {
  locator: string;
  gdsProvider: 'Amadeus' | 'Sabre' | 'Travelport' | 'NDC';
  passengerName: string;
  ticketNumber: string;
  disruptionCode?: string;
  eu261Eligible: boolean;
  eu261CompensationEur?: number;
  segments: PnrSegment[];
}

/** Active agent viewing or editing a case record. */
export interface CasePresence {
  agentId: string;
  agentName: string;
  since: string;
}

/** Unified BPO case, Travel PNR, or Clinical FHIR R4 patient record. */
export interface CaseRecord {
  id: string;
  version: number;
  mode: AppMode;
  brand: string;
  subject: string;
  subjectAr: string;
  counterpartName: string;
  counterpartNameAr: string;
  counterpartId: string;
  status: CaseStatus;
  slaState: SlaState;
  slaRemaining: string;
  queueOrDept: string;
  account?: AccountMeta;
  fhir?: FhirSummary;
  pnr?: PnrSummary;
  activeAgents?: CasePresence[];
  lastActor: ActorType;
  updatedAt: string;
  timeline: TimelineEvent[];
  citations: RagCitation[];
  pendingApproval?: PendingApproval;
  booking?: BookingProposal;
}

/** Bounded audit log entry with optional 1-click undo. */
export interface AuditEntry {
  id: string;
  timestamp: string;
  actor: ActorType;
  action: string;
  caseId: string;
  eventId?: string;
  reversible: boolean;
  undone: boolean;
}

/** Supported database engines in the universal connector tester. */
export type DbEngine =
  | 'PostgreSQL'
  | 'MySQL'
  | 'SQLite'
  | 'DuckDB'
  | 'ClickHouse'
  | 'MSSQL'
  | 'Oracle'
  | 'CockroachDB';

/** Result of a database connection test. */
export interface DbTestResult {
  engine: DbEngine;
  status: 'idle' | 'testing' | 'ok' | 'error';
  latencyMs: number | null;
  message: string;
}

/** Bounded Redis cache status snapshot. */
export interface RedisStatus {
  connected: boolean;
  usedMemoryMb: number;
  maxMemoryMb: number;
  hitRatePct: number;
  keyCount: number;
  lastChecked: string;
}

/** AI inference harness discovered on local or cloud endpoints. */
export type AiHarnessKind =
  | 'Ollama'
  | 'vLLM'
  | 'llama.cpp'
  | 'LocalAI'
  | 'LM Studio'
  | 'Cloud SSO';

/** Discovered AI harness state. */
export interface AiHarness {
  id: string;
  name: AiHarnessKind;
  endpoint: string;
  status: 'online' | 'offline' | 'unconfigured';
  models: string[];
  activeModel: string;
}

/** Multi-brand SLA scorecard row from `/api/v1/pipeline/scorecard`. */
export interface BrandScorecardRow {
  brand: string;
  openCases: number;
  slaCompliancePct: number;
  medianFirstResponseMin: number;
  breaches: number;
}

/** QA, CSAT, and First Contact Resolution row from `/api/v1/qa/metrics`. */
export interface QaMetricRow {
  brand: string;
  qaScorePct: number;
  csatPct: number;
  fcrPct: number;
  auditedSamples: number;
}

/** Queued offline mutation awaiting network sync. */
export interface SyncMutation {
  id: string;
  kind: 'note' | 'approval' | 'booking' | 'undo' | 'status';
  caseId: string;
  payload: Record<string, unknown>;
  createdAt: string;
  retries: number;
  lastError?: string;
}

/** Canned macro template triggered by `/` in the composer. */
export interface CannedMacro {
  id: string;
  trigger: string;
  label: string;
  body: string;
}

/** Industry feature flag keys controlled in the Admin Control Panel. */
export type FeatureFlagKey =
  | 'clinical_fhir'
  | 'travel_gds'
  | 'marketing_campaigns'
  | 'live_chat_channels'
  | 'pharma_gdp'
  | 'smb_sales'
  | 'telephony_sip'
  | 'ai_autonomous_ops';

/** Tenant-wide industry feature flag map. */
export type FeatureFlags = Record<FeatureFlagKey, boolean>;

/** Lifecycle status for an outbound marketing campaign. */
export type CampaignStatus = 'draft' | 'active' | 'paused' | 'completed';

/** Marketing campaign record with delivery and conversion stats. */
export interface CampaignRecord {
  id: string;
  name: string;
  channel: 'email' | 'whatsapp' | 'viber' | 'telegram' | 'wechat' | 'sms';
  status: CampaignStatus;
  audienceSize: number;
  sentCount: number;
  openRatePct: number;
  conversionRatePct: number;
  updatedAt: string;
}

/** Supported omnichannel live chat messengers. */
export type LiveChatChannel = 'whatsapp' | 'viber' | 'telegram' | 'wechat';

/** Live chat message exchanged with a customer on an external messenger. */
export interface LiveChatMessage {
  id: string;
  sessionId: string;
  channel: LiveChatChannel;
  customerName: string;
  customerHandle: string;
  text: string;
  timestamp: string;
  direction: 'inbound' | 'outbound';
  linkedCaseId?: string;
}
