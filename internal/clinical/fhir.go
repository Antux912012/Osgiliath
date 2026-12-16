// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package clinical

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
)

// ResourceProfile defines required fields and excluded roles per FHIR R4 resource.
type ResourceProfile struct {
	RequiredFields             []string
	MinimumNecessaryExclude    map[string]bool
}

var defaultProfiles = map[string]ResourceProfile{
	"Patient": {
		RequiredFields: []string{"resourceType", "id", "name"},
	},
	"Practitioner": {
		RequiredFields: []string{"resourceType", "id", "name"},
	},
	"Appointment": {
		RequiredFields: []string{"resourceType", "id", "status", "start", "end", "participant"},
	},
	"Encounter": {
		RequiredFields: []string{"resourceType", "id", "status", "class", "subject"},
	},
	"Observation": {
		RequiredFields:          []string{"resourceType", "id", "status", "code", "subject"},
		MinimumNecessaryExclude: map[string]bool{"receptionist": true, "scheduling_bot": true},
	},
	"Consent": {
		RequiredFields: []string{"resourceType", "id", "status", "scope", "patient"},
	},
	"MedicationRequest": {
		RequiredFields: []string{"resourceType", "id", "status", "subject"},
	},
	"AllergyIntolerance": {
		RequiredFields: []string{"resourceType", "id", "patient"},
	},
	"Schedule": {
		RequiredFields: []string{"resourceType", "id", "actor"},
	},
	"Slot": {
		RequiredFields: []string{"resourceType", "id", "schedule", "status", "start", "end"},
	},
}

// CheckMinimumNecessary enforces HIPAA Minimum Necessary RBAC on FHIR resources.
func CheckMinimumNecessary(role, resourceType string) error {
	prof, ok := defaultProfiles[resourceType]
	if !ok {
		return fmt.Errorf("Unsupported FHIR resource type %s.", resourceType)
	}
	if prof.MinimumNecessaryExclude[strings.ToLower(strings.TrimSpace(role))] {
		return fmt.Errorf("Role %s cannot access %s under minimum-necessary policy.", role, resourceType)
	}
	return nil
}

// ValidateFHIRResource checks that resourceType and required fields are present.
func ValidateFHIRResource(resourceType string, res map[string]any) error {
	prof, ok := defaultProfiles[resourceType]
	if !ok {
		return fmt.Errorf("Unsupported FHIR resource type %s.", resourceType)
	}
	if rt, _ := res["resourceType"].(string); rt != resourceType {
		return fmt.Errorf("Resource type must equal %s.", resourceType)
	}
	for _, f := range prof.RequiredFields {
		v, exists := res[f]
		if !exists || v == nil {
			return fmt.Errorf("Missing required field %s.", f)
		}
		if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
			return fmt.Errorf("Required field %s cannot be empty.", f)
		}
	}
	return nil
}

// FHIRStore provides bounded in-memory storage and HTTP handlers for FHIR R4 resources.
type FHIRStore struct {
	mu         sync.RWMutex
	maxPerType int
	data       map[string]map[string]map[string]any
	breakGlass *BreakGlassManager
}

// NewFHIRStore creates a bounded FHIR R4 store.
func NewFHIRStore(maxPerType int, bg *BreakGlassManager) *FHIRStore {
	if maxPerType <= 0 {
		maxPerType = 1024
	}
	data := make(map[string]map[string]map[string]any, len(defaultProfiles))
	for rt := range defaultProfiles {
		data[rt] = make(map[string]map[string]any)
	}
	return &FHIRStore{
		maxPerType: maxPerType,
		data:       data,
		breakGlass: bg,
	}
}

// Put validates and stores a FHIR R4 resource.
func (s *FHIRStore) Put(resourceType string, res map[string]any) error {
	if err := ValidateFHIRResource(resourceType, res); err != nil {
		return err
	}
	id, _ := res["id"].(string)
	s.mu.Lock()
	defer s.mu.Unlock()
	bucket := s.data[resourceType]
	if _, exists := bucket[id]; !exists && len(bucket) >= s.maxPerType {
		for k := range bucket {
			delete(bucket, k)
			break
		}
	}
	bucket[id] = res
	return nil
}

// List returns all stored resources of a type.
func (s *FHIRStore) List(resourceType string) ([]map[string]any, error) {
	if _, ok := defaultProfiles[resourceType]; !ok {
		return nil, errors.New("Unsupported FHIR resource type.")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	bucket := s.data[resourceType]
	out := make([]map[string]any, 0, len(bucket))
	for _, v := range bucket {
		out = append(out, v)
	}
	return out, nil
}

// Get retrieves a single resource by type and ID.
func (s *FHIRStore) Get(resourceType, id string) (map[string]any, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	bucket, ok := s.data[resourceType]
	if !ok {
		return nil, false
	}
	res, found := bucket[id]
	return res, found
}

// ServeHTTP handles /fhir/r4/{ResourceType} and /fhir/r4/{ResourceType}/{id}.
func (s *FHIRStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/fhir/r4/")
	parts := strings.Split(strings.Trim(trimmed, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeOperationOutcome(w, http.StatusNotFound, "FHIR resource type is required.")
		return
	}
	resourceType := parts[0]
	if _, ok := defaultProfiles[resourceType]; !ok {
		writeOperationOutcome(w, http.StatusNotFound, "Unsupported FHIR resource type.")
		return
	}

	role := r.Header.Get("X-Role")
	bgToken := r.Header.Get("X-Break-Glass-Token")
	hasBreakGlass := s.breakGlass != nil && bgToken != "" && s.breakGlass.Validate(bgToken)
	if !hasBreakGlass {
		effectiveRole := role
		if effectiveRole == "" && resourceType == "Observation" {
			effectiveRole = "anonymous"
		}
		if effectiveRole != "" {
			if err := CheckMinimumNecessary(effectiveRole, resourceType); err != nil {
				writeOperationOutcome(w, http.StatusForbidden, err.Error())
				return
			}
		}
	}

	switch r.Method {
	case http.MethodGet:
		if len(parts) == 2 {
			item, ok := s.Get(resourceType, parts[1])
			if !ok {
				writeOperationOutcome(w, http.StatusNotFound, "FHIR resource was not found.")
				return
			}
			writeFHIRJSON(w, http.StatusOK, item)
			return
		}
		items, _ := s.List(resourceType)
		bundle := map[string]any{
			"resourceType": "Bundle",
			"type":         "searchset",
			"total":        len(items),
			"entry":        items,
		}
		writeFHIRJSON(w, http.StatusOK, bundle)

	case http.MethodPost:
		body, err := io.ReadAll(io.LimitReader(r.Body, 1024*1024))
		if err != nil {
			writeOperationOutcome(w, http.StatusBadRequest, "Cannot read FHIR payload.")
			return
		}
		var res map[string]any
		if err := json.Unmarshal(body, &res); err != nil {
			writeOperationOutcome(w, http.StatusBadRequest, "Invalid FHIR JSON payload.")
			return
		}
		if err := s.Put(resourceType, res); err != nil {
			writeOperationOutcome(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		writeFHIRJSON(w, http.StatusCreated, res)

	default:
		writeOperationOutcome(w, http.StatusMethodNotAllowed, "HTTP method is not allowed.")
	}
}

func writeFHIRJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/fhir+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeOperationOutcome(w http.ResponseWriter, status int, msg string) {
	writeFHIRJSON(w, status, map[string]any{
		"resourceType": "OperationOutcome",
		"issue": []map[string]any{
			{
				"severity":    "error",
				"code":        "processing",
				"diagnostics": msg,
			},
		},
	})
}
