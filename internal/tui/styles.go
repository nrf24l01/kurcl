package tui

import (
	"charm.land/bubbles/v2/table"
	"charm.land/lipgloss/v2"
	kurclv1 "github.com/Technik12345/kurcl/api/gen/kurcl/v1"
)

var (
	colorAccent = lipgloss.Color("69")
	colorOK     = lipgloss.Color("42")
	colorWarn   = lipgloss.Color("214")
	colorError  = lipgloss.Color("203")
	colorMuted  = lipgloss.Color("241")
	colorText   = lipgloss.Color("252")
)

type theme struct {
	Title       lipgloss.Style
	TabActive   lipgloss.Style
	TabInactive lipgloss.Style
	Label       lipgloss.Style
	Value       lipgloss.Style
	Muted       lipgloss.Style
	OK          lipgloss.Style
	Warn        lipgloss.Style
	Error       lipgloss.Style
	Accent      lipgloss.Style
	Panel       lipgloss.Style
	Status      lipgloss.Style
	Table       table.Styles
}

func defaultTheme() theme {
	tableStyles := table.DefaultStyles()
	tableStyles.Header = tableStyles.Header.Foreground(colorAccent)
	tableStyles.Selected = tableStyles.Selected.Foreground(colorAccent)
	tableStyles.Cell = tableStyles.Cell.Foreground(colorText)
	return theme{
		Title:       lipgloss.NewStyle().Bold(true).Foreground(colorAccent),
		TabActive:   lipgloss.NewStyle().Bold(true).Foreground(colorAccent).Padding(0, 1),
		TabInactive: lipgloss.NewStyle().Foreground(colorMuted).Padding(0, 1),
		Label:       lipgloss.NewStyle().Foreground(colorMuted),
		Value:       lipgloss.NewStyle().Foreground(colorText),
		Muted:       lipgloss.NewStyle().Foreground(colorMuted),
		OK:          lipgloss.NewStyle().Foreground(colorOK),
		Warn:        lipgloss.NewStyle().Foreground(colorWarn),
		Error:       lipgloss.NewStyle().Foreground(colorError),
		Accent:      lipgloss.NewStyle().Foreground(colorAccent),
		Panel:       lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colorMuted).Padding(0, 1),
		Status:      lipgloss.NewStyle().Foreground(colorText),
		Table:       tableStyles,
	}
}

func (t theme) healthStyle(s kurclv1.HealthState) lipgloss.Style {
	switch s {
	case kurclv1.HealthState_HEALTH_STATE_HEALTHY:
		return t.OK
	case kurclv1.HealthState_HEALTH_STATE_DEGRADED, kurclv1.HealthState_HEALTH_STATE_UNKNOWN:
		return t.Warn
	case kurclv1.HealthState_HEALTH_STATE_UNHEALTHY, kurclv1.HealthState_HEALTH_STATE_INCOMPATIBLE:
		return t.Error
	default:
		return t.Muted
	}
}

func (t theme) daemonStyle(s kurclv1.DaemonState) lipgloss.Style {
	switch s {
	case kurclv1.DaemonState_DAEMON_STATE_CONNECTED:
		return t.OK
	case kurclv1.DaemonState_DAEMON_STATE_FAILOVER, kurclv1.DaemonState_DAEMON_STATE_CONNECTING, kurclv1.DaemonState_DAEMON_STATE_STARTING:
		return t.Warn
	case kurclv1.DaemonState_DAEMON_STATE_CORE_ERROR, kurclv1.DaemonState_DAEMON_STATE_NO_AVAILABLE_NODES:
		return t.Error
	default:
		return t.Muted
	}
}

func (t theme) logStyle(l kurclv1.LogLevel) lipgloss.Style {
	switch l {
	case kurclv1.LogLevel_LOG_LEVEL_ERROR:
		return t.Error
	case kurclv1.LogLevel_LOG_LEVEL_WARN:
		return t.Warn
	case kurclv1.LogLevel_LOG_LEVEL_DEBUG:
		return t.Muted
	default:
		return t.Value
	}
}

func lipglossHeight(s string) int {
	return lipgloss.Height(s)
}
