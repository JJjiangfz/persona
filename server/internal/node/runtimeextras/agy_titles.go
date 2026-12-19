package runtimeextras

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// AgyMetadataMax bounds the metadata file read for titles: a conversation's summary is under 2 KiB.
const AgyMetadataMax = 16 << 20

// AgyTitleBook is agy's titles by conversation as read from its metadata file, and that file.
type AgyTitleBook struct {
	Path   string
	File   os.FileInfo
	Titles map[string]string
}

// Title returns conversation's title from b, or "" when b is nil or absent.
func (b *AgyTitleBook) Title(conversation string) string {
	if b == nil {
		return ""
	}
	return b.Titles[conversation]
}

// Fresh reports whether b still matches info at path (re-reading files modified within the last second).
func (b *AgyTitleBook) Fresh(path string, info os.FileInfo, sameFile func(a, b os.FileInfo) bool) bool {
	return b != nil && b.Path == path && sameFile(info, b.File) && time.Since(info.ModTime()) > time.Second
}

// AgyStandInTitle reports whether r carries the companion's untitled placeholder (its folder name or standIn).
func AgyStandInTitle(r proto.Session, standIn string) bool {
	return r.Title == standIn || (r.Cwd != "" && r.Title == filepath.Base(r.Cwd))
}

// ReadAgyTitles reads the titles in agy's metadata file at path, nil when it cannot be opened.
func ReadAgyTitles(path string) *AgyTitleBook {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	book := &AgyTitleBook{Path: path, File: info}
	if info.Size() > AgyMetadataMax {
		return book
	}
	raw, err := io.ReadAll(io.LimitReader(f, AgyMetadataMax+1))
	if err != nil {
		return nil
	}
	var meta struct {
		Conversations map[string]struct {
			Summary *struct {
				Title string `json:"Title"`
			} `json:"summary"`
		} `json:"conversations"`
	}
	if len(raw) > AgyMetadataMax || json.Unmarshal(raw, &meta) != nil {
		return book
	}
	book.Titles = make(map[string]string, len(meta.Conversations))
	for id, c := range meta.Conversations {
		if c.Summary == nil {
			continue
		}
		if title := NormalizeRenameTitle(c.Summary.Title); title != "" {
			book.Titles[id] = title
		}
	}
	return book
}

// NormalizeRenameTitle collapses runs of whitespace and newlines into single spaces.
func NormalizeRenameTitle(title string) string {
	return strings.Join(strings.Fields(title), " ")
}

// SetSessionManualTitle clones sessions with id's Title/TitleManual/TitleSource updated, returning false if absent.
func SetSessionManualTitle(sessions []proto.Session, id, title string) ([]proto.Session, bool) {
	if id == "" || title == "" {
		return sessions, false
	}
	for i := range sessions {
		if sessions[i].SessionID == id {
			next := slices.Clone(sessions)
			next[i].Title = title
			next[i].TitleManual = true
			next[i].TitleSource = proto.TitleSourceManual
			return next, true
		}
	}
	return sessions, false
}

// AgyRenameEligible reports whether a runtime connection may handle session.rename for an agy pane in rootDir.
func AgyRenameEligible(ready bool, daemon string, remoteAgent bool, runtimeID, wantRuntime string, canRename bool, dataDir, rootDir, defaultRoot string, sameDir func(string, string) bool) bool {
	if !ready || daemon != "" || remoteAgent || runtimeID != wantRuntime || !canRename {
		return false
	}
	if dataDir != "" {
		return sameDir(dataDir, rootDir)
	}
	return rootDir == "" || sameDir(rootDir, defaultRoot)
}

// CallAgyRename forwards session.rename to peer with a bounded timeout and label-wrapped transport errors.
func CallAgyRename(ctx context.Context, timeout time.Duration, peer *rpc.Peer, label, sessionID, title string, isRPCError func(error) bool) error {
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var out json.RawMessage
	if err := peer.Call(callCtx, "session.rename", map[string]any{"session_id": sessionID, "title": title}, &out); err != nil {
		if !isRPCError(err) {
			return fmt.Errorf("%s: %w", label, err)
		}
		return err
	}
	return nil
}
