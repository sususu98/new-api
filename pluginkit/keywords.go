package pluginkit

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
	"unsafe"

	"github.com/MoeForge/moejs"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// maxKeywordMatches bounds the keywords one utils.keywords call returns.
const maxKeywordMatches = 32

// Limits for utils.matchLiterals (ad-hoc multi-literal Aho-Corasick scan).
const (
	maxLiteralMatches       = 256
	maxLiteralPatterns      = 2048
	maxLiteralPatternBytes  = 256 << 10
	maxLiteralMatcherCaches = 128
)

// maxDFACells bounds the flat alphabet-compressed DFA table to <= ~4 MiB per
// matcher; larger automatons stay in compact root-table + sorted-edge NFA form.
const maxDFACells = 1_000_000

// keywordSearchChunk is kept for compatibility with tests that exercise long
// texts spanning chunk boundaries.
const keywordSearchChunk = 4096

// keywordBuilds counts the matchers built, for tests.
var keywordBuilds atomic.Int64

// keywordList is the parsed value of a keywords format field: its distinct
// non-empty lines, trimmed. Its matchers are built when a hook first matches
// with them and then shared by every call.
type keywordList struct {
	hash    [sha256.Size]byte
	words   []string
	longest int
	once    [2]sync.Once
	built   [2]*keywordMatcher
}

type acEdge struct {
	b    byte
	next int32
}

type acNode struct {
	edges []acEdge
	fail  int32
}

// keywordMatcher is a zero-allocation UTF-8 byte-level Aho-Corasick automaton.
// Small/medium automatons promote to a flat alphabet-compressed DFA table; very
// large ones stay in compact sorted-edge NFA form with an O(1) root jump table.
type keywordMatcher struct {
	caseSensitive bool
	words         []string // output spellings indexed by matchWord[state]
	matchWord     []int32  // index into words, or -1
	dictLink      []int32  // nearest strict suffix state with matchWord >= 0, or -1
	outHead       []int32  // state if matchWord[state] >= 0, else dictLink[state]

	// Flat DFA representation (active when dfa != nil).
	dfa    []int32
	alpha  [256]uint8
	stride int

	// Compact NFA fallback (active when dfa == nil && len(nodes) > 0).
	rootNext [256]int32
	nodes    []acNode
}

func findACEdge(edges []acEdge, b byte) int32 {
	n := len(edges)
	if n <= 8 {
		for i := 0; i < n; i++ {
			if edges[i].b == b {
				return edges[i].next
			}
		}
		return -1
	}
	lo, hi := 0, n-1
	for lo <= hi {
		mid := int(uint(lo+hi) >> 1)
		mb := edges[mid].b
		if mb == b {
			return edges[mid].next
		}
		if mb < b {
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return -1
}

func insertACEdge(edges []acEdge, b byte, next int32) []acEdge {
	pos := len(edges)
	for i := 0; i < len(edges); i++ {
		if edges[i].b > b {
			pos = i
			break
		}
	}
	edges = append(edges, acEdge{})
	copy(edges[pos+1:], edges[pos:])
	edges[pos] = acEdge{b: b, next: next}
	return edges
}

func buildByteACMatcher(words []string, caseSensitive bool) *keywordMatcher {
	m := &keywordMatcher{caseSensitive: caseSensitive}
	if len(words) == 0 {
		return m
	}
	seen := make(map[string]struct{}, len(words))
	nodes := make([]acNode, 1, min(len(words)*4+1, 65536))
	matchWord := []int32{-1}
	var used [256]bool

	for _, raw := range words {
		if raw == "" {
			continue
		}
		pat := raw
		if !caseSensitive {
			pat = strings.ToLower(raw)
		}
		if _, dup := seen[pat]; dup {
			continue
		}
		seen[pat] = struct{}{}
		wordIdx := int32(len(m.words))
		m.words = append(m.words, raw)

		cur := int32(0)
		for i := 0; i < len(pat); i++ {
			b := pat[i]
			used[b] = true
			nxt := findACEdge(nodes[cur].edges, b)
			if nxt < 0 {
				nxt = int32(len(nodes))
				nodes = append(nodes, acNode{})
				matchWord = append(matchWord, -1)
				nodes[cur].edges = insertACEdge(nodes[cur].edges, b, nxt)
			}
			cur = nxt
		}
		matchWord[cur] = wordIdx
	}
	if len(m.words) == 0 {
		return m
	}

	numStates := len(nodes)
	dictLink := make([]int32, numStates)
	for i := range dictLink {
		dictLink[i] = -1
	}

	// BFS failure & dictionary suffix links; queue preserves BFS order for DFA build.
	queue := make([]int32, 0, numStates)
	for _, e := range nodes[0].edges {
		m.rootNext[e.b] = e.next
		queue = append(queue, e.next)
	}
	for head := 0; head < len(queue); head++ {
		u := queue[head]
		for _, e := range nodes[u].edges {
			v := e.next
			f := nodes[u].fail
			for f != 0 && findACEdge(nodes[f].edges, e.b) < 0 {
				f = nodes[f].fail
			}
			if f == 0 {
				nodes[v].fail = m.rootNext[e.b]
			} else {
				nodes[v].fail = findACEdge(nodes[f].edges, e.b)
			}
			failState := nodes[v].fail
			if matchWord[failState] >= 0 {
				dictLink[v] = failState
			} else {
				dictLink[v] = dictLink[failState]
			}
			queue = append(queue, v)
		}
	}

	outHead := make([]int32, numStates)
	for s := 0; s < numStates; s++ {
		if matchWord[s] >= 0 {
			outHead[s] = int32(s)
		} else {
			outHead[s] = dictLink[s]
		}
	}
	m.matchWord = matchWord
	m.dictLink = dictLink
	m.outHead = outHead

	// Alphabet compression: class 0 represents all bytes never seen in any pattern.
	classCount := 1
	for b := 0; b < 256; b++ {
		if used[b] {
			m.alpha[b] = uint8(classCount)
			classCount++
		}
	}
	if classCount <= 256 && int64(numStates)*int64(classCount) <= maxDFACells {
		dfa := make([]int32, numStates*classCount)
		for _, e := range nodes[0].edges {
			dfa[int(m.alpha[e.b])] = e.next
		}
		for _, u := range queue {
			failRow := int(nodes[u].fail) * classCount
			uRow := int(u) * classCount
			copy(dfa[uRow:uRow+classCount], dfa[failRow:failRow+classCount])
			for _, e := range nodes[u].edges {
				dfa[uRow+int(m.alpha[e.b])] = e.next
			}
		}
		m.dfa = dfa
		m.stride = classCount
	} else {
		m.nodes = nodes
	}
	return m
}

func newKeywordList(text string, hash [sha256.Size]byte) *keywordList {
	list := &keywordList{hash: hash}
	seen := make(map[string]struct{})
	for line := range strings.SplitSeq(text, "\n") {
		word := strings.TrimSpace(line)
		if word == "" {
			continue
		}
		if _, duplicate := seen[word]; duplicate {
			continue
		}
		seen[word] = struct{}{}
		list.words = append(list.words, word)
		list.longest = max(list.longest, UTF16Len(word))
	}
	return list
}

func (l *keywordList) matcher(caseSensitive bool) *keywordMatcher {
	variant := 0
	if caseSensitive {
		variant = 1
	}
	l.once[variant].Do(func() {
		keywordBuilds.Add(1)
		l.built[variant] = buildByteACMatcher(l.words, caseSensitive)
	})
	return l.built[variant]
}

// find returns the distinct keywords in text, as the list spells them, in
// the order they first end in text; at most limit.
func (m *keywordMatcher) find(text string, limit int) []string {
	if len(m.words) == 0 || text == "" || limit <= 0 {
		return nil
	}
	var found []string
	var smallSeen [16]int32
	smallN := 0
	var largeSeen map[int32]struct{}

	emit := func(out int32) bool {
		for s := out; s >= 0; s = m.dictLink[s] {
			wIdx := m.matchWord[s]
			if wIdx < 0 {
				continue
			}
			if largeSeen != nil {
				if _, dup := largeSeen[wIdx]; dup {
					continue
				}
				largeSeen[wIdx] = struct{}{}
			} else {
				dup := false
				for k := 0; k < smallN; k++ {
					if smallSeen[k] == wIdx {
						dup = true
						break
					}
				}
				if dup {
					continue
				}
				if smallN < len(smallSeen) {
					smallSeen[smallN] = wIdx
					smallN++
				} else {
					largeSeen = make(map[int32]struct{}, min(limit, 64))
					for k := 0; k < smallN; k++ {
						largeSeen[smallSeen[k]] = struct{}{}
					}
					largeSeen[wIdx] = struct{}{}
				}
			}
			found = append(found, m.words[wIdx])
			if len(found) == limit {
				return true
			}
		}
		return false
	}

	state := int32(0)
	outHead := m.outHead

	if m.dfa != nil {
		dfa := m.dfa
		stride := m.stride
		alpha := &m.alpha
		if m.caseSensitive {
			for i := 0; i < len(text); i++ {
				state = dfa[int(state)*stride+int(alpha[text[i]])]
				if out := outHead[state]; out >= 0 {
					if emit(out) {
						return found
					}
				}
			}
			return found
		}
		// Case-insensitive streaming UTF-8 lowercasing (matches strings.ToLower
		// without allocating a lowercased copy of text).
		var runeBuf [utf8.UTFMax]byte
		for i := 0; i < len(text); {
			b := text[i]
			if b < utf8.RuneSelf {
				if b >= 'A' && b <= 'Z' {
					b += 'a' - 'A'
				}
				state = dfa[int(state)*stride+int(alpha[b])]
				if out := outHead[state]; out >= 0 {
					if emit(out) {
						return found
					}
				}
				i++
				continue
			}
			r, size := utf8.DecodeRuneInString(text[i:])
			if (r >= 0x3000 && r <= 0x9FFF) || (r >= 0xAC00 && r <= 0xD7AF) {
				for j := 0; j < size; j++ {
					state = dfa[int(state)*stride+int(alpha[text[i+j]])]
					if out := outHead[state]; out >= 0 {
						if emit(out) {
							return found
						}
					}
				}
				i += size
				continue
			}
			if lr := unicode.ToLower(r); lr != r {
				n := utf8.EncodeRune(runeBuf[:], lr)
				for j := 0; j < n; j++ {
					state = dfa[int(state)*stride+int(alpha[runeBuf[j]])]
					if out := outHead[state]; out >= 0 {
						if emit(out) {
							return found
						}
					}
				}
				i += size
				continue
			}
			for j := 0; j < size; j++ {
				state = dfa[int(state)*stride+int(alpha[text[i+j]])]
				if out := outHead[state]; out >= 0 {
					if emit(out) {
						return found
					}
				}
			}
			i += size
		}
		return found
	}

	// Compact NFA fallback (used for very large >maxDFACells automatons).
	nodes := m.nodes
	rootNext := &m.rootNext
	stepNFA := func(b byte) bool {
		if state == 0 {
			state = rootNext[b]
		} else {
			for state != 0 {
				if nxt := findACEdge(nodes[state].edges, b); nxt >= 0 {
					state = nxt
					break
				}
				state = nodes[state].fail
			}
			if state == 0 {
				state = rootNext[b]
			}
		}
		if out := outHead[state]; out >= 0 {
			return emit(out)
		}
		return false
	}
	if m.caseSensitive {
		for i := 0; i < len(text); i++ {
			if stepNFA(text[i]) {
				return found
			}
		}
		return found
	}
	var runeBuf [utf8.UTFMax]byte
	for i := 0; i < len(text); {
		b := text[i]
		if b < utf8.RuneSelf {
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if stepNFA(b) {
				return found
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		if (r >= 0x3000 && r <= 0x9FFF) || (r >= 0xAC00 && r <= 0xD7AF) {
			for j := 0; j < size; j++ {
				if stepNFA(text[i+j]) {
					return found
				}
			}
			i += size
			continue
		}
		if lr := unicode.ToLower(r); lr != r {
			n := utf8.EncodeRune(runeBuf[:], lr)
			for j := 0; j < n; j++ {
				if stepNFA(runeBuf[j]) {
					return found
				}
			}
			i += size
			continue
		}
		for j := 0; j < size; j++ {
			if stepNFA(text[i+j]) {
				return found
			}
		}
		i += size
	}
	return found
}

// instanceKeywords is what an instance config's keywords fields hold, for
// the config as the instance had it: the bytes of Config, by address, and
// the config hooks read in ctx.config.
type instanceKeywords struct {
	config *byte
	length int
	fields []string
	lists  map[string]*keywordList
	view   json.RawMessage
}

type keywordConfigKey struct {
	plugin, instance string
}

// keywordConfigs maps a plugin key and instance id to its instanceKeywords.
// An instance's config is parsed again whenever the options reload, so the
// entry is matched by address first and by content hash after that; a list
// whose content did not change keeps its matchers.
var keywordConfigs sync.Map

// maxKeywordConfigs bounds keywordConfigs; past it the map starts again
// empty, dropping the entries of removed instances.
const maxKeywordConfigs = 256

var keywordConfigCount atomic.Int64

// instanceKeywordsOf returns the keywords of tctx's instance config for the
// keywords fields of its plugin.
func instanceKeywordsOf(pluginKey string, tctx *TransformContext) *instanceKeywords {
	fields := tctx.keywordFields
	config := tctx.Config
	key := keywordConfigKey{plugin: pluginKey, instance: tctx.Instance.ID}
	var previous *instanceKeywords
	if tctx.Instance.ID != "" {
		if cached, ok := keywordConfigs.Load(key); ok {
			previous = cached.(*instanceKeywords)
			if previous.config == unsafe.SliceData(config) && previous.length == len(config) && slices.Equal(previous.fields, fields) {
				return previous
			}
		}
	}
	entry := &instanceKeywords{config: unsafe.SliceData(config), length: len(config), fields: fields, lists: make(map[string]*keywordList, len(fields)), view: config}
	for _, field := range fields {
		value := gjson.GetBytes(config, gjson.Escape(field))
		if value.Type != gjson.String {
			continue
		}
		hash := sha256.Sum256([]byte(value.Str))
		list := (*keywordList)(nil)
		if previous != nil && previous.lists[field] != nil && previous.lists[field].hash == hash {
			list = previous.lists[field]
		} else {
			list = newKeywordList(value.Str, hash)
		}
		entry.lists[field] = list
		summary := fmt.Sprintf(`{"count":%d,"longest":%d}`, len(list.words), list.longest)
		if view, err := sjson.SetRawBytes(entry.view, gjson.Escape(field), []byte(summary)); err == nil {
			entry.view = view
		}
	}
	if tctx.Instance.ID != "" {
		if previous == nil && keywordConfigCount.Add(1) > maxKeywordConfigs {
			keywordConfigs.Clear()
			keywordConfigCount.Store(1)
		}
		keywordConfigs.Store(key, entry)
	}
	return entry
}

// hookConfig is ctx.config: the instance config with each keywords field
// read as {count, longest}, the number of keywords and the UTF-16 length of
// the longest.
func (p *LoadedPlugin) hookConfig(tctx *TransformContext) json.RawMessage {
	if len(tctx.keywordFields) == 0 || len(tctx.Config) == 0 {
		return tctx.Config
	}
	return instanceKeywordsOf(p.Engine.key, tctx).view
}

// keywords is utils.keywords(field, text, {caseSensitive?}): the distinct
// keywords of the instance config's keywords field that text contains.
func (c *runtimeCall) keywords(r *moejs.Realm, fieldArgument, textArgument, optionsArgument moejs.Value) (moejs.Value, error) {
	if c.transform == nil {
		return moejs.Undefined(), fmt.Errorf("utils.keywords is available in request processing hooks only")
	}
	field, err := stringValue(r, fieldArgument)
	if err != nil {
		return moejs.Undefined(), err
	}
	if !slices.Contains(c.transform.keywordFields, field) {
		return moejs.Undefined(), r.TypeError("utils.keywords: %q is not a keywords field of the instance config", field)
	}
	text, err := stringValue(r, textArgument)
	if err != nil {
		return moejs.Undefined(), err
	}
	caseSensitive := false
	if !optionsArgument.IsNullish() {
		if !optionsArgument.IsObject() {
			return moejs.Undefined(), r.TypeError("utils.keywords options must be an object")
		}
		value, err := optionsArgument.AsObject().GetProp(r, r.KeyFromGoString("caseSensitive"))
		if err != nil {
			return moejs.Undefined(), err
		}
		if !value.IsUndefined() && !value.IsBool() {
			return moejs.Undefined(), r.TypeError("utils.keywords caseSensitive must be a boolean")
		}
		caseSensitive = value.IsTrue()
	}
	var found []string
	if list := instanceKeywordsOf(c.engine.key, c.transform).lists[field]; list != nil {
		found = list.matcher(caseSensitive).find(text, maxKeywordMatches)
	}
	items := make([]moejs.Value, len(found))
	for index, word := range found {
		items[index] = moejs.String(word)
	}
	return r.FromGo(r.NewArrayFromSlice(items))
}

type literalMatcherKey struct {
	caseSensitive bool
	hash          [sha256.Size]byte
}

var (
	literalMatcherCache      sync.Map
	literalMatcherCacheCount atomic.Int64
)

func cachedLiteralMatcher(words []string, caseSensitive bool) *keywordMatcher {
	h := sha256.New()
	var lenBuf [8]byte
	for _, w := range words {
		binary.LittleEndian.PutUint64(lenBuf[:], uint64(len(w)))
		_, _ = h.Write(lenBuf[:])
		_, _ = h.Write([]byte(w))
	}
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	key := literalMatcherKey{caseSensitive: caseSensitive, hash: sum}
	if cached, ok := literalMatcherCache.Load(key); ok {
		return cached.(*keywordMatcher)
	}
	matcher := buildByteACMatcher(words, caseSensitive)
	if _, loaded := literalMatcherCache.LoadOrStore(key, matcher); !loaded {
		if literalMatcherCacheCount.Add(1) > maxLiteralMatcherCaches {
			literalMatcherCache.Clear()
			literalMatcherCache.Store(key, matcher)
			literalMatcherCacheCount.Store(1)
		}
	}
	return matcher
}

// matchLiterals is utils.matchLiterals(literals, text, {caseSensitive?}):
// scans text in a single cached Aho-Corasick pass for all distinct strings in
// literals, returning up to maxLiteralMatches unique matches.
func (c *runtimeCall) matchLiterals(r *moejs.Realm, literalsArgument, textArgument, optionsArgument moejs.Value) (moejs.Value, error) {
	if !literalsArgument.IsObject() {
		return moejs.Undefined(), r.TypeError("utils.matchLiterals literals must be an array of strings")
	}
	exported, err := r.ToGoStrict(literalsArgument)
	if err != nil {
		return moejs.Undefined(), err
	}
	rawSlice, ok := exported.([]any)
	if !ok {
		return moejs.Undefined(), r.TypeError("utils.matchLiterals literals must be an array of strings")
	}
	if len(rawSlice) > maxLiteralPatterns {
		return moejs.Undefined(), r.TypeError("utils.matchLiterals accepts at most %d literals", maxLiteralPatterns)
	}
	words := make([]string, 0, len(rawSlice))
	seen := make(map[string]struct{}, len(rawSlice))
	totalBytes := 0
	for _, elem := range rawSlice {
		s, ok := elem.(string)
		if !ok {
			return moejs.Undefined(), r.TypeError("utils.matchLiterals literals must be an array of strings")
		}
		if s == "" {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		totalBytes += len(s)
		if totalBytes > maxLiteralPatternBytes {
			return moejs.Undefined(), r.TypeError("utils.matchLiterals total literal size exceeds limit")
		}
		words = append(words, s)
	}
	text, err := stringValue(r, textArgument)
	if err != nil {
		return moejs.Undefined(), err
	}
	caseSensitive := false
	if !optionsArgument.IsNullish() {
		if !optionsArgument.IsObject() {
			return moejs.Undefined(), r.TypeError("utils.matchLiterals options must be an object")
		}
		value, err := optionsArgument.AsObject().GetProp(r, r.KeyFromGoString("caseSensitive"))
		if err != nil {
			return moejs.Undefined(), err
		}
		if !value.IsUndefined() && !value.IsBool() {
			return moejs.Undefined(), r.TypeError("utils.matchLiterals caseSensitive must be a boolean")
		}
		caseSensitive = value.IsTrue()
	}
	if len(words) == 0 || text == "" {
		return r.FromGo(r.NewArrayFromSlice(nil))
	}
	found := cachedLiteralMatcher(words, caseSensitive).find(text, maxLiteralMatches)
	items := make([]moejs.Value, len(found))
	for index, word := range found {
		items[index] = moejs.String(word)
	}
	return r.FromGo(r.NewArrayFromSlice(items))
}
