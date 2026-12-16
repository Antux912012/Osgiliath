// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package travel

import (
	"errors"
	"strings"
	"time"
)

// Supported GDS and NDC distribution providers.
const (
	GDSAmadeus    = "amadeus"
	GDSSabre      = "sabre"
	GDSTravelport = "travelport"
	GDSNDCDirect  = "ndc_direct"
)

// Supported PNR lifecycle statuses.
const (
	PNRStatusConfirmed = "confirmed"
	PNRStatusTicketed  = "ticketed"
	PNRStatusDisrupted = "disrupted"
	PNRStatusRebooked  = "rebooked"
	PNRStatusCancelled = "cancelled"
	PNRStatusRefunded  = "refunded"
)

// Passenger represents one traveler in a PNR.
type Passenger struct {
	ID        string
	GivenName string
	Surname   string
	PTC       string // "ADT" | "CHD" | "INF"
	FFPNumber string
}

// Segment represents one flight leg in a PNR itinerary.
type Segment struct {
	ID           string
	Carrier      string // 2-letter IATA airline code
	FlightNumber string
	Origin       string // 3-letter IATA airport code
	Dest         string // 3-letter IATA airport code
	DepartureAt  time.Time
	ArrivalAt    time.Time
	Cabin        string // "economy" | "premium_economy" | "business" | "first"
	FareBasis    string
	Status       string // "HK" | "HX" | "UN" | "TK" | "RR"
}

// PNR represents a Passenger Name Record or NDC order.
type PNR struct {
	RecordLocator string
	TenantID      string
	GDSProvider   string // "amadeus" | "sabre" | "travelport" | "ndc_direct"
	NDCOrderID    string
	Passengers    []Passenger
	Segments      []Segment
	TicketNumbers []string
	EMDs          []string
	Status        string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// IsValidGDSProvider reports whether provider is a supported GDS or NDC source.
func IsValidGDSProvider(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case GDSAmadeus, GDSSabre, GDSTravelport, GDSNDCDirect:
		return true
	default:
		return false
	}
}

// ValidatePNR checks required PNR fields and IATA segment codes.
func ValidatePNR(p PNR) error {
	if strings.TrimSpace(p.RecordLocator) == "" {
		return errors.New("Record locator is required.")
	}
	if !IsValidGDSProvider(p.GDSProvider) {
		return errors.New("GDS provider must be amadeus, sabre, travelport, or ndc_direct.")
	}
	for _, seg := range p.Segments {
		if len(strings.TrimSpace(seg.Carrier)) != 2 {
			return errors.New("Segment carrier must be a 2-letter IATA code.")
		}
		if len(strings.TrimSpace(seg.Origin)) != 3 || len(strings.TrimSpace(seg.Dest)) != 3 {
			return errors.New("Segment origin and destination must be 3-letter IATA codes.")
		}
		if !seg.ArrivalAt.IsZero() && !seg.DepartureAt.IsZero() && seg.ArrivalAt.Before(seg.DepartureAt) {
			return errors.New("Segment arrival time must not precede departure time.")
		}
	}
	return nil
}
