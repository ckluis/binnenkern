package binnenkern

import (
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// An answer shows while the model writes it. The words so far stay in the
// memory of the server, and only the person who asked gets them, over the
// stream of their own pages. What is saved is the whole answer.

const (
	aloudEvery = 200 * time.Millisecond // how often another server hears more
	aloudPart  = 1500                   // bytes for another server at a time
	mostAloud  = 60000
)

type aloud struct {
	owner int
	text  string
	told  int  // bytes that the other servers have
	due   bool // the other servers hear more in a moment
	heard bool // it is written on another server
}

// says adds words to an answer that is being written.
func (a *Engine) says(chat, owner int, more string) {
	p := &a.pulse
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	x := p.aloud[chat]
	if x == nil {
		x = p.begins(chat, owner)
	}
	if len(x.text)+len(more) > mostAloud {
		return
	}
	x.text += more
	p.tellAloud(chat, owner)
	if a.db != nil && !x.due {
		x.due = true
		time.AfterFunc(aloudEvery, func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			if x.due = false; !p.closed && p.aloud[chat] == x {
				a.speak()
			}
		})
	}
}

// endAloud ends it: the answer is saved now, or will not come.
func (a *Engine) endAloud(chat int) {
	p := &a.pulse
	p.mu.Lock()
	defer p.mu.Unlock()
	if x := p.aloud[chat]; x != nil {
		delete(p.aloud, chat)
		if a.db != nil && x.told > 0 {
			p.mail = append(p.mail, Row{"chat": chat, "person": x.owner, "done": true})
			a.speak()
		}
	}
}

func (p *pulse) begins(chat, owner int) *aloud {
	if p.aloud == nil {
		p.aloud = map[int]*aloud{}
	}
	x := &aloud{owner: owner}
	p.aloud[chat] = x
	return x
}

func (p *pulse) tellAloud(chat, owner int) {
	for l := range p.listeners {
		if l.who.User == owner {
			if l.aloud == nil {
				l.aloud = map[int]bool{}
			}
			l.aloud[chat] = true
			l.nudge()
		}
	}
}

// aloudNotes is what the other servers do not have yet. The caller holds the
// pulse.
func (p *pulse) aloudNotes() []note {
	var out []note
	for chat, x := range p.aloud {
		for !x.heard && x.told < len(x.text) {
			end := min(len(x.text), x.told+aloudPart)
			for end < len(x.text) && !utf8.RuneStart(x.text[end]) {
				end--
			}
			out = append(out, note{From: p.name, Chat: chat, Person: x.owner, Start: x.told, Text: x.text[x.told:end]})
			x.told = end
		}
	}
	return out
}

// hearsAloud takes in what another server says. Who missed the start shows the
// answer when it is saved.
func (p *pulse) hearsAloud(n note) {
	x := p.aloud[n.Chat]
	switch {
	case x != nil && !x.heard:
		return
	case n.Done:
		delete(p.aloud, n.Chat)
		return
	case n.Start == 0:
		x = p.begins(n.Chat, n.Person)
		x.heard = true
	case x == nil || x.owner != n.Person || len(x.text) != n.Start:
		delete(p.aloud, n.Chat)
		return
	}
	x.text += n.Text
	p.tellAloud(n.Chat, n.Person)
}

// soFar is what the model has written of an answer.
func (a *Engine) soFar(chat, owner int) string {
	p := &a.main().pulse
	p.mu.Lock()
	defer p.mu.Unlock()
	if x := p.aloud[chat]; x != nil && x.owner == owner {
		return tidyEnd(x.text)
	}
	return ""
}

// tidyEnd leaves out the start of a mark whose end is still to come, so that a
// bold word does not begin as two stars.
func tidyEnd(text string) string {
	text = strings.TrimRight(cleaned(text), " \n\t*`-")
	line := text[strings.LastIndexByte(text, '\n')+1:]
	if strings.Count(line, "**")%2 == 1 {
		return text + "**"
	}
	if strings.Count(line, "`")%2 == 1 {
		return text + "`"
	}
	return text
}

// speaker sends a text to a page while it is written. Until the first words it
// has sent nothing, so that a refusal is an ordinary one.
type speaker struct {
	w       http.ResponseWriter
	c       *http.ResponseController
	started bool
	gone    bool
}

func (s *speaker) send(x Row) {
	if s.gone {
		return
	}
	if !s.started {
		s.started = true
		s.w.Header().Set("Content-Type", "text/event-stream")
		s.w.Header().Set("X-Accel-Buffering", "no")
	}
	s.c.SetWriteDeadline(time.Now().Add(streamWrite))
	if _, e := s.w.Write([]byte("data: " + string(encode(x)) + "\n\n")); e != nil || s.c.Flush() != nil {
		s.gone = true
	}
}
