// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package logging

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultBufferMaxEntries = 5000
	defaultBufferMaxBytes   = 16 * 1024 * 1024 // 16 MiB
	activeLogFileName       = "komabox.log.jsonl"
	rotatedLogFileName      = "komabox.log.1.jsonl"
	minHalfFileBytes        = 64 * 1024 // 64 KiB floor for small test caps
	defaultQueryLimit       = 200
	maxQueryLimit           = 2000
)

// Entry represents a single structured log record stored in memory and on disk.
type Entry struct {
	ID        uint64         `json:"id"`
	Time      time.Time      `json:"time"`
	Level     string         `json:"level"`
	Module    string         `json:"module"`
	Message   string         `json:"msg"`
	RequestID string         `json:"requestId,omitempty"`
	Attrs     map[string]any `json:"attrs,omitempty"`
}

// Query filters log entries returned by Store.Query and live SSE streaming.
type Query struct {
	Levels    []string
	MinLevel  string
	Modules   []string
	Search    string
	RequestID string
	Since     time.Time
	Until     time.Time
	BeforeID  uint64
	AfterID   uint64
	Limit     int
	Order     string // "desc" (default) or "asc"
}

// StatusConfig describes the current logging configuration and storage usage.
type StatusConfig struct {
	Enabled          bool   `json:"enabled"`
	Level            string `json:"level"`
	Format           string `json:"format"`
	SensitiveInfo    bool   `json:"sensitiveInfo"`
	ViewerMaxMB      int    `json:"viewerMaxMb"`
	DiskBytes        int64  `json:"diskBytes"`
	BufferEntries    int    `json:"bufferEntries"`
	BufferMaxEntries int    `json:"bufferMaxEntries"`
	BufferBytes      int64  `json:"bufferBytes"`
}

// QueryResult is the response payload for GET /admin/api/logs.
type QueryResult struct {
	Enabled       bool           `json:"enabled"`
	Entries       []Entry        `json:"entries"`
	TotalMatched  int            `json:"totalMatched"`
	TotalBuffered int            `json:"totalBuffered"`
	HasMore       bool           `json:"hasMore"`
	NextBeforeID  uint64         `json:"nextBeforeId,omitempty"`
	Modules       []string       `json:"modules"`
	Counts        map[string]int `json:"counts"`
	Config        StatusConfig   `json:"config"`
}

// StoreOptions configures the bounded ring buffer and optional rotating disk log store.
type StoreOptions struct {
	Enabled          bool
	LogsDir          string
	MaxDiskBytes     int64
	BufferMaxEntries int
	BufferMaxBytes   int64
}

type storedEntry struct {
	entry     Entry
	approxLen int64
	searchBuf string
}

// Store maintains a thread-safe bounded ring buffer, optional two-file rotating NDJSON persistence,
// and live subscriber fan-out for Server-Sent Events.
type Store struct {
	mu               sync.RWMutex
	enabled          bool
	logsDir          string
	maxDiskBytes     int64
	halfFileBytes    int64
	bufferMaxEntries int
	bufferMaxBytes   int64

	entries     []storedEntry
	bufferBytes int64
	nextID      uint64

	activeFile     *os.File
	activeFileSize int64

	subMu       sync.Mutex
	subscribers map[uint64]chan Entry
	nextSubID   uint64
}

// NewStore creates and initializes a log Store, loading prior entries from disk if present.
func NewStore(opts StoreOptions) (*Store, error) {
	maxEntries := opts.BufferMaxEntries
	if maxEntries <= 0 {
		maxEntries = defaultBufferMaxEntries
	}
	maxBytes := opts.BufferMaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultBufferMaxBytes
	}
	halfDisk := opts.MaxDiskBytes / 2
	if opts.MaxDiskBytes > 0 && halfDisk < minHalfFileBytes {
		halfDisk = opts.MaxDiskBytes
	}

	s := &Store{
		enabled:          opts.Enabled,
		logsDir:          strings.TrimSpace(opts.LogsDir),
		maxDiskBytes:     opts.MaxDiskBytes,
		halfFileBytes:    halfDisk,
		bufferMaxEntries: maxEntries,
		bufferMaxBytes:   maxBytes,
		subscribers:      make(map[uint64]chan Entry),
	}
	if !s.enabled {
		return s, nil
	}

	if s.logsDir != "" && s.maxDiskBytes > 0 {
		if err := os.MkdirAll(s.logsDir, 0o700); err != nil {
			return nil, fmt.Errorf("create logs directory: %w", err)
		}
		s.loadExistingFiles()
		if err := s.openActiveFileLocked(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Enabled reports whether the structured log viewer store is active.
func (s *Store) Enabled() bool {
	if s == nil {
		return false
	}
	return s.enabled
}

// Append records a new log entry into the ring buffer, rotating disk file, and live subscribers.
func (s *Store) Append(e Entry) Entry {
	if s == nil || !s.enabled {
		return e
	}
	if e.Time.IsZero() {
		e.Time = time.Now().UTC()
	} else {
		e.Time = e.Time.UTC()
	}
	if e.Level == "" {
		e.Level = "info"
	}
	if e.Module == "" {
		e.Module = "app"
	}

	s.mu.Lock()
	s.nextID++
	e.ID = s.nextID

	line, marshalErr := json.Marshal(e)
	approxLen := int64(len(line))
	if approxLen <= 0 {
		approxLen = int64(len(e.Message) + 64)
	}
	s.appendRingLocked(e, approxLen)
	if marshalErr == nil && s.logsDir != "" && s.maxDiskBytes > 0 {
		s.writeDiskLineLocked(line)
	}
	s.mu.Unlock()

	s.broadcast(e)
	return e
}

// Query filters and returns matching log entries along with buffer counts and distinct modules.
func (s *Store) Query(q Query) QueryResult {
	res := QueryResult{
		Enabled: s != nil && s.enabled,
		Entries: []Entry{},
		Modules: []string{},
		Counts: map[string]int{
			"trace": 0,
			"debug": 0,
			"info":  0,
			"warn":  0,
			"error": 0,
			"fatal": 0,
		},
	}
	if s == nil || !s.enabled {
		return res
	}

	limit := q.Limit
	if limit <= 0 {
		limit = defaultQueryLimit
	}
	if limit > maxQueryLimit {
		limit = maxQueryLimit
	}
	asc := strings.EqualFold(strings.TrimSpace(q.Order), "asc")

	compiled := compileQuery(q)

	s.mu.RLock()
	totalBuffered := len(s.entries)
	moduleSet := make(map[string]struct{}, 16)
	for _, se := range s.entries {
		res.Counts[se.entry.Level]++
		if se.entry.Module != "" {
			moduleSet[se.entry.Module] = struct{}{}
		}
	}

	matched := make([]Entry, 0, min(limit, totalBuffered))
	totalMatched := 0

	if asc {
		for i := 0; i < len(s.entries); i++ {
			se := s.entries[i]
			if !compiled.matchesStored(se) {
				continue
			}
			totalMatched++
			if len(matched) < limit {
				matched = append(matched, cloneEntry(se.entry))
			}
		}
	} else {
		for i := len(s.entries) - 1; i >= 0; i-- {
			se := s.entries[i]
			if !compiled.matchesStored(se) {
				continue
			}
			totalMatched++
			if len(matched) < limit {
				matched = append(matched, cloneEntry(se.entry))
			}
		}
	}
	s.mu.RUnlock()

	modules := make([]string, 0, len(moduleSet))
	for m := range moduleSet {
		modules = append(modules, m)
	}
	sort.Strings(modules)

	res.Entries = matched
	res.TotalMatched = totalMatched
	res.TotalBuffered = totalBuffered
	res.HasMore = totalMatched > len(matched)
	if !asc && len(matched) > 0 && res.HasMore {
		res.NextBeforeID = matched[len(matched)-1].ID
	}
	res.Modules = modules
	return res
}

// Matches reports whether entry satisfies the query filters (used for live SSE streaming).
func Matches(e Entry, q Query) bool {
	c := compileQuery(q)
	return c.matchesStored(storedEntry{
		entry:     e,
		searchBuf: buildSearchText(e),
	})
}

// Subscribe registers a live subscriber channel for newly appended log entries.
func (s *Store) Subscribe(bufSize int) (<-chan Entry, func()) {
	if s == nil || !s.enabled {
		ch := make(chan Entry)
		close(ch)
		return ch, func() {}
	}
	if bufSize <= 0 {
		bufSize = 128
	}
	ch := make(chan Entry, bufSize)

	s.subMu.Lock()
	s.nextSubID++
	id := s.nextSubID
	s.subscribers[id] = ch
	s.subMu.Unlock()

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			s.subMu.Lock()
			if sub, ok := s.subscribers[id]; ok {
				delete(s.subscribers, id)
				close(sub)
			}
			s.subMu.Unlock()
		})
	}
	return ch, cancel
}

// Clear removes all buffered and persisted log entries.
func (s *Store) Clear() (int, error) {
	if s == nil || !s.enabled {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	cleared := len(s.entries)
	s.entries = nil
	s.bufferBytes = 0

	if s.activeFile != nil {
		_ = s.activeFile.Close()
		s.activeFile = nil
		s.activeFileSize = 0
	}
	if s.logsDir != "" && s.maxDiskBytes > 0 {
		_ = os.Remove(filepath.Join(s.logsDir, activeLogFileName))
		_ = os.Remove(filepath.Join(s.logsDir, rotatedLogFileName))
		if err := s.openActiveFileLocked(); err != nil {
			return cleared, err
		}
	}
	return cleared, nil
}

// Stats returns current buffer count, buffer memory bytes, and on-disk log bytes.
func (s *Store) Stats() (entries int, bufferBytes int64, diskBytes int64) {
	if s == nil || !s.enabled {
		return 0, 0, 0
	}
	s.mu.RLock()
	entries = len(s.entries)
	bufferBytes = s.bufferBytes
	activeSize := s.activeFileSize
	logsDir := s.logsDir
	s.mu.RUnlock()

	diskBytes = activeSize
	if logsDir != "" {
		if st, err := os.Stat(filepath.Join(logsDir, rotatedLogFileName)); err == nil {
			diskBytes += st.Size()
		}
	}
	return entries, bufferBytes, diskBytes
}

// Close flushes and closes the active log file and closes all live subscribers.
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.subMu.Lock()
	for id, ch := range s.subscribers {
		delete(s.subscribers, id)
		close(ch)
	}
	s.subMu.Unlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activeFile != nil {
		err := s.activeFile.Close()
		s.activeFile = nil
		return err
	}
	return nil
}

func (s *Store) appendRingLocked(e Entry, approxLen int64) {
	s.entries = append(s.entries, storedEntry{
		entry:     cloneEntry(e),
		approxLen: approxLen,
		searchBuf: buildSearchText(e),
	})
	s.bufferBytes += approxLen

	trim := 0
	for len(s.entries)-trim > s.bufferMaxEntries || (len(s.entries)-trim > 1 && s.bufferBytes > s.bufferMaxBytes) {
		s.bufferBytes -= s.entries[trim].approxLen
		trim++
	}
	if trim > 0 {
		remaining := make([]storedEntry, len(s.entries)-trim)
		copy(remaining, s.entries[trim:])
		s.entries = remaining
	}
}

func (s *Store) loadExistingFiles() {
	paths := []string{
		filepath.Join(s.logsDir, rotatedLogFileName),
		filepath.Join(s.logsDir, activeLogFileName),
	}
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := scanner.Bytes()
			if len(line) == 0 {
				continue
			}
			var e Entry
			if err := json.Unmarshal(line, &e); err != nil {
				continue
			}
			if e.ID > s.nextID {
				s.nextID = e.ID
			}
			s.appendRingLocked(e, int64(len(line)))
		}
		_ = f.Close()
	}
}

func (s *Store) openActiveFileLocked() error {
	p := filepath.Join(s.logsDir, activeLogFileName)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open log store file: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return fmt.Errorf("stat log store file: %w", err)
	}
	s.activeFile = f
	s.activeFileSize = info.Size()
	return nil
}

func (s *Store) writeDiskLineLocked(line []byte) {
	if s.activeFile == nil {
		if err := s.openActiveFileLocked(); err != nil {
			return
		}
	}
	need := int64(len(line) + 1)
	if s.halfFileBytes > 0 && s.activeFileSize+need > s.halfFileBytes && s.activeFileSize > 0 {
		s.rotateDiskFilesLocked()
	}
	if s.activeFile == nil {
		return
	}
	buf := make([]byte, len(line)+1)
	copy(buf, line)
	buf[len(line)] = '\n'
	if n, err := s.activeFile.Write(buf); err == nil {
		s.activeFileSize += int64(n)
	}
}

func (s *Store) rotateDiskFilesLocked() {
	if s.activeFile != nil {
		_ = s.activeFile.Close()
		s.activeFile = nil
		s.activeFileSize = 0
	}
	activePath := filepath.Join(s.logsDir, activeLogFileName)
	rotatedPath := filepath.Join(s.logsDir, rotatedLogFileName)
	_ = os.Remove(rotatedPath)
	_ = os.Rename(activePath, rotatedPath)
	_ = s.openActiveFileLocked()
}

func (s *Store) broadcast(e Entry) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	for _, ch := range s.subscribers {
		select {
		case ch <- cloneEntry(e):
		default:
			// Drop if subscriber is lagging to never block logging callers.
		}
	}
}

type compiledQuery struct {
	levels      map[string]struct{}
	hasMinLevel bool
	minLevel    int
	modules     map[string]struct{}
	search      string
	requestID   string
	since       time.Time
	until       time.Time
	beforeID    uint64
	afterID     uint64
}

func compileQuery(q Query) compiledQuery {
	c := compiledQuery{
		search:    strings.ToLower(strings.TrimSpace(q.Search)),
		requestID: strings.ToLower(strings.TrimSpace(q.RequestID)),
		since:     q.Since,
		until:     q.Until,
		beforeID:  q.BeforeID,
		afterID:   q.AfterID,
	}
	if len(q.Levels) > 0 {
		c.levels = make(map[string]struct{}, len(q.Levels))
		for _, lv := range q.Levels {
			if norm := strings.TrimSpace(lv); norm != "" {
				c.levels[NormalizeLevel(norm)] = struct{}{}
			}
		}
	}
	if strings.TrimSpace(q.MinLevel) != "" {
		c.hasMinLevel = true
		c.minLevel = int(ParseLevel(q.MinLevel))
	}
	if len(q.Modules) > 0 {
		c.modules = make(map[string]struct{}, len(q.Modules))
		for _, m := range q.Modules {
			if norm := strings.ToLower(strings.TrimSpace(m)); norm != "" {
				c.modules[norm] = struct{}{}
			}
		}
	}
	return c
}

func (c compiledQuery) matchesStored(se storedEntry) bool {
	e := se.entry
	if c.beforeID > 0 && e.ID >= c.beforeID {
		return false
	}
	if c.afterID > 0 && e.ID <= c.afterID {
		return false
	}
	if !c.since.IsZero() && e.Time.Before(c.since) {
		return false
	}
	if !c.until.IsZero() && e.Time.After(c.until) {
		return false
	}
	if len(c.levels) > 0 {
		if _, ok := c.levels[e.Level]; !ok {
			return false
		}
	}
	if c.hasMinLevel && int(ParseLevel(e.Level)) < c.minLevel {
		return false
	}
	if len(c.modules) > 0 {
		if _, ok := c.modules[strings.ToLower(e.Module)]; !ok {
			return false
		}
	}
	if c.requestID != "" && !strings.HasPrefix(strings.ToLower(e.RequestID), c.requestID) {
		return false
	}
	if c.search != "" && !strings.Contains(se.searchBuf, c.search) {
		return false
	}
	return true
}

func buildSearchText(e Entry) string {
	var b strings.Builder
	b.WriteString(strings.ToLower(e.Level))
	b.WriteByte(' ')
	b.WriteString(strings.ToLower(e.Module))
	if e.RequestID != "" {
		b.WriteByte(' ')
		b.WriteString(strings.ToLower(e.RequestID))
	}
	b.WriteByte(' ')
	b.WriteString(strings.ToLower(e.Message))
	if len(e.Attrs) > 0 {
		keys := make([]string, 0, len(e.Attrs))
		for k := range e.Attrs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b.WriteByte(' ')
			b.WriteString(strings.ToLower(k))
			b.WriteByte('=')
			b.WriteString(strings.ToLower(formatScalar(e.Attrs[k])))
		}
	}
	return b.String()
}

func cloneEntry(e Entry) Entry {
	out := e
	if len(e.Attrs) > 0 {
		out.Attrs = make(map[string]any, len(e.Attrs))
		for k, v := range e.Attrs {
			out.Attrs[k] = v
		}
	}
	return out
}

// FormatEntryText formats a structured Entry in Komabox's human-readable plain-text log format.
func FormatEntryText(e Entry) string {
	var b strings.Builder
	ts := e.Time.UTC().Format("2006-01-02T15:04:05.000Z")
	label := LevelLabel(ParseLevel(e.Level))
	mod := e.Module
	if mod == "" {
		mod = "app"
	}

	b.WriteString(ts)
	b.WriteString(" | ")
	b.WriteString(label)
	b.WriteString(" | [")
	b.WriteString(mod)
	b.WriteByte(']')
	if e.RequestID != "" {
		b.WriteString(" [req=")
		b.WriteString(e.RequestID)
		b.WriteByte(']')
	}
	if e.Message != "" {
		b.WriteByte(' ')
		b.WriteString(e.Message)
	}
	if len(e.Attrs) > 0 {
		keys := make([]string, 0, len(e.Attrs))
		for k := range e.Attrs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b.WriteByte(' ')
			b.WriteString(k)
			b.WriteByte('=')
			b.WriteString(formatAttrValue(e.Attrs[k]))
		}
	}
	return b.String()
}

func formatScalar(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		if raw, err := json.Marshal(x); err == nil {
			return string(raw)
		}
		return fmt.Sprint(x)
	}
}

func formatAttrValue(v any) string {
	s := formatScalar(v)
	if s == "" || strings.ContainsAny(s, " \t\n\r\"=") {
		return strconv.Quote(s)
	}
	return s
}
