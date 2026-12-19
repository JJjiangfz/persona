package node

import (
	"os"
	"path/filepath"

	"github.com/nwverse/persona/server/internal/node/runtimeextras"
	"github.com/nwverse/persona/server/internal/proto"
)

// An agy pane's row is herdr's agent (sessions.go), titled with the terminal's title. agy sets none, so the row kept the
// shell's ("user@host: /path") or nothing, and the apps showed herdr's tab name ("agent-2") even once the node read the
// pane's conversation (#13639). Once the node knows that conversation (agyConversation, agypane.go), the row is titled
// after it, as the companion titles the conversation's own row (integrations/antigravity, listSessions):
//   - the companion's title for it, unless that is its stand-in for a conversation agy has not titled (agyStandInTitle);
//   - else agy's own title: the summary the CLI keeps for each conversation in cache/conversation_metadata.json. agy
//     does not record whether a person or its model chose it, so its provenance stays unknown and Persona's automatic
//     naming leaves it as it is;
//   - else the first message the user typed into it, clipped like any untitled row's (promptTitle), with title_source
//     "prompt", which Persona's automatic naming may replace.
// With none of them yet, and while the conversation is not known, the terminal's title stands.

// agyStandIn is the title the companion gives a conversation agy has not titled and that has no folder.
const agyStandIn = "Antigravity"

// agyMetadataFile is where agy's CLI keeps a summary of each of its conversations, under its data directory.
var agyMetadataFile = filepath.Join("cache", "conversation_metadata.json")

type agyTitleBook = runtimeextras.AgyTitleBook

// agyPaneTitle titles s, the row of an agy pane, after conversation, the pane's conversation ("" while not known).
func (n *Node) agyPaneTitle(s *proto.Session, conversation string) { n.agyPaneTitleIn(s, conversation, nil) }

func (n *Node) agyPaneTitleIn(s *proto.Session, conversation string, pass *codexListPass) {
	if isStartScriptTitle(s.Title) {
		s.Title = ""
	}
	if conversation != "" {
		if r, _, ok := n.runtimes.rowOf(agyAgent + "-" + conversation); ok && r.Title != "" && (r.TitleManual || !runtimeextras.AgyStandInTitle(r, agyStandIn)) {
			s.Title, s.TitleManual, s.TitleSource = r.Title, r.TitleManual, r.TitleSource
			return
		}
		if title := n.agyNativeTitleIn(conversation, pass); title != "" {
			s.Title, s.TitleManual, s.TitleSource = title, false, proto.TitleSourceUnknown
			return
		}
		if u, ok := n.agyTranscriptMetaForList(conversation, pass); ok {
			if title := promptTitle(u.First()); title != "" {
				s.Title, s.TitleManual, s.TitleSource = title, false, proto.TitleSourcePrompt
				return
			}
		}
	}
	if n.state != nil {
		if st, ok := n.state.get(s.SessionID); ok && st.StartTitle != "" &&
			(s.Title == "" || s.Title == agyAgent || (s.Cwd != "" && s.Title == filepath.Base(s.Cwd))) {
			s.Title, s.TitleManual, s.TitleSource = st.StartTitle, false, proto.TitleSourcePrompt
		}
	}
}

// agyNativeTitle is agy's own title for conversation, "" while it has none or its metadata cannot be read. agy rewrites
// the file as its conversations go on and the list is built every second, so it is parsed again only when it changed.
func (n *Node) agyNativeTitle(conversation string) string {
	return n.agyNativeTitleIn(conversation, nil)
}

func (n *Node) agyNativeTitleIn(conversation string, pass *codexListPass) string {
	path := filepath.Join(n.agyRootKnownFor(conversation), agyMetadataFile)
	if pass != nil {
		if book, ok := pass.agyTitleBooks[path]; ok {
			return book.Title(conversation)
		}
	}
	remember := func(book *agyTitleBook) {
		if pass != nil {
			if pass.agyTitleBooks == nil {
				pass.agyTitleBooks = map[string]*agyTitleBook{}
			}
			pass.agyTitleBooks[path] = book
		}
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		remember(nil)
		return ""
	}
	n.mu.Lock()
	book := n.agyTitles[path]
	n.mu.Unlock()
	if !book.Fresh(path, info, sameAgyFile) {
		if book = runtimeextras.ReadAgyTitles(path); book == nil {
			remember(nil)
			return ""
		}
		n.mu.Lock()
		if n.agyTitles == nil {
			n.agyTitles = map[string]*agyTitleBook{}
		}
		n.agyTitles[path] = book
		n.mu.Unlock()
	}
	remember(book)
	return book.Title(conversation)
}
