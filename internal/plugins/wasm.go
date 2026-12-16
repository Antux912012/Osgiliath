// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package plugins

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
)

// ResourceLimits constrains memory pages and execution time for sandboxed WASM plugins.
type ResourceLimits struct {
	MaxMemoryPages   uint32        `json:"max_memory_pages"`
	ExecutionTimeout time.Duration `json:"execution_timeout"`
}

// DefaultResourceLimits returns safe bounds for <= 8 GB RAM systems (16 MiB max WASM memory).
func DefaultResourceLimits() ResourceLimits {
	return ResourceLimits{
		MaxMemoryPages:   256,
		ExecutionTimeout: 2 * time.Second,
	}
}

// PluginManifest describes a sandboxed WASM plugin.
type PluginManifest struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Version     string         `json:"version"`
	Description string         `json:"description"`
	Entrypoint  string         `json:"entrypoint"`
	Permissions []string       `json:"permissions"`
	Limits      ResourceLimits `json:"limits"`
}

// Validate checks required manifest fields and applies default resource bounds.
func (m *PluginManifest) Validate() error {
	if m.ID == "" || m.Name == "" || m.Version == "" {
		return errors.New("Plugin ID, name, and version are required.")
	}
	if m.Entrypoint == "" {
		m.Entrypoint = "run"
	}
	if m.Limits.MaxMemoryPages == 0 {
		m.Limits.MaxMemoryPages = DefaultResourceLimits().MaxMemoryPages
	}
	if m.Limits.ExecutionTimeout <= 0 {
		m.Limits.ExecutionTimeout = DefaultResourceLimits().ExecutionTimeout
	}
	return nil
}

// WASMRunner manages manifests and executes WASM modules inside a memory-bounded wazero runtime.
type WASMRunner struct {
	mu        sync.RWMutex
	manifests map[string]PluginManifest
}

// NewWASMRunner creates a sandboxed WASM plugin runner.
func NewWASMRunner() *WASMRunner {
	return &WASMRunner{
		manifests: make(map[string]PluginManifest),
	}
}

// Register validates and stores a plugin manifest.
func (r *WASMRunner) Register(m PluginManifest) error {
	if err := m.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.manifests[m.ID] = m
	return nil
}

// List returns all registered plugin manifests.
func (r *WASMRunner) List() []PluginManifest {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]PluginManifest, 0, len(r.manifests))
	for _, m := range r.manifests {
		out = append(out, m)
	}
	return out
}

// Execute instantiates and runs a WASM module entrypoint with strict memory page limits.
func (r *WASMRunner) Execute(ctx context.Context, pluginID string, wasmBytes []byte, args ...uint64) ([]uint64, error) {
	if len(wasmBytes) == 0 {
		return nil, errors.New("WASM module bytes are required.")
	}
	r.mu.RLock()
	m, ok := r.manifests[pluginID]
	r.mu.RUnlock()
	if !ok {
		return nil, errors.New("Plugin manifest was not found.")
	}

	execCtx, cancel := context.WithTimeout(ctx, m.Limits.ExecutionTimeout)
	defer cancel()

	cfg := wazero.NewRuntimeConfig().
		WithMemoryLimitPages(m.Limits.MaxMemoryPages).
		WithCloseOnContextDone(true)
	rt := wazero.NewRuntimeWithConfig(execCtx, cfg)
	defer func() {
		_ = rt.Close(context.Background())
	}()

	mod, err := rt.InstantiateWithConfig(execCtx, wasmBytes, wazero.NewModuleConfig().WithName(m.ID))
	if err != nil {
		return nil, err
	}
	fn := mod.ExportedFunction(m.Entrypoint)
	if fn == nil {
		return nil, nil
	}
	return fn.Call(execCtx, args...)
}
