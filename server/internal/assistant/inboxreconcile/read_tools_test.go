package inboxreconcile

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestParseListRequest(t *testing.T) {
	req, err := ParseListRequest(nil)
	if err != nil {
		t.Fatalf("empty args: %v", err)
	}
	if req.Status != "open" || req.Limit != defaultReadListLimit {
		t.Fatalf("defaults = %+v", req)
	}

	req, err = ParseListRequest(json.RawMessage(`{"status":"all","source":"Lark","folder":" work / alerts ","query":"Deploy","limit":999}`))
	if err != nil {
		t.Fatalf("valid args: %v", err)
	}
	if req.Status != "all" || req.Source != "lark" || req.Folder != "work/alerts" || req.Query != "deploy" || req.Limit != maxReadListLimit {
		t.Fatalf("parsed = %+v", req)
	}

	req, err = ParseListRequest(json.RawMessage(`{"folder":"Unfiled"}`))
	if err != nil || req.Folder != "unfiled" {
		t.Fatalf("unfiled = %+v, err=%v", req, err)
	}

	for _, raw := range []string{`{"status":"invalid"}`, `{"limit":0}`, `{"folder":"///"}`, `{bad`} {
		if _, err := ParseListRequest(json.RawMessage(raw)); err == nil {
			t.Errorf("expected error for %s", raw)
		}
	}
}

func TestParseGetRequest(t *testing.T) {
	id, err := ParseGetRequest(json.RawMessage(`{"id":" item-1 "}`))
	if err != nil || id != "item-1" {
		t.Fatalf("got id=%q err=%v", id, err)
	}
	for _, raw := range []string{``, `{}`, `{"id":"   "}`, `{bad`} {
		if _, err := ParseGetRequest(json.RawMessage(raw)); err == nil {
			t.Errorf("expected error for %s", raw)
		}
	}
}

func TestFormatListOrderingFilteringAndDetail(t *testing.T) {
	now := time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC)
	doneAt := now.Add(-10 * time.Minute)
	items := []ReadItem{
		{
			ID: "old-open", Source: "mail", SourceName: "Mail", Title: "Weekly invoice",
			Sender: "billing@example.com", Folder: "finance/bills", Tier: "fyi",
			Open: true, UpdatedAt: now.Add(-2 * time.Hour), Summary: "Invoice summary",
		},
		{
			ID: "urgent-open", Source: "lark", SourceName: "Feishu", Title: "Production alert",
			Sender: "Alice", Folder: "work/alerts", Tier: "action", Urgent: true,
			Open: true, UpdatedAt: now.Add(-1 * time.Hour), Recap: "Database latency spike",
			SuggestionKind: "reply", SuggestionSummary: "Acknowledge alert", SuggestionText: "Investigating now.",
			HandlingState: "waiting", FollowNext: "Confirm mitigation", ParentKind: "todo", ParentID: "td-1",
		},
		{
			ID: "done-item", Source: "github", SourceName: "GitHub", Title: "Merged PR #42",
			Sender: "Bob", Folder: "", Tier: "action", Open: false, DoneBy: "user", DoneAt: &doneAt,
			UpdatedAt: now.Add(-5 * time.Minute), Preview: "Looks good", Body: "Full PR thread body",
		},
	}

	out := FormatList(items, ListRequest{Status: "open", Limit: 20})
	if !strings.Contains(out, "Inbox items (open): showing 2 of 2") {
		t.Fatalf("unexpected header: %s", out)
	}
	if strings.Index(out, "id=urgent-open") > strings.Index(out, "id=old-open") {
		t.Fatalf("urgent item should sort before older non-urgent open item:\n%s", out)
	}
	if strings.Contains(out, "id=done-item") {
		t.Fatalf("open filter leaked done item:\n%s", out)
	}

	unfiled := FormatList(items, ListRequest{Status: "all", Folder: "unfiled", Limit: 20})
	if !strings.Contains(unfiled, "id=done-item") || strings.Contains(unfiled, "id=old-open") {
		t.Fatalf("unfiled filter mismatch:\n%s", unfiled)
	}

	byQuery := FormatList(items, ListRequest{Status: "all", Source: "mail", Query: "invoice", Limit: 20})
	if !strings.Contains(byQuery, "id=old-open") || strings.Contains(byQuery, "id=urgent-open") {
		t.Fatalf("source+query filter mismatch:\n%s", byQuery)
	}

	detail := FormatDetail(items[1])
	for _, want := range []string{
		"id: urgent-open", "status: open", "source: Feishu (lark)", "title: Production alert",
		"sender: Alice", "folder: work/alerts", "tier: action", "flags: urgent",
		"handling: waiting", "follow_next: Confirm mitigation", "parent: todo td-1",
		"recap:\nDatabase latency spike", "suggestion: kind=reply · Acknowledge alert", "Investigating now.",
	} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail missing %q:\n%s", want, detail)
		}
	}
}
