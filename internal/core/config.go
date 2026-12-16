// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package core

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"strconv"
	"strings"
)

// Config holds runtime settings for Osgiliath.
type Config struct {
	Port             string
	Mode             string
	DatabaseURL      string
	RedisURL         string
	MasterKey        []byte
	BlindIndexKey    []byte
	ComplianceRegion string
	LocalAIOnly      bool
	MaxDBConns       int
	MaxMemoryMB      int
	EphemeralKeys    bool
}

// LoadConfig reads settings from environment variables with safe defaults.
func LoadConfig() (*Config, error) {
	port := getenvDefault("OSGILIATH_PORT", getenvDefault("PORT", "8080"))
	mode := strings.ToLower(getenvDefault("OSGILIATH_MODE", "standard"))
	if mode != "standard" && mode != "clinical" {
		return nil, errors.New("mode must be standard or clinical")
	}

	region := strings.ToUpper(getenvDefault("OSGILIATH_REGION", string(RegionEU)))
	if _, err := GetCompliancePack(region); err != nil {
		return nil, err
	}

	maxDBConns, err := parsePositiveInt(getenvDefault("OSGILIATH_MAX_DB_CONNS", "10"), "OSGILIATH_MAX_DB_CONNS")
	if err != nil {
		return nil, err
	}

	maxMemMB, err := parsePositiveInt(getenvDefault("OSGILIATH_MAX_MEMORY_MB", "512"), "OSGILIATH_MAX_MEMORY_MB")
	if err != nil {
		return nil, err
	}

	ephemeral := false
	masterKey, err := loadKey32("OSGILIATH_MASTER_KEY")
	if err != nil {
		return nil, err
	}
	if masterKey == nil {
		masterKey, err = randomKey32()
		if err != nil {
			return nil, err
		}
		ephemeral = true
	}

	blindKey, err := loadKey32("OSGILIATH_BLIND_KEY")
	if err != nil {
		return nil, err
	}
	if blindKey == nil {
		blindKey, err = randomKey32()
		if err != nil {
			return nil, err
		}
		ephemeral = true
	}

	localAI := strings.EqualFold(os.Getenv("OSGILIATH_LOCAL_AI_ONLY"), "true") ||
		os.Getenv("OSGILIATH_LOCAL_AI_ONLY") == "1"

	return &Config{
		Port:             port,
		Mode:             mode,
		DatabaseURL:      os.Getenv("DATABASE_URL"),
		RedisURL:         os.Getenv("REDIS_URL"),
		MasterKey:        masterKey,
		BlindIndexKey:    blindKey,
		ComplianceRegion: region,
		LocalAIOnly:      localAI,
		MaxDBConns:       maxDBConns,
		MaxMemoryMB:      maxMemMB,
		EphemeralKeys:    ephemeral,
	}, nil
}

func getenvDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func parsePositiveInt(raw, name string) (int, error) {
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return 0, errors.New(name + " must be a positive integer")
	}
	return v, nil
}

func loadKey32(envName string) ([]byte, error) {
	raw := strings.TrimSpace(os.Getenv(envName))
	if raw == "" {
		return nil, nil
	}
	b, err := hex.DecodeString(raw)
	if err != nil || len(b) != 32 {
		return nil, errors.New(envName + " must be a 64-char hex key")
	}
	return b, nil
}

func randomKey32() ([]byte, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}
