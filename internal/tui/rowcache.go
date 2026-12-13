package tui

import (
	"reflect"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/ChristopherDavenport/agentconsole/view"
)

// rowKey is what a settled row's block is drawn from besides the row.
type rowKey struct {
	entry      string // the row's EntryID
	o          opts   // the row's opts after flips (ro in renderRows)
	w          int    // the wrap width w in renderRows
	pal        Palette
	mdGen      int  // md.gen: the markdown theme's generation
	resultBack bool // ask.results[row.Call.CallID] when row.Call != nil
}

// rowBlock is a settled row's block as renderRows drew it.
type rowBlock struct {
	row       view.Row  // the row it was drawn from, compared on a hit
	linked    view.Call // ask.calls[row.ResultOf] when row.ResultOf != "", compared on a hit
	hasLinked bool
	b         string // the block after wrap(b, w), before any gutter
	h         int    // lipgloss.Height(b)
}

// rowCache keeps the blocks of settled rows between layouts, so a layout
// that only moves a spinner or repeats a message does not render and wrap
// the whole conversation again. It has the markdown's two generations: the
// blocks the last layout drew, and those this one has drawn so far, which
// replace the last at the layout's end (sweep). A nil *rowCache never hits
// and stores nothing.
//
// A settled row is exact to cache because its block is a function of the
// row, its key and its linked call only. A row reads the clock (asks.now,
// see clockOf and backgroundClock), the spinner frame and the asks (the
// permissions, questions and offered rules) only for calls in motion, in
// the background or asked about; settledRow admits none of those, so the
// block a hit returns is the one a fresh render would draw.
type rowCache struct {
	cache, used map[rowKey]rowBlock
	// wraps and wrapsUsed are the same for the blocks drawn outside the
	// rows, by their text and width (wrapped).
	wraps, wrapsUsed map[wrapKey]rowBlock
	// hits counts the blocks served from the cache, for the tests.
	hits int
	// lastSize is the length of the conversation renderRows drew last, the
	// size the next layout's builder is grown to (growTo).
	lastSize int
}

// growTo gives out room for the conversation the last layout drew, with an
// eighth to spare, so the layout writes its blocks without regrowing the
// builder. A nil cache has no last layout, so it grows nothing.
func (c *rowCache) growTo(out *strings.Builder) {
	if c == nil {
		return
	}
	out.Grow(c.lastSize + c.lastSize/8)
}

// noteSize keeps n as the size of the conversation the layout drew. A nil
// cache keeps nothing.
func (c *rowCache) noteSize(n int) {
	if c == nil {
		return
	}
	c.lastSize = n
}

// get is the block drawn for key k from a row r (and its linked call), if
// the layout has one that was drawn from the same row and linked call.
func (c *rowCache) get(k rowKey, r view.Row, linked view.Call, hasLinked bool) (rowBlock, bool) {
	if c == nil {
		return rowBlock{}, false
	}
	blk, ok := c.used[k]
	if !ok {
		blk, ok = c.cache[k]
		if !ok {
			return rowBlock{}, false
		}
	}
	if !reflect.DeepEqual(blk.row, r) || blk.hasLinked != hasLinked {
		return rowBlock{}, false
	}
	if hasLinked && !reflect.DeepEqual(blk.linked, linked) {
		return rowBlock{}, false
	}
	if _, ok := c.used[k]; !ok {
		if c.used == nil {
			c.used = map[rowKey]rowBlock{}
		}
		c.used[k] = blk
	}
	c.hits++
	return blk, true
}

// put stores the block drawn for key k in this layout.
func (c *rowCache) put(k rowKey, blk rowBlock) {
	if c == nil {
		return
	}
	if c.used == nil {
		c.used = map[rowKey]rowBlock{}
	}
	c.used[k] = blk
}

// wrapKey is a block drawn outside the rows (a turn's header, a quiet
// run's line) and the width it is wrapped to.
type wrapKey struct {
	s string
	w int
}

// wrapped is s wrapped to w and the number of its lines. A wrapping is a
// function of the text and the width alone, so the blocks drawn outside
// the rows are kept by their text, in the same two generations as the
// rows' blocks. A nil cache wraps every time.
func (c *rowCache) wrapped(s string, w int) (string, int) {
	if c == nil {
		b := wrap(s, w)
		return b, lipgloss.Height(b)
	}
	k := wrapKey{s, w}
	blk, ok := c.wrapsUsed[k]
	if !ok {
		if blk, ok = c.wraps[k]; !ok {
			blk.b = wrap(s, w)
			blk.h = lipgloss.Height(blk.b)
		}
		if c.wrapsUsed == nil {
			c.wrapsUsed = map[wrapKey]rowBlock{}
		}
		c.wrapsUsed[k] = blk
	}
	return blk.b, blk.h
}

// sweep ends a layout: what it did not draw is dropped.
func (c *rowCache) sweep() {
	if c == nil {
		return
	}
	c.cache, c.used = c.used, map[rowKey]rowBlock{}
	c.wraps, c.wrapsUsed = c.wrapsUsed, map[wrapKey]rowBlock{}
}

// settledRow is whether row r is settled, so its block may be cached, and
// the call it links to when it is a delivered result's row (linked, and
// hasLinked when that call is on the drawn rows). A row is settled when it
// is committed, not open, and no prompt; each call on it, and on the linked
// call, is ended: not in motion, not in the background, not deferred, and
// neither asked about nor offered a rule.
func settledRow(r view.Row, ask asks) (linked view.Call, hasLinked, ok bool) {
	if r.EntryID == "" || r.Live || r.Open || r.Prompt != nil {
		return view.Call{}, false, false
	}
	if r.Call != nil && !settledCall(*r.Call, ask) {
		return view.Call{}, false, false
	}
	if r.ResultOf != "" {
		linked, hasLinked = ask.calls[r.ResultOf]
		if hasLinked && !settledCall(linked, ask) {
			return view.Call{}, false, false
		}
	}
	return linked, hasLinked, true
}

// settledCall is whether c and every call under it is settled (see
// settledRow).
func settledCall(c view.Call, ask asks) bool {
	if moving(c) || inBackground(c) || c.State == view.CallDeferred {
		return false
	}
	if _, ok := ask.perms[c.CallID]; ok {
		return false
	}
	if _, ok := ask.questions[c.CallID]; ok {
		return false
	}
	if _, ok := ask.rules[c.CallID]; ok {
		return false
	}
	for _, ch := range c.Children {
		if !settledCall(ch, ask) {
			return false
		}
	}
	return true
}
