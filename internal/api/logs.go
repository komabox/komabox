// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/komabox/komabox/internal/logging"
)

func (s *Server) logManager() *logging.Manager {
	if s.logs != nil {
		return s.logs
	}
	return logging.Default()
}

func (s *Server) handleAdminLogs(w http.ResponseWriter, r *http.Request) {
	mgr := s.logManager()
	if mgr == nil || mgr.Store() == nil {
		writeJSON(w, http.StatusOK, logging.QueryResult{
			Enabled: false,
			Entries: []logging.Entry{},
			Modules: []string{},
			Counts:  map[string]int{},
			Config:  logging.StatusConfig{},
		})
		return
	}

	q := parseLogQuery(r)
	res := mgr.Store().Query(q)
	res.Config = mgr.Status()
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAdminLogsStream(w http.ResponseWriter, r *http.Request) {
	mgr := s.logManager()
	if mgr == nil || mgr.Store() == nil || !mgr.Store().Enabled() {
		writeError(w, http.StatusConflict, "log viewer is disabled (set KOMABOX_LOG_VIEWER_MAX_MB > 0 to enable)")
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	q := parseLogQuery(r)
	afterID := q.AfterID
	if afterID == 0 {
		if rawLast := strings.TrimSpace(r.Header.Get("Last-Event-ID")); rawLast != "" {
			if parsed, err := strconv.ParseUint(rawLast, 10, 64); err == nil {
				afterID = parsed
			}
		}
	}

	// Subscribe before backfilling so no entries are missed between backlog and live stream.
	ch, cancel := mgr.Store().Subscribe(256)
	defer cancel()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	_, _ = w.Write([]byte(": connected\n\n"))
	flusher.Flush()

	var lastSentID uint64
	if afterID > 0 {
		backlogQ := q
		backlogQ.AfterID = afterID
		backlogQ.Order = "asc"
		backlogQ.Limit = 500
		backlog := mgr.Store().Query(backlogQ)
		for _, entry := range backlog.Entries {
			if !writeSSELogEntry(w, entry) {
				return
			}
			lastSentID = entry.ID
		}
		flusher.Flush()
	}

	// Clear cursor bounds before evaluating live events.
	liveQ := q
	liveQ.BeforeID = 0
	liveQ.AfterID = 0
	liveQ.Until = time.Time{}

	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case entry, open := <-ch:
			if !open {
				return
			}
			if entry.ID <= lastSentID {
				continue
			}
			if !logging.Matches(entry, liveQ) {
				continue
			}
			if !writeSSELogEntry(w, entry) {
				return
			}
			lastSentID = entry.ID
			flusher.Flush()
		case <-ticker.C:
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *Server) handleAdminLogsExport(w http.ResponseWriter, r *http.Request) {
	mgr := s.logManager()
	if mgr == nil || mgr.Store() == nil || !mgr.Store().Enabled() {
		writeError(w, http.StatusConflict, "log viewer is disabled")
		return
	}

	q := parseLogQuery(r)
	if q.Limit <= 0 {
		q.Limit = 2000
	}
	if strings.TrimSpace(r.URL.Query().Get("order")) == "" {
		q.Order = "asc"
	}
	res := mgr.Store().Query(q)

	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	stamp := time.Now().UTC().Format("20060102-150405Z")

	if format == "jsonl" || format == "json" {
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="komabox-logs-%s.jsonl"`, stamp))
		w.WriteHeader(http.StatusOK)
		enc := json.NewEncoder(w)
		for _, e := range res.Entries {
			_ = enc.Encode(e)
		}
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="komabox-logs-%s.log"`, stamp))
	w.WriteHeader(http.StatusOK)
	for _, e := range res.Entries {
		_, _ = fmt.Fprintln(w, logging.FormatEntryText(e))
	}
}

func (s *Server) handleAdminLogsClear(w http.ResponseWriter, r *http.Request) {
	mgr := s.logManager()
	if mgr == nil || mgr.Store() == nil || !mgr.Store().Enabled() {
		writeError(w, http.StatusConflict, "log viewer is disabled")
		return
	}
	cleared, err := mgr.Store().Clear()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	adminLogger.InfoContext(r.Context(), "admin cleared log viewer buffer", "cleared", cleared)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "cleared",
		"cleared": cleared,
	})
}

func writeSSELogEntry(w http.ResponseWriter, entry logging.Entry) bool {
	raw, err := json.Marshal(entry)
	if err != nil {
		return true
	}
	if _, err := fmt.Fprintf(w, "id: %d\nevent: log\ndata: %s\n\n", entry.ID, raw); err != nil {
		return false
	}
	return true
}

func parseLogQuery(r *http.Request) logging.Query {
	q := r.URL.Query()
	var out logging.Query

	if rawLevels := strings.TrimSpace(q.Get("levels")); rawLevels != "" {
		for _, part := range strings.Split(rawLevels, ",") {
			if p := strings.TrimSpace(part); p != "" {
				out.Levels = append(out.Levels, p)
			}
		}
	}
	out.MinLevel = strings.TrimSpace(q.Get("level"))
	if rawModules := strings.TrimSpace(q.Get("module")); rawModules != "" {
		for _, part := range strings.Split(rawModules, ",") {
			if p := strings.TrimSpace(part); p != "" {
				out.Modules = append(out.Modules, p)
			}
		}
	}
	out.Search = strings.TrimSpace(q.Get("q"))
	out.RequestID = strings.TrimSpace(q.Get("requestId"))
	out.Order = strings.TrimSpace(q.Get("order"))

	if rawSince := strings.TrimSpace(q.Get("since")); rawSince != "" {
		if ts, ok := parseLogTimeBound(rawSince); ok {
			out.Since = ts
		}
	}
	if rawUntil := strings.TrimSpace(q.Get("until")); rawUntil != "" {
		if ts, ok := parseLogTimeBound(rawUntil); ok {
			out.Until = ts
		}
	}
	if v, err := strconv.ParseUint(strings.TrimSpace(q.Get("beforeId")), 10, 64); err == nil {
		out.BeforeID = v
	}
	if v, err := strconv.ParseUint(strings.TrimSpace(q.Get("afterId")), 10, 64); err == nil {
		out.AfterID = v
	}
	if v, err := strconv.Atoi(strings.TrimSpace(q.Get("limit"))); err == nil && v > 0 {
		out.Limit = v
	}
	return out
}

func parseLogTimeBound(raw string) (time.Time, bool) {
	if d, err := time.ParseDuration(raw); err == nil && d > 0 {
		return time.Now().UTC().Add(-d), true
	}
	if ts, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return ts.UTC(), true
	}
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts.UTC(), true
	}
	return time.Time{}, false
}
