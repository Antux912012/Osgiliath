// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

import type { AuditEntry, CaseRecord, SyncMutation } from '../types/osgiliath';

const DB_NAME = 'osgiliath-offline-v1';
const DB_VERSION = 1;
const STORE_CASES = 'cases';
const STORE_SYNC = 'syncQueue';
const STORE_AUDIT = 'auditLog';
const MAX_AUDIT_ENTRIES = 200;

/** In-memory fallback for environments where IndexedDB is unavailable. */
const memoryCases = new Map<string, CaseRecord>();
const memorySync = new Map<string, SyncMutation>();
const memoryAudit = new Map<string, AuditEntry>();

let dbPromise: Promise<IDBDatabase | null> | null = null;
let flushInFlight: Promise<FlushResult> | null = null;
let idbAvailable = typeof indexedDB !== 'undefined';
let lastError: string | null = null;

/** Result returned by a sync queue flush cycle. */
export interface FlushResult {
  synced: number;
  failed: number;
  error: string | null;
}

/** Current IndexedDB availability and last error for UI warnings. */
export function getOfflineDbStatus(): { idbAvailable: boolean; lastError: string | null } {
  return { idbAvailable, lastError };
}

/** Open or reuse the single IndexedDB connection. */
function openDb(): Promise<IDBDatabase | null> {
  if (dbPromise) return dbPromise;

  dbPromise = new Promise((resolve) => {
    if (typeof indexedDB === 'undefined') {
      idbAvailable = false;
      lastError = 'IndexedDB unavailable. Using memory cache.';
      resolve(null);
      return;
    }

    try {
      const request = indexedDB.open(DB_NAME, DB_VERSION);

      request.onupgradeneeded = () => {
        const db = request.result;
        if (!db.objectStoreNames.contains(STORE_CASES)) {
          db.createObjectStore(STORE_CASES, { keyPath: 'id' });
        }
        if (!db.objectStoreNames.contains(STORE_SYNC)) {
          db.createObjectStore(STORE_SYNC, { keyPath: 'id' });
        }
        if (!db.objectStoreNames.contains(STORE_AUDIT)) {
          db.createObjectStore(STORE_AUDIT, { keyPath: 'id' });
        }
      };

      request.onsuccess = () => {
        idbAvailable = true;
        resolve(request.result);
      };
      request.onerror = () => {
        idbAvailable = false;
        lastError = 'Private browsing or storage block disabled IndexedDB.';
        resolve(null);
      };
    } catch {
      idbAvailable = false;
      lastError = 'IndexedDB blocked. Changes stay in memory only.';
      resolve(null);
    }
  });

  return dbPromise;
}

/** Read all records from an object store with bounded memory fallback. */
async function getAllFromStore<T>(
  storeName: string,
  fallback: Map<string, T>
): Promise<T[]> {
  const db = await openDb();
  if (!db) return Array.from(fallback.values());

  return new Promise((resolve) => {
    try {
      const tx = db.transaction(storeName, 'readonly');
      const store = tx.objectStore(storeName);
      const req = store.getAll();
      req.onsuccess = () => resolve((req.result as T[]) ?? []);
      req.onerror = () => {
        lastError = `Failed to read ${storeName} from IndexedDB.`;
        resolve(Array.from(fallback.values()));
      };
    } catch {
      lastError = `Failed to access ${storeName} in IndexedDB.`;
      resolve(Array.from(fallback.values()));
    }
  });
}

/** Upsert a single record into an object store. */
async function putIntoStore<T extends { id: string }>(
  storeName: string,
  item: T,
  fallback: Map<string, T>
): Promise<void> {
  fallback.set(item.id, item);
  const db = await openDb();
  if (!db) return;

  await new Promise<void>((resolve) => {
    try {
      const tx = db.transaction(storeName, 'readwrite');
      tx.objectStore(storeName).put(item);
      tx.oncomplete = () => resolve();
      tx.onerror = () => {
        lastError = `Failed to write ${storeName} to IndexedDB.`;
        resolve();
      };
    } catch {
      lastError = `Failed to write ${storeName} to IndexedDB.`;
      resolve();
    }
  });
}

/** Load cached cases from IndexedDB. */
export async function loadCachedCases(): Promise<CaseRecord[]> {
  return getAllFromStore<CaseRecord>(STORE_CASES, memoryCases);
}

/** Save or update a case in the offline cache. */
export async function saveCachedCase(record: CaseRecord): Promise<void> {
  await putIntoStore(STORE_CASES, record, memoryCases);
}

/** Replace cached cases from server hydration while keeping offline-first cache fresh. */
export async function replaceCachedCases(records: CaseRecord[]): Promise<void> {
  for (const item of records) {
    await saveCachedCase(item);
  }
}

/** Seed initial cases only if the local store is empty. */
export async function seedCasesIfEmpty(seed: CaseRecord[]): Promise<CaseRecord[]> {
  const existing = await loadCachedCases();
  if (existing.length > 0) return existing;

  for (const item of seed) {
    await saveCachedCase(item);
  }
  return seed;
}

/** Queue a mutation for background sync when network is available. */
export async function enqueueSyncMutation(mutation: SyncMutation): Promise<void> {
  await putIntoStore(STORE_SYNC, mutation, memorySync);
}

/** List all pending mutations in the sync queue. */
export async function listSyncQueue(): Promise<SyncMutation[]> {
  return getAllFromStore<SyncMutation>(STORE_SYNC, memorySync);
}

/** Remove a synced mutation from the queue. */
export async function dequeueSyncMutation(id: string): Promise<void> {
  memorySync.delete(id);
  const db = await openDb();
  if (!db) return;

  await new Promise<void>((resolve) => {
    try {
      const tx = db.transaction(STORE_SYNC, 'readwrite');
      tx.objectStore(STORE_SYNC).delete(id);
      tx.oncomplete = () => resolve();
      tx.onerror = () => resolve();
    } catch {
      resolve();
    }
  });
}

/** Flush queued mutations against `/api/v1/sync` with an in-flight mutex lock. */
export async function flushSyncQueue(): Promise<FlushResult> {
  if (flushInFlight) return flushInFlight;

  flushInFlight = (async (): Promise<FlushResult> => {
    if (typeof navigator !== 'undefined' && !navigator.onLine) {
      return { synced: 0, failed: 0, error: 'Offline. Sync deferred.' };
    }

    const pending = await listSyncQueue();
    if (pending.length === 0) {
      return { synced: 0, failed: 0, error: null };
    }

    let synced = 0;
    let failed = 0;
    let error: string | null = null;

    for (const item of pending) {
      try {
        const res = await fetch('/api/v1/sync', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(item),
        });
        if (res.ok) {
          await dequeueSyncMutation(item.id);
          synced += 1;
        } else {
          failed += 1;
          error = `Sync failed with HTTP ${res.status}.`;
          await putIntoStore(
            STORE_SYNC,
            { ...item, retries: item.retries + 1, lastError: error },
            memorySync
          );
          break;
        }
      } catch {
        failed += 1;
        error = 'Sync endpoint unreachable. Mutation stays queued.';
        await putIntoStore(
          STORE_SYNC,
          { ...item, retries: item.retries + 1, lastError: error },
          memorySync
        );
        break;
      }
    }

    return { synced, failed, error };
  })();

  try {
    return await flushInFlight;
  } finally {
    flushInFlight = null;
  }
}

/** Load bounded audit log entries sorted newest first. */
export async function loadAuditEntries(): Promise<AuditEntry[]> {
  const all = await getAllFromStore<AuditEntry>(STORE_AUDIT, memoryAudit);
  return all.sort((a, b) => b.timestamp.localeCompare(a.timestamp)).slice(0, MAX_AUDIT_ENTRIES);
}

/** Append an audit log entry and batch-trim excess entries in one transaction. */
export async function appendAuditEntry(entry: AuditEntry): Promise<void> {
  await putIntoStore(STORE_AUDIT, entry, memoryAudit);
  const all = await getAllFromStore<AuditEntry>(STORE_AUDIT, memoryAudit);
  if (all.length <= MAX_AUDIT_ENTRIES) return;

  const sorted = all.sort((a, b) => a.timestamp.localeCompare(b.timestamp));
  const excess = sorted.slice(0, all.length - MAX_AUDIT_ENTRIES);
  for (const old of excess) {
    memoryAudit.delete(old.id);
  }

  const db = await openDb();
  if (!db) return;

  await new Promise<void>((resolve) => {
    try {
      const tx = db.transaction(STORE_AUDIT, 'readwrite');
      const store = tx.objectStore(STORE_AUDIT);
      for (const old of excess) {
        store.delete(old.id);
      }
      tx.oncomplete = () => resolve();
      tx.onerror = () => resolve();
    } catch {
      resolve();
    }
  });
}

/** Update an existing audit entry (for example marking it undone). */
export async function updateAuditEntry(entry: AuditEntry): Promise<void> {
  await putIntoStore(STORE_AUDIT, entry, memoryAudit);
}
