// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

import { useState } from 'react';
import type { FeatureFlagKey, FeatureFlags } from '../types/osgiliath';

interface AdminPanelModalProps {
  open: boolean;
  flags: FeatureFlags;
  onUpdateFlags: (next: FeatureFlags) => void;
  onClose: () => void;
  onAnnounce: (msg: string) => void;
}

const FLAG_META: { key: FeatureFlagKey; label: string; description: string }[] = [
  {
    key: 'clinical_fhir',
    label: 'Clinical FHIR R4',
    description: 'Enable clinical encounters, allergy alerts, and session lock.',
  },
  {
    key: 'travel_gds',
    label: 'Travel GDS & EU261',
    description: 'Enable PNR segment view, rebooking, and EU261 disruption checks.',
  },
  {
    key: 'marketing_campaigns',
    label: 'Marketing Campaigns',
    description: 'Enable outbound campaign builder and delivery metrics.',
  },
  {
    key: 'live_chat_channels',
    label: 'Omnichannel Live Chat',
    description: 'Enable WhatsApp, Viber, Telegram, and WeChat messaging.',
  },
  {
    key: 'pharma_gdp',
    label: 'Pharma GDP Compliance',
    description: 'Enable cold-chain and Good Distribution Practice controls.',
  },
  {
    key: 'smb_sales',
    label: 'SMB Sales Pipeline',
    description: 'Enable deal workspace, quotes, and renewal cohorts.',
  },
  {
    key: 'telephony_sip',
    label: 'Telephony WebRTC / SIP',
    description: 'Enable voice gateway controls and auto-catch queues.',
  },
  {
    key: 'ai_autonomous_ops',
    label: 'AI Autonomous Operations',
    description: 'Enable AI Co-Pilot CRM actions and HITL workflows.',
  },
];

/** Admin Control Panel modal for separate admin login and industry feature flags. */
export function AdminPanelModal({
  open,
  flags,
  onUpdateFlags,
  onClose,
  onAnnounce,
}: AdminPanelModalProps) {
  const [adminToken, setAdminToken] = useState<string | null>(null);
  const [email, setEmail] = useState('admin@osgiliath.local');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [statusMsg, setStatusMsg] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  if (!open) return null;

  const handleLogin = async (e: React.FormEvent) => {
    e.preventDefault();
    setErrorMsg(null);
    setStatusMsg(null);

    if (!email.trim() || !password.trim()) {
      setErrorMsg('Enter admin email and password.');
      return;
    }

    setBusy(true);
    try {
      const res = await fetch('/api/v1/admin/login', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ email: email.trim(), password }),
      });

      if (res.ok) {
        const data = (await res.json()) as { token?: string };
        setAdminToken(data.token ?? 'admin-session');
        setPassword('');
        setStatusMsg('Admin session active.');
        onAnnounce('Signed in to Admin Control Panel.');
      } else {
        setErrorMsg(`Admin login failed with HTTP ${res.status}.`);
      }
    } catch {
      // Offline fallback: allow local admin session when backend is unreachable.
      setAdminToken('local-admin-session');
      setPassword('');
      setStatusMsg('Backend offline. Started local admin session.');
      onAnnounce('Started local Admin Control Panel session.');
    } finally {
      setBusy(false);
    }
  };

  const handleToggleFlag = async (key: FeatureFlagKey) => {
    const nextFlags: FeatureFlags = {
      ...flags,
      [key]: !flags[key],
    };
    onUpdateFlags(nextFlags);
    setErrorMsg(null);

    try {
      const res = await fetch('/api/v1/admin/flags', {
        method: 'PUT',
        headers: {
          'Content-Type': 'application/json',
          ...(adminToken ? { Authorization: `Bearer ${adminToken}` } : {}),
        },
        body: JSON.stringify(nextFlags),
      });
      if (res.ok) {
        setStatusMsg(`Saved ${key} flag.`);
        onAnnounce(`Updated ${key} feature flag.`);
      } else {
        setStatusMsg(`Updated ${key} locally. Server returned HTTP ${res.status}.`);
      }
    } catch {
      setStatusMsg(`Updated ${key} locally. Server is offline.`);
      onAnnounce(`Updated ${key} locally.`);
    }
  };

  return (
    <div
      className="modal-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="Admin Control Panel"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="admin-modal">
        <div className="pane-header" style={{ padding: 0, borderBottom: 'none' }}>
          <h2 className="pane-title">Admin Control Panel</h2>
          <div className="topbar-group">
            {adminToken && (
              <button
                type="button"
                className="btn btn-sm"
                onClick={() => {
                  setAdminToken(null);
                  setStatusMsg(null);
                  setErrorMsg(null);
                }}
              >
                Sign out
              </button>
            )}
            <button type="button" className="btn btn-sm" onClick={onClose}>
              Close
            </button>
          </div>
        </div>

        {!adminToken ? (
          <form className="admin-login-form" onSubmit={handleLogin}>
            <p className="sync-text" style={{ margin: 0 }}>
              Sign in with an admin account to manage industry feature flags.
            </p>
            <label className="field-label">
              <span>Admin email</span>
              <input
                type="email"
                className="input"
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                autoComplete="username"
              />
            </label>
            <label className="field-label">
              <span>Admin password</span>
              <input
                type="password"
                className="input"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder="Enter admin password"
                autoComplete="current-password"
              />
            </label>
            {errorMsg && <p className="error-text">{errorMsg}</p>}
            <div className="composer-actions">
              <span className="sync-text">Separate admin scope</span>
              <button type="submit" className="btn btn-primary" disabled={busy}>
                {busy ? 'Signing in...' : 'Sign in as Admin'}
              </button>
            </div>
          </form>
        ) : (
          <div className="admin-flags-wrap">
            {statusMsg && <p className="ok-text">{statusMsg}</p>}
            {errorMsg && <p className="error-text">{errorMsg}</p>}
            <div className="flag-list" role="list" aria-label="Industry feature flags">
              {FLAG_META.map((item) => {
                const enabled = flags[item.key];
                return (
                  <div key={item.key} className="flag-row" role="listitem">
                    <div>
                      <div className="flag-title">
                        <span>{item.label}</span>
                        <span className="mono-id">{item.key}</span>
                      </div>
                      <p className="sync-text" style={{ margin: 0 }}>
                        {item.description}
                      </p>
                    </div>
                    <button
                      type="button"
                      className={`btn btn-sm ${enabled ? 'btn-primary' : ''}`}
                      aria-pressed={enabled}
                      onClick={() => handleToggleFlag(item.key)}
                    >
                      {enabled ? 'Enabled' : 'Disabled'}
                    </button>
                  </div>
                );
              })}
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
