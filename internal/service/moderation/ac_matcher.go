package moderation

import (
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	domainmoderation "github.com/Tidehyc/gorangefeed/internal/domain/moderation"
)

type acPattern struct {
	word      string
	riskScore int
}

type acNode struct {
	children    map[rune]*acNode
	fail        *acNode
	ownPatterns []acPattern
	patterns    []acPattern
}

func newACNode() *acNode {
	return &acNode{
		children: make(map[rune]*acNode),
	}
}

// ACMatcher implements domainmoderation.SensitiveMatcher using the Aho-Corasick algorithm.
type ACMatcher struct {
	mu        sync.RWMutex
	root      *acNode
	rootASCII [128]*acNode
}

// NewACMatcher creates an initialized ACMatcher with default high-risk and medium-risk vocabularies.
func NewACMatcher() *ACMatcher {
	m := &ACMatcher{
		root: newACNode(),
	}
	m.loadDefaultDictionary()
	m.Build()
	return m
}

func (m *ACMatcher) loadDefaultDictionary() {
	// High-risk prohibited keywords (score 80~100) -> auto rejected
	highRisk := []string{"违禁品", "赌博", "枪支", "毒品", "暴恐", "反动", "炸弹", "色情", "诈骗", "假钞"}
	for _, w := range highRisk {
		m.AddWord(w, 85)
	}

	// Medium-risk sensitive keywords (score 30~50) -> pending human review
	mediumRisk := []string{"兼职刷单", "加微信", "加v信", "私聊", "引流", "高仿", "办证", "免费领苹果", "日入过万"}
	for _, w := range mediumRisk {
		m.AddWord(w, 40)
	}
}

// AddWord inserts a keyword with its risk score into the Trie before Build.
func (m *ACMatcher) AddWord(word string, riskScore int) {
	m.mu.Lock()
	defer m.mu.Unlock()

	word = strings.TrimSpace(strings.ToLower(word))
	if word == "" {
		return
	}
	curr := m.root
	for _, r := range word {
		child, ok := curr.children[r]
		if !ok {
			child = newACNode()
			curr.children[r] = child
		}
		curr = child
	}
	curr.ownPatterns = append(curr.ownPatterns, acPattern{
		word:      word,
		riskScore: riskScore,
	})
}

// Build constructs the BFS failure links across the Trie.
// Repeated calls to Build are idempotent.
func (m *ACMatcher) Build() {
	m.mu.Lock()
	defer m.mu.Unlock()

	var clearASCII [128]*acNode
	m.rootASCII = clearASCII
	m.root.fail = nil
	m.root.patterns = nil

	queue := make([]*acNode, 0, len(m.root.children))
	for r, child := range m.root.children {
		child.fail = m.root
		child.patterns = child.ownPatterns
		if r >= 0 && r < 128 {
			m.rootASCII[r] = child
		}
		queue = append(queue, child)
	}

	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]

		for r, child := range curr.children {
			f := curr.fail
			for f != nil {
				if next, ok := f.children[r]; ok {
					child.fail = next
					break
				}
				f = f.fail
			}
			if child.fail == nil {
				child.fail = m.root
			}
			if len(child.fail.patterns) > 0 {
				if len(child.ownPatterns) == 0 {
					child.patterns = child.fail.patterns
				} else {
					merged := make([]acPattern, 0, len(child.ownPatterns)+len(child.fail.patterns))
					merged = append(merged, child.ownPatterns...)
					merged = append(merged, child.fail.patterns...)
					child.patterns = merged
				}
			} else {
				child.patterns = child.ownPatterns
			}
			queue = append(queue, child)
		}
	}
}

// Match scans text against the Aho-Corasick automaton in O(n) time.
func (m *ACMatcher) Match(text string) domainmoderation.MatchResult {
	m.mu.RLock()
	defer m.mu.RUnlock()

	curr := m.root
	var matchedMap map[string]int
	maxRisk := 0

	for _, r := range text {
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		} else if r >= utf8.RuneSelf {
			r = unicode.ToLower(r)
		}

		for {
			if curr == m.root {
				if r >= 0 && r < 128 {
					if next := m.rootASCII[r]; next != nil {
						curr = next
					}
					break
				}
				if next, ok := curr.children[r]; ok {
					curr = next
				}
				break
			}
			if len(curr.children) > 0 {
				if next, ok := curr.children[r]; ok {
					curr = next
					break
				}
			}
			curr = curr.fail
			if curr == nil {
				curr = m.root
			}
		}

		if len(curr.patterns) > 0 {
			if matchedMap == nil {
				matchedMap = make(map[string]int)
			}
			for _, pat := range curr.patterns {
				matchedMap[pat.word] = pat.riskScore
				if pat.riskScore > maxRisk {
					maxRisk = pat.riskScore
				}
			}
		}
	}

	if len(matchedMap) == 0 {
		return domainmoderation.MatchResult{
			MatchedWords: []string{},
			RiskScore:    0,
		}
	}

	words := make([]string, 0, len(matchedMap))
	for w := range matchedMap {
		words = append(words, w)
	}

	return domainmoderation.MatchResult{
		MatchedWords: words,
		RiskScore:    maxRisk,
	}
}
