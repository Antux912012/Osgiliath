// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

import { useEffect, useState } from 'react';
import { CANNED_MACROS } from '../data/seedData';
import type {
  CannedMacro,
  CasePresence,
  CaseRecord,
  CaseStatus,
  NoteKind,
  TextDirection,
} from '../types/osgiliath';

interface CaseDetailProps {
  record: CaseRecord | undefined;
  dir: TextDirection;
  hiddenOnMobile: boolean;
  draftReply: string;
  onDraftReplyChange: (text: string) => void;
  onAddNote: (caseId: string, text: string, noteKind: NoteKind) => void;
  onStatusChange: (caseId: string, status: CaseStatus) => void;
  onUndoEvent: (caseId: string, eventId: string) => void;
  onAnnounce: (msg: string) => void;
}

function formatCurrencyCents(cents: number): string {
  return `$${Math.round(cents / 100).toLocaleString('en-US')}`;
}

/** Center workspace pane showing case or patient details and timeline. */
export function CaseDetail({
  record,
  dir,
  hiddenOnMobile,
  draftReply,
  onDraftReplyChange,
  onAddNote,
  onStatusChange,
  onUndoEvent,
  onAnnounce,
}: CaseDetailProps) {
  const [noteKind, setNoteKind] = useState<NoteKind>('reply');
  const [macroOpen, setMacroOpen] = useState(false);
  const [qbrBusy, setQbrBusy] = useState(false);
  const [presenceList, setPresenceList] = useState<CasePresence[]>([]);
  const [travelBusy, setTravelBusy] = useState(false);
  const [eu261Result, setEu261Result] = useState<string | null>(null);

  useEffect(() => {
    setMacroOpen(draftReply.startsWith('/'));
  }, [draftReply]);

  useEffect(() => {
    if (!record) {
      setPresenceList([]);
      return;
    }
    setPresenceList(record.activeAgents ?? []);
    setEu261Result(null);

    let active = true;
    (async () => {
      try {
        const res = await fetch(`/api/v1/cases/${encodeURIComponent(record.id)}/presence`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ agentId: 'AGT-SELF', agentName: 'Current Operator' }),
        });
        if (!active || !res.ok) return;
        const data = (await res.json()) as { viewers?: CasePresence[] };
        if (Array.isArray(data.viewers)) {
          setPresenceList(data.viewers.filter((v) => v.agentId !== 'AGT-SELF'));
        }
      } catch {
        // Keep seed/local presence when offline.
      }
    })();
    return () => {
      active = false;
    };
  }, [record?.id]);

  if (!record) {
    return (
      <main
        className="pane pane-detail"
        data-mobile-hidden={hiddenOnMobile ? 'true' : 'false'}
      >
        <div className="pane-scroll">
          <p style={{ color: 'var(--nord4)' }}>Select a record from the list to inspect details.</p>
        </div>
      </main>
    );
  }

  const handleEvaluateDisruption = async () => {
    if (!record.pnr) return;
    setTravelBusy(true);
    try {
      const res = await fetch('/api/v1/disruptions/evaluate', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'If-Match': `"${record.version}"`,
        },
        body: JSON.stringify({
          caseId: record.id,
          version: record.version,
          locator: record.pnr.locator,
        }),
      });
      if (res.ok) {
        const data = (await res.json()) as { summary?: string; compensationEur?: number };
        const msg =
          data.summary ??
          `EU261 verified: ${data.compensationEur ?? record.pnr.eu261CompensationEur ?? 0} EUR eligible.`;
        setEu261Result(msg);
        onAnnounce(msg);
        return;
      }
      setEu261Result(
        `Evaluated locally: ${record.pnr.eu261Eligible ? `${record.pnr.eu261CompensationEur ?? 600} EUR eligible` : 'Not eligible'}.`
      );
    } catch {
      const msg = record.pnr.eu261Eligible
        ? `Offline check: EU261 eligible (${record.pnr.eu261CompensationEur ?? 600} EUR).`
        : 'Offline check: Not eligible under EU261.';
      setEu261Result(msg);
      onAnnounce(msg);
    } finally {
      setTravelBusy(false);
    }
  };

  const handleRebookSegment = async () => {
    if (!record.pnr) return;
    setTravelBusy(true);
    try {
      const res = await fetch(`/api/v1/pnr/${encodeURIComponent(record.pnr.locator)}/rebook`, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'If-Match': `"${record.version}"`,
        },
        body: JSON.stringify({
          caseId: record.id,
          version: record.version,
          locator: record.pnr.locator,
        }),
      });
      if (res.ok) {
        onAddNote(
          record.id,
          `Rebooked PNR ${record.pnr.locator} via ${record.pnr.gdsProvider} GDS.`,
          'internal'
        );
        onAnnounce(`Rebooked PNR ${record.pnr.locator}.`);
        return;
      }
      onAddNote(
        record.id,
        `Queued rebook for PNR ${record.pnr.locator} (HTTP ${res.status}).`,
        'internal'
      );
    } catch {
      onAddNote(
        record.id,
        `Logged offline rebook request for PNR ${record.pnr.locator}.`,
        'internal'
      );
      onAnnounce(`Logged offline rebook for PNR ${record.pnr.locator}.`);
    } finally {
      setTravelBusy(false);
    }
  };

  const title = dir === 'rtl' ? record.subjectAr : record.subject;
  const counterpart = dir === 'rtl' ? record.counterpartNameAr : record.counterpartName;

  const matchingMacros = draftReply.startsWith('/')
    ? CANNED_MACROS.filter((m) =>
        m.trigger.toLowerCase().startsWith(draftReply.trim().toLowerCase())
      )
    : CANNED_MACROS;

  const submitNote = () => {
    const trimmed = draftReply.trim();
    if (!trimmed) return;
    onAddNote(record.id, trimmed, noteKind);
    onDraftReplyChange('');
    setMacroOpen(false);
  };

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    submitNote();
  };

  const handleKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
      e.preventDefault();
      submitNote();
    } else if (e.key === 'Escape' && macroOpen) {
      e.stopPropagation();
      setMacroOpen(false);
    }
  };

  const handleSelectMacro = (macro: CannedMacro) => {
    onDraftReplyChange(macro.body);
    setMacroOpen(false);
    onAnnounce(`Inserted macro: ${macro.label}.`);
  };

  const handleExportQbr = async () => {
    if (!record.account) return;
    setQbrBusy(true);
    try {
      const res = await fetch('/api/v1/compliance/qbr', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          accountId: record.account.accountId,
          caseId: record.id,
        }),
      });
      if (res.ok) {
        onAnnounce(`Exported QBR for ${record.account.orgName}.`);
        return;
      }
      onAnnounce(`QBR export returned HTTP ${res.status}. Downloaded local summary.`);
    } catch {
      onAnnounce(`Backend offline. Downloaded local QBR summary for ${record.account.orgName}.`);
    } finally {
      setQbrBusy(false);
    }

    const summary = [
      `# QBR Summary — ${record.account.orgName}`,
      `- Account ID: ${record.account.accountId}`,
      `- Brand: ${record.brand}`,
      `- ARR: ${formatCurrencyCents(record.account.arrCents)}`,
      `- MRR: ${formatCurrencyCents(record.account.mrrCents)}`,
      `- Health Score: ${record.account.healthScore}/100`,
      `- Renewal Date: ${record.account.renewalDate}`,
      `- Active Case: ${record.id} (${record.status})`,
    ].join('\n');

    const blob = new Blob([summary], { type: 'text/markdown;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = url;
    link.download = `qbr-${record.account.accountId}.md`;
    link.click();
    URL.revokeObjectURL(url);
  };

  return (
    <main
      className="pane pane-detail"
      data-mobile-hidden={hiddenOnMobile ? 'true' : 'false'}
    >
      <div className="detail-header">
        <div className="case-row-top">
          <span className="mono-id">
            {record.id} · {record.brand} · {record.queueOrDept}
          </span>
          <div className="topbar-group">
            <span className={`sla-${record.slaState}`}>SLA {record.slaRemaining}</span>
            <select
              className="select select-compact"
              value={record.status}
              onChange={(e) => onStatusChange(record.id, e.target.value as CaseStatus)}
              aria-label="Case status"
            >
              <option value="open">Open</option>
              <option value="pending">Pending</option>
              <option value="pending_customer">Pending customer</option>
              <option value="resolved">Resolved</option>
            </select>
          </div>
        </div>
        <h1 className="detail-title">{title}</h1>
        <div className="detail-meta-row">
          <span>
            {counterpart} ({record.counterpartId})
          </span>
          <span>
            Status: {record.status} · v{record.version}
          </span>
        </div>

        {presenceList.length > 0 && (
          <div className="presence-banner" role="status" aria-live="polite">
            <span className="presence-dot" />
            <span>
              Collision guard: {presenceList.map((p) => p.agentName).join(', ')} also viewing (v
              {record.version}).
            </span>
          </div>
        )}

        {record.account && (
          <div className="account-strip" aria-label="Account summary">
            <div className="account-metrics">
              <span style={{ fontWeight: 600, color: 'var(--nord6)' }}>
                {record.account.orgName}
              </span>
              <span className="fhir-val">
                ARR {formatCurrencyCents(record.account.arrCents)}
              </span>
              <span className="fhir-val">
                MRR {formatCurrencyCents(record.account.mrrCents)}
              </span>
              <span className="fhir-val">Health {record.account.healthScore}</span>
              <span className="fhir-val">Renewal {record.account.renewalDate}</span>
            </div>
            <button
              type="button"
              className="btn btn-sm"
              onClick={handleExportQbr}
              disabled={qbrBusy}
            >
              {qbrBusy ? 'Exporting...' : 'Export QBR'}
            </button>
          </div>
        )}

        {record.mode === 'clinical' &&
          (record.fhir?.allergies?.length || record.fhir?.criticalValue) && (
            <div
              className="clinical-alert-strip"
              role="alert"
              aria-label="Clinical allergy and critical value alert"
            >
              {record.fhir?.allergies?.length ? (
                <div>
                  <span className="clinical-alert-label">ALLERGY</span>
                  <span>{record.fhir.allergies}</span>
                </div>
              ) : null}
              {record.fhir?.criticalValue ? (
                <div>
                  <span className="clinical-alert-label">CRITICAL VALUE</span>
                  <span className="fhir-val">{record.fhir.criticalValue}</span>
                </div>
              ) : null}
            </div>
          )}

        {record.fhir && (
          <div className="fhir-strip" aria-label="FHIR R4 clinical summary">
            <div>
              <span className="fhir-label">Resource</span>
              <span className="fhir-val">{record.fhir.resourceType}</span>
            </div>
            <div>
              <span className="fhir-label">Encounter</span>
              <span className="fhir-val">{record.fhir.encounterStatus}</span>
            </div>
            <div>
              <span className="fhir-label">Condition</span>
              <span className="fhir-val">{record.fhir.conditionCode}</span>
            </div>
            <div>
              <span className="fhir-label">Allergies</span>
              <span className="fhir-val">{record.fhir.allergies}</span>
            </div>
          </div>
        )}

        {record.mode === 'travel' && record.pnr && (
          <div className="pnr-panel" aria-label="PNR and EU261 disruption">
            <div className="fhir-strip" style={{ marginTop: 0 }}>
              <div>
                <span className="fhir-label">PNR Locator</span>
                <span className="fhir-val">{record.pnr.locator}</span>
              </div>
              <div>
                <span className="fhir-label">GDS</span>
                <span className="fhir-val">{record.pnr.gdsProvider}</span>
              </div>
              <div>
                <span className="fhir-label">Ticket</span>
                <span className="fhir-val">{record.pnr.ticketNumber}</span>
              </div>
              <div>
                <span className="fhir-label">EU261</span>
                <span className="fhir-val">
                  {record.pnr.eu261Eligible
                    ? `Eligible (€${record.pnr.eu261CompensationEur ?? 600})`
                    : 'Not eligible'}
                </span>
              </div>
            </div>

            <div className="pnr-segments">
              {record.pnr.segments.map((seg) => (
                <div key={`${seg.flightNumber}-${seg.departureUtc}`} className="pnr-seg-row">
                  <span className="mono-id">{seg.flightNumber}</span>
                  <span>
                    {seg.origin} → {seg.destination}
                  </span>
                  <span className="sync-text">{seg.departureUtc}</span>
                  <span className="sync-text">{seg.cabin}</span>
                  <span
                    className={
                      seg.status === 'cancelled' || seg.status === 'delayed'
                        ? 'error-text'
                        : 'ok-text'
                    }
                  >
                    {seg.status}
                  </span>
                </div>
              ))}
            </div>

            <div className="eu261-card">
              <div>
                <strong style={{ color: 'var(--nord6)', fontSize: '12px' }}>
                  Disruption & EU261 ({record.pnr.disruptionCode ?? 'IROPS'})
                </strong>
                {eu261Result && <p className="ok-text">{eu261Result}</p>}
              </div>
              <div className="topbar-group">
                <button
                  type="button"
                  className="btn btn-sm"
                  disabled={travelBusy}
                  onClick={handleEvaluateDisruption}
                >
                  Evaluate EU261
                </button>
                <button
                  type="button"
                  className="btn btn-sm btn-primary"
                  disabled={travelBusy}
                  onClick={handleRebookSegment}
                >
                  Rebook Segment
                </button>
              </div>
            </div>
          </div>
        )}
      </div>

      <div className="pane-scroll">
        <div className="timeline-list" aria-label="Case timeline">
          {record.timeline.map((evt) => (
            <article
              key={evt.id}
              className={`timeline-item ${evt.undone ? 'is-undone' : ''}`}
            >
              <div className="timeline-head">
                <div className="topbar-group">
                  <span className={`actor-tag actor-${evt.actor}`}>{evt.actor}</span>
                  {evt.noteKind && (
                    <span className="note-kind-tag">[{evt.noteKind}]</span>
                  )}
                  <span className="sync-text">{evt.timestamp}</span>
                </div>
                {evt.reversible && !evt.undone && (
                  <button
                    type="button"
                    className="btn btn-sm"
                    onClick={() => onUndoEvent(record.id, evt.id)}
                  >
                    Undo
                  </button>
                )}
                {evt.undone && <span className="sync-text">Undone</span>}
              </div>
              <p className="timeline-summary">{evt.summary}</p>
              <p className="timeline-detail">{evt.detail}</p>
            </article>
          ))}
        </div>
      </div>

      <form className="composer" onSubmit={handleSubmit}>
        <div className="composer-actions">
          <div className="segmented" role="group" aria-label="Note type">
            {(
              [
                { value: 'reply', label: 'Customer Reply' },
                { value: 'internal', label: 'Internal Note' },
                { value: 'handoff', label: 'Shift Handoff' },
                { value: 'side_conversation', label: 'Side Conversation' },
              ] as const
            ).map((opt) => (
              <button
                key={opt.value}
                type="button"
                className="seg-btn"
                aria-pressed={noteKind === opt.value}
                onClick={() => setNoteKind(opt.value)}
              >
                {opt.label}
              </button>
            ))}
          </div>

          <button
            type="button"
            className="btn btn-sm"
            onClick={() => setMacroOpen((open) => !open)}
          >
            / Macros
          </button>
        </div>

        <div className="composer-wrap">
          {macroOpen && matchingMacros.length > 0 && (
            <div className="macro-menu" role="menu" aria-label="Canned macros">
              {matchingMacros.map((macro) => (
                <button
                  key={macro.id}
                  type="button"
                  role="menuitem"
                  className="macro-item"
                  onClick={() => handleSelectMacro(macro)}
                >
                  <span className="mono-id">
                    {macro.trigger} — {macro.label}
                  </span>
                  <span style={{ fontSize: '12px', color: 'var(--nord4)' }}>
                    {macro.body}
                  </span>
                </button>
              ))}
            </div>
          )}

          <textarea
            className="textarea"
            value={draftReply}
            onChange={(e) => onDraftReplyChange(e.target.value)}
            onKeyDown={handleKeyDown}
            placeholder="Write a reply, type / for macros, or press Cmd/Ctrl+Enter to save..."
            aria-label="Operator note"
          />
        </div>

        <div className="composer-actions">
          <span className="sync-text">Actor: HUMAN · Cmd/Ctrl+Enter to save</span>
          <button type="submit" className="btn btn-primary" disabled={!draftReply.trim()}>
            Save{' '}
            {noteKind === 'reply'
              ? 'reply'
              : noteKind === 'handoff'
                ? 'handoff'
                : noteKind === 'side_conversation'
                  ? 'side conversation'
                  : 'note'}
          </button>
        </div>
      </form>
    </main>
  );
}
