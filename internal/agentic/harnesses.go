// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package agentic

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"
)

// HarnessEndpoint describes a discovered local or cloud AI runtime.
type HarnessEndpoint struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	BaseURL   string `json:"base_url"`
	ProbePath string `json:"probe_path"`
	Available bool   `json:"available"`
	LatencyMS int64  `json:"latency_ms"`
}

// DefaultLocalHarnesses returns the five standard local inference endpoints.
func DefaultLocalHarnesses() []HarnessEndpoint {
	return []HarnessEndpoint{
		{Name: "ollama", Kind: "local", BaseURL: "http://127.0.0.1:11434", ProbePath: "/api/tags"},
		{Name: "vllm", Kind: "local", BaseURL: "http://127.0.0.1:8000", ProbePath: "/v1/models"},
		{Name: "localai", Kind: "local", BaseURL: "http://127.0.0.1:8080", ProbePath: "/v1/models"},
		{Name: "llamacpp", Kind: "local", BaseURL: "http://127.0.0.1:8081", ProbePath: "/v1/models"},
		{Name: "lmstudio", Kind: "local", BaseURL: "http://127.0.0.1:1234", ProbePath: "/v1/models"},
	}
}

// DiscoverHarnesses probes local AI harnesses concurrently with a bounded timeout.
func DiscoverHarnesses(ctx context.Context, client *http.Client, targets ...HarnessEndpoint) []HarnessEndpoint {
	if len(targets) == 0 {
		targets = DefaultLocalHarnesses()
	}
	if client == nil {
		client = &http.Client{Timeout: 500 * time.Millisecond}
	}

	results := make([]HarnessEndpoint, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func(idx int, ep HarnessEndpoint) {
			defer wg.Done()
			probeCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
			defer cancel()

			start := time.Now()
			req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, ep.BaseURL+ep.ProbePath, nil)
			if err == nil {
				resp, reqErr := client.Do(req)
				if reqErr == nil {
					_ = resp.Body.Close()
					if resp.StatusCode >= 200 && resp.StatusCode < 400 {
						ep.Available = true
					}
				}
			}
			ep.LatencyMS = time.Since(start).Milliseconds()
			results[idx] = ep
		}(i, t)
	}
	wg.Wait()
	return results
}

// CloudAIConfig defines SSO and OAuth2 settings for cloud AI providers.
type CloudAIConfig struct {
	Provider    string   `json:"provider"`
	ClientID    string   `json:"client_id"`
	AuthURL     string   `json:"auth_url"`
	TokenURL    string   `json:"token_url"`
	RedirectURI string   `json:"redirect_uri"`
	Scopes      []string `json:"scopes"`
	PKCEEnabled bool     `json:"pkce_enabled"`
	TenantID    string   `json:"tenant_id"`
}

// Validate checks that required Cloud AI SSO/OAuth fields are present.
func (c CloudAIConfig) Validate() error {
	if c.Provider == "" {
		return errors.New("Cloud AI provider is required.")
	}
	if c.ClientID == "" || c.AuthURL == "" || c.TokenURL == "" {
		return errors.New("OAuth client ID, auth URL, and token URL are required.")
	}
	return nil
}
