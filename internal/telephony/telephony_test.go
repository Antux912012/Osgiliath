// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package telephony

import (
	"context"
	"net"
	"testing"
)

func TestGatewayAndE911(t *testing.T) {
	cfg, err := DefaultGatewayConfig("pbx.osgiliath.local")
	if err != nil {
		t.Fatalf("DefaultGatewayConfig failed: %v", err)
	}
	if !cfg.RequireSRTP || cfg.SIPTransport != "tls" || len(cfg.WebRTCConfig.ICEServers) == 0 {
		t.Fatalf("unexpected gateway config: %+v", cfg)
	}

	locMap := NewE911LocationMap()
	if err := locMap.Register(E911Location{
		Extension:       "1042",
		Building:        "North Wing",
		Floor:           "3",
		Room:            "308",
		DispatchAddress: "100 Clinic Way",
		PSAPCode:        "US-CA-01",
	}); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	loc, ok := locMap.Lookup("1042")
	if !ok || loc.Room != "308" {
		t.Fatalf("unexpected E911 lookup: %+v ok=%v", loc, ok)
	}
}

func TestAudioHookAndAutoCatch(t *testing.T) {
	bus := NewAudioHookBus()
	var frames int
	bus.Register(func(ctx context.Context, frame VoiceAudioFrame) error {
		frames++
		return nil
	})
	if err := bus.Emit(context.Background(), VoiceAudioFrame{CallID: "c1", SampleRate: 16000, PCM: []byte{1, 2}}); err != nil {
		t.Fatalf("Emit failed: %v", err)
	}
	if frames != 1 {
		t.Fatalf("expected 1 audio frame, got %d", frames)
	}

	t.Setenv("SIP_PROXY", "sip.example.com:5061")
	t.Setenv("SIP_TRANSPORT", "tls")
	scanner := AutoCatchScanner{
		AllowedSRVDomains: []string{"example.com"},
		LookupSRV: func(ctx context.Context, service, proto, name string) (string, []*net.SRV, error) {
			if service != "sips" || proto != "tcp" {
				t.Fatalf("unexpected SRV query: _%s._%s.%s", service, proto, name)
			}
			return "", []*net.SRV{
				{Target: "sbc1.example.com.", Port: 5061},
				{Target: "rogue.attacker.net.", Port: 5061},
			}, nil
		},
	}
	res := scanner.Scan(context.Background(), "example.com")
	if res.Proxy != "sip.example.com:5061" || len(res.SRVTargets) != 1 || res.SRVTargets[0] != "sbc1.example.com:5061" {
		t.Fatalf("unexpected AutoCatch result: %+v", res)
	}
	if len(res.RejectedSRVs) != 1 || res.RejectedSRVs[0] != "rogue.attacker.net:5061" {
		t.Fatalf("expected rogue SRV target to be rejected: %+v", res)
	}
}
