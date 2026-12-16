// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

import { useEffect, useState } from 'react';
import type { CaseRecord, RagCitation } from '../types/osgiliath';

interface CopilotDockProps {
  record: CaseRecord | undefined;
  hiddenOnMobile: boolean;
  onApprove: (caseId: string, decision: 'approved' | 'rejected', approvalId: string) => void;
  onConfirmBooking: (caseId: string, date: string, timeSlot: string) => void;
  onInsertReply: (replyText: string) => void;
  onAnnounce: (msg: string) => void;
}

/** Right workspace pane housing AI Co-Pilot RAG citations, booking, and HITL controls. */
export function CopilotDock({
  record,
  hiddenOnMobile,
  onApprove,
  onConfirmBooking,
  onInsertReply,
  onAnnounce,
}: CopilotDockProps) {
  const [bookingDate, setBookingDate] = useState('');
  const [bookingSlot, setBookingSlot] = useState('');
  const [copiedCitationId, setCopiedCitationId] = useState<string | null>(null);

  useEffect(() => {
    setBookingDate(record?.booking?.date ?? '');
    setBookingSlot(record?.booking?.timeSlot ?? '');
  }, [record?.id, record?.booking?.date, record?.booking?.timeSlot]);

  const handleCopyCitation = async (cit: RagCitation) => {
    const text = `[${cit.sourceTitle} - ${cit.section}] ${cit.snippet}`;
    try {
      if (navigator.clipboard) {
        await navigator.clipboard.writeText(text);
      }
      setCopiedCitationId(cit.id);
      onAnnounce(`Copied citation ${cit.sourceTitle}.`);
      window.setTimeout(() => {
        setCopiedCitationId((prev) => (prev === cit.id ? null : prev));
      }, 1500);
    } catch {
      onAnnounce('Clipboard unavailable in this browser.');
    }
  };

  if (!record) {
    return (
      <aside
        className="pane pane-copilot"
        aria-label="AI Co-Pilot"
        data-mobile-hidden={hiddenOnMobile ? 'true' : 'false'}
      >
        <div className="pane-header">
          <h2 className="pane-title">AI Co-Pilot</h2>
        </div>
        <div className="pane-scroll">
          <p style={{ color: 'var(--nord4)' }}>Select a record to load grounded suggestions.</p>
        </div>
      </aside>
    );
  }

  return (
    <aside
      className="pane pane-copilot"
      aria-label="AI Co-Pilot"
      data-mobile-hidden={hiddenOnMobile ? 'true' : 'false'}
    >
      <div className="pane-header">
        <h2 className="pane-title">AI Co-Pilot</h2>
        <span className="actor-tag actor-CO_PILOT">CO_PILOT</span>
      </div>

      <div className="pane-scroll">
        <section className="copilot-section">
          <h3 className="section-heading">Human approval</h3>
          {record.pendingApproval ? (
            <div className="hitl-box">
              <div style={{ fontWeight: 600, color: 'var(--nord6)' }}>
                {record.pendingApproval.actionLabel}
              </div>
              <div style={{ fontSize: '12px', color: 'var(--nord4)' }}>
                {record.pendingApproval.summary}
              </div>
              <p className="hitl-reply">{record.pendingApproval.proposedReply}</p>
              <div className="topbar-group" style={{ flexWrap: 'wrap' }}>
                <button
                  type="button"
                  className="btn btn-sm"
                  onClick={() => onInsertReply(record.pendingApproval!.proposedReply)}
                >
                  Insert into reply
                </button>
                {record.pendingApproval.status === 'pending' && (
                  <>
                    <button
                      type="button"
                      className="btn btn-ok btn-sm"
                      onClick={() =>
                        onApprove(record.id, 'approved', record.pendingApproval!.id)
                      }
                    >
                      Approve
                    </button>
                    <button
                      type="button"
                      className="btn btn-danger btn-sm"
                      onClick={() =>
                        onApprove(record.id, 'rejected', record.pendingApproval!.id)
                      }
                    >
                      Reject
                    </button>
                  </>
                )}
              </div>
              {record.pendingApproval.status !== 'pending' && (
                <span
                  className={
                    record.pendingApproval.status === 'approved' ? 'ok-text' : 'error-text'
                  }
                >
                  Decision: {record.pendingApproval.status}.
                </span>
              )}
            </div>
          ) : (
            <p style={{ margin: 0, fontSize: '13px', color: 'var(--nord4)' }}>
              No pending AI actions require approval.
            </p>
          )}
        </section>

        <section className="copilot-section">
          <h3 className="section-heading">RAG citations ({record.citations.length})</h3>
          {record.citations.length === 0 ? (
            <p style={{ margin: 0, fontSize: '13px', color: 'var(--nord4)' }}>
              No citations attached to this record.
            </p>
          ) : (
            record.citations.map((cit) => (
              <button
                key={cit.id}
                type="button"
                className="citation-item"
                style={{ width: '100%', textAlign: 'start', cursor: 'pointer' }}
                onClick={() => handleCopyCitation(cit)}
                title="Copy citation to clipboard"
              >
                <div className="case-row-top">
                  <span className="citation-title">
                    {cit.sourceTitle} ({cit.section})
                  </span>
                  <span className="sync-text">
                    {copiedCitationId === cit.id ? 'Copied' : 'Copy'}
                  </span>
                </div>
                <p className="citation-snippet">{cit.snippet}</p>
              </button>
            ))
          )}
        </section>

        <section className="copilot-section">
          <h3 className="section-heading">Booking action</h3>
          {record.booking ? (
            <div>
              <div style={{ fontSize: '13px', fontWeight: 600, marginBottom: '6px' }}>
                {record.booking.title} ({record.booking.channel})
              </div>
              <div className="booking-grid">
                <input
                  type="date"
                  className="input"
                  value={bookingDate}
                  onChange={(e) => setBookingDate(e.target.value)}
                  aria-label="Booking date"
                />
                <input
                  type="text"
                  className="input"
                  value={bookingSlot}
                  onChange={(e) => setBookingSlot(e.target.value)}
                  aria-label="Booking time slot"
                />
              </div>
              {record.booking.confirmed ? (
                <p className="ok-text">
                  Booked for {record.booking.date} at {record.booking.timeSlot}.
                </p>
              ) : (
                <button
                  type="button"
                  className="btn btn-primary btn-sm"
                  onClick={() => onConfirmBooking(record.id, bookingDate, bookingSlot)}
                >
                  Confirm booking
                </button>
              )}
            </div>
          ) : (
            <p style={{ margin: 0, fontSize: '13px', color: 'var(--nord4)' }}>
              No booking slot proposed.
            </p>
          )}
        </section>
      </div>
    </aside>
  );
}
