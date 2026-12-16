// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package travel

import (
	"errors"
	"math"
	"strings"
	"time"
)

// Money stores a monetary value in integer minor units to avoid float drift.
type Money struct {
	AmountMinor int64
	Currency    string
	MinorUnit   uint8
}

// NewMoney validates currency and constructs a Money value.
func NewMoney(amountMinor int64, currency string, minorUnit uint8) (Money, error) {
	code := strings.ToUpper(strings.TrimSpace(currency))
	if len(code) != 3 {
		return Money{}, errors.New("Currency must be a 3-letter ISO code.")
	}
	return Money{
		AmountMinor: amountMinor,
		Currency:    code,
		MinorUnit:   minorUnit,
	}, nil
}

// Add sums two Money values with matching currency and minor unit.
func (m Money) Add(other Money) (Money, error) {
	if m.Currency != other.Currency || m.MinorUnit != other.MinorUnit {
		return Money{}, errors.New("Money currency and minor unit must match.")
	}
	return Money{
		AmountMinor: m.AmountMinor + other.AmountMinor,
		Currency:    m.Currency,
		MinorUnit:   m.MinorUnit,
	}, nil
}

// Sub subtracts other from m when currency and minor unit match.
func (m Money) Sub(other Money) (Money, error) {
	if m.Currency != other.Currency || m.MinorUnit != other.MinorUnit {
		return Money{}, errors.New("Money currency and minor unit must match.")
	}
	return Money{
		AmountMinor: m.AmountMinor - other.AmountMinor,
		Currency:    m.Currency,
		MinorUnit:   m.MinorUnit,
	}, nil
}

// IsZero reports whether the monetary amount is zero.
func (m Money) IsZero() bool {
	return m.AmountMinor == 0
}

// TaxLine represents a single IATA tax or surcharge component.
type TaxLine struct {
	Code   string
	Amount Money
}

// FareBreakdown itemizes base fare, taxes, and agency or carrier fees.
type FareBreakdown struct {
	BaseFare Money
	Taxes    []TaxLine
	Fees     Money
}

// Total computes the full fare across base fare, taxes, and fees.
func (f FareBreakdown) Total() (Money, error) {
	total := f.BaseFare
	for _, tax := range f.Taxes {
		var err error
		total, err = total.Add(tax.Amount)
		if err != nil {
			return Money{}, err
		}
	}
	if f.Fees.Currency != "" {
		var err error
		total, err = total.Add(f.Fees)
		if err != nil {
			return Money{}, err
		}
	}
	return total, nil
}

// FXSnapshot records an immutable foreign-exchange rate at booking or settlement time.
type FXSnapshot struct {
	BaseCurrency  string
	QuoteCurrency string
	Rate          float64
	Source        string
	CapturedAt    time.Time
}

// Convert converts m from BaseCurrency to QuoteCurrency using the snapshot rate.
func (fx FXSnapshot) Convert(m Money, targetMinorUnit uint8) (Money, error) {
	base := strings.ToUpper(strings.TrimSpace(fx.BaseCurrency))
	quote := strings.ToUpper(strings.TrimSpace(fx.QuoteCurrency))
	if len(base) != 3 || len(quote) != 3 {
		return Money{}, errors.New("Snapshot currencies must be 3-letter ISO codes.")
	}
	if fx.Rate <= 0 {
		return Money{}, errors.New("FX rate must be positive.")
	}
	if strings.ToUpper(strings.TrimSpace(m.Currency)) != base {
		return Money{}, errors.New("Money currency does not match snapshot base currency.")
	}
	scaleDiff := math.Pow10(int(targetMinorUnit) - int(m.MinorUnit))
	converted := int64(math.Round(float64(m.AmountMinor) * fx.Rate * scaleDiff))
	return Money{
		AmountMinor: converted,
		Currency:    quote,
		MinorUnit:   targetMinorUnit,
	}, nil
}
