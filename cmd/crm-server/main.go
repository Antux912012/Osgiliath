// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package main

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Antux912012/osgiliath/internal/admincp"
	"github.com/Antux912012/osgiliath/internal/agentic"
	"github.com/Antux912012/osgiliath/internal/audit"
	"github.com/Antux912012/osgiliath/internal/cache"
	"github.com/Antux912012/osgiliath/internal/calendar"
	"github.com/Antux912012/osgiliath/internal/cases"
	"github.com/Antux912012/osgiliath/internal/clinical"
	"github.com/Antux912012/osgiliath/internal/core"
	"github.com/Antux912012/osgiliath/internal/db"
	"github.com/Antux912012/osgiliath/internal/livechat"
	"github.com/Antux912012/osgiliath/internal/marketing"
	"github.com/Antux912012/osgiliath/internal/pipeline"
	"github.com/Antux912012/osgiliath/internal/plugins"
	"github.com/Antux912012/osgiliath/internal/qa"
	"github.com/Antux912012/osgiliath/internal/telephony"
	"github.com/Antux912012/osgiliath/internal/travel"
)

type serverDeps struct {
	caseStore     *cases.Store
	auditLedger   *audit.Ledger
	pipelineBoard *pipeline.Board
	cacheStore    *cache.Store
	calEngine     *calendar.SyncEngine
	dbConnector   *db.Connector
	breaker       *agentic.CircuitBreaker
	hitlQueue     *agentic.HITLQueue
	ragStore      *agentic.HybridRAGStore
	mcpServer     *agentic.MCPServer
	triageBot     *agentic.TriageRouterBot
	qaMetrics     *qa.MetricsTracker
	bgManager     *clinical.BreakGlassManager
	fhirStore     *clinical.FHIRStore
	wasmRunner    *plugins.WASMRunner
	webhookDisp   *plugins.WebhookDispatcher
	autoCatch     *telephony.AutoCatchScanner
	adminStore    *admincp.AdminStore
	campaignMgr   *marketing.CampaignManager
	chatRouter    *livechat.ChannelRouter
	aiOps         *livechat.AIAssistantOps
	gdsRegistry   *travel.GDSRegistry
}

func newServerDeps() *serverDeps {
	cacheStore, err := cache.NewStore(os.Getenv("REDIS_URL"))
	if err != nil {
		log.Printf("Redis unavailable, using in-memory cache: %v", err)
		cacheStore, _ = cache.NewStore("")
	}
	calEngine, _ := calendar.NewSyncEngine(cacheStore)
	breaker := agentic.NewCircuitBreaker(12, 3)
	hitlQueue := agentic.NewHITLQueue(512)
	ragStore := agentic.NewHybridRAGStore(2048)
	ragStore.SetScrubPII(true)

	bgManager := clinical.NewBreakGlassManager(func(a clinical.PrivacyOfficerAlert) {
		log.Printf("PRIVACY_ALERT actor=%s patient=%s reason=%q", a.ActorID, a.PatientID, a.Reason)
	})

	adminStore, err := admincp.NewAdminStoreFromEnv()
	if err != nil {
		var devKEK [32]byte
		_, _ = rand.Read(devKEK[:])
		adminStore, err = admincp.NewAdminStore(filepath.Join(os.TempDir(), "osgiliath-admin.enc"), devKEK[:])
		if err != nil {
			log.Fatalf("AdminStore init failed: %v", err)
		}
	}
	if adminEmail := os.Getenv("OSGILIATH_ADMIN_EMAIL"); adminEmail != "" {
		if adminPass := os.Getenv("OSGILIATH_ADMIN_PASSWORD"); adminPass != "" {
			_ = adminStore.CreateAdmin(adminEmail, adminPass, "superadmin")
		}
	}
	chatRouter := livechat.NewChannelRouter(10000)

	return &serverDeps{
		caseStore:     cases.NewStore(),
		auditLedger:   audit.NewLedger(),
		pipelineBoard: pipeline.NewBoard(),
		cacheStore:    cacheStore,
		calEngine:     calEngine,
		dbConnector:   db.NewConnector(),
		breaker:       breaker,
		hitlQueue:     hitlQueue,
		ragStore:      ragStore,
		mcpServer:     agentic.NewMCPServer(breaker),
		triageBot:     &agentic.TriageRouterBot{RAG: ragStore, HITL: hitlQueue},
		qaMetrics:     qa.NewMetricsTracker(),
		bgManager:     bgManager,
		fhirStore:     clinical.NewFHIRStore(1024, bgManager),
		wasmRunner:    plugins.NewWASMRunner(),
		webhookDisp:   plugins.NewWebhookDispatcher(),
		autoCatch:     &telephony.AutoCatchScanner{},
		adminStore:    adminStore,
		campaignMgr:   marketing.NewCampaignManager(10000),
		chatRouter:    chatRouter,
		aiOps:         livechat.NewAIAssistantOps(chatRouter, 2048),
		gdsRegistry:   travel.NewGDSRegistry(12, 3, 20, 40),
	}
}

func buildMux(d *serverDeps) *http.ServeMux {
	mux := http.NewServeMux()

	// System & Auth
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		cacheOK := d.cacheStore.Ping(r.Context()) == nil
		writeJSON(w, http.StatusOK, map[string]any{
			"status":   "ok",
			"version":  "4.0.0",
			"memory":   "256MiB-limit",
			"cache_ok": cacheOK,
		})
	})

	mux.HandleFunc("POST /api/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Email string `json:"email"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil || req.Email == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Email is required."})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"token": "osgiliath-session-token",
			"user":  map[string]string{"email": req.Email, "role": "clinician"},
		})
	})

	// Cases & Shift Handoffs
	mux.HandleFunc("GET /api/v1/cases", func(w http.ResponseWriter, r *http.Request) {
		tenantID := tenantFromRequest(r)
		status := r.URL.Query().Get("status")
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		items, total := d.caseStore.ListPaged(r.Context(), tenantID, status, offset, limit)
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "offset": offset, "limit": limit})
	})

	mux.HandleFunc("POST /api/v1/cases", func(w http.ResponseWriter, r *http.Request) {
		var c cases.Case
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&c); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid case payload."})
			return
		}
		if c.TenantID == "" {
			c.TenantID = tenantFromRequest(r)
		}
		created, err := d.caseStore.Create(r.Context(), c)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		_, _ = d.auditLedger.Append(r.Context(), created.TenantID, actorFromRequest(r), audit.ActorHuman, "case.create", "case", created.ID)
		writeJSON(w, http.StatusCreated, created)
	})

	mux.HandleFunc("PATCH /api/v1/cases/{id}", func(w http.ResponseWriter, r *http.Request) {
		tenantID := tenantFromRequest(r)
		caseID := r.PathValue("id")
		var patch cases.CasePatch
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid case patch."})
			return
		}
		updated, err := d.caseStore.Update(r.Context(), tenantID, caseID, patch)
		if err != nil {
			if errors.Is(err, cases.ErrVersionConflict) {
				writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		_, _ = d.auditLedger.Append(r.Context(), tenantID, actorFromRequest(r), audit.ActorHuman, "case.update", "case", caseID)
		w.Header().Set("ETag", `W/"v`+strconv.FormatUint(updated.Version, 10)+`"`)
		writeJSON(w, http.StatusOK, updated)
	})

	mux.HandleFunc("POST /api/v1/cases/{id}/presence", func(w http.ResponseWriter, r *http.Request) {
		caseID := r.PathValue("id")
		tenantID := tenantFromRequest(r)
		actor := actorFromRequest(r)
		key := "presence:" + tenantID + ":" + caseID + ":" + actor
		_ = d.cacheStore.Set(r.Context(), key, []byte(time.Now().UTC().Format(time.RFC3339)), 30*time.Second)
		writeJSON(w, http.StatusOK, map[string]any{"case_id": caseID, "actor_id": actor, "ttl_sec": 30})
	})

	mux.HandleFunc("POST /api/v1/cases/{id}/merge", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			DuplicateIDs []string `json:"duplicate_ids"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid merge payload."})
			return
		}
		merged, err := d.caseStore.MergeCases(r.Context(), tenantFromRequest(r), r.PathValue("id"), req.DuplicateIDs)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, merged)
	})

	mux.HandleFunc("POST /api/v1/cases/{id}/split", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			NoteIDs   []string `json:"note_ids"`
			NewCaseID string   `json:"new_case_id"`
			NewTitle  string   `json:"new_title"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid split payload."})
			return
		}
		if req.NewCaseID == "" {
			req.NewCaseID = "split-" + strconv.FormatInt(time.Now().UnixNano(), 10)
		}
		split, err := d.caseStore.SplitCase(r.Context(), tenantFromRequest(r), r.PathValue("id"), req.NewCaseID, req.NewTitle, req.NoteIDs)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusCreated, split)
	})

	mux.HandleFunc("POST /api/v1/cases/route", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TenantID string               `json:"tenant_id"`
			CaseID   string               `json:"case_id"`
			Agents   []cases.AgentProfile `json:"agents"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid route payload."})
			return
		}
		if req.TenantID == "" {
			req.TenantID = tenantFromRequest(r)
		}
		c, err := d.caseStore.Get(r.Context(), req.TenantID, req.CaseID)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		agent, err := cases.RouteCase(r.Context(), c, req.Agents, time.Now().UTC())
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		updated, err := d.caseStore.Update(r.Context(), req.TenantID, req.CaseID, cases.CasePatch{
			AssignedActorID: &agent.ID,
			ActorType:       &agent.ActorType,
		})
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"case": updated, "agent": agent})
	})

	mux.HandleFunc("POST /api/v1/cases/bulk-reassign", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TenantID   string   `json:"tenant_id"`
			CaseIDs    []string `json:"case_ids"`
			AssigneeID string   `json:"assignee_id"`
			ActorType  string   `json:"actor_type"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid bulk reassign payload."})
			return
		}
		if req.TenantID == "" {
			req.TenantID = tenantFromRequest(r)
		}
		count, err := d.caseStore.BulkReassign(r.Context(), req.TenantID, req.CaseIDs, req.AssigneeID, req.ActorType)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		_, _ = d.auditLedger.Append(r.Context(), req.TenantID, actorFromRequest(r), audit.ActorHuman, "case.bulk_reassign", "case", req.AssigneeID)
		writeJSON(w, http.StatusOK, map[string]any{"reassigned": count})
	})

	mux.HandleFunc("GET /api/v1/cases/sla-alerts", func(w http.ResponseWriter, r *http.Request) {
		alerts := d.caseStore.EvaluateSLATiers(tenantFromRequest(r), time.Now().UTC())
		writeJSON(w, http.StatusOK, map[string]any{"alerts": alerts})
	})

	mux.HandleFunc("POST /api/v1/shifts/handoff", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TenantID string `json:"tenant_id"`
			CaseID   string `json:"case_id"`
			Summary  string `json:"summary"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil || req.CaseID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Case ID and summary are required."})
			return
		}
		if req.TenantID == "" {
			req.TenantID = tenantFromRequest(r)
		}
		actor := actorFromRequest(r)
		err := d.caseStore.AddNote(r.Context(), req.TenantID, req.CaseID, cases.PaneNote{
			Pane:       "handoff",
			AuthorID:   actor,
			AuthorType: string(audit.ActorHuman),
			Body:       req.Summary,
		})
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		_, _ = d.auditLedger.Append(r.Context(), req.TenantID, actor, audit.ActorHuman, "shift.handoff", "case", req.CaseID)
		writeJSON(w, http.StatusOK, map[string]any{"status": "handed_off", "case_id": req.CaseID})
	})

	// Pipeline
	mux.HandleFunc("GET /api/v1/pipeline/stages", func(w http.ResponseWriter, r *http.Request) {
		tenantID := tenantFromRequest(r)
		stageID := r.URL.Query().Get("stage_id")
		if stageID == "" {
			stageID = "lead"
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"stages": []string{"lead", "qualified", "proposal", "closed_won", "intake", "triage", "treatment", "discharge"},
			"items":  d.pipelineBoard.ListByStage(r.Context(), tenantID, stageID),
		})
	})

	mux.HandleFunc("POST /api/v1/pipeline/import", func(w http.ResponseWriter, r *http.Request) {
		tenantID := tenantFromRequest(r)
		track := pipeline.TrackType(r.URL.Query().Get("track"))
		if track == "" {
			track = pipeline.TrackSales
		}
		res, err := d.pipelineBoard.ImportCSV(r.Context(), tenantID, track, http.MaxBytesReader(w, r.Body, 2*1024*1024))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("GET /api/v1/pipeline/scorecard", func(w http.ResponseWriter, r *http.Request) {
		sc := d.pipelineBoard.TenantScorecard(tenantFromRequest(r))
		writeJSON(w, http.StatusOK, sc)
	})

	// GDO & Pharma Distribution
	mux.HandleFunc("POST /api/v1/orders/validate-line", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			GTIN string `json:"gtin"`
			Qty  int    `json:"qty"`
			MOQ  int    `json:"moq"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid order line payload."})
			return
		}
		if err := pipeline.ValidateOrderLine(req.GTIN, req.Qty, req.MOQ); err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"valid": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"valid": true, "gtin": req.GTIN, "qty": req.Qty})
	})

	mux.HandleFunc("POST /api/v1/distribution/cold-chain/alerts", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TenantID   string  `json:"tenant_id"`
			ShipmentID string  `json:"shipment_id"`
			TempC      float64 `json:"temp_c"`
			MinC       float64 `json:"min_c"`
			MaxC       float64 `json:"max_c"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid cold-chain payload."})
			return
		}
		if req.TenantID == "" {
			req.TenantID = tenantFromRequest(r)
		}
		if req.MaxC <= req.MinC {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Max temperature must exceed min temperature."})
			return
		}
		// Excursion check (ready to delegate to core.EvaluateColdChain once exported in internal/core).
		excursion := req.TempC < req.MinC || req.TempC > req.MaxC
		if excursion {
			_, _ = d.auditLedger.Append(r.Context(), req.TenantID, actorFromRequest(r), audit.ActorAIBot, "cold_chain.excursion", "shipment", req.ShipmentID)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"excursion": excursion,
			"temp_c":    req.TempC,
			"min_c":     req.MinC,
			"max_c":     req.MaxC,
		})
	})

	// Calendar
	mux.HandleFunc("GET /api/v1/calendar/events", func(w http.ResponseWriter, r *http.Request) {
		items, _ := d.fhirStore.List("Appointment")
		writeJSON(w, http.StatusOK, map[string]any{"events": items})
	})

	mux.HandleFunc("POST /api/v1/calendar/events", func(w http.ResponseWriter, r *http.Request) {
		var ev calendar.Event
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&ev); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid calendar event."})
			return
		}
		if ev.TenantID == "" {
			ev.TenantID = tenantFromRequest(r)
		}
		booked, err := d.calEngine.BookEvent(r.Context(), ev)
		if err != nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusCreated, booked)
	})

	// Agentic AI & MCP
	mux.HandleFunc("GET /api/v1/agentic/harnesses", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"harnesses": agentic.DiscoverHarnesses(r.Context(), nil)})
	})

	mux.HandleFunc("POST /api/v1/agentic/copilot", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TenantID string `json:"tenant_id"`
			Text     string `json:"text"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid JSON payload."})
			return
		}
		if req.TenantID == "" {
			req.TenantID = tenantFromRequest(r)
		}
		scrubbed, _ := agentic.ScrubPII(req.Text)
		wrapped := agentic.WrapUntrusted("copilot_input", scrubbed)
		act, err := d.triageBot.RouteCase(r.Context(), req.TenantID, wrapped)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, act)
	})

	mux.HandleFunc("GET /api/v1/agentic/hitl", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"items": d.hitlQueue.ListPending(r.URL.Query().Get("tenant_id"))})
	})

	mux.HandleFunc("POST /api/v1/agentic/hitl/{id}/decide", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Approver string `json:"approver"`
			Approved bool   `json:"approved"`
			Note     string `json:"note"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid decision payload."})
			return
		}
		if req.Approver == "" {
			req.Approver = actorFromRequest(r)
		}
		item, err := d.hitlQueue.Decide(r.PathValue("id"), req.Approver, req.Approved, req.Note)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		_, _ = d.auditLedger.Append(r.Context(), item.TenantID, req.Approver, audit.ActorHuman, "hitl.decide", "hitl", item.ID)
		writeJSON(w, http.StatusOK, item)
	})

	mux.HandleFunc("POST /mcp", d.mcpServer.HTTPHandler())

	// QA Scoring & Metrics
	mux.HandleFunc("POST /api/v1/qa/score", func(w http.ResponseWriter, r *http.Request) {
		var req qa.ScoreRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid QA score request."})
			return
		}
		res, err := qa.ScoreInteraction(req)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		csatVal := 3
		npsVal := 6
		if res.Passed {
			csatVal = 5
			npsVal = 9
		}
		d.qaMetrics.RecordOutcome(req.TenantID, req.Channel, req.Domain, csatVal, npsVal, res.Passed)
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("GET /api/v1/qa/metrics", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, d.qaMetrics.Summary(tenantFromRequest(r)))
	})

	// System Databases & Redis
	mux.HandleFunc("GET /api/v1/system/databases", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"connectors": d.dbConnector.ListDrivers()})
	})

	mux.HandleFunc("POST /api/v1/system/databases", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			DSN string `json:"dsn"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil || req.DSN == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Database DSN is required."})
			return
		}
		conn, err := d.dbConnector.Open(r.Context(), req.DSN)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		defer func() { _ = conn.Close() }()
		if err := d.dbConnector.HealthCheck(r.Context(), conn); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"connected": false, "driver": conn.Driver, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"connected": true, "driver": conn.Driver, "protocol": conn.Protocol})
	})

	mux.HandleFunc("POST /api/v1/system/redis/flush", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Key string `json:"key"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req)
		if req.Key != "" {
			if err := d.cacheStore.Del(r.Context(), req.Key); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"flushed": true, "remote_redis": d.cacheStore.IsRemote()})
	})

	// Audit & Compliance
	mux.HandleFunc("GET /api/v1/audit", func(w http.ResponseWriter, r *http.Request) {
		entries := d.auditLedger.Entries()
		valid := audit.VerifyChain(entries) == nil
		writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "chain_valid": valid})
	})

	mux.HandleFunc("POST /api/v1/clinical/break-glass", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ActorID   string `json:"actor_id"`
			PatientID string `json:"patient_id"`
			Reason    string `json:"reason"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid break-glass request."})
			return
		}
		tok, err := d.bgManager.Activate(req.ActorID, req.PatientID, req.Reason, 30*time.Minute)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, tok)
	})

	mux.HandleFunc("GET /api/v1/clinical/export/safe-harbor", func(w http.ResponseWriter, r *http.Request) {
		patients, _ := d.fhirStore.List("Patient")
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.WriteHeader(http.StatusOK)
		_, _ = clinical.ExportSafeHarborNDJSON(r.Context(), patients, w)
	})

	mux.HandleFunc("POST /api/v1/compliance/dsar", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TenantID   string         `json:"tenant_id"`
			SubjectRef string         `json:"subject_ref"`
			Region     string         `json:"region"`
			Records    map[string]any `json:"records"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid DSAR request."})
			return
		}
		if req.TenantID == "" {
			req.TenantID = tenantFromRequest(r)
		}
		if req.Region == "" {
			req.Region = "EU"
		}
		exp, err := core.BuildDSARExport(req.TenantID, req.SubjectRef, req.Region, req.Records)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, exp)
	})

	mux.HandleFunc("GET /api/v1/compliance/packs", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"packs": core.ListCompliancePacks()})
	})

	mux.HandleFunc("POST /api/v1/compliance/qbr", func(w http.ResponseWriter, r *http.Request) {
		tenantID := tenantFromRequest(r)
		writeJSON(w, http.StatusOK, map[string]any{
			"tenant_id":   tenantID,
			"generated":   time.Now().UTC(),
			"scorecard":   d.pipelineBoard.TenantScorecard(tenantID),
			"qa_metrics":  d.qaMetrics.Summary(tenantID),
			"sla_alerts":  d.caseStore.EvaluateSLATiers(tenantID, time.Now().UTC()),
		})
	})

	// Offline Queue Sync
	mux.HandleFunc("POST /api/v1/sync", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TenantID string `json:"tenant_id"`
			Ops      []struct {
				Type string `json:"type"`
				ID   string `json:"id"`
			} `json:"ops"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid sync payload."})
			return
		}
		if req.TenantID == "" {
			req.TenantID = tenantFromRequest(r)
		}
		_, _ = d.auditLedger.Append(r.Context(), req.TenantID, actorFromRequest(r), audit.ActorHuman, "offline.sync", "sync", strconv.Itoa(len(req.Ops)))
		writeJSON(w, http.StatusOK, map[string]any{"synced": len(req.Ops), "server_time": time.Now().UTC()})
	})

	// Telephony & Plugins
	mux.HandleFunc("GET /api/v1/telephony/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, d.autoCatch.Scan(r.Context(), r.URL.Query().Get("domain")))
	})

	mux.HandleFunc("GET /api/v1/plugins", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"wasm_plugins": d.wasmRunner.List(),
			"connectors":   plugins.StarterConnectors(),
		})
	})

	mux.HandleFunc("GET /api/v1/webhooks/dlq", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"entries": d.webhookDisp.ListDLQ()})
	})
	mux.HandleFunc("POST /api/v1/webhooks/dlq/{id}/replay", func(w http.ResponseWriter, r *http.Request) {
		if err := d.webhookDisp.ReplayDLQ(r.Context(), r.PathValue("id")); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "requeued"})
	})

	// Dedicated Encrypted Admin Control Panel DB & Industry Feature Flags
	mux.HandleFunc("POST /api/v1/admin/login", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Email    string `json:"email"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid admin login payload."})
			return
		}
		user, err := d.adminStore.Authenticate(req.Email, req.Password)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid admin credentials."})
			return
		}
		tok, err := d.adminStore.IssueToken(user.Email, 8*time.Hour)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"token": tok, "admin": user})
	})

	mux.HandleFunc("GET /api/v1/admin/flags", func(w http.ResponseWriter, r *http.Request) {
		flags, err := d.adminStore.GetFlags(tenantFromRequest(r))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"tenant_id": tenantFromRequest(r), "flags": flags, "known": admincp.KnownFlags()})
	})

	mux.HandleFunc("PUT /api/v1/admin/flags", func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		claims, err := d.adminStore.VerifyToken(tok)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Admin token is required."})
			return
		}
		var req struct {
			TenantID string `json:"tenant_id"`
			Flag     string `json:"flag"`
			Enabled  bool   `json:"enabled"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid flag payload."})
			return
		}
		if req.TenantID == "" {
			req.TenantID = tenantFromRequest(r)
		}
		if err := d.adminStore.SetFlag(req.TenantID, req.Flag, req.Enabled, claims.Email); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		flags, _ := d.adminStore.GetFlags(req.TenantID)
		writeJSON(w, http.StatusOK, map[string]any{"tenant_id": req.TenantID, "flags": flags})
	})

	// Marketing Campaigns
	mux.HandleFunc("GET /api/v1/marketing/campaigns", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"campaigns": d.campaignMgr.List(tenantFromRequest(r))})
	})
	mux.HandleFunc("POST /api/v1/marketing/campaigns", func(w http.ResponseWriter, r *http.Request) {
		var c marketing.Campaign
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024)).Decode(&c); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid campaign payload."})
			return
		}
		if c.TenantID == "" {
			c.TenantID = tenantFromRequest(r)
		}
		created, err := d.campaignMgr.Create(c)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusCreated, created)
	})
	mux.HandleFunc("POST /api/v1/marketing/campaigns/{id}/launch", func(w http.ResponseWriter, r *http.Request) {
		if err := d.campaignMgr.Launch(r.PathValue("id"), true); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		st, _ := d.campaignMgr.Stats(r.PathValue("id"))
		writeJSON(w, http.StatusOK, st)
	})
	mux.HandleFunc("POST /api/v1/marketing/campaigns/{id}/pause", func(w http.ResponseWriter, r *http.Request) {
		if err := d.campaignMgr.Pause(r.PathValue("id")); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		st, _ := d.campaignMgr.Stats(r.PathValue("id"))
		writeJSON(w, http.StatusOK, st)
	})

	// Omnichannel Live Chat (WhatsApp, Viber, Telegram, WeChat) & AI CRM Ops
	mux.HandleFunc("POST /api/v1/webhooks/inbound/{channel}", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Cannot read webhook body."})
			return
		}
		ch := livechat.Channel(strings.ToLower(r.PathValue("channel")))
		msg, err := livechat.NormalizeWebhook(tenantFromRequest(r), ch, body)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		sess, err := d.chatRouter.OpenSession(msg.TenantID, msg.Channel, msg.ExternalUserID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"message": msg, "session": sess})
	})
	mux.HandleFunc("POST /api/v1/livechat/ai-ops", func(w http.ResponseWriter, r *http.Request) {
		var req livechat.OperationRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid AI operation payload."})
			return
		}
		if req.TenantID == "" {
			req.TenantID = tenantFromRequest(r)
		}
		rec, err := d.aiOps.Execute(r.Context(), req)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		_, _ = d.auditLedger.Append(r.Context(), req.TenantID, req.ActorID, audit.ActorAIBot, "livechat."+req.Operation, "session", req.SessionID)
		writeJSON(w, http.StatusOK, rec)
	})

	// Travel GDS & EU261/DOT Disruption Engine
	mux.HandleFunc("GET /api/v1/pnr/{locator}", func(w http.ResponseWriter, r *http.Request) {
		provider := r.URL.Query().Get("provider")
		if provider == "" {
			provider = "amadeus"
		}
		pnr, err := d.gdsRegistry.RetrievePNR(r.Context(), provider, actorFromRequest(r), r.PathValue("locator"))
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, pnr)
	})
	mux.HandleFunc("POST /api/v1/pnr/{locator}/rebook", func(w http.ResponseWriter, r *http.Request) {
		var req travel.RebookRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid rebook payload."})
			return
		}
		req.RecordLocator = r.PathValue("locator")
		if req.TenantID == "" {
			req.TenantID = tenantFromRequest(r)
		}
		res, err := travel.RebookPNR(r.Context(), d.cacheStore, d.gdsRegistry, req)
		if err != nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
	mux.HandleFunc("POST /api/v1/disruptions/evaluate", func(w http.ResponseWriter, r *http.Request) {
		var in travel.DisruptionInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid disruption payload."})
			return
		}
		dec, err := travel.EvaluateDutyOfCare(in)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, dec)
	})

	// HL7 FHIR R4 routes
	mux.Handle("/fhir/r4/", d.fhirStore)

	// Optional static SPA serving from ./web/dist
	if info, err := os.Stat("./web/dist"); err == nil && info.IsDir() {
		mux.Handle("/", spaHandler("./web/dist"))
	}

	return mux
}

func main() {
	// Cap Go heap + runtime memory to 256 MiB for <= 8 GB RAM deployments.
	debug.SetMemoryLimit(256 << 20)

	deps := newServerDeps()
	handler := withMiddleware(buildMux(deps), newIPRateLimiter(60, 120))

	addr := os.Getenv("OSGILIATH_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		log.Printf("Osgiliath server listening on %s", addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server failed: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
	_ = deps.cacheStore.Close()
}

// withMiddleware adds X-Request-ID, per-IP rate limiting, and gzip compression.
func withMiddleware(next http.Handler, limiter *ipRateLimiter) http.Handler {
	gzipPool := &sync.Pool{
		New: func() any {
			return gzip.NewWriter(io.Discard)
		},
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := r.Header.Get("X-Request-ID")
		if reqID == "" {
			var b [8]byte
			_, _ = rand.Read(b[:])
			reqID = "req-" + hex.EncodeToString(b[:])
		}
		w.Header().Set("X-Request-ID", reqID)

		if limiter != nil && !limiter.allow(clientIP(r)) {
			w.Header().Set("Retry-After", "1")
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "Rate limit exceeded."})
			return
		}

		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			gz := gzipPool.Get().(*gzip.Writer)
			gz.Reset(w)
			defer func() {
				_ = gz.Close()
				gzipPool.Put(gz)
			}()
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Add("Vary", "Accept-Encoding")
			next.ServeHTTP(&gzipResponseWriter{ResponseWriter: w, Writer: gz}, r)
			return
		}

		next.ServeHTTP(w, r)
	})
}

type gzipResponseWriter struct {
	http.ResponseWriter
	io.Writer
}

func (g *gzipResponseWriter) Write(b []byte) (int, error) {
	return g.Writer.Write(b)
}

type tokenBucket struct {
	tokens     float64
	lastRefill time.Time
}

type ipRateLimiter struct {
	mu      sync.Mutex
	rate    float64
	burst   float64
	buckets map[string]*tokenBucket
}

func newIPRateLimiter(ratePerSec, burst int) *ipRateLimiter {
	return &ipRateLimiter{
		rate:    float64(ratePerSec),
		burst:   float64(burst),
		buckets: make(map[string]*tokenBucket),
	}
}

func (l *ipRateLimiter) allow(ip string) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.buckets) >= 4096 {
		for k := range l.buckets {
			delete(l.buckets, k)
			break
		}
	}
	b, ok := l.buckets[ip]
	if !ok {
		l.buckets[ip] = &tokenBucket{tokens: l.burst - 1, lastRefill: now}
		return true
	}
	elapsed := now.Sub(b.lastRefill).Seconds()
	b.tokens += elapsed * l.rate
	if b.tokens > l.burst {
		b.tokens = l.burst
	}
	b.lastRefill = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func tenantFromRequest(r *http.Request) string {
	if t := strings.TrimSpace(r.Header.Get("X-Tenant-ID")); t != "" {
		return t
	}
	if t := strings.TrimSpace(r.URL.Query().Get("tenant_id")); t != "" {
		return t
	}
	return "default"
}

func actorFromRequest(r *http.Request) string {
	if a := strings.TrimSpace(r.Header.Get("X-Actor-ID")); a != "" {
		return a
	}
	return "system"
}

func spaHandler(distDir string) http.Handler {
	fs := http.FileServer(http.Dir(distDir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/fhir/") {
			http.NotFound(w, r)
			return
		}
		target := filepath.Join(distDir, filepath.Clean(r.URL.Path))
		if info, err := os.Stat(target); err == nil && !info.IsDir() {
			fs.ServeHTTP(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(distDir, "index.html"))
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
