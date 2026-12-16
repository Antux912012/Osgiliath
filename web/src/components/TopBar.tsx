// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

import type { AppMode, AppView, FeatureFlags, TextDirection } from '../types/osgiliath';

interface TopBarProps {
  view: AppView;
  onViewChange: (view: AppView) => void;
  mode: AppMode;
  onModeChange: (mode: AppMode) => void;
  flags: FeatureFlags;
  brandFilter: string;
  brands: string[];
  onBrandFilterChange: (brand: string) => void;
  dir: TextDirection;
  onToggleDir: () => void;
  isOnline: boolean;
  pendingSyncCount: number;
  idbAvailable: boolean;
  onOpenShortcuts: () => void;
  onOpenAudit: () => void;
  onOpenAdmin: () => void;
  onLockNow: () => void;
}

/** Primary application bar with view, mode, brand, RTL, sync, and lock controls. */
export function TopBar({
  view,
  onViewChange,
  mode,
  onModeChange,
  flags,
  brandFilter,
  brands,
  onBrandFilterChange,
  dir,
  onToggleDir,
  isOnline,
  pendingSyncCount,
  idbAvailable,
  onOpenShortcuts,
  onOpenAudit,
  onOpenAdmin,
  onLockNow,
}: TopBarProps) {
  const showCampaignsTab = flags.marketing_campaigns || flags.live_chat_channels;

  return (
    <header className="topbar">
      <div className="topbar-group">
        <span className="brand">Osgiliath</span>
        <nav className="segmented" aria-label="Primary views">
          <button
            type="button"
            className="seg-btn"
            aria-pressed={view === 'workspace'}
            onClick={() => onViewChange('workspace')}
          >
            Workspace
          </button>
          {showCampaignsTab && (
            <button
              type="button"
              className="seg-btn"
              aria-pressed={view === 'campaigns'}
              onClick={() => onViewChange('campaigns')}
            >
              Campaigns & Chat
            </button>
          )}
          <button
            type="button"
            className="seg-btn"
            aria-pressed={view === 'infrastructure'}
            onClick={() => onViewChange('infrastructure')}
          >
            Infrastructure
          </button>
        </nav>

        <div className="segmented" role="group" aria-label="Operational mode">
          <button
            type="button"
            className="seg-btn"
            aria-pressed={mode === 'bpo'}
            onClick={() => onModeChange('bpo')}
          >
            Standard BPO
          </button>
          {flags.smb_sales && (
            <button
              type="button"
              className="seg-btn"
              aria-pressed={mode === 'sales'}
              onClick={() => onModeChange('sales')}
            >
              SMB Sales
            </button>
          )}
          {flags.travel_gds && (
            <button
              type="button"
              className="seg-btn"
              aria-pressed={mode === 'travel'}
              onClick={() => onModeChange('travel')}
            >
              Travel GDS
            </button>
          )}
          {flags.clinical_fhir && (
            <button
              type="button"
              className="seg-btn clinical-active"
              aria-pressed={mode === 'clinical'}
              onClick={() => onModeChange('clinical')}
            >
              Clinical FHIR R4
            </button>
          )}
        </div>

        <select
          className="select select-compact"
          value={brandFilter}
          onChange={(e) => onBrandFilterChange(e.target.value)}
          aria-label="Filter by brand"
        >
          <option value="all">All brands</option>
          {brands.map((b) => (
            <option key={b} value={b}>
              {b}
            </option>
          ))}
        </select>
      </div>

      <div className="topbar-group">
        <span className="sync-text" title="Network and sync queue state">
          <span className={`status-dot ${isOnline ? '' : 'offline'}`} />{' '}
          {isOnline ? 'Online' : 'Offline'}
          {pendingSyncCount > 0 ? ` (${pendingSyncCount} queued)` : ''}
          {!idbAvailable ? ' · Memory-only' : ''}
        </span>

        <button
          type="button"
          className="btn btn-sm"
          onClick={onToggleDir}
          aria-pressed={dir === 'rtl'}
        >
          {dir === 'rtl' ? 'RTL (العربية)' : 'LTR'}
        </button>

        <button
          type="button"
          className="btn btn-sm"
          onClick={onOpenShortcuts}
          aria-label="Keyboard shortcuts"
          title="Keyboard shortcuts (?)"
        >
          ?
        </button>

        <button type="button" className="btn btn-sm" onClick={onOpenAudit}>
          Audit log
        </button>

        <button type="button" className="btn btn-sm" onClick={onOpenAdmin}>
          Admin
        </button>

        {mode === 'clinical' && (
          <button type="button" className="btn btn-sm btn-danger" onClick={onLockNow}>
            Lock screen
          </button>
        )}
      </div>
    </header>
  );
}
