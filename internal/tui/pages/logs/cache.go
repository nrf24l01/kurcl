package logs

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/Technik12345/kurcl/internal/tui/viewmodel"
)

const (
	// maxFields bounds structured metadata kept per entry.
	maxFields = 64
	// maxFieldBytes bounds one structured field value.
	maxFieldBytes = 2048
)

// entriesKey is a cheap change detector for the root-owned append-only ring.
// It deliberately hashes only the shape and boundary entries: the page is not
// expected to observe in-place rewrites of old entries (root replaces its
// snapshot slice, which changes length or a sequence boundary).
func entriesKey(entries []viewmodel.LogEntryView) string {
	if len(entries) == 0 {
		return "0"
	}
	first := entries[0]
	last := entries[len(entries)-1]
	return fmt.Sprintf("%d:%d:%d:%d:%d:%d:%d:%d", len(entries),
		first.Sequence, last.Sequence,
		first.At.UnixNano(), last.At.UnixNano(),
		len(first.Message), len(last.Message), len(last.Fields))
}

// absorb applies the page's stricter cache bound. Root already bounds its ring;
// this defends against a future root bug and against unexpectedly huge
// messages. Every untrusted field (message, source, structured key/value) is
// sanitized and credential-redacted exactly once here.
func (m *Model) absorb(entries []viewmodel.LogEntryView) {
	start := 0
	if len(entries) > MaxEntries {
		start = len(entries) - MaxEntries
	}
	m.entries = m.entries[:0]
	m.entriesBytes = 0
	var prevSeq uint64
	m.entryGaps = 0

	for _, e := range entries[start:] {
		raw := e.Message
		original := len(raw)
		clipped := false
		if len(raw) > MaxMessageBytes {
			raw = raw[:MaxMessageBytes]
			// Back up to a UTF-8 boundary; the sanitizer discards any incomplete
			// sequence at the cut, including a partially displayed OSC payload.
			for len(raw) > 0 && !utf8.ValidString(raw) {
				raw = raw[:len(raw)-1]
			}
			clipped = true
		}
		clean := cleanMultiline(raw)
		if len(clean) > MaxMessageBytes {
			clean = clipUTF8(clean, MaxMessageBytes)
			clipped = true
		}
		seq := e.Sequence
		if prevSeq > 0 && seq > 0 && seq > prevSeq+1 {
			m.entryGaps++
		}
		if seq > prevSeq && seq > 0 {
			prevSeq = seq
		}
		fields, fieldBytes := cleanFields(e.Fields)
		weight := len(clean) + fieldBytes
		m.entries = append(m.entries, entry{
			seq:            seq,
			at:             e.At,
			level:          normalizeLevel(e.Level),
			source:         normalizeSource(e.Source),
			message:        clean,
			fields:         fields,
			truncated:      e.Truncated,
			localTruncated: clipped,
			droppedBefore:  e.DroppedBefore,
			originalBytes:  original,
			weight:         weight,
		})
		m.entriesBytes += weight
	}

	// Evict oldest entries until the overall message-byte budget fits.
	for m.entriesBytes > MaxTotalBytes && len(m.entries) > 1 {
		m.entriesBytes -= m.entries[0].weight
		m.entries = m.entries[1:]
	}
}

func cleanFields(fields []viewmodel.LogFieldView) ([]field, int) {
	if len(fields) == 0 {
		return nil, 0
	}
	out := make([]field, 0, min(len(fields), maxFields))
	total := 0
	for _, f := range fields {
		if len(out) >= maxFields {
			break
		}
		key := cleanLine(f.Key)
		if key == "" {
			continue
		}
		value := cleanMultiline(f.Value)
		if sensitiveKey(key) {
			// The key itself identifies a credential; mask the whole value so a
			// value with no key=value shape cannot leak.
			value = "[redacted]"
		} else if len(value) > maxFieldBytes {
			value = clipUTF8(value, maxFieldBytes) + " [truncated]"
		}
		if value == "" {
			value = "—"
		}
		out = append(out, field{key: key, value: value})
		total += len(key) + len(value)
	}
	return out, total
}

func clipUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

func normalizeLevel(l viewmodel.LogLevel) viewmodel.LogLevel {
	switch l {
	case viewmodel.LogLevelDebug, viewmodel.LogLevelInfo, viewmodel.LogLevelWarn, viewmodel.LogLevelError:
		return l
	default:
		// Unknown severity is shown at INFO+ rather than silently hidden.
		return viewmodel.LogLevelInfo
	}
}

// normalizeSource canonicalizes a source name. The input is untrusted: it is
// sanitized and credential-redacted before comparison or display, and the
// canonical value is what the page stores, filters on and shows everywhere.
func normalizeSource(s string) string {
	s = strings.ToLower(strings.TrimSpace(cleanLine(s)))
	switch s {
	case "daemon", "kurcld":
		return sourceDaemon
	case "core", "mihomo":
		return sourceCore
	case "subscription", "subscriptions", "subs":
		return sourceSubscription
	case "health", "healthcheck", "healthchecks":
		return sourceHealth
	case "selector", "selection":
		return sourceSelector
	default:
		return s
	}
}

func levelRank(l viewmodel.LogLevel) int {
	switch l {
	case viewmodel.LogLevelDebug:
		return 0
	case viewmodel.LogLevelInfo, viewmodel.LogLevelUnspecified:
		return 1
	case viewmodel.LogLevelWarn:
		return 2
	case viewmodel.LogLevelError:
		return 3
	default:
		return 1
	}
}

func (m *Model) entryMatches(e *entry) bool {
	if m.filterSource != sourceAll && e.source != m.filterSource {
		return false
	}
	if levelRank(e.level) < levelRank(m.filterLevel) {
		return false
	}
	if q := strings.ToLower(strings.TrimSpace(m.searchQuery)); q != "" {
		var b strings.Builder
		b.WriteString(e.message)
		b.WriteByte(' ')
		b.WriteString(e.source)
		b.WriteByte(' ')
		b.WriteString(string(e.level))
		b.WriteByte(' ')
		b.WriteString(e.at.Format("15:04:05"))
		for _, f := range e.fields {
			b.WriteByte(' ')
			b.WriteString(f.key)
			b.WriteByte('=')
			b.WriteString(f.value)
		}
		if !strings.Contains(strings.ToLower(b.String()), q) {
			return false
		}
	}
	return true
}

// rebuild recomputes the filtered line cache. It preserves the visible entry
// anchor when paused, so incoming entries or a resize never jump the view. It
// is called from Update/SetSnapshot/Resize/SetTheme, never from View.
func (m *Model) rebuild() {
	m.rebuilds++
	m.rebuildFromAnchor(m.captureAnchor())
}

func (m *Model) rebuildFromAnchor(anchor anchor) {
	m.filtered = m.filtered[:0]
	m.lines = m.lines[:0]
	m.lineEntry = m.lineEntry[:0]
	m.entryLine = m.entryLine[:0]

	width := m.logWidth()
	for i := range m.entries {
		e := &m.entries[i]
		if !m.entryMatches(e) {
			continue
		}
		fi := len(m.filtered)
		m.filtered = append(m.filtered, i)
		m.entryLine = append(m.entryLine, len(m.lines))
		lines := m.renderEntry(e, width)
		for _, ln := range lines {
			m.lines = append(m.lines, ln)
			m.lineEntry = append(m.lineEntry, fi)
		}
	}

	m.viewport.SetContentLines(m.lines)
	m.applyScroll(anchor)
}

// applyScroll restores follow mode or the paused anchor after a content or
// geometry change. It never rebuilds the line cache.
func (m *Model) applyScroll(anchor anchor) {
	switch {
	case m.paused:
		m.restoreAnchor(anchor)
		m.newCount = m.countNew()
	case len(m.lines) > 0:
		m.viewport.GotoBottom()
		m.newCount = 0
	default:
		m.viewport.GotoTop()
		m.newCount = 0
	}
	m.syncSelection()
}

func (m *Model) countNew() int {
	if !m.paused || m.pauseSeq == 0 {
		return 0
	}
	n := 0
	for _, fi := range m.filtered {
		if m.entries[fi].seq > m.pauseSeq {
			n++
		}
	}
	return n
}

type anchor struct {
	seq    uint64
	offset int
	valid  bool
}

// captureAnchor snapshots the entry visible at the top of the viewport. It
// validates every cached index against the current slices so a stale cache
// (for example after the root ring cleared) can never panic.
func (m *Model) captureAnchor() anchor {
	if len(m.lines) == 0 || len(m.lineEntry) == 0 || m.viewport.Height() <= 0 {
		return anchor{}
	}
	line := m.viewport.YOffset()
	if line < 0 {
		line = 0
	}
	if line >= len(m.lineEntry) || line >= len(m.lines) {
		line = min(len(m.lineEntry), len(m.lines)) - 1
	}
	if line < 0 {
		return anchor{}
	}
	fi := m.lineEntry[line]
	if fi < 0 || fi >= len(m.filtered) || fi >= len(m.entryLine) {
		return anchor{}
	}
	idx := m.filtered[fi]
	if idx < 0 || idx >= len(m.entries) {
		return anchor{}
	}
	start := m.entryLine[fi]
	off := line - start
	if off < 0 {
		off = 0
	}
	return anchor{seq: m.entries[idx].seq, offset: off, valid: true}
}

func (m *Model) restoreAnchor(a anchor) {
	if !a.valid || len(m.filtered) == 0 {
		return
	}
	// Find the same sequence, or the first surviving entry after it.
	fi := -1
	for i, idx := range m.filtered {
		if idx < 0 || idx >= len(m.entries) {
			continue
		}
		seq := m.entries[idx].seq
		if seq == a.seq {
			fi = i
			break
		}
		if seq > a.seq {
			fi = i
			break
		}
	}
	if fi < 0 {
		fi = len(m.filtered) - 1
	}
	if fi < 0 || fi >= len(m.entryLine) {
		return
	}
	start := m.entryLine[fi]
	height := m.entryHeight(fi)
	off := a.offset
	if height > 0 && off >= height {
		off = height - 1
	}
	m.viewport.SetYOffset(start + max(0, off))
}

func (m *Model) entryHeight(fi int) int {
	if fi < 0 || fi >= len(m.filtered) || fi >= len(m.entryLine) {
		return 0
	}
	start := m.entryLine[fi]
	end := len(m.lines)
	if fi+1 < len(m.entryLine) {
		end = m.entryLine[fi+1]
	}
	return end - start
}

func (m *Model) logWidth() int {
	// The viewport reserves a 2-cell gutter for the focused-entry marker.
	return max(0, m.viewport.Width()-2)
}

func (m *Model) selectedEntry() (entry, bool) {
	if len(m.filtered) == 0 {
		return entry{}, false
	}
	var fi int
	if !m.paused {
		fi = len(m.filtered) - 1
	} else {
		line := m.viewport.YOffset()
		if line < 0 {
			line = 0
		}
		if line >= len(m.lineEntry) {
			line = len(m.lineEntry) - 1
		}
		if line < 0 || line >= len(m.lineEntry) {
			return entry{}, false
		}
		fi = m.lineEntry[line]
	}
	if fi < 0 || fi >= len(m.filtered) {
		return entry{}, false
	}
	idx := m.filtered[fi]
	if idx < 0 || idx >= len(m.entries) {
		return entry{}, false
	}
	return m.entries[idx], true
}

func (m *Model) syncSelection() {
	if len(m.lines) == 0 {
		m.gutter.selectedLine = -1
		return
	}
	if !m.paused {
		fi := len(m.filtered) - 1
		if fi >= 0 && fi < len(m.entryLine) {
			m.gutter.selectedLine = m.entryLine[fi]
		}
		return
	}
	line := m.viewport.YOffset()
	if line < 0 {
		line = 0
	}
	if line >= len(m.lineEntry) {
		line = len(m.lineEntry) - 1
	}
	if line < 0 || line >= len(m.lineEntry) {
		m.gutter.selectedLine = -1
		return
	}
	fi := m.lineEntry[line]
	if fi >= 0 && fi < len(m.entryLine) {
		m.gutter.selectedLine = m.entryLine[fi]
	}
}

// sortedSources returns canonical source options plus any unknown source names
// observed in the stream. Unknown names are preserved (already sanitized and
// redacted) instead of dropped.
func (m *Model) sortedSources() []string {
	base := []string{sourceAll, sourceDaemon, sourceCore, sourceSubscription, sourceHealth, sourceSelector}
	seen := make(map[string]bool, len(base))
	for _, s := range base {
		seen[s] = true
	}
	var extra []string
	for _, s := range m.sources {
		name := normalizeSource(s.Source)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		extra = append(extra, name)
	}
	sort.Strings(extra)
	return append(base, extra...)
}

// cleanLine sanitizes a single-line untrusted value and redacts credentials.
func cleanLine(s string) string { return redactSecrets(components.SanitizeLine(s)) }

// cleanMultiline sanitizes multi-line untrusted text and redacts credentials.
func cleanMultiline(s string) string { return redactSecrets(components.SanitizeMultiline(s)) }

// redactSecrets is a last line of defence for page text. The daemon redacts
// before sending; the page still strips obvious credential assignments, JSON
// credential pairs and URL userinfo so a bug in a producer cannot leak a token
// into a screenshot or golden file. Whole values are replaced; no partial
// token fragments are left behind.
var (
	// scheme://user:pass@host — userinfo password.
	urlUserinfo = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.\-]*://)([^/\s:@]+):([^/\s@]+)@`)
	// key=value / key: value / "key":"value" credential pairs. Keys may be
	// quoted (JSON) and values may be quoted, a Bearer token, or a bare token.
	// Credential pair key grammar shared with sensitiveKey: an exact sensitive
	// name, or any dotted/underscored/dashed key ending in a credential suffix
	// (db_key, signing_key, encryption_key, my.app.token). A leading \b keeps
	// unrelated words such as "monkey" or "supersecret" from matching.
	secretKey    = `(?:` + sensitiveAlternation() + `|[a-z0-9]+(?:[_.\-][a-z0-9]+)*[_.\-](?:key|token|secret|password|passwd|passphrase))`
	secretAssign = regexp.MustCompile(`(?i)(["']?)\b(` + secretKey + `)(["']?)(\s*[:=]\s*)("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|(?i:bearer)\s+[^\s,;}]+|[^\s,;}]+)`)
)

// sensitiveExact and sensitiveSuffixes are the single credential-key
// vocabulary. Dotted and dashed keys are normalized to underscores before
// matching, so db.key, signing-key and my.app.token share the same predicate
// as db_key / signing_key / my_app_token. Matching is by whole name or suffix,
// never substring: monkey, supersecret and security_key_note stay visible.
var sensitiveWords = []string{
	"access_token", "refresh_token", "private_key", "set_cookie",
	"api_key", "apikey", "authorization", "passphrase", "password",
	"passwd", "cookie", "bearer", "secret", "token", "uuid",
}

var sensitiveExact = func() map[string]bool {
	m := make(map[string]bool, len(sensitiveWords))
	for _, w := range sensitiveWords {
		m[w] = true
	}
	return m
}()

var sensitiveSuffixes = []string{"_token", "_secret", "_password", "_key"}

// normalizeKeyName folds case and the '.', '-', ' ' separators that appear in
// JSON, YAML and CLI-style field names onto one token.
func normalizeKeyName(key string) string {
	k := strings.ToLower(strings.TrimSpace(key))
	return strings.NewReplacer(".", "_", "-", "_", " ", "_").Replace(k)
}

// sensitiveKey reports whether a structured field name denotes a credential.
func sensitiveKey(key string) bool {
	k := normalizeKeyName(key)
	if k == "" {
		return false
	}
	if sensitiveExact[k] {
		return true
	}
	for _, suffix := range sensitiveSuffixes {
		if strings.HasSuffix(k, suffix) {
			return true
		}
	}
	return false
}

// sensitiveAlternation builds the regex alternation from the same vocabulary
// sensitiveKey uses, so freeform and structured redaction cannot drift. The
// vocabulary only contains [a-z_] words, so no regexp escaping is needed.
func sensitiveAlternation() string {
	words := append([]string(nil), sensitiveWords...)
	sort.Slice(words, func(i, j int) bool { return len(words[i]) > len(words[j]) })
	return strings.Join(words, "|")
}

func redactSecrets(s string) string {
	if s == "" {
		return s
	}
	s = urlUserinfo.ReplaceAllString(s, "${1}${2}:[redacted]@")
	return secretAssign.ReplaceAllString(s, "${1}${2}${3}${4}[redacted]")
}
