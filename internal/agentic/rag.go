// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package agentic

import (
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
)

// KnowledgeDoc represents an indexed document chunk in the hybrid RAG store.
type KnowledgeDoc struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	Title     string    `json:"title"`
	Content   string    `json:"content"`
	SourceURI string    `json:"source_uri"`
	Embedding []float64 `json:"embedding,omitempty"`
}

// Citation provides mandatory grounding metadata for RAG responses.
type Citation struct {
	DocumentID string  `json:"document_id"`
	Title      string  `json:"title"`
	Snippet    string  `json:"snippet"`
	SourceURI  string  `json:"source_uri"`
	Score      float64 `json:"score"`
}

// HybridRAGStore combines BM25 lexical scoring with cosine vector similarity.
type HybridRAGStore struct {
	mu      sync.RWMutex
	maxDocs int
	scrub   bool
	docs    []KnowledgeDoc
}

// NewHybridRAGStore creates a bounded in-memory hybrid RAG store.
func NewHybridRAGStore(maxDocs int) *HybridRAGStore {
	if maxDocs <= 0 {
		maxDocs = 2048
	}
	return &HybridRAGStore{
		maxDocs: maxDocs,
		docs:    make([]KnowledgeDoc, 0, 64),
	}
}

// SetScrubPII enables or disables automatic PII/PHI scrubbing on Upsert.
func (s *HybridRAGStore) SetScrubPII(enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scrub = enabled
}

// UpsertScrubbed masks PII/PHI in title and content before indexing.
func (s *HybridRAGStore) UpsertScrubbed(doc KnowledgeDoc) error {
	doc.Title, _ = ScrubPII(doc.Title)
	doc.Content, _ = ScrubPII(doc.Content)
	return s.upsertInternal(doc, false)
}

// Upsert indexes a document chunk while respecting the memory bound.
func (s *HybridRAGStore) Upsert(doc KnowledgeDoc) error {
	return s.upsertInternal(doc, true)
}

func (s *HybridRAGStore) upsertInternal(doc KnowledgeDoc, checkScrub bool) error {
	if doc.ID == "" || doc.TenantID == "" || doc.Content == "" {
		return errors.New("Document ID, tenant ID, and content are required.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if checkScrub && s.scrub {
		doc.Title, _ = ScrubPII(doc.Title)
		doc.Content, _ = ScrubPII(doc.Content)
	}
	for i := range s.docs {
		if s.docs[i].ID == doc.ID && s.docs[i].TenantID == doc.TenantID {
			s.docs[i] = doc
			return nil
		}
	}
	if len(s.docs) >= s.maxDocs {
		s.docs = s.docs[1:]
	}
	s.docs = append(s.docs, doc)
	return nil
}

// Search returns ranked citations for a tenant query using hybrid BM25 + vector scoring.
func (s *HybridRAGStore) Search(tenantID, query string, queryVec []float64, topK int) ([]Citation, error) {
	if tenantID == "" || strings.TrimSpace(query) == "" {
		return nil, errors.New("Tenant ID and query are required.")
	}
	if topK <= 0 {
		topK = 3
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	queryTerms := tokenize(query)
	if len(queryTerms) == 0 {
		return nil, errors.New("Query has no searchable terms.")
	}

	var citations []Citation
	for _, d := range s.docs {
		if d.TenantID != tenantID {
			continue
		}
		bm25 := bm25Score(queryTerms, d.Content+" "+d.Title)
		vec := 0.0
		if len(queryVec) > 0 && len(d.Embedding) == len(queryVec) {
			vec = cosineSimilarity(queryVec, d.Embedding)
		}
		combined := 0.6*bm25 + 0.4*vec
		if combined <= 0 {
			continue
		}
		snippet := d.Content
		if len(snippet) > 160 {
			snippet = snippet[:160] + "..."
		}
		citations = append(citations, Citation{
			DocumentID: d.ID,
			Title:      d.Title,
			Snippet:    snippet,
			SourceURI:  d.SourceURI,
			Score:      combined,
		})
	}

	sort.Slice(citations, func(i, j int) bool {
		return citations[i].Score > citations[j].Score
	})
	if len(citations) > topK {
		citations = citations[:topK]
	}
	return citations, nil
}

func tokenize(s string) []string {
	fields := strings.Fields(strings.ToLower(s))
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		trimmed := strings.Trim(f, ".,;:!?\"'()[]{}")
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func bm25Score(queryTerms []string, doc string) float64 {
	docTerms := tokenize(doc)
	if len(docTerms) == 0 {
		return 0
	}
	freq := make(map[string]int, len(docTerms))
	for _, t := range docTerms {
		freq[t]++
	}
	const k1 = 1.5
	score := 0.0
	for _, qt := range queryTerms {
		tf := float64(freq[qt])
		if tf == 0 {
			continue
		}
		score += (tf * (k1 + 1)) / (tf + k1)
	}
	return score / float64(len(queryTerms))
}

func cosineSimilarity(a, b []float64) float64 {
	var dot, normA, normB float64
	for i := range a {
		dot += a[i] * b[i]
		normA += a[i] * a[i]
		normB += b[i] * b[i]
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}
