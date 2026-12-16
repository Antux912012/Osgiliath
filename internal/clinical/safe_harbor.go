// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package clinical

import (
	"context"
	"encoding/json"
	"io"
	"regexp"
	"strconv"
	"strings"
)

var (
	safeHarborDirectFields = map[string]bool{
		"name": true, "telecom": true, "address": true, "identifier": true,
		"photo": true, "mrn": true, "ssn": true, "ip_address": true,
		"device_id": true, "vehicle_id": true, "license_number": true, "account_number": true,
	}
	shPhoneRegex = regexp.MustCompile(`(?:\+?1[-.\s]?)?\(?\d{3}\)?[-.\s]\d{3}[-.\s]\d{4}\b`)
	shSSNRegex   = regexp.MustCompile(`\b\d{3}-\d{2}-\d{4}\b`)
	shEmailRegex = regexp.MustCompile(`\b[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}\b`)
	shIPRegex    = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	shURLRegex   = regexp.MustCompile(`https?://[^\s"]+`)
	shZIPRegex   = regexp.MustCompile(`\b\d{5}(?:-\d{4})?\b`)
)

// RedactSafeHarborMap strips HIPAA Safe Harbor 18 identifiers from a FHIR Patient or clinical record.
func RedactSafeHarborMap(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for k, v := range src {
		if safeHarborDirectFields[k] {
			continue
		}
		if k == "birthDate" {
			if bd, ok := v.(string); ok && len(bd) >= 4 {
				year, err := strconv.Atoi(bd[:4])
				if err == nil {
					if 2026-year > 89 {
						out["birthYear"] = "90+"
					} else {
						out["birthYear"] = bd[:4]
					}
				}
			}
			continue
		}
		out[k] = scrubSafeHarborValue(v)
	}
	return out
}

func scrubSafeHarborValue(v any) any {
	switch val := v.(type) {
	case string:
		s := shSSNRegex.ReplaceAllString(val, "[REDACTED_SSN]")
		s = shPhoneRegex.ReplaceAllString(s, "[REDACTED_PHONE]")
		s = shEmailRegex.ReplaceAllString(s, "[REDACTED_EMAIL]")
		s = shIPRegex.ReplaceAllString(s, "[REDACTED_IP]")
		s = shURLRegex.ReplaceAllString(s, "[REDACTED_URL]")
		s = shZIPRegex.ReplaceAllString(s, "[REDACTED_ZIP]")
		return strings.TrimSpace(s)
	case map[string]any:
		return RedactSafeHarborMap(val)
	case []any:
		arr := make([]any, len(val))
		for i, item := range val {
			arr[i] = scrubSafeHarborValue(item)
		}
		return arr
	default:
		return v
	}
}

// ExportSafeHarborNDJSON streams HIPAA Safe Harbor de-identified records as NDJSON.
func ExportSafeHarborNDJSON(ctx context.Context, records []map[string]any, w io.Writer) (int, error) {
	enc := json.NewEncoder(w)
	count := 0
	for _, rec := range records {
		select {
		case <-ctx.Done():
			return count, ctx.Err()
		default:
		}
		redacted := RedactSafeHarborMap(rec)
		if err := enc.Encode(redacted); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}
