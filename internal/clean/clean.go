package clean

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

func BuildWhisperPrompt(_ bool, _, _, customVocab string) string {
	vocab := strings.TrimRight(strings.TrimSpace(customVocab), " ,.")
	if vocab == "" {
		return ""
	}
	return "Using " + vocab + "."
}

var (
	knownBracketMarkerRe = regexp.MustCompile(`(?i)\[\s*(?:blank[_\s]?audio|music|applause|laughter|silence|inaudible|no[_\s]?speech)\s*\]`)
	capsBracketMarkerRe  = regexp.MustCompile(`\[[A-Z]{2,}(?:[\s_-]+[A-Z0-9]+)*\]`)
	parenMarkerRe        = regexp.MustCompile(`(?i)\(\s*(?:silence|music|applause|laughter)\s*\)`)
	multiSpaceRe         = regexp.MustCompile(`\s+`)
)

func StripMarkers(text string) string {
	text = knownBracketMarkerRe.ReplaceAllString(text, " ")
	text = capsBracketMarkerRe.ReplaceAllString(text, " ")
	text = parenMarkerRe.ReplaceAllString(text, " ")
	return strings.TrimSpace(multiSpaceRe.ReplaceAllString(text, " "))
}

func CollapseRepetition(text string) string {
	words := strings.Fields(text)
	if len(words) < 4 {
		return text
	}

	norm := make([]string, len(words))
	for i, w := range words {
		norm[i] = strings.ToLower(strings.TrimFunc(w, func(r rune) bool {
			return unicode.IsPunct(r) || unicode.IsSymbol(r)
		}))
	}

	maxPeriod := 8
	if len(words)/4 < maxPeriod {
		maxPeriod = len(words) / 4
	}

	var out []string
	i := 0
	for i < len(words) {
		collapsed := false
		for p := 1; p <= maxPeriod && i+p*4 <= len(words); p++ {
			reps := 1
			for i+(reps+1)*p <= len(words) {
				match := true
				for k := 0; k < p; k++ {
					if norm[i+k] == "" || norm[i+k] != norm[i+reps*p+k] {
						match = false
						break
					}
				}
				if !match {
					break
				}
				reps++
			}
			if reps >= 4 {
				out = append(out, words[i:i+p]...)
				i += reps * p
				collapsed = true
				break
			}
		}
		if !collapsed {
			out = append(out, words[i])
			i++
		}
	}
	return strings.Join(out, " ")
}

var (
	ellipsisRe   = regexp.MustCompile(`\.{3,}|…+`)
	fillerRe     = regexp.MustCompile(`(?i)\b(?:uh[\s-]+oh|uh[\s-]+huh|umm?[\s-]+hmm?|uh+|um+|erm+|er|ah+|eh|hm+|mm+|mhm+|oo+h)\b`)
	dupCommaRe   = regexp.MustCompile(`,(?:\s*,)+`)
	commaPunctRe = regexp.MustCompile(`,\s*([.!?])`)
)

func CleanFillers(text string) string {
	text = ellipsisRe.ReplaceAllString(text, " ")
	matches := fillerRe.FindAllStringIndex(text, -1)

	var out strings.Builder
	cursor := 0
	pendingCap := false

	for _, m := range matches {
		start, end := m[0], m[1]
		if start < cursor {
			continue
		}
		if !validLeftBoundary(text, start) || !validRightBoundary(text, end) {
			continue
		}

		gap := text[cursor:start]
		if pendingCap {
			gap, pendingCap = applyPendingCap(gap)
		}
		out.WriteString(gap)

		firstRune, _ := utf8.DecodeRuneInString(text[start:end])
		wasCap := unicode.IsUpper(firstRune)

		written := strings.TrimRightFunc(out.String(), unicode.IsSpace)
		atStart := written == ""
		afterSentenceEnd := false
		afterComma := false
		if !atStart {
			last, _ := utf8.DecodeLastRuneInString(written)
			afterSentenceEnd = last == '.' || last == '!' || last == '?'
			afterComma = last == ','
		}

		if wasCap && (atStart || afterSentenceEnd) {
			pendingCap = true
		}

		if afterComma {
			if r, size := utf8.DecodeRuneInString(text[end:]); (r == '.' || r == '!' || r == '?') && isAfterTerminalPunct(text, end+size) {
				trimmed := strings.TrimRightFunc(written[:len(written)-1], unicode.IsSpace)
				out.Reset()
				out.WriteString(trimmed)
				cursor = end
				continue
			}
		}

		next := consumeFillerPunct(text, end)
		if afterComma && strings.TrimSpace(text[next:]) == "" {
			trimmed := strings.TrimRightFunc(written[:len(written)-1], unicode.IsSpace)
			out.Reset()
			out.WriteString(trimmed)
		}
		cursor = next
	}

	tail := text[cursor:]
	if pendingCap {
		tail, _ = applyPendingCap(tail)
	}
	out.WriteString(tail)

	return cleanupFillerSpacing(out.String())
}

func validLeftBoundary(s string, start int) bool {
	if start == 0 {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(s[:start])
	if unicode.IsLetter(r) || unicode.IsDigit(r) {
		return false
	}
	switch r {
	case '_', '.', '/', '-', '\'':
		return false
	}
	return true
}

func validRightBoundary(s string, end int) bool {
	if end >= len(s) {
		return true
	}
	r, size := utf8.DecodeRuneInString(s[end:])
	if unicode.IsLetter(r) || unicode.IsDigit(r) {
		return false
	}
	switch r {
	case '_', '/', '\'':
		return false
	case '-':
		if end+size < len(s) {
			next, _ := utf8.DecodeRuneInString(s[end+size:])
			if unicode.IsLetter(next) || unicode.IsDigit(next) {
				return false
			}
		}
	}
	return true
}

func isAfterTerminalPunct(s string, idx int) bool {
	if idx >= len(s) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(s[idx:])
	return unicode.IsSpace(r)
}

func consumeFillerPunct(s string, pos int) int {
	cur := pos
	for cur < len(s) {
		r, size := utf8.DecodeRuneInString(s[cur:])
		if r == ',' || r == '.' || r == '!' || r == '?' || r == ';' || r == '—' || r == '–' {
			cur += size
			continue
		}
		if r == '-' {
			dashEnd := cur
			for dashEnd < len(s) && s[dashEnd] == '-' {
				dashEnd++
			}
			if dashEnd < len(s) {
				next, _ := utf8.DecodeRuneInString(s[dashEnd:])
				if unicode.IsLetter(next) || unicode.IsDigit(next) {
					break
				}
			}
			cur = dashEnd
			continue
		}
		if unicode.IsSpace(r) {
			wsEnd := cur + size
			for wsEnd < len(s) {
				wr, wsize := utf8.DecodeRuneInString(s[wsEnd:])
				if !unicode.IsSpace(wr) {
					break
				}
				wsEnd += wsize
			}
			if wsEnd < len(s) {
				nr, nsize := utf8.DecodeRuneInString(s[wsEnd:])
				if nr == '—' || nr == '–' {
					cur = wsEnd + nsize
					continue
				}
				if nr == '-' {
					dashEnd := wsEnd
					for dashEnd < len(s) && s[dashEnd] == '-' {
						dashEnd++
					}
					if dashEnd >= len(s) {
						cur = dashEnd
						continue
					}
					after, _ := utf8.DecodeRuneInString(s[dashEnd:])
					if !unicode.IsLetter(after) && !unicode.IsDigit(after) {
						cur = dashEnd
						continue
					}
				}
			}
		}
		break
	}
	return cur
}

func applyPendingCap(s string) (string, bool) {
	i := 0
	for i < len(s) {
		r, size := utf8.DecodeRuneInString(s[i:])
		if !unicode.IsSpace(r) {
			if !unicode.IsLower(r) {
				return s, false
			}
			if wordHasLaterUpper(s[i+size:]) {
				return s, false
			}
			return s[:i] + string(unicode.ToUpper(r)) + s[i+size:], false
		}
		i += size
	}
	return s, true
}

func wordHasLaterUpper(rest string) bool {
	for _, r := range rest {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return false
		}
		if unicode.IsUpper(r) {
			return true
		}
	}
	return false
}

func cleanupFillerSpacing(s string) string {
	s = strings.TrimSpace(multiSpaceRe.ReplaceAllString(s, " "))
	s = stripSpaceBeforePunct(s)
	s = dupCommaRe.ReplaceAllString(s, ",")
	s = commaPunctRe.ReplaceAllString(s, "$1")
	s = stripLeadingStrayPunct(s)
	s = strings.TrimSpace(multiSpaceRe.ReplaceAllString(s, " "))
	if isOnlyPunctOrSpace(s) {
		return ""
	}
	return s
}

func stripSpaceBeforePunct(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == ' ' && i+size < len(s) {
			next, nsize := utf8.DecodeRuneInString(s[i+size:])
			switch next {
			case ',', '!', '?', ';':
				i += size
				continue
			case '.', ':':
				afterIdx := i + size + nsize
				if afterIdx >= len(s) {
					i += size
					continue
				}
				after, _ := utf8.DecodeRuneInString(s[afterIdx:])
				if !unicode.IsLetter(after) && !unicode.IsDigit(after) {
					i += size
					continue
				}
			}
		}
		b.WriteRune(r)
		i += size
	}
	return b.String()
}

func stripLeadingStrayPunct(s string) string {
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		if unicode.IsSpace(r) || r == ',' || r == ';' || r == '!' || r == '?' || r == '—' || r == '–' {
			s = s[size:]
			continue
		}
		if r == '.' || r == ':' {
			if size >= len(s) {
				return ""
			}
			next, _ := utf8.DecodeRuneInString(s[size:])
			if !unicode.IsLetter(next) && !unicode.IsDigit(next) {
				s = s[size:]
				continue
			}
		}
		if r == '-' {
			if size >= len(s) {
				return ""
			}
			next, _ := utf8.DecodeRuneInString(s[size:])
			if !unicode.IsLetter(next) && !unicode.IsDigit(next) && next != '-' {
				s = s[size:]
				continue
			}
		}
		break
	}
	return s
}

func isOnlyPunctOrSpace(s string) bool {
	if s == "" {
		return true
	}
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		switch r {
		case ',', '.', '!', '?', ';', ':', '-', '–', '—', '…':
			continue
		default:
			return false
		}
	}
	return true
}

type symKind int

const (
	symNone symKind = iota
	symPlain
	symOpen
	symClose
	symGlueBoth
	symSlash
	symDashDash
	symPrefix
	symPrefixDollar
	symPrefixTilde
	symPostfix
	symBacktick
	symDoubleQuote
	symSingleQuote
	symDotExt
)

type symbolRule struct {
	phrase string
	out    string
	kind   symKind
}

var symbolRules = []symbolRule{
	{"triple backticks", "```", symPlain},
	{"triple backtick", "```", symPlain},

	{"open square bracket", "[", symOpen},
	{"left square bracket", "[", symOpen},
	{"close square bracket", "]", symClose},
	{"right square bracket", "]", symClose},
	{"square brackets", "[]", symPlain},

	{"open curly brace", "{", symOpen},
	{"open curly bracket", "{", symOpen},
	{"left curly brace", "{", symOpen},
	{"left curly bracket", "{", symOpen},
	{"open brace", "{", symOpen},
	{"close curly brace", "}", symClose},
	{"close curly bracket", "}", symClose},
	{"right curly brace", "}", symClose},
	{"right curly bracket", "}", symClose},
	{"close brace", "}", symClose},
	{"curly braces", "{}", symPlain},
	{"curly brackets", "{}", symPlain},

	{"open parenthesis", "(", symOpen},
	{"left parenthesis", "(", symOpen},
	{"open paren", "(", symOpen},
	{"left paren", "(", symOpen},
	{"close parenthesis", ")", symClose},
	{"right parenthesis", ")", symClose},
	{"close paren", ")", symClose},
	{"right paren", ")", symClose},

	{"open angle bracket", "<", symOpen},
	{"left angle bracket", "<", symOpen},
	{"close angle bracket", ">", symClose},
	{"right angle bracket", ">", symClose},
	{"angle brackets", "<>", symPlain},

	{"forward slash", "/", symSlash},
	{"back slash", `\`, symPlain},
	{"backslash", `\`, symPlain},
	{"back tick", "`", symBacktick},
	{"backtick", "`", symBacktick},
	{"double quotes", `"`, symDoubleQuote},
	{"double quote", `"`, symDoubleQuote},
	{"single quote", `'`, symSingleQuote},

	{"fat arrow", "=>", symPlain},
	{"thin arrow", "->", symPlain},
	{"right arrow", "->", symPlain},
	{"triple equals", "===", symPlain},
	{"double equals", "==", symPlain},
	{"not equals", "!=", symPlain},
	{"bang equals", "!=", symPlain},
	{"double colon", "::", symGlueBoth},
	{"double dash", "--", symDashDash},
	{"dash dash", "--", symDashDash},
	{"double slash", "//", symPlain},
	{"double ampersand", "&&", symPlain},
	{"double pipe", "||", symPlain},

	{"exclamation mark", "!", symPostfix},
	{"exclamation point", "!", symPostfix},
	{"question mark", "?", symPostfix},
	{"at sign", "@", symPrefix},
	{"hash sign", "#", symPrefix},
	{"pound sign", "#", symPrefix},
	{"hashtag", "#", symPrefix},
	{"dollar sign", "$", symPrefixDollar},
	{"percent sign", "%", symPlain},
	{"caret sign", "^", symPlain},
	{"pipe symbol", "|", symPlain},
	{"vertical bar", "|", symPlain},
	{"semi colon", ";", symPostfix},
	{"semicolon", ";", symPostfix},

	{"slash", "/", symSlash},
	{"underscore", "_", symGlueBoth},
	{"ampersand", "&", symPlain},
	{"asterisk", "*", symPlain},
	{"tilde", "~", symPrefixTilde},
	{"colon", ":", symPostfix},
}

var codingExtensions = []string{
	"go", "ts", "tsx", "js", "jsx", "mjs", "cjs", "svelte", "vue",
	"css", "scss", "html", "json", "yaml", "yml", "toml", "md", "txt",
	"py", "rs", "rb", "php", "java", "kt", "swift",
	"c", "h", "cpp", "hpp", "m", "mm", "cs",
	"gd", "tscn", "tres", "sh", "zsh", "bash", "sql", "env",
	"xml", "svg", "png", "jpg", "webp", "lock", "log", "csv", "pdf",
	"app", "dmg", "zip",
}

var dotLeadIns = map[string]struct{}{
	"a": {}, "an": {}, "the": {}, "in": {}, "on": {}, "at": {}, "to": {},
	"for": {}, "of": {}, "with": {}, "my": {}, "our": {}, "this": {}, "that": {},
	"your": {}, "every": {}, "any": {}, "some": {}, "new": {}, "add": {},
	"edit": {}, "open": {}, "read": {}, "check": {}, "update": {}, "create": {},
	"delete": {}, "remove": {}, "fix": {}, "find": {}, "see": {}, "use": {},
	"is": {}, "are": {}, "was": {}, "from": {}, "into": {},
}

var slashLeadIns = map[string]struct{}{
	"a": {}, "an": {}, "the": {}, "use": {}, "run": {}, "type": {}, "say": {},
	"with": {}, "in": {}, "to": {}, "for": {}, "of": {}, "on": {}, "at": {},
	"is": {}, "are": {}, "was": {}, "or": {}, "and": {}, "by": {}, "from": {},
	"into": {}, "like": {}, "called": {}, "named": {}, "open": {}, "check": {},
	"edit": {}, "read": {}, "see": {}, "try": {}, "hit": {}, "press": {},
	"call": {}, "write": {}, "put": {}, "add": {}, "do": {}, "just": {},
	"then": {}, "also": {}, "maybe": {},
}

var (
	symbolRe       *regexp.Regexp
	symbolLookup   map[string]symbolRule
	wordSepSplitRe = regexp.MustCompile(`[\s-]+`)
)

func init() {
	sorted := append([]symbolRule(nil), symbolRules...)
	sort.Slice(sorted, func(i, j int) bool {
		return len(sorted[i].phrase) > len(sorted[j].phrase)
	})

	symbolLookup = make(map[string]symbolRule, len(sorted))
	alts := make([]string, 0, len(sorted)+1)
	for _, r := range sorted {
		symbolLookup[r.phrase] = r
		words := strings.Fields(r.phrase)
		for i, w := range words {
			words[i] = regexp.QuoteMeta(w)
		}
		alts = append(alts, strings.Join(words, `[\s-]+`))
	}

	exts := append([]string(nil), codingExtensions...)
	sort.Slice(exts, func(i, j int) bool {
		return len(exts[i]) > len(exts[j])
	})
	alts = append(alts, `dot\s+(?:`+strings.Join(exts, "|")+`)`)

	symbolRe = regexp.MustCompile(`(?i)\b(?:` + strings.Join(alts, "|") + `)\b`)
}

type pieceKind int

const (
	pieceSpace pieceKind = iota
	pieceWord
	piecePunct
	pieceSym
)

type piece struct {
	kind pieceKind
	sym  symKind
	text string
	drop bool
}

func ApplyCodingSymbols(text string) string {
	if text == "" {
		return ""
	}

	matches := symbolRe.FindAllStringIndex(text, -1)
	var pieces []piece
	cursor := 0

	for _, m := range matches {
		start, end := m[0], m[1]
		if start < cursor {
			continue
		}
		if !validLeftBoundary(text, start) || !validRightBoundary(text, end) {
			continue
		}

		matched := text[start:end]
		symText, symK, ok := resolveSymbolMatch(matched)
		if !ok {
			continue
		}

		pieces = appendLiteralPieces(pieces, text[cursor:start])
		pieces = append(pieces, piece{kind: pieceSym, sym: symK, text: symText})
		cursor = end
	}
	pieces = appendLiteralPieces(pieces, text[cursor:])

	pairDelimiters(pieces, symBacktick)
	pairDelimiters(pieces, symDoubleQuote)
	pairDelimiters(pieces, symSingleQuote)

	applySymbolSpacing(pieces)

	var b strings.Builder
	b.Grow(len(text))
	lastWasSpace := false
	for _, p := range pieces {
		if p.drop {
			continue
		}
		if p.kind == pieceSpace {
			if b.Len() == 0 || lastWasSpace {
				continue
			}
			b.WriteByte(' ')
			lastWasSpace = true
			continue
		}
		b.WriteString(p.text)
		lastWasSpace = false
	}

	return strings.TrimSpace(b.String())
}

func resolveSymbolMatch(matched string) (string, symKind, bool) {
	norm := strings.ToLower(strings.Join(wordSepSplitRe.Split(matched, -1), " "))
	if rule, ok := symbolLookup[norm]; ok {
		return rule.out, rule.kind, true
	}
	fields := strings.Fields(strings.ToLower(matched))
	if len(fields) == 2 && fields[0] == "dot" {
		return "." + fields[1], symDotExt, true
	}
	return "", symNone, false
}

func appendLiteralPieces(pieces []piece, s string) []piece {
	i := 0
	for i < len(s) {
		r, size := utf8.DecodeRuneInString(s[i:])
		if unicode.IsSpace(r) {
			j := i + size
			for j < len(s) {
				nr, nsize := utf8.DecodeRuneInString(s[j:])
				if !unicode.IsSpace(nr) {
					break
				}
				j += nsize
			}
			pieces = append(pieces, piece{kind: pieceSpace, text: " "})
			i = j
			continue
		}

		j := i + size
		for j < len(s) {
			nr, nsize := utf8.DecodeRuneInString(s[j:])
			if unicode.IsSpace(nr) {
				break
			}
			j += nsize
		}
		pieces = appendTokenPieces(pieces, s[i:j])
		i = j
	}
	return pieces
}

func appendTokenPieces(pieces []piece, tok string) []piece {
	firstWord := -1
	for i, r := range tok {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			firstWord = i
			break
		}
	}
	if firstWord < 0 {
		return append(pieces, piece{kind: piecePunct, text: tok})
	}

	lastWordEnd := len(tok)
	for lastWordEnd > firstWord {
		r, size := utf8.DecodeLastRuneInString(tok[:lastWordEnd])
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			break
		}
		lastWordEnd -= size
	}

	if firstWord > 0 {
		pieces = append(pieces, piece{kind: piecePunct, text: tok[:firstWord]})
	}
	pieces = append(pieces, piece{kind: pieceWord, text: tok[firstWord:lastWordEnd]})
	if lastWordEnd < len(tok) {
		pieces = append(pieces, piece{kind: piecePunct, text: tok[lastWordEnd:]})
	}
	return pieces
}

func pairDelimiters(pieces []piece, target symKind) {
	openIdx := -1
	for i := range pieces {
		if pieces[i].kind != pieceSym || pieces[i].sym != target {
			continue
		}
		if openIdx < 0 {
			openIdx = i
		} else {
			pieces[openIdx].sym = symOpen
			pieces[i].sym = symClose
			openIdx = -1
		}
	}
}

func applySymbolSpacing(pieces []piece) {
	for i := range pieces {
		if pieces[i].kind != pieceSym {
			continue
		}
		switch pieces[i].sym {
		case symOpen:
			dropSpaceRight(pieces, i)
		case symClose:
			dropSpaceLeft(pieces, i)
		case symPostfix:
			dropSpaceLeft(pieces, i)
			if i+1 < len(pieces) && pieces[i+1].kind == piecePunct {
				next := pieces[i+1].text
				if next == "." && (pieces[i].text == "!" || pieces[i].text == "?" || pieces[i].text == ";") {
					pieces[i+1].drop = true
				} else if next == pieces[i].text && (pieces[i].text == "!" || pieces[i].text == "?") {
					pieces[i+1].drop = true
				}
			}
		case symGlueBoth:
			leftIdx := prevNonSpace(pieces, i)
			rightIdx := nextNonSpace(pieces, i)
			leftOK := leftIdx >= 0 && isGlueNeighbor(pieces[leftIdx], pieces[i].text)
			rightOK := rightIdx >= 0 && isGlueNeighbor(pieces[rightIdx], pieces[i].text)
			if leftOK && rightOK {
				dropSpaceLeft(pieces, i)
				dropSpaceRight(pieces, i)
			} else if pieces[i].text == "_" {
				if (leftIdx < 0 || (pieces[leftIdx].kind == pieceSym && pieces[leftIdx].sym == symOpen)) && rightOK {
					dropSpaceRight(pieces, i)
				} else if leftIdx >= 0 && pieces[leftIdx].kind == pieceSym && pieces[leftIdx].text == "_" && rightIdx < 0 {
					dropSpaceLeft(pieces, i)
				}
			}
		case symSlash:
			leftIdx := prevNonSpace(pieces, i)
			rightIdx := nextNonSpace(pieces, i)
			if leftIdx >= 0 && shouldSlashGlueLeft(pieces, leftIdx) {
				dropSpaceLeft(pieces, i)
			}
			if rightIdx >= 0 && isSlashRightNeighbor(pieces[rightIdx]) {
				dropSpaceRight(pieces, i)
			}
		case symDashDash:
			rightIdx := nextNonSpace(pieces, i)
			if rightIdx >= 0 && pieces[rightIdx].kind == pieceWord {
				dropSpaceRight(pieces, i)
			}
		case symPrefix:
			rightIdx := nextNonSpace(pieces, i)
			if rightIdx >= 0 && pieces[rightIdx].kind == pieceWord {
				dropSpaceRight(pieces, i)
			}
		case symPrefixDollar:
			rightIdx := nextNonSpace(pieces, i)
			if rightIdx >= 0 && (pieces[rightIdx].kind == pieceWord || (pieces[rightIdx].kind == pieceSym && pieces[rightIdx].sym == symOpen)) {
				dropSpaceRight(pieces, i)
			}
		case symPrefixTilde:
			rightIdx := nextNonSpace(pieces, i)
			if rightIdx >= 0 && (pieces[rightIdx].kind == pieceWord || (pieces[rightIdx].kind == pieceSym && pieces[rightIdx].sym == symSlash)) {
				dropSpaceRight(pieces, i)
			}
		case symDotExt:
			leftIdx := prevNonSpace(pieces, i)
			if leftIdx >= 0 && shouldDotGlueLeft(pieces, leftIdx) {
				dropSpaceLeft(pieces, i)
			}
		}
	}
}

func dropSpaceLeft(pieces []piece, i int) {
	if i > 0 && pieces[i-1].kind == pieceSpace {
		pieces[i-1].drop = true
	}
}

func dropSpaceRight(pieces []piece, i int) {
	if i+1 < len(pieces) && pieces[i+1].kind == pieceSpace {
		pieces[i+1].drop = true
	}
}

func prevNonSpace(pieces []piece, i int) int {
	for j := i - 1; j >= 0; j-- {
		if pieces[j].drop || pieces[j].kind == pieceSpace {
			continue
		}
		return j
	}
	return -1
}

func nextNonSpace(pieces []piece, i int) int {
	for j := i + 1; j < len(pieces); j++ {
		if pieces[j].drop || pieces[j].kind == pieceSpace {
			continue
		}
		return j
	}
	return -1
}

func isGlueNeighbor(p piece, symText string) bool {
	if p.kind == pieceWord {
		return true
	}
	return p.kind == pieceSym && p.text == symText
}

func isPathContinuation(pieces []piece, idx int) bool {
	p := pieces[idx]
	if p.kind == pieceWord && (strings.Contains(p.text, "/") || strings.Contains(p.text, "_")) {
		return true
	}
	if idx == 0 {
		return false
	}
	if pieces[idx-1].kind == pieceSpace && !pieces[idx-1].drop {
		return false
	}
	prev := prevNonSpace(pieces, idx)
	if prev < 0 {
		return false
	}
	return pieces[prev].kind == pieceSym && (pieces[prev].sym == symSlash || pieces[prev].sym == symGlueBoth)
}

func shouldSlashGlueLeft(pieces []piece, leftIdx int) bool {
	p := pieces[leftIdx]
	switch p.kind {
	case pieceWord:
		if isPathContinuation(pieces, leftIdx) {
			return true
		}
		_, leadIn := slashLeadIns[strings.ToLower(p.text)]
		return !leadIn
	case pieceSym:
		switch p.sym {
		case symPrefixTilde, symSlash, symDotExt, symClose, symGlueBoth:
			return true
		}
	}
	return false
}

func isSlashRightNeighbor(p piece) bool {
	switch p.kind {
	case pieceWord:
		return true
	case pieceSym:
		switch p.sym {
		case symDotExt, symSlash, symPrefix, symPrefixDollar, symPrefixTilde, symOpen, symGlueBoth:
			return true
		}
	}
	return false
}

func shouldDotGlueLeft(pieces []piece, leftIdx int) bool {
	p := pieces[leftIdx]
	if p.kind == pieceWord {
		if isPathContinuation(pieces, leftIdx) {
			return true
		}
		_, leadIn := dotLeadIns[strings.ToLower(p.text)]
		return !leadIn
	}
	if p.kind == pieceSym && (p.sym == symClose || p.sym == symGlueBoth) {
		return true
	}
	return false
}
