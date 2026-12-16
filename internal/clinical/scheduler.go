// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package clinical

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// MultiResourceBooking represents an atomic reservation across multiple resources.
type MultiResourceBooking struct {
	ID          string    `json:"id"`
	PatientID   string    `json:"patient_id"`
	ResourceIDs []string  `json:"resource_ids"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
}

// MultiResourceScheduler prevents partial double-bookings across practitioners, rooms, and devices.
type MultiResourceScheduler struct {
	mu       sync.Mutex
	bookings []MultiResourceBooking
}

// NewMultiResourceScheduler creates an atomic multi-resource scheduler.
func NewMultiResourceScheduler() *MultiResourceScheduler {
	return &MultiResourceScheduler{
		bookings: make([]MultiResourceBooking, 0, 32),
	}
}

// Book atomically reserves all requested resources for the given time window.
func (s *MultiResourceScheduler) Book(id, patientID string, resourceIDs []string, start, end time.Time) (MultiResourceBooking, error) {
	if id == "" || patientID == "" || len(resourceIDs) == 0 {
		return MultiResourceBooking{}, errors.New("Booking ID, patient ID, and resources are required.")
	}
	if !end.After(start) {
		return MultiResourceBooking{}, errors.New("End time must be after start time.")
	}

	reqSet := make(map[string]bool, len(resourceIDs))
	for _, r := range resourceIDs {
		reqSet[r] = true
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.bookings {
		if !(start.Before(existing.End) && end.After(existing.Start)) {
			continue
		}
		for _, er := range existing.ResourceIDs {
			if reqSet[er] {
				return MultiResourceBooking{}, fmt.Errorf("Resource %s is already booked in this window.", er)
			}
		}
	}

	b := MultiResourceBooking{
		ID:          id,
		PatientID:   patientID,
		ResourceIDs: append([]string(nil), resourceIDs...),
		Start:       start,
		End:         end,
	}
	s.bookings = append(s.bookings, b)
	return b, nil
}
