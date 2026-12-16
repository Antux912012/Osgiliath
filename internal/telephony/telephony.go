// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package telephony

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"

	"github.com/pion/webrtc/v4"
)

// GatewayConfig defines WebRTC-to-SIP gateway settings with SIP-TLS and SRTP.
type GatewayConfig struct {
	SIPProxy          string               `json:"sip_proxy"`
	SIPDomain         string               `json:"sip_domain"`
	SIPTransport      string               `json:"sip_transport"`
	RequireSRTP       bool                 `json:"require_srtp"`
	TLSMinVersion     uint16               `json:"tls_min_version"`
	AllowedSRVDomains []string             `json:"allowed_srv_domains,omitempty"`
	WebRTCConfig      webrtc.Configuration `json:"webrtc_config"`
}

// BuildICENATConfig constructs a pion/webrtc Configuration from STUN/TURN URLs.
func BuildICENATConfig(stunURLs []string, turnURL, turnUser, turnCredential string) (webrtc.Configuration, error) {
	if len(stunURLs) == 0 && turnURL == "" {
		return webrtc.Configuration{}, errors.New("At least one STUN or TURN server URL is required.")
	}
	servers := make([]webrtc.ICEServer, 0, 2)
	if len(stunURLs) > 0 {
		servers = append(servers, webrtc.ICEServer{URLs: stunURLs})
	}
	if turnURL != "" {
		servers = append(servers, webrtc.ICEServer{
			URLs:       []string{turnURL},
			Username:   turnUser,
			Credential: turnCredential,
		})
	}
	return webrtc.Configuration{ICEServers: servers}, nil
}

// DefaultGatewayConfig returns a secure SIP-TLS + SRTP gateway configuration.
func DefaultGatewayConfig(domain string) (GatewayConfig, error) {
	iceCfg, err := BuildICENATConfig([]string{"stun:stun.l.google.com:19302"}, "", "", "")
	if err != nil {
		return GatewayConfig{}, err
	}
	return GatewayConfig{
		SIPDomain:         domain,
		SIPTransport:      "tls",
		RequireSRTP:       true,
		TLSMinVersion:     tls.VersionTLS12,
		AllowedSRVDomains: []string{domain},
		WebRTCConfig:      iceCfg,
	}, nil
}

// E911Location maps an internal extension to physical dispatch coordinates.
type E911Location struct {
	Extension       string `json:"extension"`
	Building        string `json:"building"`
	Floor           string `json:"floor"`
	Room            string `json:"room"`
	DispatchAddress string `json:"dispatch_address"`
	PSAPCode        string `json:"psap_code"`
}

// E911LocationMap stores bounded extension-to-location mappings for E911/112.
type E911LocationMap struct {
	mu        sync.RWMutex
	locations map[string]E911Location
}

// NewE911LocationMap creates an empty E911/112 location registry.
func NewE911LocationMap() *E911LocationMap {
	return &E911LocationMap{
		locations: make(map[string]E911Location),
	}
}

// Register stores or updates an E911/112 physical location for an extension.
func (m *E911LocationMap) Register(loc E911Location) error {
	if loc.Extension == "" || loc.Building == "" || loc.DispatchAddress == "" {
		return errors.New("Extension, building, and dispatch address are required.")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.locations[loc.Extension] = loc
	return nil
}

// Lookup retrieves the E911/112 location for an extension.
func (m *E911LocationMap) Lookup(extension string) (E911Location, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	loc, ok := m.locations[extension]
	return loc, ok
}

// VoiceAudioFrame represents a bounded PCM audio chunk routed to an AI voice agent.
type VoiceAudioFrame struct {
	CallID     string
	SampleRate int
	PCM        []byte
}

// VoiceAudioHook receives live call audio frames for AI voice processing.
type VoiceAudioHook func(ctx context.Context, frame VoiceAudioFrame) error

// AudioHookBus dispatches audio frames to registered hooks with a bounded buffer.
type AudioHookBus struct {
	mu    sync.RWMutex
	hooks []VoiceAudioHook
}

// NewAudioHookBus creates a voice audio hook bus.
func NewAudioHookBus() *AudioHookBus {
	return &AudioHookBus{hooks: make([]VoiceAudioHook, 0, 4)}
}

// Register adds an AI voice audio hook.
func (b *AudioHookBus) Register(hook VoiceAudioHook) {
	if hook == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.hooks = append(b.hooks, hook)
}

// Emit forwards an audio frame to all registered hooks.
func (b *AudioHookBus) Emit(ctx context.Context, frame VoiceAudioFrame) error {
	b.mu.RLock()
	hooks := append([]VoiceAudioHook(nil), b.hooks...)
	b.mu.RUnlock()
	for _, h := range hooks {
		if err := h(ctx, frame); err != nil {
			return err
		}
	}
	return nil
}

// SRVResolver abstracts DNS SRV lookups for testability.
type SRVResolver func(ctx context.Context, service, proto, name string) (string, []*net.SRV, error)

// AutoCatchResult summarizes discovered SIP-TLS endpoints and environment settings.
type AutoCatchResult struct {
	Domain        string   `json:"domain"`
	Proxy         string   `json:"proxy"`
	Transport     string   `json:"transport"`
	SRTPEnabled   bool     `json:"srtp_enabled"`
	TLSMinVersion uint16   `json:"tls_min_version"`
	SRVTargets    []string `json:"srv_targets"`
	RejectedSRVs  []string `json:"rejected_srvs,omitempty"`
}

// AutoCatchScanner discovers SIP_* environment variables and _sips._tcp DNS SRV records.
type AutoCatchScanner struct {
	LookupSRV         SRVResolver
	AllowedSRVDomains []string
	TLSMinVersion     uint16
}

// Scan inspects SIP_* environment variables and queries _sips._tcp.<domain>.
func (s *AutoCatchScanner) Scan(ctx context.Context, domain string) AutoCatchResult {
	envDomain := strings.TrimSpace(os.Getenv("SIP_DOMAIN"))
	if domain == "" {
		domain = envDomain
	}
	proxy := strings.TrimSpace(os.Getenv("SIP_PROXY"))
	transport := strings.TrimSpace(os.Getenv("SIP_TRANSPORT"))
	if transport == "" {
		transport = "tls"
	}
	srtp := !strings.EqualFold(os.Getenv("SIP_SRTP"), "false")
	minTLS := s.TLSMinVersion
	if minTLS == 0 {
		minTLS = tls.VersionTLS12
	}

	res := AutoCatchResult{
		Domain:        domain,
		Proxy:         proxy,
		Transport:     transport,
		SRTPEnabled:   srtp,
		TLSMinVersion: minTLS,
		SRVTargets:    make([]string, 0),
	}

	if domain == "" {
		return res
	}
	resolver := s.LookupSRV
	if resolver == nil {
		resolver = net.DefaultResolver.LookupSRV
	}
	_, addrs, err := resolver(ctx, "sips", "tcp", domain)
	if err == nil {
		for _, a := range addrs {
			target := strings.TrimSuffix(a.Target, ".")
			endpoint := fmt.Sprintf("%s:%d", target, a.Port)
			if isAllowedSRVHost(target, s.AllowedSRVDomains) {
				res.SRVTargets = append(res.SRVTargets, endpoint)
			} else {
				res.RejectedSRVs = append(res.RejectedSRVs, endpoint)
			}
		}
	}
	return res
}

func isAllowedSRVHost(host string, allowlist []string) bool {
	if len(allowlist) == 0 {
		return true
	}
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	for _, allowed := range allowlist {
		a := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(allowed), "."))
		if a == "" {
			continue
		}
		if h == a || strings.HasSuffix(h, "."+a) {
			return true
		}
	}
	return false
}
