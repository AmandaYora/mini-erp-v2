package presentation

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A second annual workbook is refused while one is being built, before any
// figure is read: two at once could exhaust the container's memory.
func TestAnnualCloseOneAtATime(t *testing.T) {
	annualSlot.Lock()
	defer annualSlot.Unlock()
	rec := httptest.NewRecorder()
	NewHandler(nil).AnnualClose(rec, httptest.NewRequest(http.MethodGet, "/api/v1/finance/export/annual-close?year=2026", nil))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "sedang dibuat") {
		t.Fatalf("second export = %d: %s", rec.Code, rec.Body.String())
	}
}
