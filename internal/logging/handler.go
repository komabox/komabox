// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package logging

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	ansiReset   = "\033[0m"
	ansiDim     = "\033[2m"
	ansiBold    = "\033[1m"
	ansiRed     = "\033[31m"
	ansiGreen   = "\033[32m"
	ansiYellow  = "\033[33m"
	ansiMagenta = "\033[35m"
	ansiCyan    = "\033[36m"
	ansiGray    = "\033[90m"
)

// Options configures a logging Manager.
type Options struct {
	Writer           io.Writer
	Level            string
	Format           string // "text" or "json"
	Color            string // "auto", "true", "false"
	SensitiveInfo    bool
	LogsDir          string
	ViewerMaxMB      int
	BufferMaxEntries int
	BufferMaxBytes   int64
	Secrets          []string
}

// Manager owns the active slog handler, runtime log level/format controls,
// secret redactor, and structured log store.
type Manager struct {
	mu               sync.RWMutex
	writer           io.Writer
	writeMu          sync.Mutex
	levelVar         *slog.LevelVar
	format           string
	colorEnabled     bool
	viewerMaxMB      int
	bufferMaxEntries int
	redactor         *Redactor
	store            *Store
	logger           *slog.Logger
}

var (
	globalMu  sync.RWMutex
	globalMgr *Manager
)

// Setup initializes a new logging Manager, registers it as the process default,
// and installs its logger via slog.SetDefault.
func Setup(opts Options) (*Manager, error) {
	mgr, err := NewManager(opts)
	if err != nil {
		return nil, err
	}
	globalMu.Lock()
	globalMgr = mgr
	globalMu.Unlock()
	slog.SetDefault(mgr.Logger())
	return mgr, nil
}

// Default returns the active global logging Manager, if Setup has been called.
func Default() *Manager {
	globalMu.RLock()
	defer globalMu.RUnlock()
	return globalMgr
}

// NewManager creates an isolated logging Manager without mutating process globals.
func NewManager(opts Options) (*Manager, error) {
	w := opts.Writer
	if w == nil {
		w = os.Stdout
	}
	lv := &slog.LevelVar{}
	lv.Set(ParseLevel(opts.Level))

	maxMB := opts.ViewerMaxMB
	if maxMB < 0 {
		maxMB = 0
	}
	maxEntries := opts.BufferMaxEntries
	if maxEntries <= 0 {
		maxEntries = defaultBufferMaxEntries
	}

	st, err := NewStore(StoreOptions{
		Enabled:          maxMB > 0,
		LogsDir:          opts.LogsDir,
		MaxDiskBytes:     int64(maxMB) * 1024 * 1024,
		BufferMaxEntries: maxEntries,
		BufferMaxBytes:   opts.BufferMaxBytes,
	})
	if err != nil {
		return nil, err
	}

	mgr := &Manager{
		writer:           w,
		levelVar:         lv,
		format:           NormalizeFormat(opts.Format),
		colorEnabled:     resolveColor(opts.Color, w),
		viewerMaxMB:      maxMB,
		bufferMaxEntries: maxEntries,
		redactor:         NewRedactor(opts.SensitiveInfo, opts.Secrets...),
		store:            st,
	}
	mgr.logger = slog.New(&handler{mgr: mgr})
	return mgr, nil
}

// Logger returns the root *slog.Logger backed by this Manager.
func (m *Manager) Logger() *slog.Logger {
	return m.logger
}

// Store returns the Manager's structured log Store (may be disabled if ViewerMaxMB == 0).
func (m *Manager) Store() *Store {
	if m == nil {
		return nil
	}
	return m.store
}

// SetLevel updates the runtime minimum log level and returns the canonical level name.
func (m *Manager) SetLevel(raw string) string {
	lv := ParseLevel(raw)
	m.levelVar.Set(lv)
	return LevelName(lv)
}

// Level returns the current canonical runtime log level name.
func (m *Manager) Level() string {
	return LevelName(m.levelVar.Level())
}

// SetFormat updates the runtime console output format ("text" or "json").
func (m *Manager) SetFormat(raw string) string {
	norm := NormalizeFormat(raw)
	m.mu.Lock()
	m.format = norm
	m.mu.Unlock()
	return norm
}

// Format returns the current runtime console output format.
func (m *Manager) Format() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.format
}

// RegisterSecrets replaces the dynamic list of known secrets to redact from all log output.
func (m *Manager) RegisterSecrets(secrets ...string) {
	if m == nil || m.redactor == nil {
		return
	}
	m.redactor.SetSecrets(secrets...)
}

// Status returns a snapshot of the current logging configuration and storage usage.
func (m *Manager) Status() StatusConfig {
	if m == nil {
		return StatusConfig{}
	}
	entries, bufBytes, diskBytes := m.store.Stats()
	return StatusConfig{
		Enabled:          m.store.Enabled(),
		Level:            m.Level(),
		Format:           m.Format(),
		SensitiveInfo:    m.redactor.SensitiveInfo(),
		ViewerMaxMB:      m.viewerMaxMB,
		DiskBytes:        diskBytes,
		BufferEntries:    entries,
		BufferMaxEntries: m.bufferMaxEntries,
		BufferBytes:      bufBytes,
	}
}

// Close flushes and closes the underlying log store.
func (m *Manager) Close() error {
	if m == nil || m.store == nil {
		return nil
	}
	return m.store.Close()
}

// Module returns a scoped *slog.Logger tagged with the given module name (e.g. "catalog", "debrid").
// It dynamically delegates to the current slog.Default() handler, making it safe to store in package-level vars.
func Module(name string) *slog.Logger {
	return slog.New(&dynamicModuleHandler{module: normalizeModule(name)})
}

// ModuleWithMinLevel returns a scoped *slog.Logger that clamps emitted records to at least minLevel
// (useful for suppressing verbose third-party libraries such as anacrolix/torrent).
func ModuleWithMinLevel(name string, minLevel slog.Level) *slog.Logger {
	return slog.New(&dynamicModuleHandler{
		module:      normalizeModule(name),
		hasMinLevel: true,
		minLevel:    minLevel,
	})
}

// Trace emits a LevelTrace log record on logger.
func Trace(ctx context.Context, logger *slog.Logger, msg string, args ...any) {
	if logger == nil {
		return
	}
	logger.Log(ctx, LevelTrace, msg, args...)
}

// Fatal emits a LevelFatal log record on logger (does not call os.Exit).
func Fatal(ctx context.Context, logger *slog.Logger, msg string, args ...any) {
	if logger == nil {
		return
	}
	logger.Log(ctx, LevelFatal, msg, args...)
}

type dynamicModuleHandler struct {
	module      string
	hasMinLevel bool
	minLevel    slog.Level
	attrs       []slog.Attr
	groups      []string
}

func (d *dynamicModuleHandler) Enabled(ctx context.Context, level slog.Level) bool {
	if d.hasMinLevel && level < d.minLevel {
		return false
	}
	return slog.Default().Handler().Enabled(ctx, level)
}

func (d *dynamicModuleHandler) Handle(ctx context.Context, r slog.Record) error {
	if d.hasMinLevel && r.Level < d.minLevel {
		return nil
	}
	base := slog.Default().Handler()
	if !base.Enabled(ctx, r.Level) {
		return nil
	}
	h := base.WithAttrs([]slog.Attr{slog.String("module", d.module)})
	for _, g := range d.groups {
		h = h.WithGroup(g)
	}
	if len(d.attrs) > 0 {
		h = h.WithAttrs(d.attrs)
	}
	return h.Handle(ctx, r)
}

func (d *dynamicModuleHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	cp := *d
	cp.attrs = append(append([]slog.Attr(nil), d.attrs...), attrs...)
	return &cp
}

func (d *dynamicModuleHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return d
	}
	cp := *d
	cp.groups = append(append([]string(nil), d.groups...), name)
	return &cp
}

// handler implements slog.Handler for Manager.
type handler struct {
	mgr    *Manager
	module string
	attrs  []slog.Attr
	groups []string
}

func (h *handler) Enabled(_ context.Context, level slog.Level) bool {
	cur := h.mgr.levelVar.Level()
	if cur >= LevelSilent {
		return false
	}
	return level >= cur
}

func (h *handler) Handle(ctx context.Context, r slog.Record) error {
	if !h.Enabled(ctx, r.Level) {
		return nil
	}

	ts := r.Time
	if ts.IsZero() {
		ts = time.Now().UTC()
	} else {
		ts = ts.UTC()
	}

	module := h.module
	requestID := RequestIDFromContext(ctx)
	attrs := make(map[string]any, len(h.attrs)+r.NumAttrs())

	collect := func(a slog.Attr, prefix string) {
		a.Value = a.Value.Resolve()
		if a.Equal(slog.Attr{}) {
			return
		}
		key := a.Key
		if prefix != "" {
			key = prefix + "." + key
		}
		if a.Value.Kind() == slog.KindGroup {
			sub := a.Value.Group()
			nextPrefix := key
			if a.Key == "" {
				nextPrefix = prefix
			}
			for _, sa := range sub {
				collectGroup(sa, nextPrefix, attrs, &module, &requestID, h.mgr.redactor)
			}
			return
		}
		if key == "module" {
			if s := strings.TrimSpace(a.Value.String()); s != "" {
				module = normalizeModule(s)
			}
			return
		}
		if key == "requestId" || key == "request_id" {
			if s := strings.TrimSpace(a.Value.String()); s != "" {
				requestID = s
			}
			return
		}
		attrs[key] = h.mgr.redactor.RedactValue(key, attrValueToAny(a.Value))
	}

	groupPrefix := strings.Join(h.groups, ".")
	for _, a := range h.attrs {
		collect(a, "")
	}
	r.Attrs(func(a slog.Attr) bool {
		collect(a, groupPrefix)
		return true
	})

	if module == "" {
		module = "app"
	}

	msg := h.mgr.redactor.RedactString(r.Message)
	entry := Entry{
		Time:      ts,
		Level:     LevelName(r.Level),
		Module:    module,
		Message:   msg,
		RequestID: requestID,
	}
	if len(attrs) > 0 {
		entry.Attrs = attrs
	}

	if h.mgr.store != nil && h.mgr.store.Enabled() {
		entry = h.mgr.store.Append(entry)
	}

	line := h.formatConsoleLine(entry, r.Level)
	h.mgr.writeMu.Lock()
	_, err := io.WriteString(h.mgr.writer, line)
	h.mgr.writeMu.Unlock()
	return err
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	cp := &handler{
		mgr:    h.mgr,
		module: h.module,
		attrs:  append([]slog.Attr(nil), h.attrs...),
		groups: append([]string(nil), h.groups...),
	}
	prefix := strings.Join(h.groups, ".")
	for _, a := range attrs {
		if prefix == "" && a.Key == "module" {
			if s := strings.TrimSpace(a.Value.Resolve().String()); s != "" {
				cp.module = normalizeModule(s)
				continue
			}
		}
		if prefix != "" && a.Key != "" {
			a.Key = prefix + "." + a.Key
		}
		cp.attrs = append(cp.attrs, a)
	}
	return cp
}

func (h *handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	cp := &handler{
		mgr:    h.mgr,
		module: h.module,
		attrs:  append([]slog.Attr(nil), h.attrs...),
		groups: append(append([]string(nil), h.groups...), name),
	}
	return cp
}

func (h *handler) formatConsoleLine(e Entry, lv slog.Level) string {
	if h.mgr.Format() == FormatJSON {
		return formatJSONLine(e)
	}
	if !h.mgr.colorEnabled {
		return FormatEntryText(e) + "\n"
	}
	return formatColorTextLine(e, lv) + "\n"
}

func formatJSONLine(e Entry) string {
	obj := make(map[string]any, len(e.Attrs)+6)
	for k, v := range e.Attrs {
		switch k {
		case "time", "level", "service", "module", "requestId", "msg":
			obj["attr_"+k] = v
		default:
			obj[k] = v
		}
	}
	obj["time"] = e.Time.UTC().Format(time.RFC3339Nano)
	obj["level"] = e.Level
	obj["service"] = "komabox"
	obj["module"] = e.Module
	if e.RequestID != "" {
		obj["requestId"] = e.RequestID
	}
	obj["msg"] = e.Message

	raw, err := json.Marshal(obj)
	if err != nil {
		return FormatEntryText(e) + "\n"
	}
	return string(raw) + "\n"
}

func formatColorTextLine(e Entry, lv slog.Level) string {
	var b strings.Builder
	ts := e.Time.UTC().Format("2006-01-02T15:04:05.000Z")
	levelColor := ansiGreen
	switch {
	case lv >= LevelFatal:
		levelColor = ansiBold + ansiRed
	case lv >= LevelError:
		levelColor = ansiRed
	case lv >= LevelWarn:
		levelColor = ansiYellow
	case lv >= LevelInfo:
		levelColor = ansiGreen
	case lv >= LevelDebug:
		levelColor = ansiCyan
	default:
		levelColor = ansiGray
	}

	b.WriteString(ansiDim)
	b.WriteString(ts)
	b.WriteString(ansiReset)
	b.WriteString(" | ")
	b.WriteString(levelColor)
	b.WriteString(LevelLabel(lv))
	b.WriteString(ansiReset)
	b.WriteString(" | ")
	b.WriteString(ansiMagenta)
	b.WriteByte('[')
	b.WriteString(e.Module)
	b.WriteByte(']')
	b.WriteString(ansiReset)
	if e.RequestID != "" {
		b.WriteByte(' ')
		b.WriteString(ansiDim)
		b.WriteString("[req=")
		b.WriteString(e.RequestID)
		b.WriteByte(']')
		b.WriteString(ansiReset)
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
			if k == "err" || k == "error" || strings.HasSuffix(k, "Err") {
				b.WriteString(ansiRed)
				b.WriteString(k)
				b.WriteByte('=')
				b.WriteString(formatAttrValue(e.Attrs[k]))
				b.WriteString(ansiReset)
			} else {
				b.WriteString(ansiDim)
				b.WriteString(k)
				b.WriteByte('=')
				b.WriteString(ansiReset)
				b.WriteString(formatAttrValue(e.Attrs[k]))
			}
		}
	}
	return b.String()
}

func collectGroup(a slog.Attr, prefix string, dst map[string]any, module, requestID *string, redactor *Redactor) {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return
	}
	key := a.Key
	if prefix != "" && key != "" {
		key = prefix + "." + key
	} else if key == "" {
		key = prefix
	}
	if a.Value.Kind() == slog.KindGroup {
		for _, sa := range a.Value.Group() {
			collectGroup(sa, key, dst, module, requestID, redactor)
		}
		return
	}
	if key == "module" {
		if s := strings.TrimSpace(a.Value.String()); s != "" {
			*module = normalizeModule(s)
		}
		return
	}
	if key == "requestId" || key == "request_id" {
		if s := strings.TrimSpace(a.Value.String()); s != "" {
			*requestID = s
		}
		return
	}
	dst[key] = redactor.RedactValue(key, attrValueToAny(a.Value))
}

func attrValueToAny(v slog.Value) any {
	switch v.Kind() {
	case slog.KindString:
		return v.String()
	case slog.KindBool:
		return v.Bool()
	case slog.KindInt64:
		return v.Int64()
	case slog.KindUint64:
		return v.Uint64()
	case slog.KindFloat64:
		return v.Float64()
	case slog.KindDuration:
		return v.Duration().String()
	case slog.KindTime:
		return v.Time().UTC().Format(time.RFC3339Nano)
	case slog.KindAny:
		return v.Any()
	default:
		return v.String()
	}
}

func normalizeModule(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return "app"
	}
	return n
}

func resolveColor(raw string, w io.Writer) bool {
	if _, noColor := os.LookupEnv("NO_COLOR"); noColor {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "yes", "always":
		return true
	case "false", "0", "no", "never":
		return false
	default:
		f, ok := w.(*os.File)
		if !ok {
			return false
		}
		fi, err := f.Stat()
		if err != nil {
			return false
		}
		return (fi.Mode() & os.ModeCharDevice) != 0
	}
}
