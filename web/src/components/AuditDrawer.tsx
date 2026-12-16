// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

import { useEffect } from 'react';
import type { AuditEntry } from '../types/osgiliath';

interface AuditDrawerProps {
  open: boolean;
  entries: AuditEntry[];
  onClose: () => void;
  onUndoEntry: (entry: AuditEntry) => void;
}

/** Slide-over drawer listing bounded audit events with 1-click undo. */
export function AuditDrawer({ open, entries, onClose, onUndoEntry }: AuditDrawerProps) {
  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, onClose]);

  if (!open) return null;

  return (
    <div
      className="drawer-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="Audit log"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="drawer-panel">
        <div className="pane-header">
          <h2 className="pane-title">Audit log ({entries.length})</h2>
          <button type="button" className="btn btn-sm" onClick={onClose}>
            Close
          </button>
        </div>

        <div className="case-list-scroll">
          {entries.length === 0 ? (
            <p className="pane-scroll" style={{ color: 'var(--nord4)' }}>
              No audit entries recorded yet.
            </p>
          ) : (
            entries.map((entry) => (
              <div key={entry.id} className="audit-row">
                <div className="case-row-top">
                  <div className="topbar-group">
                    <span className={`actor-tag actor-${entry.actor}`}>{entry.actor}</span>
                    <span className="mono-id">{entry.caseId}</span>
                  </div>
                  <span className="sync-text">{entry.timestamp}</span>
                </div>

                <div style={{ color: entry.undone ? 'var(--nord4)' : 'var(--nord6)' }}>
                  {entry.action}
                </div>

                {entry.reversible && !entry.undone && (
                  <div>
                    <button
                      type="button"
                      className="btn btn-sm"
                      onClick={() => onUndoEntry(entry)}
                    >
                      Undo
                    </button>
                  </div>
                )}
                {entry.undone && <span className="sync-text">Undone</span>}
              </div>
            ))
          )}
        </div>
      </div>
    </div>
  );
}
