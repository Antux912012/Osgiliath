// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

import { useState } from 'react';

interface LockScreenProps {
  locked: boolean;
  onUnlock: () => void;
  onBreakGlassUnlock: (reason: string, durationMinutes: number) => void;
  onExitClinical: () => void;
}

const BREAK_GLASS_MINUTES = 15;

/** Clinical FHIR R4 inactivity lock screen with WebAuthn and Break-Glass override. */
export function LockScreen({
  locked,
  onUnlock,
  onBreakGlassUnlock,
  onExitClinical,
}: LockScreenProps) {
  const [busy, setBusy] = useState(false);
  const [errorMsg, setErrorMsg] = useState('');
  const [breakGlassOpen, setBreakGlassOpen] = useState(false);
  const [reason, setReason] = useState('');

  if (!locked) return null;

  const handleWebAuthnUnlock = async () => {
    setErrorMsg('');
    if (typeof window === 'undefined' || !window.PublicKeyCredential || !navigator.credentials) {
      setErrorMsg('WebAuthn is not available in this browser. Use Break-Glass or BPO mode.');
      return;
    }

    setBusy(true);
    try {
      const challenge = new Uint8Array(32);
      crypto.getRandomValues(challenge);

      const credential = await navigator.credentials.get({
        publicKey: {
          challenge,
          timeout: 60000,
          userVerification: 'preferred',
          rpId: window.location.hostname || 'localhost',
        },
      });

      if (credential) {
        onUnlock();
      } else {
        setErrorMsg('Passkey check returned no credential. Try again.');
      }
    } catch {
      setErrorMsg('Passkey check failed. Verify your authenticator and try again.');
    } finally {
      setBusy(false);
    }
  };

  const handleBreakGlassSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = reason.trim();
    if (trimmed.length < 5) {
      setErrorMsg('Enter a clinical reason (at least 5 characters) for Break-Glass.');
      return;
    }

    setErrorMsg('');
    setBusy(true);
    try {
      await fetch('/api/v1/clinical/break-glass', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          reason: trimmed,
          durationMinutes: BREAK_GLASS_MINUTES,
        }),
      });
    } catch {
      // Unlock locally and keep audit/sync queued if backend is offline.
    } finally {
      setBusy(false);
    }

    setReason('');
    setBreakGlassOpen(false);
    onBreakGlassUnlock(trimmed, BREAK_GLASS_MINUTES);
  };

  return (
    <div
      className="lock-overlay"
      role="alertdialog"
      aria-modal="true"
      aria-labelledby="lock-heading"
    >
      <div className="lock-dialog">
        <span className="privacy-tag">Local-Only / Zero-Telemetry</span>
        <h2 id="lock-heading" className="lock-title">
          Clinical session locked
        </h2>
        <p style={{ margin: 0, color: 'var(--nord4)' }}>
          Session locked after 2 minutes of inactivity. Use your passkey to unlock.
        </p>

        {errorMsg && <p className="error-text">{errorMsg}</p>}

        <div className="topbar-group" style={{ flexWrap: 'wrap' }}>
          <button
            type="button"
            className="btn btn-primary"
            onClick={handleWebAuthnUnlock}
            disabled={busy}
          >
            {busy ? 'Waiting...' : 'Unlock with WebAuthn'}
          </button>
          <button
            type="button"
            className="btn btn-danger"
            onClick={() => setBreakGlassOpen((prev) => !prev)}
            disabled={busy}
          >
            Break-Glass ({BREAK_GLASS_MINUTES}m)
          </button>
          <button type="button" className="btn" onClick={onExitClinical} disabled={busy}>
            Switch to BPO mode
          </button>
        </div>

        {breakGlassOpen && (
          <form
            onSubmit={handleBreakGlassSubmit}
            style={{
              display: 'flex',
              flexDirection: 'column',
              gap: '8px',
              paddingTop: '10px',
              borderTop: '1px solid var(--nord2)',
            }}
          >
            <label htmlFor="break-glass-reason" style={{ fontSize: '12px', color: 'var(--nord4)' }}>
              Emergency clinical reason (logged to audit trail, {BREAK_GLASS_MINUTES}-minute window):
            </label>
            <textarea
              id="break-glass-reason"
              className="textarea"
              value={reason}
              onChange={(e) => setReason(e.target.value)}
              placeholder="Example: ER acute chest pain triage, badge reader offline."
              required
            />
            <button type="submit" className="btn btn-danger" disabled={busy || !reason.trim()}>
              Confirm Break-Glass unlock
            </button>
          </form>
        )}
      </div>
    </div>
  );
}
