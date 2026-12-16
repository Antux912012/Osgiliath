// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

import type { RefObject } from 'react';
import type {
  AppMode,
  CaseListFilter,
  CaseRecord,
  TextDirection,
} from '../types/osgiliath';

interface CaseListProps {
  mode: AppMode;
  dir: TextDirection;
  cases: CaseRecord[];
  selectedId: string;
  searchQuery: string;
  listFilter: CaseListFilter;
  hiddenOnMobile: boolean;
  searchInputRef: RefObject<HTMLInputElement | null>;
  onSelect: (id: string) => void;
  onSearchChange: (q: string) => void;
  onListFilterChange: (filter: CaseListFilter) => void;
}

const FILTER_OPTIONS: { value: CaseListFilter; label: string }[] = [
  { value: 'all', label: 'All' },
  { value: 'open', label: 'Open' },
  { value: 'pending_customer', label: 'Pending customer' },
  { value: 'at_risk', label: 'At risk' },
  { value: 'renewal_30d', label: 'Renewal 30d' },
];

function formatMrr(cents: number): string {
  return `$${Math.round(cents / 100).toLocaleString('en-US')}`;
}

/** Left split-pane list of BPO cases or Clinical FHIR R4 patients. */
export function CaseList({
  mode,
  dir,
  cases,
  selectedId,
  searchQuery,
  listFilter,
  hiddenOnMobile,
  searchInputRef,
  onSelect,
  onSearchChange,
  onListFilterChange,
}: CaseListProps) {
  const heading =
    mode === 'clinical'
      ? 'Patients'
      : mode === 'sales'
        ? 'Deals'
        : mode === 'travel'
          ? 'PNR Cases'
          : 'Cases';

  const handleListKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    if (cases.length === 0) return;
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
    e.preventDefault();
    const idx = cases.findIndex((c) => c.id === selectedId);
    const delta = e.key === 'ArrowDown' ? 1 : -1;
    const nextIdx =
      idx === -1 ? 0 : (idx + delta + cases.length) % cases.length;
    onSelect(cases[nextIdx].id);
  };

  return (
    <aside
      className="pane pane-list"
      aria-label={heading}
      data-mobile-hidden={hiddenOnMobile ? 'true' : 'false'}
    >
      <div className="pane-header">
        <h2 className="pane-title">{heading}</h2>
        <span className="sync-text">{cases.length}</span>
      </div>

      <div className="list-controls">
        <input
          ref={searchInputRef}
          type="search"
          className="input"
          value={searchQuery}
          onChange={(e) => onSearchChange(e.target.value)}
          placeholder={
            mode === 'clinical'
              ? 'Filter patients or MRN (/)'
              : mode === 'sales'
                ? 'Filter deals or account (/)'
                : mode === 'travel'
                  ? 'Filter PNR or locator (/)'
                  : 'Filter cases or ID (/)'
          }
          aria-label="Filter list"
        />

        <select
          className="select"
          value={listFilter}
          onChange={(e) => onListFilterChange(e.target.value as CaseListFilter)}
          aria-label="Cohort filter"
        >
          {FILTER_OPTIONS.map((opt) => (
            <option key={opt.value} value={opt.value}>
              {opt.label}
            </option>
          ))}
        </select>
      </div>

      <div
        className="case-list-scroll"
        role="listbox"
        aria-label={heading}
        tabIndex={0}
        onKeyDown={handleListKeyDown}
      >
        {cases.length === 0 ? (
          <p className="pane-scroll" style={{ color: 'var(--nord4)' }}>
            No matching records. Clear the filter to view all items.
          </p>
        ) : (
          cases.map((item) => {
            const title = dir === 'rtl' ? item.subjectAr : item.subject;
            const name = dir === 'rtl' ? item.counterpartNameAr : item.counterpartName;
            return (
              <button
                key={item.id}
                type="button"
                role="option"
                aria-selected={item.id === selectedId}
                className="case-row"
                onClick={() => onSelect(item.id)}
              >
                <div className="case-row-top">
                  <span className="mono-id">{item.id}</span>
                  <span className={`actor-tag actor-${item.lastActor}`}>{item.lastActor}</span>
                </div>
                <div className="case-subject">{title}</div>
                <div className="case-meta">
                  <span>{name}</span>
                  <span className={`sla-${item.slaState}`}>{item.slaRemaining}</span>
                </div>
                {item.account && (
                  <div className="case-meta" style={{ fontFamily: 'var(--font-mono)' }}>
                    <span>MRR {formatMrr(item.account.mrrCents)}</span>
                    <span>H:{item.account.healthScore}</span>
                    <span>R:{item.account.renewalDate.slice(5)}</span>
                  </div>
                )}
              </button>
            );
          })
        )}
      </div>
    </aside>
  );
}
