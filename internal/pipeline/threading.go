// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package pipeline

import (
	"sort"
	"strings"
	"time"
)

// EmailMessage holds RFC-5322 headers and content for threading.
type EmailMessage struct {
	MessageID  string
	InReplyTo  string
	References []string
	Subject    string
	From       string
	Body       string
	SentAt     time.Time
}

// EmailThread groups related messages under a root Message-ID.
type EmailThread struct {
	RootID   string
	Subject  string
	Messages []EmailMessage
}

// ThreadEmails groups messages using RFC-5322 Message-ID, In-Reply-To, and References.
func ThreadEmails(messages []EmailMessage) []*EmailThread {
	if len(messages) == 0 {
		return nil
	}

	parentOf := make(map[string]string, len(messages))
	byID := make(map[string]EmailMessage, len(messages))
	order := make([]string, 0, len(messages))

	for _, m := range messages {
		id := normalizeMsgID(m.MessageID)
		if id == "" {
			continue
		}
		m.MessageID = id
		m.InReplyTo = normalizeMsgID(m.InReplyTo)
		byID[id] = m
		order = append(order, id)

		if m.InReplyTo != "" {
			parentOf[id] = m.InReplyTo
		} else if len(m.References) > 0 {
			parentOf[id] = normalizeMsgID(m.References[len(m.References)-1])
		}
	}

	// Resolve root ancestor for each message with cycle protection.
	findRoot := func(id string) string {
		curr := id
		seen := make(map[string]bool, 8)
		for {
			if seen[curr] {
				return curr
			}
			seen[curr] = true
			p, ok := parentOf[curr]
			if !ok || p == "" {
				return curr
			}
			if _, exists := byID[p]; !exists {
				// Parent message is missing; treat parent ID as thread root anchor.
				return p
			}
			curr = p
		}
	}

	threadsMap := make(map[string]*EmailThread)
	for _, id := range order {
		msg := byID[id]
		root := findRoot(id)
		th, ok := threadsMap[root]
		if !ok {
			th = &EmailThread{
				RootID:  root,
				Subject: cleanSubject(msg.Subject),
			}
			threadsMap[root] = th
		}
		if th.Subject == "" {
			th.Subject = cleanSubject(msg.Subject)
		}
		th.Messages = append(th.Messages, msg)
	}

	out := make([]*EmailThread, 0, len(threadsMap))
	for _, th := range threadsMap {
		sort.Slice(th.Messages, func(i, j int) bool {
			return th.Messages[i].SentAt.Before(th.Messages[j].SentAt)
		})
		out = append(out, th)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].RootID < out[j].RootID
	})
	return out
}

func normalizeMsgID(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "<")
	s = strings.TrimSuffix(s, ">")
	return strings.TrimSpace(s)
}

func cleanSubject(subj string) string {
	s := strings.TrimSpace(subj)
	for {
		lower := strings.ToLower(s)
		if strings.HasPrefix(lower, "re:") {
			s = strings.TrimSpace(s[3:])
			continue
		}
		if strings.HasPrefix(lower, "fwd:") {
			s = strings.TrimSpace(s[4:])
			continue
		}
		return s
	}
}
