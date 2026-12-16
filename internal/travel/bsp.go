// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package travel

import (
	"context"
	"errors"
	"strings"

	"github.com/Antux912012/osgiliath/internal/audit"
)

// BSPTransaction represents one IATA BSP/ARC billing report line.
type BSPTransaction struct {
	ID              string
	RecordLocator   string
	DocumentNumber  string
	Type            string // "TKTT" | "RFND" | "EMDS" | "ACMA" | "ADMA"
	ReportedAmount  Money
	SettledAmount   Money
	ReportingPeriod string
}

// BSPDiscrepancy describes a mismatch between reported and settled BSP amounts.
type BSPDiscrepancy struct {
	DocumentNumber string
	Reason         string
	DeltaMinor     int64
	Currency       string
}

// BSPReconciliationReport summarizes BSP settlement checks and links the audit entry.
type BSPReconciliationReport struct {
	TenantID      string
	Period        string
	TotalReported int
	Matched       int
	Discrepancies []BSPDiscrepancy
	AuditEntrySeq int64
}

// BSPReconcile compares reported vs settled BSP transactions and logs an audit entry.
func BSPReconcile(
	ctx context.Context,
	ledger *audit.Ledger,
	tenantID, actorID string,
	actorType audit.ActorType,
	period string,
	txns []BSPTransaction,
) (BSPReconciliationReport, error) {
	if ledger == nil {
		return BSPReconciliationReport{}, errors.New("Audit ledger is required.")
	}
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(actorID) == "" {
		return BSPReconciliationReport{}, errors.New("Tenant ID and actor ID are required.")
	}
	if strings.TrimSpace(period) == "" {
		return BSPReconciliationReport{}, errors.New("Reporting period is required.")
	}

	report := BSPReconciliationReport{
		TenantID:      tenantID,
		Period:        period,
		TotalReported: len(txns),
	}

	for _, tx := range txns {
		if tx.ReportedAmount.Currency != tx.SettledAmount.Currency || tx.ReportedAmount.MinorUnit != tx.SettledAmount.MinorUnit {
			report.Discrepancies = append(report.Discrepancies, BSPDiscrepancy{
				DocumentNumber: tx.DocumentNumber,
				Reason:         "Currency mismatch between reported and settled amounts.",
				DeltaMinor:     tx.ReportedAmount.AmountMinor,
				Currency:       tx.ReportedAmount.Currency,
			})
			continue
		}
		diff := tx.SettledAmount.AmountMinor - tx.ReportedAmount.AmountMinor
		if diff != 0 {
			report.Discrepancies = append(report.Discrepancies, BSPDiscrepancy{
				DocumentNumber: tx.DocumentNumber,
				Reason:         "Settled amount differs from reported amount.",
				DeltaMinor:     diff,
				Currency:       tx.ReportedAmount.Currency,
			})
			continue
		}
		report.Matched++
	}

	entry, err := ledger.Append(ctx, tenantID, actorID, actorType, "bsp.reconcile", "bsp_period", period)
	if err != nil {
		return BSPReconciliationReport{}, err
	}
	report.AuditEntrySeq = entry.Seq
	return report, nil
}
