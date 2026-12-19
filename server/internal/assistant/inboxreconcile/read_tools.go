package inboxreconcile

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const (
	// ListToolName is the read-only MCP tool for listing Persona Inbox items.
	ListToolName = "inbox_list"
	// GetToolName is the read-only MCP tool for inspecting a single Persona Inbox item.
	GetToolName = "inbox_get"

	defaultReadListLimit = 20
	maxReadListLimit     = 50
	maxReadSnippetRunes  = 180
	maxReadBodyRunes     = 8000
)

// ReadToolNames lists the read-only Inbox inspection MCP tools in canonical order.
var ReadToolNames = []string{ListToolName, GetToolName}

// IsReadTool reports whether name is one of the read-only Inbox inspection tools.
func IsReadTool(name string) bool {
	return name == ListToolName || name == GetToolName
}

// ListRequest holds validated arguments for inbox_list.
type ListRequest struct {
	Status string
	Source string
	Folder string
	Query  string
	Limit  int
}

// ParseListRequest decodes and validates an inbox_list JSON argument payload.
func ParseListRequest(raw json.RawMessage) (ListRequest, error) {
	var in struct {
		Status string `json:"status"`
		Source string `json:"source"`
		Folder string `json:"folder"`
		Query  string `json:"query"`
		Limit  *int   `json:"limit"`
	}
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return ListRequest{}, fmt.Errorf("arguments: %v", err)
		}
	}
	status := strings.ToLower(strings.TrimSpace(in.Status))
	if status == "" {
		status = "open"
	}
	switch status {
	case "open", "done", "all":
	default:
		return ListRequest{}, fmt.Errorf("status must be one of open, done, or all (got %q)", in.Status)
	}
	limit := defaultReadListLimit
	if in.Limit != nil {
		if *in.Limit < 1 {
			return ListRequest{}, errors.New("limit must be at least 1")
		}
		limit = min(*in.Limit, maxReadListLimit)
	}
	folder := strings.TrimSpace(in.Folder)
	if folder != "" && !strings.EqualFold(folder, "unfiled") {
		folder = normalizeReadFolder(folder)
		if folder == "" {
			return ListRequest{}, fmt.Errorf("folder %q has no name between the slashes", in.Folder)
		}
	} else if strings.EqualFold(folder, "unfiled") {
		folder = "unfiled"
	}
	return ListRequest{
		Status: status,
		Source: strings.ToLower(strings.TrimSpace(in.Source)),
		Folder: folder,
		Query:  strings.ToLower(strings.TrimSpace(in.Query)),
		Limit:  limit,
	}, nil
}

// ParseGetRequest decodes and validates an inbox_get JSON argument payload.
func ParseGetRequest(raw json.RawMessage) (string, error) {
	var in struct {
		ID string `json:"id"`
	}
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return "", fmt.Errorf("arguments: %v", err)
		}
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		return "", errors.New("id is required")
	}
	return id, nil
}

// ReadItem is a read-only projection of one visible Persona Inbox item.
type ReadItem struct {
	ID                string
	Source            string
	SourceName        string
	Kind              string
	Title             string
	Sender            string
	Where             string
	Folder            string
	Tier              string
	Status            string
	Now               string
	Version           string
	Open              bool
	Urgent            bool
	Mentioned         bool
	Read              bool
	Count             int
	DoneBy            string
	DoneAt            *time.Time
	StartedAt         time.Time
	UpdatedAt         time.Time
	Summary           string
	Recap             string
	Preview           string
	Body              string
	Reason            string
	HandlingState     string
	HandlingReason    string
	SuggestionKind    string
	SuggestionSummary string
	SuggestionText    string
	FollowNext        string
	ParentKind        string
	ParentID          string
}

func normalizeReadFolder(raw string) string {
	return assistantwire.NormalizeInboxFolder(raw)
}

func singleLine(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

func clipText(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:maxRunes])) + "…"
}

func matchesListRequest(it ReadItem, req ListRequest) bool {
	switch req.Status {
	case "open":
		if !it.Open {
			return false
		}
	case "done":
		if it.Open {
			return false
		}
	}
	if req.Source != "" {
		src := strings.ToLower(strings.TrimSpace(it.Source))
		name := strings.ToLower(strings.TrimSpace(it.SourceName))
		if src != req.Source && name != req.Source {
			return false
		}
	}
	if req.Folder != "" {
		if req.Folder == "unfiled" {
			if strings.TrimSpace(it.Folder) != "" {
				return false
			}
		} else {
			f := normalizeReadFolder(it.Folder)
			if f != req.Folder && !strings.HasPrefix(f, req.Folder+"/") {
				return false
			}
		}
	}
	if req.Query != "" {
		haystack := strings.ToLower(strings.Join([]string{
			it.ID, it.Title, it.Sender, it.Where, it.Folder, it.Summary, it.Recap, it.Preview, it.Source, it.SourceName,
		}, "\n"))
		if !strings.Contains(haystack, req.Query) {
			return false
		}
	}
	return true
}

// FormatList filters, orders, and renders visible Inbox items for inbox_list.
func FormatList(items []ReadItem, req ListRequest) string {
	matched := make([]ReadItem, 0, len(items))
	for _, it := range items {
		if matchesListRequest(it, req) {
			matched = append(matched, it)
		}
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].Open != matched[j].Open {
			return matched[i].Open
		}
		if matched[i].Open && matched[i].Urgent != matched[j].Urgent {
			return matched[i].Urgent
		}
		if !matched[i].UpdatedAt.Equal(matched[j].UpdatedAt) {
			return matched[i].UpdatedAt.After(matched[j].UpdatedAt)
		}
		return matched[i].ID < matched[j].ID
	})
	total := len(matched)
	if total == 0 {
		return fmt.Sprintf("No matching %s inbox items.", req.Status)
	}
	shown := matched
	if len(shown) > req.Limit {
		shown = shown[:req.Limit]
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Inbox items (%s): showing %d of %d", req.Status, len(shown), total)
	if req.Source != "" {
		fmt.Fprintf(&out, " · source=%s", req.Source)
	}
	if req.Folder != "" {
		fmt.Fprintf(&out, " · folder=%s", req.Folder)
	}
	if req.Query != "" {
		fmt.Fprintf(&out, " · query=%q", req.Query)
	}
	out.WriteString("\n")
	for _, it := range shown {
		state := "open"
		if !it.Open {
			state = "done"
		}
		src := it.SourceName
		if src == "" {
			src = it.Source
		}
		fmt.Fprintf(&out, "- id=%s · [%s] · %s · %s", it.ID, state, singleLine(src), clipText(singleLine(it.Title), 90))
		if it.Sender != "" {
			fmt.Fprintf(&out, " · from %s", clipText(singleLine(it.Sender), 40))
		}
		if it.Tier != "" {
			fmt.Fprintf(&out, " · tier=%s", it.Tier)
		}
		if it.Urgent {
			out.WriteString(" · urgent")
		}
		if it.Folder != "" {
			fmt.Fprintf(&out, " · folder=%s", it.Folder)
		}
		if it.SuggestionKind != "" {
			fmt.Fprintf(&out, " · suggestion=%s", it.SuggestionKind)
		}
		if !it.UpdatedAt.IsZero() {
			fmt.Fprintf(&out, " · %s", it.UpdatedAt.UTC().Format(time.RFC3339))
		}
		out.WriteString("\n")
		snippet := firstNonEmptyTrimmed(it.Recap, it.Summary, it.Preview)
		if snippet != "" {
			fmt.Fprintf(&out, "  %s\n", clipText(singleLine(snippet), maxReadSnippetRunes))
		}
	}
	return strings.TrimRight(out.String(), "\n")
}

// FormatDetail renders a single visible Inbox item for inbox_get.
func FormatDetail(it ReadItem) string {
	var out strings.Builder
	state := "open"
	if !it.Open {
		state = "done"
	}
	src := it.SourceName
	if src == "" {
		src = it.Source
	}
	fmt.Fprintf(&out, "id: %s\n", it.ID)
	fmt.Fprintf(&out, "status: %s", state)
	if !it.Open && it.DoneBy != "" {
		fmt.Fprintf(&out, " (done_by=%s)", it.DoneBy)
	}
	out.WriteString("\n")
	if it.Version != "" {
		fmt.Fprintf(&out, "version: %s\n", it.Version)
	}
	if src != "" {
		fmt.Fprintf(&out, "source: %s", singleLine(src))
		if it.Source != "" && !strings.EqualFold(it.Source, src) {
			fmt.Fprintf(&out, " (%s)", it.Source)
		}
		out.WriteString("\n")
	}
	if it.Kind != "" {
		fmt.Fprintf(&out, "kind: %s\n", it.Kind)
	}
	if it.Title != "" {
		fmt.Fprintf(&out, "title: %s\n", singleLine(it.Title))
	}
	if it.Sender != "" {
		fmt.Fprintf(&out, "sender: %s\n", singleLine(it.Sender))
	}
	if it.Where != "" {
		fmt.Fprintf(&out, "where: %s\n", singleLine(it.Where))
	}
	if it.Folder != "" {
		fmt.Fprintf(&out, "folder: %s\n", it.Folder)
	}
	if it.Tier != "" {
		fmt.Fprintf(&out, "tier: %s\n", it.Tier)
	}
	var flags []string
	if it.Urgent {
		flags = append(flags, "urgent")
	}
	if it.Mentioned {
		flags = append(flags, "mentioned")
	}
	if it.Read {
		flags = append(flags, "read")
	}
	if len(flags) > 0 {
		fmt.Fprintf(&out, "flags: %s\n", strings.Join(flags, ", "))
	}
	if it.Count > 0 {
		fmt.Fprintf(&out, "count: %d\n", it.Count)
	}
	if !it.StartedAt.IsZero() {
		fmt.Fprintf(&out, "started_at: %s\n", it.StartedAt.UTC().Format(time.RFC3339))
	}
	if !it.UpdatedAt.IsZero() {
		fmt.Fprintf(&out, "updated_at: %s\n", it.UpdatedAt.UTC().Format(time.RFC3339))
	}
	if it.DoneAt != nil && !it.DoneAt.IsZero() {
		fmt.Fprintf(&out, "done_at: %s\n", it.DoneAt.UTC().Format(time.RFC3339))
	}
	if it.Now != "" {
		fmt.Fprintf(&out, "now: %s\n", it.Now)
	}
	if it.HandlingState != "" {
		fmt.Fprintf(&out, "handling: %s", it.HandlingState)
		if it.HandlingReason != "" {
			fmt.Fprintf(&out, " (%s)", clipText(singleLine(it.HandlingReason), maxReadSnippetRunes))
		}
		out.WriteString("\n")
	}
	if it.FollowNext != "" {
		fmt.Fprintf(&out, "follow_next: %s\n", clipText(singleLine(it.FollowNext), maxReadSnippetRunes))
	}
	if it.ParentKind != "" || it.ParentID != "" {
		fmt.Fprintf(&out, "parent: %s %s\n", it.ParentKind, it.ParentID)
	}
	writeSection := func(label, body string) {
		body = strings.TrimSpace(body)
		if body == "" {
			return
		}
		fmt.Fprintf(&out, "\n%s:\n%s\n", label, clipText(body, maxReadBodyRunes))
	}
	writeSection("summary", it.Summary)
	writeSection("recap", it.Recap)
	writeSection("reason", it.Reason)
	writeSection("preview", it.Preview)
	if strings.TrimSpace(it.Body) != "" && strings.TrimSpace(it.Body) != strings.TrimSpace(it.Preview) {
		writeSection("body", it.Body)
	}
	if it.SuggestionKind != "" || it.SuggestionSummary != "" || it.SuggestionText != "" {
		var parts []string
		if it.SuggestionKind != "" {
			parts = append(parts, "kind="+it.SuggestionKind)
		}
		if it.SuggestionSummary != "" {
			parts = append(parts, clipText(singleLine(it.SuggestionSummary), maxReadSnippetRunes))
		}
		if len(parts) > 0 {
			fmt.Fprintf(&out, "\nsuggestion: %s\n", strings.Join(parts, " · "))
		}
		if strings.TrimSpace(it.SuggestionText) != "" {
			fmt.Fprintf(&out, "%s\n", clipText(it.SuggestionText, maxReadBodyRunes))
		}
	}
	return strings.TrimRight(out.String(), "\n")
}

// FolderStat summarizes one Inbox folder for FormatFolders.
type FolderStat struct {
	Path  string
	Count int
	Open  int
}

// FoldersRequest holds validated arguments for inbox_folders.
type FoldersRequest struct {
	Folder  string
	Unfiled bool
}

// ParseFoldersRequest decodes and validates an inbox_folders JSON payload.
func ParseFoldersRequest(raw json.RawMessage) (FoldersRequest, error) {
	var a struct {
		Folder  string `json:"folder"`
		Unfiled bool   `json:"unfiled"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return FoldersRequest{}, fmt.Errorf("arguments: %v", err)
	}
	f := normalizeReadFolder(a.Folder)
	if f == "" && strings.TrimSpace(a.Folder) != "" {
		return FoldersRequest{}, fmt.Errorf("folder %q has no name between the slashes", a.Folder)
	}
	return FoldersRequest{Folder: f, Unfiled: a.Unfiled}, nil
}

// FormatFolders renders the inbox_folders response identically to the legacy root formatter.
func FormatFolders(autoFiling bool, folders []FolderStat, items []ReadItem, req FoldersRequest, maxItems int) string {
	var out strings.Builder
	if autoFiling {
		out.WriteString("Automatic filing is on: the triage model files new items that have no folder.\n")
	} else {
		out.WriteString("Automatic filing is off: only moves by the user (or inbox_move) file items.\n")
	}
	if len(folders) == 0 {
		out.WriteString("No folders in use.\n")
	} else {
		out.WriteString("Folders in use (items, open):\n")
		for _, x := range folders {
			fmt.Fprintf(&out, "- %s (%d, %d open)\n", x.Path, x.Count, x.Open)
		}
	}
	if req.Folder == "" && !req.Unfiled {
		return out.String()
	}
	matched := make([]ReadItem, 0, len(items))
	for _, it := range items {
		if req.Folder != "" && (it.Folder == req.Folder || strings.HasPrefix(it.Folder, req.Folder+"/")) || req.Folder == "" && it.Folder == "" {
			matched = append(matched, it)
		}
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].Open != matched[j].Open {
			return matched[i].Open
		}
		return matched[i].UpdatedAt.After(matched[j].UpdatedAt)
	})
	where := "in no folder"
	if req.Folder != "" {
		where = "in " + req.Folder + " and below"
	}
	countStr := fmt.Sprintf("%d items", len(matched))
	if len(matched) == 1 {
		countStr = "1 item"
	}
	fmt.Fprintf(&out, "\n%s %s", countStr, where)
	if maxItems > 0 && len(matched) > maxItems {
		fmt.Fprintf(&out, " (the %d most recent open ones first)", maxItems)
		matched = matched[:maxItems]
	}
	out.WriteString(":\n")
	for _, it := range matched {
		fmt.Fprintf(&out, "- id=%s · %s · %s", it.ID, it.SourceName, clipText(singleLine(it.Title), 80))
		if it.Sender != "" {
			fmt.Fprintf(&out, " · from %s", singleLine(it.Sender))
		}
		if it.Folder != "" && it.Folder != req.Folder {
			fmt.Fprintf(&out, " · folder %s", it.Folder)
		}
		if !it.Open {
			out.WriteString(" · done")
		}
		out.WriteString("\n")
	}
	return out.String()
}

// RunMove validates inbox_move arguments, verifies every id exists, and applies move to each item.
func RunMove(raw json.RawMessage, ready func() error, withLock func(func(exists func(string) bool)), move func(id string, folder *string) error) (string, error) {
	var a struct {
		Items  []string `json:"items"`
		Folder *string  `json:"folder"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", fmt.Errorf("arguments: %v", err)
	}
	if len(a.Items) == 0 || a.Folder == nil {
		return "", errors.New("items (ids from inbox_folders) and folder are required; folder \"\" takes the items out of every folder")
	}
	f := assistantwire.NormalizeInboxFolder(*a.Folder)
	if f == "" && strings.TrimSpace(*a.Folder) != "" {
		return "", fmt.Errorf("folder %q has no name between the slashes; nothing was moved", *a.Folder)
	}
	if err := ready(); err != nil {
		return "", err
	}
	var ids, unknown []string
	seen := map[string]bool{}
	withLock(func(exists func(string) bool) {
		for _, id := range a.Items {
			id = strings.TrimSpace(id)
			if seen[id] {
				continue
			}
			seen[id] = true
			if !exists(id) {
				unknown = append(unknown, id)
			} else {
				ids = append(ids, id)
			}
		}
	})
	if len(unknown) > 0 {
		return "", fmt.Errorf("no inbox item %s (ids come from inbox_folders); nothing was moved", strings.Join(unknown, ", "))
	}
	var failed []string
	for _, id := range ids {
		if err := move(id, &f); err != nil {
			failed = append(failed, id+" ("+err.Error()+")")
		}
	}
	moved := len(ids) - len(failed)
	where := "into " + f
	if f == "" {
		where = "out of every folder"
	}
	if len(failed) > 0 {
		return "", fmt.Errorf("moved %d of %d items %s; not moved: %s", moved, len(ids), where, strings.Join(failed, "; "))
	}
	countStr := fmt.Sprintf("%d items", moved)
	if moved == 1 {
		countStr = "1 item"
	}
	return fmt.Sprintf("Moved %s %s. They stay where they are put: the triage model no longer files them.", countStr, where), nil
}

// RunList parses raw arguments, loads visible Inbox items via load, and renders the filtered list.
func RunList(raw json.RawMessage, load func() ([]ReadItem, error)) (string, error) {
	req, err := ParseListRequest(raw)
	if err != nil {
		return "", err
	}
	items, err := load()
	if err != nil {
		return "", err
	}
	return FormatList(items, req), nil
}

// RunGet parses raw arguments, loads one visible Inbox item via load, and renders its details.
func RunGet(raw json.RawMessage, load func(id string) (ReadItem, bool, error)) (string, error) {
	id, err := ParseGetRequest(raw)
	if err != nil {
		return "", err
	}
	item, ok, err := load(id)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrNotFound
	}
	return FormatDetail(item), nil
}

func firstNonEmptyTrimmed(vals ...string) string {
	idx := slices.IndexFunc(vals, func(s string) bool { return strings.TrimSpace(s) != "" })
	if idx < 0 {
		return ""
	}
	return strings.TrimSpace(vals[idx])
}
