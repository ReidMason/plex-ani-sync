package server_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
)

type auditState struct {
	Status   string `json:"status"`
	Progress int    `json:"progress"`
}

type auditRecord struct {
	AniListID int         `json:"anilistId"`
	Trigger   string      `json:"trigger"`
	CreatedAt time.Time   `json:"createdAt"`
	Before    *auditState `json:"before"`
	After     auditState  `json:"after"`
	Outcome   string      `json:"outcome"`
}

func (b *browser) auditRecords() (int, []auditRecord) {
	b.t.Helper()
	resp := b.do(http.MethodGet, b.app.URL+"/api/audit-records")
	defer resp.Body.Close()
	var out []auditRecord
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func auditFor(records []auditRecord, anilistID int) *auditRecord {
	for i := range records {
		if records[i].AniListID == anilistID {
			return &records[i]
		}
	}
	return nil
}

func TestASuccessfulSyncRecordsOneAuditRecordPerEntry(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT", Progress: 1})
	b.syncNow()

	b.applySync(applyItem{AniListID: 10, Status: "PAUSED", Progress: 3}, applyItem{AniListID: 20, Status: "CURRENT", Progress: 2})

	status, records := b.auditRecords()
	if status != http.StatusOK || len(records) != 2 {
		t.Fatalf("status %d, records %+v", status, records)
	}
	updated, added := auditFor(records, 10), auditFor(records, 20)
	if updated == nil || updated.Trigger != "manual" || updated.Outcome != "succeeded" ||
		updated.Before == nil || *updated.Before != (auditState{"CURRENT", 1}) || updated.After != (auditState{"PAUSED", 3}) {
		t.Errorf("updated entry %+v", updated)
	}
	if added == nil || added.Before != nil || added.After != (auditState{"CURRENT", 2}) || added.Outcome != "succeeded" {
		t.Errorf("added entry %+v", added)
	}
}

func TestAFailedWriteIsRecordedAsFailed(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b)
	p.anilist.FailSaving(20, "Media not found")

	b.applySync(applyItem{AniListID: 10, Status: "CURRENT", Progress: 1}, applyItem{AniListID: 20, Status: "CURRENT", Progress: 1})

	_, records := b.auditRecords()
	if len(records) != 2 || auditFor(records, 10).Outcome != "succeeded" || auditFor(records, 20).Outcome != "failed" {
		t.Errorf("records %+v", records)
	}
}

func TestAThrottledWriteIsRecordedAsNotAttempted(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b)
	p.anilist.ThrottleWritesAfter(1, 90)
	var items []applyItem
	for id := 1; id <= 60; id++ {
		items = append(items, applyItem{AniListID: int64(id), Status: "CURRENT", Progress: 1})
	}
	b.applySyncSteppingClock(items...)

	_, records := b.auditRecords()

	counts := map[string]int{}
	for _, r := range records {
		counts[r.Outcome]++
	}
	if counts["succeeded"] != 25 || counts["not_attempted"] != 35 {
		t.Errorf("counts %v", counts)
	}
}

func TestAuditRecordsListNewestFirst(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b)

	b.applySync(applyItem{AniListID: 10, Status: "CURRENT", Progress: 1})
	b.applySync(applyItem{AniListID: 20, Status: "CURRENT", Progress: 1})
	b.applySync(applyItem{AniListID: 30, Status: "CURRENT", Progress: 1})

	_, records := b.auditRecords()
	if len(records) != 3 || records[0].AniListID != 30 || records[1].AniListID != 20 || records[2].AniListID != 10 {
		t.Errorf("records %+v", records)
	}
}

func TestAuditRecordsBelongToTheUserWhoSynced(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b)
	b.applySync(applyItem{AniListID: 10, Status: "CURRENT", Progress: 1})
	bob := p.signedIn("sub-bob", "Bob")

	status, records := bob.auditRecords()

	if status != http.StatusOK || len(records) != 0 {
		t.Errorf("status %d, bob sees %+v", status, records)
	}
}

func TestAuditRecordsRequireSignIn(t *testing.T) {
	t.Parallel()
	p := startApp(t)

	resp, err := http.Get(p.URL + "/api/audit-records")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status %d", resp.StatusCode)
	}
}
