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
	return fmt.Sprintf("%d:%d:%d:%d:%d:%d:%d", len(entries),
		first.Sequence, last.Sequence,
		first.At.UnixNano(), last.At.UnixNano(),
		len(first.Message), len(last.Message))
}

// absorb applies the page's stricter cache bound. Root already bounds its ring;
// this defends against a future root bug and against unexpectedly huge
// messages. Messages are sanitized and redacted exactly once here.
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
		clean := redactSecrets(components.SanitizeMultiline(raw))
		if len(clean) > MaxMessageBytes {
			clean = clean[:MaxMessageBytes]
			for len(clean) > 0 && !utf8.ValidString(clean) {
				clean = clean[:len(clean)-1]
			}
			clipped = true
		}
		seq := e.Sequence
		if prevSeq > 0 && seq > 0 && seq > prevSeq+1 {
			m.entryGaps++
		}
		if seq > prevSeq && seq > 0 {
			prevSeq = seq
		}
		m.entries = append(m.entries, entry{
			seq:            seq,
			at:             e.At,
			level:          normalizeLevel(e.Level),
			source:         normalizeSource(e.Source),
			message:        clean,
			truncated:      e.Truncated,
			localTruncated: clipped,
			droppedBefore:  e.DroppedBefore,
			originalBytes:  original,
		})
		m.entriesBytes += len(clean)
	}

	// Evict oldest entries until the overall message-byte budget fits.
	for m.entriesBytes > MaxTotalBytes && len(m.entries) > 1 {
		m.entriesBytes -= len(m.entries[0].message)
		m.entries = m.entries[1:]
	}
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

func normalizeSource(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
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
		haystack := strings.ToLower(e.message + " " + e.source + " " + string(e.level) + " " + e.at.Format("15:04:05"))
		if !strings.Contains(haystack, q) {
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
	if m.paused {
		m.restoreAnchor(anchor)
		m.newCount = m.countNew()
	} else if len(m.lines) > 0 {
		m.viewport.GotoBottom()
		m.newCount = 0
	} else {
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

func (m *Model) captureAnchor() anchor {
	if len(m.lines) == 0 || m.viewport.Height() <= 0 {
		return anchor{}
	}
	line := m.viewport.YOffset()
	if line < 0 {
		line = 0
	}
	if line >= len(m.lines) {
		line = len(m.lines) - 1
	}
	fi := m.lineEntry[line]
	if fi < 0 || fi >= len(m.filtered) {
		return anchor{}
	}
	start := m.entryLine[fi]
	off := line - start
	if off < 0 {
		off = 0
	}
	return anchor{seq: m.entries[m.filtered[fi]].seq, offset: off, valid: true}
}

func (m *Model) restoreAnchor(a anchor) {
	if !a.valid || len(m.filtered) == 0 {
		return
	}
	// Find the same sequence, or the first surviving entry after it.
	fi := -1
	for i, idx := range m.filtered {
		if m.entries[idx].seq == a.seq {
			fi = i
			break
		}
		if m.entries[idx].seq > a.seq {
			fi = i
			break
		}
	}
	if fi < 0 {
		fi = len(m.filtered) - 1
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
	if fi < 0 || fi >= len(m.filtered) {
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
		fi = m.lineEntry[line]
	}
	if fi < 0 || fi >= len(m.filtered) {
		return entry{}, false
	}
	return m.entries[m.filtered[fi]], true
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
	fi := m.lineEntry[line]
	if fi >= 0 && fi < len(m.entryLine) {
		m.gutter.selectedLine = m.entryLine[fi]
	}
}

// sortedSources returns canonical source options plus any unknown source names
// observed in the stream. Unknown names are preserved instead of dropped.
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

// redactSecrets is a last line of defence for log text. The daemon redacts
// before sending; the page still strips obvious credential assignments so a
// bug in a producer cannot leak a token into a screenshot or golden file.
var (
	secretAssign = regexp.MustCompile(`(?i)\b(token|access_token|refresh_token|password|passwd|secret|api_key|apikey|authorization|auth|bearer|cookie|set-cookie|private_key|uuid|[a-z0-9_]*(?:_token|_secret|_password|_key))\s*[:=]\s*("[^"]*"|'[^']*'|bearer\s+\S+|\S+)`)
)

func redactSecrets(s string) string {
	if s == "" {
		return s
	}
	return secretAssign.ReplaceAllString(s, "$1=[redacted]")
}
