// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { AdminPanelModal } from './components/AdminPanelModal';
import { AuditDrawer } from './components/AuditDrawer';
import { CaseDetail } from './components/CaseDetail';
import { CaseList } from './components/CaseList';
import { CopilotDock } from './components/CopilotDock';
import { InfraView } from './components/InfraView';
import { LockScreen } from './components/LockScreen';
import { MarketingLiveChatView } from './components/MarketingLiveChatView';
import { TopBar } from './components/TopBar';
import { DEFAULT_FEATURE_FLAGS, SEED_AUDIT, SEED_CASES } from './data/seedData';
import {
  appendAuditEntry,
  enqueueSyncMutation,
  flushSyncQueue,
  getOfflineDbStatus,
  listSyncQueue,
  loadAuditEntries,
  replaceCachedCases,
  saveCachedCase,
  seedCasesIfEmpty,
  updateAuditEntry,
} from './lib/offlineDb';
import type {
  AppMode,
  AppView,
  AuditEntry,
  CaseListFilter,
  CaseRecord,
  CaseStatus,
  FeatureFlags,
  LiveChatMessage,
  NoteKind,
  TextDirection,
} from './types/osgiliath';

const CLINICAL_INACTIVITY_MS = 120_000;
const CLINICAL_PRELOCK_SEC = 15;
const THIRTY_DAYS_MS = 30 * 24 * 60 * 60 * 1000;

function nowUtcLabel(): string {
  return new Date().toISOString().slice(11, 16) + ' UTC';
}

function makeId(prefix: string): string {
  return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`;
}

function isRenewalWithin30Days(renewalDate: string): boolean {
  const ts = Date.parse(renewalDate);
  if (Number.isNaN(ts)) return false;
  const diff = ts - Date.now();
  return diff >= 0 && diff <= THIRTY_DAYS_MS;
}

function isEditableElement(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  const tag = target.tagName;
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || target.isContentEditable;
}

/** Root application shell for Osgiliath workspace and infrastructure views. */
export function App() {
  const [view, setView] = useState<AppView>('workspace');
  const [mode, setMode] = useState<AppMode>('bpo');
  const [brandFilter, setBrandFilter] = useState<string>('all');
  const [dir, setDir] = useState<TextDirection>('ltr');
  const [mobilePane, setMobilePane] = useState<'list' | 'detail' | 'copilot'>('list');

  const [cases, setCases] = useState<CaseRecord[]>(SEED_CASES);
  const [selectedId, setSelectedId] = useState<string>(SEED_CASES[0].id);
  const [searchQuery, setSearchQuery] = useState('');
  const [listFilter, setListFilter] = useState<CaseListFilter>('all');
  const [draftReply, setDraftReply] = useState('');

  const [auditEntries, setAuditEntries] = useState<AuditEntry[]>(SEED_AUDIT);
  const [auditOpen, setAuditOpen] = useState(false);
  const [adminOpen, setAdminOpen] = useState(false);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [flags, setFlags] = useState<FeatureFlags>(DEFAULT_FEATURE_FLAGS);

  const [isOnline, setIsOnline] = useState<boolean>(
    typeof navigator !== 'undefined' ? navigator.onLine : true
  );
  const [pendingSyncCount, setPendingSyncCount] = useState(0);
  const [idbAvailable, setIdbAvailable] = useState(true);
  const [liveStatus, setLiveStatus] = useState('');
  const [clinicalLocked, setClinicalLocked] = useState(false);
  const [preLockSeconds, setPreLockSeconds] = useState<number | null>(null);

  const searchInputRef = useRef<HTMLInputElement | null>(null);

  // Hydrate cases from GET /api/v1/cases when reachable, falling back to IndexedDB/seed.
  useEffect(() => {
    let active = true;
    (async () => {
      let hydrated = await seedCasesIfEmpty(SEED_CASES);

      if (typeof navigator === 'undefined' || navigator.onLine) {
        try {
          const [casesRes, flagsRes] = await Promise.all([
            fetch('/api/v1/cases'),
            fetch('/api/v1/admin/flags'),
          ]);
          if (casesRes.ok) {
            const remote = (await casesRes.json()) as CaseRecord[];
            if (Array.isArray(remote) && remote.length > 0) {
              hydrated = remote;
              await replaceCachedCases(remote);
            }
          }
          if (flagsRes.ok) {
            const remoteFlags = (await flagsRes.json()) as Partial<FeatureFlags>;
            if (active && remoteFlags && typeof remoteFlags === 'object') {
              setFlags((prev) => ({ ...prev, ...remoteFlags }));
            }
          }
        } catch {
          // Offline or backend not running: keep IndexedDB cache.
        }
      }

      const audits = await loadAuditEntries();
      if (audits.length === 0) {
        for (const entry of SEED_AUDIT) {
          await appendAuditEntry(entry);
        }
      }
      const finalAudits = audits.length > 0 ? audits : SEED_AUDIT;
      const queued = await listSyncQueue();
      const dbStatus = getOfflineDbStatus();

      if (!active) return;
      setCases(hydrated);
      setAuditEntries(finalAudits);
      setPendingSyncCount(queued.length);
      setIdbAvailable(dbStatus.idbAvailable);
      if (dbStatus.lastError) {
        setLiveStatus(dbStatus.lastError);
      }
    })();
    return () => {
      active = false;
    };
  }, []);

  // Sync RTL direction onto document root.
  useEffect(() => {
    document.documentElement.dir = dir;
    document.documentElement.lang = dir === 'rtl' ? 'ar' : 'en';
  }, [dir]);

  // Monitor browser online/offline state and flush queued mutations.
  useEffect(() => {
    const handleOnline = async () => {
      setIsOnline(true);
      const result = await flushSyncQueue();
      const remaining = await listSyncQueue();
      setPendingSyncCount(remaining.length);
      if (result.synced > 0) {
        setLiveStatus(`Synced ${result.synced} queued change(s).`);
      } else if (result.error) {
        setLiveStatus(result.error);
      }
    };
    const handleOffline = () => {
      setIsOnline(false);
      setLiveStatus('Offline. Changes will queue locally.');
    };

    window.addEventListener('online', handleOnline);
    window.addEventListener('offline', handleOffline);
    return () => {
      window.removeEventListener('online', handleOnline);
      window.removeEventListener('offline', handleOffline);
    };
  }, []);

  // Enforce 2-minute inactivity lock with 15s pre-lock warning in Clinical FHIR R4 mode.
  useEffect(() => {
    if (mode !== 'clinical' || clinicalLocked) {
      setPreLockSeconds(null);
      return;
    }

    let lastActivity = Date.now();
    let lastReset = lastActivity;

    const tick = () => {
      const elapsedMs = Date.now() - lastActivity;
      const remainingSec = Math.ceil((CLINICAL_INACTIVITY_MS - elapsedMs) / 1000);
      if (remainingSec <= 0) {
        setPreLockSeconds(null);
        setClinicalLocked(true);
      } else if (remainingSec <= CLINICAL_PRELOCK_SEC) {
        setPreLockSeconds(remainingSec);
      } else {
        setPreLockSeconds(null);
      }
    };

    const intervalId = window.setInterval(tick, 1000);

    const resetTimer = () => {
      const now = Date.now();
      if (now - lastReset < 1000) return;
      lastReset = now;
      lastActivity = now;
      setPreLockSeconds(null);
    };

    window.addEventListener('pointerdown', resetTimer, { passive: true });
    window.addEventListener('keydown', resetTimer, { passive: true });
    return () => {
      window.clearInterval(intervalId);
      window.removeEventListener('pointerdown', resetTimer);
      window.removeEventListener('keydown', resetTimer);
    };
  }, [mode, clinicalLocked]);

  const brands = useMemo(() => {
    const set = new Set<string>();
    for (const c of cases) {
      if (c.brand) set.add(c.brand);
    }
    return Array.from(set).sort();
  }, [cases]);

  const filteredCases = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return cases.filter((c) => {
      if (c.mode !== mode) return false;
      if (brandFilter !== 'all' && c.brand !== brandFilter) return false;

      if (listFilter === 'open' && c.status !== 'open') return false;
      if (listFilter === 'pending_customer' && c.status !== 'pending_customer') return false;
      if (listFilter === 'at_risk' && (!c.account || c.account.healthScore >= 65)) return false;
      if (
        listFilter === 'renewal_30d' &&
        (!c.account || !isRenewalWithin30Days(c.account.renewalDate))
      ) {
        return false;
      }

      if (!q) return true;
      return (
        c.id.toLowerCase().includes(q) ||
        c.subject.toLowerCase().includes(q) ||
        c.subjectAr.includes(q) ||
        c.counterpartName.toLowerCase().includes(q) ||
        c.counterpartId.toLowerCase().includes(q)
      );
    });
  }, [cases, mode, brandFilter, listFilter, searchQuery]);

  // Keep a valid case selected when switching modes or filters.
  useEffect(() => {
    if (filteredCases.length === 0) return;
    const stillVisible = filteredCases.some((c) => c.id === selectedId);
    if (!stillVisible) {
      setSelectedId(filteredCases[0].id);
    }
  }, [filteredCases, selectedId]);

  // Fall back to safe defaults if an active mode or view is disabled by feature flags.
  useEffect(() => {
    if (mode === 'clinical' && !flags.clinical_fhir) setMode('bpo');
    if (mode === 'travel' && !flags.travel_gds) setMode('bpo');
    if (mode === 'sales' && !flags.smb_sales) setMode('bpo');
    if (
      view === 'campaigns' &&
      !flags.marketing_campaigns &&
      !flags.live_chat_channels
    ) {
      setView('workspace');
    }
  }, [flags, mode, view]);

  // Global keyboard shortcuts: j/k nav, / search focus, ? shortcuts modal, Esc close.
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (adminOpen) {
          setAdminOpen(false);
          return;
        }
        if (shortcutsOpen) {
          setShortcutsOpen(false);
          return;
        }
        if (auditOpen) {
          setAuditOpen(false);
          return;
        }
      }

      if (isEditableElement(e.target) || clinicalLocked) return;

      if (e.key === '?') {
        e.preventDefault();
        setShortcutsOpen((prev) => !prev);
      } else if (e.key === '/' && view === 'workspace') {
        e.preventDefault();
        searchInputRef.current?.focus();
      } else if ((e.key === 'j' || e.key === 'k') && view === 'workspace') {
        if (filteredCases.length === 0) return;
        e.preventDefault();
        const idx = filteredCases.findIndex((c) => c.id === selectedId);
        const delta = e.key === 'j' ? 1 : -1;
        const nextIdx =
          idx === -1 ? 0 : (idx + delta + filteredCases.length) % filteredCases.length;
        setSelectedId(filteredCases[nextIdx].id);
      }
    };

    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [adminOpen, shortcutsOpen, auditOpen, clinicalLocked, view, filteredCases, selectedId]);

  const selectedCase = useMemo(
    () => cases.find((c) => c.id === selectedId),
    [cases, selectedId]
  );

  const queueMutation = useCallback(
    async (
      kind: 'note' | 'approval' | 'booking' | 'undo' | 'status',
      caseId: string,
      payload: Record<string, unknown>
    ) => {
      await enqueueSyncMutation({
        id: makeId('SYNC'),
        kind,
        caseId,
        payload,
        createdAt: new Date().toISOString(),
        retries: 0,
      });
      if (navigator.onLine) {
        const result = await flushSyncQueue();
        if (result.error) {
          setLiveStatus(result.error);
        }
      }
      const remaining = await listSyncQueue();
      setPendingSyncCount(remaining.length);
    },
    []
  );

  const recordAudit = useCallback(async (entry: AuditEntry) => {
    await appendAuditEntry(entry);
    setAuditEntries((prev) => [entry, ...prev].slice(0, 200));
  }, []);

  const handleAddNote = async (caseId: string, text: string, noteKind: NoteKind) => {
    const existing = cases.find((c) => c.id === caseId);
    if (!existing) return;

    const currentVersion = existing.version ?? 1;
    const evtId = makeId('EVT');
    const ts = nowUtcLabel();
    const summaryMap: Record<NoteKind, string> = {
      reply: 'Operator sent customer reply.',
      internal: 'Operator added internal note.',
      handoff: 'Operator logged shift handoff.',
      side_conversation: 'Operator logged side conversation.',
    };

    const updatedRecord: CaseRecord = {
      ...existing,
      version: currentVersion + 1,
      lastActor: 'HUMAN',
      updatedAt: new Date().toISOString(),
      timeline: [
        ...existing.timeline,
        {
          id: evtId,
          timestamp: ts,
          actor: 'HUMAN',
          noteKind,
          summary: summaryMap[noteKind],
          detail: text,
          reversible: true,
        },
      ],
    };

    setCases((prev) => prev.map((c) => (c.id === caseId ? updatedRecord : c)));
    await saveCachedCase(updatedRecord);
    setLiveStatus(`Saved ${noteKind} on ${caseId}.`);

    await recordAudit({
      id: makeId('AUD'),
      timestamp: ts,
      actor: 'HUMAN',
      action: `Added ${noteKind} to ${caseId}`,
      caseId,
      eventId: evtId,
      reversible: true,
      undone: false,
    });
    await queueMutation('note', caseId, {
      evtId,
      text,
      noteKind,
      version: currentVersion,
    });
  };

  const handleStatusChange = async (caseId: string, nextStatus: CaseStatus) => {
    const existing = cases.find((c) => c.id === caseId);
    if (!existing || existing.status === nextStatus) return;

    const currentVersion = existing.version ?? 1;
    const evtId = makeId('EVT');
    const ts = nowUtcLabel();
    const updatedRecord: CaseRecord = {
      ...existing,
      version: currentVersion + 1,
      status: nextStatus,
      lastActor: 'HUMAN',
      updatedAt: new Date().toISOString(),
      timeline: [
        ...existing.timeline,
        {
          id: evtId,
          timestamp: ts,
          actor: 'HUMAN',
          noteKind: 'internal',
          summary: `Changed status to ${nextStatus}.`,
          detail: `Previous status was ${existing.status}.`,
          reversible: true,
          undoSnapshot: { previousStatus: existing.status },
        },
      ],
    };

    setCases((prev) => prev.map((c) => (c.id === caseId ? updatedRecord : c)));
    await saveCachedCase(updatedRecord);
    setLiveStatus(`Updated ${caseId} status to ${nextStatus}.`);

    await recordAudit({
      id: makeId('AUD'),
      timestamp: ts,
      actor: 'HUMAN',
      action: `Set ${caseId} status to ${nextStatus}`,
      caseId,
      eventId: evtId,
      reversible: true,
      undone: false,
    });

    try {
      const res = await fetch(`/api/v1/cases/${encodeURIComponent(caseId)}`, {
        method: 'PATCH',
        headers: {
          'Content-Type': 'application/json',
          'If-Match': `"${currentVersion}"`,
        },
        body: JSON.stringify({ status: nextStatus, version: currentVersion }),
      });
      if (res.status === 409 || res.status === 412) {
        setLiveStatus(`Version conflict on ${caseId}. Refresh case before retrying.`);
        return;
      }
      if (!res.ok) {
        await queueMutation('status', caseId, {
          status: nextStatus,
          version: currentVersion,
        });
      }
    } catch {
      await queueMutation('status', caseId, {
        status: nextStatus,
        version: currentVersion,
      });
    }
  };

  const handleApprove = async (
    caseId: string,
    decision: 'approved' | 'rejected',
    approvalId: string
  ) => {
    const existing = cases.find((c) => c.id === caseId);
    if (!existing || !existing.pendingApproval) return;

    const evtId = makeId('EVT');
    const ts = nowUtcLabel();
    const updatedRecord: CaseRecord = {
      ...existing,
      lastActor: 'HUMAN',
      status: decision === 'approved' ? 'resolved' : existing.status,
      pendingApproval: { ...existing.pendingApproval, status: decision },
      timeline: [
        ...existing.timeline,
        {
          id: evtId,
          timestamp: ts,
          actor: 'HUMAN',
          noteKind: 'internal',
          summary:
            decision === 'approved'
              ? `Approved Co-Pilot action: ${existing.pendingApproval.actionLabel}`
              : `Rejected Co-Pilot action: ${existing.pendingApproval.actionLabel}`,
          detail: existing.pendingApproval.summary,
          reversible: true,
          undoSnapshot: {
            previousStatus: existing.status,
            previousApprovalStatus: existing.pendingApproval.status,
          },
        },
      ],
    };

    setCases((prev) => prev.map((c) => (c.id === caseId ? updatedRecord : c)));
    await saveCachedCase(updatedRecord);
    setLiveStatus(`Co-Pilot action ${decision} on ${caseId}.`);

    await recordAudit({
      id: makeId('AUD'),
      timestamp: ts,
      actor: 'HUMAN',
      action: `${decision === 'approved' ? 'Approved' : 'Rejected'} Co-Pilot action`,
      caseId,
      eventId: evtId,
      reversible: true,
      undone: false,
    });

    try {
      const res = await fetch(
        `/api/v1/agentic/hitl/${encodeURIComponent(approvalId)}/decide`,
        {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ caseId, decision }),
        }
      );
      if (!res.ok) {
        await queueMutation('approval', caseId, { approvalId, decision });
      }
    } catch {
      await queueMutation('approval', caseId, { approvalId, decision });
    }
  };

  const handleConfirmBooking = async (caseId: string, date: string, timeSlot: string) => {
    const existing = cases.find((c) => c.id === caseId);
    if (!existing || !existing.booking) return;

    const evtId = makeId('EVT');
    const ts = nowUtcLabel();
    const updatedRecord: CaseRecord = {
      ...existing,
      lastActor: 'CO_PILOT',
      booking: { ...existing.booking, date, timeSlot, confirmed: true },
      timeline: [
        ...existing.timeline,
        {
          id: evtId,
          timestamp: ts,
          actor: 'CO_PILOT',
          noteKind: 'internal',
          summary: `Confirmed booking: ${existing.booking.title}`,
          detail: `${date} at ${timeSlot} (${existing.booking.channel})`,
          reversible: true,
          undoSnapshot: {
            previousBookingConfirmed: existing.booking.confirmed,
          },
        },
      ],
    };

    setCases((prev) => prev.map((c) => (c.id === caseId ? updatedRecord : c)));
    await saveCachedCase(updatedRecord);
    setLiveStatus(`Confirmed booking for ${caseId} on ${date}.`);

    await recordAudit({
      id: makeId('AUD'),
      timestamp: ts,
      actor: 'CO_PILOT',
      action: `Confirmed booking for ${date} ${timeSlot}`,
      caseId,
      eventId: evtId,
      reversible: true,
      undone: false,
    });
    await queueMutation('booking', caseId, { date, timeSlot });
  };

  const handleUndoEvent = async (caseId: string, eventId: string) => {
    const existing = cases.find((c) => c.id === caseId);
    if (!existing) return;

    const targetEvent = existing.timeline.find((evt) => evt.id === eventId);
    if (!targetEvent || targetEvent.undone) return;

    const snap = targetEvent.undoSnapshot;
    const updatedRecord: CaseRecord = {
      ...existing,
      status: snap?.previousStatus ?? existing.status,
      pendingApproval:
        existing.pendingApproval && snap?.previousApprovalStatus !== undefined
          ? { ...existing.pendingApproval, status: snap.previousApprovalStatus }
          : existing.pendingApproval,
      booking:
        existing.booking && snap?.previousBookingConfirmed !== undefined
          ? { ...existing.booking, confirmed: snap.previousBookingConfirmed }
          : existing.booking,
      timeline: existing.timeline.map((evt) =>
        evt.id === eventId ? { ...evt, undone: true } : evt
      ),
    };

    setCases((prev) => prev.map((c) => (c.id === caseId ? updatedRecord : c)));
    await saveCachedCase(updatedRecord);
    setLiveStatus(`Reverted action ${eventId} on ${caseId}.`);

    const matchingAudit = auditEntries.find(
      (a) => a.caseId === caseId && a.eventId === eventId && !a.undone
    );
    if (matchingAudit) {
      const nextAudit = { ...matchingAudit, undone: true };
      await updateAuditEntry(nextAudit);
      setAuditEntries((prev) =>
        prev.map((a) => (a.id === nextAudit.id ? nextAudit : a))
      );
    }

    await queueMutation('undo', caseId, { eventId });
  };

  const handleUndoAuditEntry = async (entry: AuditEntry) => {
    const nextAudit = { ...entry, undone: true };
    await updateAuditEntry(nextAudit);
    setAuditEntries((prev) => prev.map((a) => (a.id === nextAudit.id ? nextAudit : a)));

    if (entry.eventId) {
      await handleUndoEvent(entry.caseId, entry.eventId);
    }
  };

  const handleModeChange = (nextMode: AppMode) => {
    setMode(nextMode);
    if (nextMode !== 'clinical') {
      setClinicalLocked(false);
      setPreLockSeconds(null);
    }
  };

  const handleBreakGlassUnlock = async (reason: string, durationMinutes: number) => {
    setClinicalLocked(false);
    setPreLockSeconds(null);
    const ts = nowUtcLabel();
    const targetId = selectedCase?.id ?? 'CLINICAL-SESSION';
    setLiveStatus(`Break-Glass active for ${durationMinutes}m.`);
    await recordAudit({
      id: makeId('AUD'),
      timestamp: ts,
      actor: 'HUMAN',
      action: `Break-Glass (${durationMinutes}m): ${reason}`,
      caseId: targetId,
      reversible: false,
      undone: false,
    });
  };

  const handleCreateCaseFromChat = async (msg: LiveChatMessage) => {
    const newId = makeId('CASE').toUpperCase();
    const ts = nowUtcLabel();
    const created: CaseRecord = {
      id: newId,
      version: 1,
      mode: 'bpo',
      brand: 'Pelargir FinOps',
      subject: `${msg.channel.toUpperCase()} inquiry from ${msg.customerName}`,
      subjectAr: `استفسار ${msg.channel} من ${msg.customerName}`,
      counterpartName: msg.customerName,
      counterpartNameAr: msg.customerName,
      counterpartId: msg.customerHandle,
      status: 'open',
      slaState: 'ok',
      slaRemaining: '02h 00m',
      queueOrDept: 'Omnichannel Live Chat',
      lastActor: 'AI_BOT',
      updatedAt: new Date().toISOString(),
      timeline: [
        {
          id: makeId('EVT'),
          timestamp: ts,
          actor: 'AI_BOT',
          noteKind: 'internal',
          summary: `Created case from ${msg.channel} session ${msg.sessionId}.`,
          detail: msg.text,
          reversible: false,
        },
      ],
      citations: [],
    };

    setCases((prev) => [created, ...prev]);
    await saveCachedCase(created);
    setMode('bpo');
    setSelectedId(newId);
    setView('workspace');
    setLiveStatus(`Created case ${newId} from ${msg.channel} chat.`);
  };

  return (
    <div className="app-shell">
      <div className="sr-only" role="status" aria-live="polite">
        {liveStatus}
      </div>

      <TopBar
        view={view}
        onViewChange={setView}
        mode={mode}
        onModeChange={handleModeChange}
        flags={flags}
        brandFilter={brandFilter}
        brands={brands}
        onBrandFilterChange={setBrandFilter}
        dir={dir}
        onToggleDir={() => setDir((d) => (d === 'ltr' ? 'rtl' : 'ltr'))}
        isOnline={isOnline}
        pendingSyncCount={pendingSyncCount}
        idbAvailable={idbAvailable}
        onOpenShortcuts={() => setShortcutsOpen(true)}
        onOpenAudit={() => setAuditOpen(true)}
        onOpenAdmin={() => setAdminOpen(true)}
        onLockNow={() => setClinicalLocked(true)}
      />

      {mode === 'clinical' && !clinicalLocked && preLockSeconds !== null && (
        <div className="prelock-banner" role="alert">
          <span>
            Clinical session locks in {preLockSeconds}s due to inactivity.
          </span>
          <button
            type="button"
            className="btn btn-sm"
            onClick={() => setPreLockSeconds(null)}
          >
            Stay unlocked
          </button>
        </div>
      )}

      {view === 'workspace' ? (
        <>
          <div className="mobile-pane-tabs" role="tablist" aria-label="Workspace panes">
            {(['list', 'detail', 'copilot'] as const).map((pane) => (
              <button
                key={pane}
                type="button"
                role="tab"
                aria-selected={mobilePane === pane}
                className="seg-btn"
                aria-pressed={mobilePane === pane}
                onClick={() => setMobilePane(pane)}
              >
                {pane === 'list' ? 'List' : pane === 'detail' ? 'Details' : 'Co-Pilot'}
              </button>
            ))}
          </div>

          <div className="workspace-grid">
            <CaseList
              mode={mode}
              dir={dir}
              cases={filteredCases}
              selectedId={selectedId}
              searchQuery={searchQuery}
              listFilter={listFilter}
              hiddenOnMobile={mobilePane !== 'list'}
              searchInputRef={searchInputRef}
              onSelect={(id) => {
                setSelectedId(id);
                setMobilePane('detail');
              }}
              onSearchChange={setSearchQuery}
              onListFilterChange={setListFilter}
            />

            <CaseDetail
              record={selectedCase}
              dir={dir}
              hiddenOnMobile={mobilePane !== 'detail'}
              draftReply={draftReply}
              onDraftReplyChange={setDraftReply}
              onAddNote={handleAddNote}
              onStatusChange={handleStatusChange}
              onUndoEvent={handleUndoEvent}
              onAnnounce={setLiveStatus}
            />

            <CopilotDock
              record={selectedCase}
              hiddenOnMobile={mobilePane !== 'copilot'}
              onApprove={handleApprove}
              onConfirmBooking={handleConfirmBooking}
              onInsertReply={(text) => {
                setDraftReply(text);
                setMobilePane('detail');
                setLiveStatus('Inserted Co-Pilot reply into composer.');
              }}
              onAnnounce={setLiveStatus}
            />
          </div>
        </>
      ) : view === 'campaigns' ? (
        <MarketingLiveChatView
          flags={flags}
          onCreateCaseFromChat={handleCreateCaseFromChat}
          onAnnounce={setLiveStatus}
        />
      ) : (
        <InfraView />
      )}

      <AdminPanelModal
        open={adminOpen}
        flags={flags}
        onUpdateFlags={setFlags}
        onClose={() => setAdminOpen(false)}
        onAnnounce={setLiveStatus}
      />

      <AuditDrawer
        open={auditOpen}
        entries={auditEntries}
        onClose={() => setAuditOpen(false)}
        onUndoEntry={handleUndoAuditEntry}
      />

      {shortcutsOpen && (
        <div
          className="modal-backdrop"
          role="dialog"
          aria-modal="true"
          aria-label="Keyboard shortcuts"
          onClick={(e) => {
            if (e.target === e.currentTarget) setShortcutsOpen(false);
          }}
        >
          <div className="shortcuts-modal">
            <div className="pane-header" style={{ padding: 0, borderBottom: 'none' }}>
              <h2 className="pane-title">Keyboard shortcuts</h2>
              <button
                type="button"
                className="btn btn-sm"
                onClick={() => setShortcutsOpen(false)}
              >
                Close
              </button>
            </div>
            <div>
              <div className="shortcut-row">
                <span>Next / previous case</span>
                <span>
                  <kbd className="kbd">j</kbd> / <kbd className="kbd">k</kbd>
                </span>
              </div>
              <div className="shortcut-row">
                <span>Focus search filter</span>
                <kbd className="kbd">/</kbd>
              </div>
              <div className="shortcut-row">
                <span>Open macro picker in composer</span>
                <kbd className="kbd">/</kbd>
              </div>
              <div className="shortcut-row">
                <span>Save note or reply</span>
                <kbd className="kbd">Cmd/Ctrl + Enter</kbd>
              </div>
              <div className="shortcut-row">
                <span>Close modal or drawer</span>
                <kbd className="kbd">Esc</kbd>
              </div>
            </div>
          </div>
        </div>
      )}

      <LockScreen
        locked={clinicalLocked}
        onUnlock={() => setClinicalLocked(false)}
        onBreakGlassUnlock={handleBreakGlassUnlock}
        onExitClinical={() => {
          setClinicalLocked(false);
          setMode('bpo');
        }}
      />
    </div>
  );
}
