package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestRenderAllViewsAtCommonSizes(t *testing.T) {
	fake := &fakeClient{snapshotResp: testSnapshot()}
	for _, width := range []int{120, 80, 60, 40} {
		m := loadedModel(t, fake)
		next, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
		m = next.(Model)
		for _, v := range []viewID{viewDashboard, viewNodes, viewSubscriptions, viewLogs, viewSettings} {
			m.view = v
			m.layoutComponents()
			if v == viewNodes || v == viewSubscriptions {
				m.rebuildNodeRows()
				m.rebuildSubRows()
			}
			if v == viewLogs {
				m.rebuildLogs()
			}
			out := m.View().Content
			if strings.TrimSpace(out) == "" {
				t.Fatalf("view %v width %d rendered empty", v, width)
			}
		}
	}
}
