// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

type ctxKey string

const tenantCtxKey ctxKey = "osgiliath_tenant_id"

// ErrMissingTenant reports that no tenant ID exists in context.
var ErrMissingTenant = errors.New("tenant ID missing from context")

// ErrInvalidTenantID reports a malformed tenant UUID.
var ErrInvalidTenantID = errors.New("tenant ID must be a valid UUID")

// WithTenant attaches a tenant ID to ctx.
func WithTenant(ctx context.Context, tenantID string) context.Context {
	return context.WithValue(ctx, tenantCtxKey, strings.TrimSpace(tenantID))
}

// TenantFromContext extracts the tenant ID from ctx.
func TenantFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	v, ok := ctx.Value(tenantCtxKey).(string)
	if !ok || strings.TrimSpace(v) == "" {
		return "", false
	}
	return v, true
}

// MustTenant returns the tenant ID or ErrMissingTenant.
func MustTenant(ctx context.Context) (string, error) {
	id, ok := TenantFromContext(ctx)
	if !ok {
		return "", ErrMissingTenant
	}
	return id, nil
}

// RLSSetLocalSQL builds a safe PostgreSQL SET LOCAL statement for app.tenant_id.
func RLSSetLocalSQL(tenantID string) (string, error) {
	clean := strings.TrimSpace(tenantID)
	if !isUUID(clean) {
		return "", ErrInvalidTenantID
	}
	return fmt.Sprintf("SET LOCAL app.tenant_id = '%s'", clean), nil
}

// isUUID validates canonical 8-4-4-4-12 hexadecimal UUID format.
func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
