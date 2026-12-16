// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package auth

import "strings"

// Role constants supported by Osgiliath RBAC.
const (
	RoleAdmin      = "admin"
	RoleSupervisor = "supervisor"
	RoleAgent      = "agent"
	RoleClinician  = "clinician"
	RoleAuditor    = "auditor"
	RoleAIBot      = "ai_bot"
	RoleReadOnly   = "readonly"
)

// rbacPolicy maps role -> resource -> allowed actions.
var rbacPolicy = map[string]map[string]map[string]bool{
	RoleAdmin: {
		"*": {"*": true},
	},
	RoleSupervisor: {
		"cases":     {"read": true, "create": true, "update": true, "assign": true, "export": true},
		"pipeline":  {"read": true, "create": true, "update": true, "rollback": true},
		"calendar":  {"read": true, "create": true, "update": true, "delete": true},
		"audit":     {"read": true},
		"compliance": {"read": true, "dsar": true},
	},
	RoleAgent: {
		"cases":    {"read": true, "create": true, "update": true},
		"pipeline": {"read": true, "create": true, "update": true},
		"calendar": {"read": true, "create": true, "update": true},
	},
	RoleClinician: {
		"cases":    {"read": true, "create": true, "update": true},
		"pipeline": {"read": true, "update": true},
		"calendar": {"read": true, "create": true, "update": true},
	},
	RoleAuditor: {
		"audit":      {"read": true, "verify": true},
		"cases":      {"read": true},
		"compliance": {"read": true, "dsar": true},
	},
	RoleAIBot: {
		"cases":    {"read": true, "triage": true, "draft": true},
		"pipeline": {"read": true},
		"calendar": {"read": true},
	},
	RoleReadOnly: {
		"cases":    {"read": true},
		"pipeline": {"read": true},
		"calendar": {"read": true},
	},
}

// CanAccess evaluates whether role may perform action on resource.
func CanAccess(role, resource, action string) bool {
	r := strings.ToLower(strings.TrimSpace(role))
	res := strings.ToLower(strings.TrimSpace(resource))
	act := strings.ToLower(strings.TrimSpace(action))

	resources, ok := rbacPolicy[r]
	if !ok {
		return false
	}
	if wildcardActions, ok := resources["*"]; ok {
		if wildcardActions["*"] || wildcardActions[act] {
			return true
		}
	}
	actions, ok := resources[res]
	if !ok {
		return false
	}
	return actions["*"] || actions[act]
}
