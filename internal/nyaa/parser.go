// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package nyaa

import (
	"path"
	"regexp"
	"strings"
	"unicode"
)

var foldExtra = map[rune]rune{
	'\u3000': ' ', '【': '[', '】': ']', '「': '[', '」': ']', '『': '[', '』': ']',
	'〈': '[', '〉': ']', '〔': '[', '〕': ']', '［': '[', '］': ']',
	'（': '(', '）': ')', '｛': '{', '｝': '}',
	'〜': '~', '～': '~', '－': '-', '‐': '-', '–': '-', '—': '-', '―': '-',
	'−': '-', 'ｰ': '-', '・': '·',
}

var reVersionBracket = regexp.MustCompile(`(?i)^[fv]\d+$`)

// ParseTitle extracts series title, volume/chapter numbers or ranges, release group, and format hints.
func ParseTitle(raw string) ReleaseMeta {
	return ParseTitleWithCategory(raw, "")
}

// ParseTitleWithCategory parses a release title using a Nyaa literature category hint ("3_1", "3_2", "3_3").
func ParseTitleWithCategory(raw, category string) ReleaseMeta {
	orig := []rune(strings.TrimSpace(raw))
	s := foldRunes(orig)
	lower := strings.ToLower(string(s))

	format := ""
	if m := reExt.FindStringIndex(lower); m != nil {
		format = strings.TrimSpace(lower[m[0]+1 : m[1]])
		s = blankRunes(s, runeOffset(lower, m[0]), runeOffset(lower, m[1]))
	}

	groups := scanBrackets(s, orig)
	for _, g := range groups {
		s = blankRunes(s, g.start, g.end)
	}
	body := s

	edition := ""
	if start, end, label := matchEdition(string(body)); label != "" && strings.TrimSpace(string(body[:start])) != "" {
		edition = label
		body = blankRunes(body, runeOffset(string(body), start), runeOffset(string(body), end))
	}

	hasBody := strings.TrimSpace(strings.Trim(string(body), " -~_.,")) != ""
	kinds, payloads := classifyBrackets(groups, category, hasBody)

	grp := ""
	for i := len(kinds) - 1; i >= 0; i-- {
		if kinds[i] == "group" {
			grp = payloads[i]
			break
		}
	}
	if edition == "" {
		for i, k := range kinds {
			if k == "edition" {
				edition = payloads[i]
				break
			}
		}
	}
	if format == "" {
		for i, k := range kinds {
			if k == "format" {
				format = payloads[i]
				break
			}
		}
	}

	byGroup := ""
	if bs := string(body); true {
		if m := reByGroup.FindStringSubmatchIndex(bs); m != nil {
			byGroup = strings.TrimSpace(bs[m[2]:m[3]])
			body = blankRunes(body, runeOffset(bs, m[0]), runeOffset(bs, m[1]))
		}
	}
	if grp == "" {
		grp = byGroup
	}

	for _, rx := range []*regexp.Regexp{reBonusTag, reTrailNoise, reDate1, reDate2, reDate3} {
		bs := string(body)
		for _, m := range rx.FindAllStringIndex(bs, -1) {
			end := runeOffset(bs, m[1])
			if rx == reDate3 && m[1] > m[0] && (bs[m[1]-1] < '0' || bs[m[1]-1] > '9') {
				end--
			}
			body = blankRunes(body, runeOffset(bs, m[0]), end)
		}
	}

	dumpCueFlag := reDumpCue.MatchString(string(orig))
	bundlePlusFlag := reDumpPlus.MatchString(string(body))

	bodyCopy := append([]rune(nil), body...)
	var grpExtra []string
	n, body2 := extractNumbers(bodyCopy, category, false, &grpExtra)

	seriesBracket := ""
	for i, k := range kinds {
		if k == "series" {
			seriesBracket = groups[i].origInner
			break
		}
	}

	// Fill any still-missing volume or chapter from non-flag brackets.
	if n.vol == "" || n.chap == "" {
		for i, g := range groups {
			if kinds[i] == "flag" || kinds[i] == "date" || kinds[i] == "edition" ||
				kinds[i] == "format" || reDPI.MatchString(g.inner) {
				continue
			}
			if n.chap != "" && reVersionBracket.MatchString(strings.TrimSpace(g.inner)) {
				continue
			}
			v, rest := extractNumbers([]rune(g.inner), category, true, &grpExtra)
			if v.vol != "" && n.vol == "" {
				n.vol, n.volEnd = v.vol, v.volEnd
			}
			if v.chap != "" && n.chap == "" {
				n.chap, n.chapEnd = v.chap, v.chapEnd
			}
			if (v.vol != "" || v.chap != "") && seriesBracket == "" && kinds[i] == "series" {
				seriesBracket = strings.Trim(string(rest), " -~,.")
			}
			if n.vol != "" && n.chap != "" {
				break
			}
		}
	}
	if grp == "" && len(grpExtra) > 0 {
		grp = grpExtra[0]
	}

	// Trailing " - Group" after numbers/trailing brackets (e.g. "... 第01-33巻 [EPUB] - FakeEpub").
	if grp == "" {
		grp, body2 = extractTrailingDashGroup(body2, groups, n.maxCutEnd)
	}

	series := assembleSeries(orig, body2, groups, kinds, seriesBracket)
	if dumpCueFlag {
		series, n = "", parsedNumbers{}
	} else if bundlePlusFlag {
		series = ""
	}

	isNonManga := reNovelCue.MatchString(string(orig)) ||
		format == "epub" || format == "azw3" || format == "mobi"
	if format == "pdf" {
		isNonManga = reNovelCue.MatchString(string(orig))
	}
	if reComicCue.MatchString(string(orig)) {
		isNonManga = false
	}

	isBatch := n.volEnd != "" || n.chapEnd != "" || strings.Contains(lower, "batch")
	return ReleaseMeta{
		SeriesTitle:     series,
		NormalizedTitle: NormalizeTitle(series),
		Group:           grp,
		Edition:         edition,
		Volume:          n.vol,
		VolumeEnd:       n.volEnd,
		Chapter:         n.chap,
		ChapterEnd:      n.chapEnd,
		Format:          format,
		IsDigital:       strings.Contains(lower, "digital"),
		IsArchive:       IsArchiveFormat(format),
		IsBatch:         isBatch,
		IsNonManga:      isNonManga,
	}
}

// NormalizeTitle folds a series title into a stable lowercase alphanumeric lookup key.
func NormalizeTitle(title string) string {
	cleaned := bracketTagRe.ReplaceAllString(title, " ")
	var b strings.Builder
	b.Grow(len(cleaned))
	prevSpace := true
	for _, r := range strings.ToLower(cleaned) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevSpace = false
		} else if !prevSpace {
			b.WriteByte(' ')
			prevSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

// IsArchiveFormat reports whether format is a supported comic archive container.
func IsArchiveFormat(format string) bool {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(format), ".")) {
	case "cbz", "zip", "cbr", "rar":
		return true
	default:
		return false
	}
}

// IsUnsupportedFormat reports whether format is an archive/ebook container that Komabox cannot stream as comic pages.
func IsUnsupportedFormat(format string) bool {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(format), ".")) {
	case "epub", "pdf", "7z", "azw3", "mobi":
		return true
	default:
		return false
	}
}

// IsImagePath reports whether a file path has a supported manga page image extension.
func IsImagePath(p string) bool {
	switch strings.ToLower(path.Ext(strings.TrimSpace(p))) {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".avif", ".bmp":
		return true
	default:
		return false
	}
}

type bracketGroup struct {
	start, end int
	opener     rune
	inner      string
	origInner  string
}

func foldRunes(in []rune) []rune {
	out := make([]rune, len(in))
	for i, c := range in {
		if c >= 0xFF01 && c <= 0xFF5E {
			c -= 0xFEE0
		} else if m, ok := foldExtra[c]; ok {
			c = m
		}
		out[i] = c
	}
	return out
}

func blankRunes(d []rune, a, b int) []rune {
	if a < 0 {
		a = 0
	}
	if b > len(d) {
		b = len(d)
	}
	for i := a; i < b; i++ {
		d[i] = ' '
	}
	return d
}

func scanBrackets(d, orig []rune) []bracketGroup {
	var out []bracketGroup
	var stack []rune
	start := -1
	for i, c := range d {
		if c == '[' || c == '(' || c == '{' {
			if len(stack) == 0 {
				start = i
			}
			stack = append(stack, closingBracket(c))
		} else if (c == ']' || c == ')' || c == '}') && len(stack) > 0 && c == stack[len(stack)-1] {
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				out = append(out, bracketGroup{
					start:     start,
					end:       i + 1,
					opener:    d[start],
					inner:     string(d[start+1 : i]),
					origInner: string(orig[start+1 : i]),
				})
			}
		}
	}
	if len(stack) > 0 && start >= 0 {
		out = append(out, bracketGroup{
			start:     start,
			end:       len(d),
			opener:    d[start],
			inner:     string(d[start+1:]),
			origInner: string(orig[start+1:]),
		})
	}
	return out
}

func closingBracket(c rune) rune {
	switch c {
	case '[':
		return ']'
	case '(':
		return ')'
	default:
		return '}'
	}
}

func classifyBrackets(groups []bracketGroup, cat string, hasBody bool) ([]string, []string) {
	kinds := make([]string, len(groups))
	payloads := make([]string, len(groups))

	for i, g := range groups {
		prevKind := ""
		if i > 0 {
			prevKind = kinds[i-1]
		}
		kinds[i], payloads[i] = classifyOneBracket(g, i, len(groups), cat, hasBody, prevKind)
	}

	// For body-less CJK packs with >=3 brackets (e.g. [Pub][Author][Series][Vol]),
	// treat the bracket right before the numeric bracket as series and [0] as group.
	if !hasBody && len(groups) >= 3 {
		for i := 2; i < len(kinds); i++ {
			if kinds[i] != "numeric" {
				continue
			}
			prev := i - 1
			if kinds[prev] == "group" || kinds[prev] == "author" {
				kinds[prev] = "series"
				payloads[prev] = groups[prev].origInner
			}
			for j := 1; j < prev; j++ {
				if kinds[j] == "group" {
					kinds[j] = "author"
					payloads[j] = ""
				}
			}
			if (kinds[0] == "author" || kinds[0] == "series") && cat != "3_3" {
				kinds[0] = "group"
				payloads[0] = strings.Trim(groups[0].inner, " -~_")
			}
			break
		}
	}
	return kinds, payloads
}

func classifyOneBracket(g bracketGroup, pos, nBrackets int, cat string, hasBody bool, prevKind string) (string, string) {
	t := strings.Trim(g.inner, " -~_")
	low := strings.ToLower(t)
	if t == "" {
		return "flag", ""
	}
	if g.opener == '{' && reISBNBrace.MatchString(t) {
		return "flag", ""
	}
	if reFlagYear.MatchString(t) || reFlagYears.MatchString(t) || reFlagComic.MatchString(t) || reFlagDate8.MatchString(t) {
		return "date", ""
	}
	if flagWords[low] {
		return "flag", ""
	}
	if _, _, label := matchEdition(t); label != "" {
		return "edition", label
	}
	if reDPI.MatchString(t) || reLangBlock.MatchString(t) {
		return "flag", ""
	}
	if reNumericCJK.MatchString(t) {
		return "numeric", ""
	}
	if strings.HasPrefix(low, "aka ") || reNovelCue.MatchString(t) ||
		strings.HasPrefix(low, "complete") || strings.HasPrefix(low, "web ") ||
		strings.HasPrefix(low, "raw ") || low == "raw" ||
		strings.Contains(low, "1080p") || strings.Contains(low, "webrip") ||
		strings.Contains(low, "bluray") {
		return "flag", ""
	}
	if reNumeric.MatchString(t) {
		return "numeric", ""
	}
	if fm := reFmtBracket.FindStringSubmatch(t); fm != nil && reFmtBracket2.MatchString(t) {
		return "format", strings.ToLower(fm[1])
	}
	if strings.HasPrefix(low, "www.") || strings.Contains(low, "raw1st") || strings.Contains(low, "updateraw") {
		return "group", t
	}
	for _, kw := range groupKeywords {
		if strings.Contains(low, kw) {
			return "group", t
		}
	}
	if reRomaji.MatchString(t) && hasLatinLetter(t) {
		return "series", g.origInner
	}
	if pos == 0 && !hasBody {
		return "series", g.origInner
	}
	if strings.Contains(t, "×") {
		return "author", ""
	}
	cjk := reCJK.MatchString(t)
	if cjk {
		for _, pub := range cjkPublishers {
			if strings.Contains(t, pub) {
				return "group", t
			}
		}
	}
	if cjk && cat == "3_3" {
		return "author", ""
	}
	if pos == 0 && cjk && nBrackets > 1 {
		return "author", ""
	}
	if cat != "" && cat != "3_1" && (pos == 0 || (pos == 1 && prevKind == "group" && hasBody)) && reAuthorCap.MatchString(t) {
		return "author", ""
	}
	return "group", t
}

func extractTrailingDashGroup(body []rune, groups []bracketGroup, maxCutEnd int) (string, []rune) {
	firstText := -1
	for i, r := range body {
		if r != ' ' {
			firstText = i
			break
		}
	}
	lastMetaEnd := maxCutEnd
	for _, g := range groups {
		if g.end > lastMetaEnd && (firstText < 0 || g.start > firstText) {
			lastMetaEnd = g.end
		}
	}
	if firstText < 0 || lastMetaEnd <= firstText {
		return "", body
	}
	bs := string(body)
	if m := reDashGroup.FindStringSubmatchIndex(bs); m != nil {
		dashOff := strings.IndexByte(bs[m[0]:], '-')
		if dashOff >= 0 && runeOffset(bs, m[0]+dashOff) >= lastMetaEnd {
			return strings.TrimSpace(bs[m[2]:m[3]]), blankRunes(body, runeOffset(bs, m[0]+dashOff), runeOffset(bs, m[1]))
		}
	}
	return "", body
}

func assembleSeries(orig, body []rune, groups []bracketGroup, kinds []string, seriesBracket string) string {
	var sb strings.Builder
	for i := range orig {
		if i < len(body) && body[i] != ' ' {
			sb.WriteRune(orig[i])
		} else {
			sb.WriteRune(' ')
		}
	}
	series := sb.String()

	if strings.Trim(series, " -~_.,") == "" {
		var cands []string
		for i, k := range kinds {
			if (k == "group" || k == "author" || k == "series") && !strings.ContainsAny(groups[i].inner, "0123456789") {
				cands = append(cands, groups[i].origInner)
			}
		}
		if len(cands) > 0 {
			series = cands[len(cands)-1]
		} else if seriesBracket != "" {
			series = seriesBracket
		}
	}

	romaji := ""
	for _, g := range groups {
		if m := reRomaji.FindStringSubmatch(g.origInner); m != nil {
			cand := strings.Trim(m[1], " -~,.")
			if hasLatinLetter(cand) && !reCJK.MatchString(cand) {
				romaji = cand
			}
		}
	}
	if romaji != "" && (strings.Trim(series, " -~_.,") == "" || reCJK.MatchString(series)) {
		series = romaji
	}

	if reSlashSplit.MatchString(series) {
		series = pickLatinSegment(reSlashSplit.Split(series, -1), true)
	}
	if reCJK.MatchString(series) && reDashSplit.MatchString(series) {
		if lat := pickLatinSegment(reDashSplit.Split(series, -1), false); lat != "" {
			series = lat
		}
	}
	if rePipeSplit.MatchString(series) {
		series = rePipeSplit.Split(series, -1)[0]
	}
	if hasLatinLetter(series) {
		if loc := reHangul.FindStringIndex(series); loc != nil {
			series = series[:loc[0]]
		}
	}

	series = reGluedYear.ReplaceAllString(series, "$1")
	series = reTrailYear.ReplaceAllString(series, "")
	series = strings.ReplaceAll(series, "新作", " ")
	series = reLangTail.ReplaceAllString(series, "")
	series = reDJ.ReplaceAllString(series, "")
	series = reNewWork.ReplaceAllString(series, " ")
	series = strings.ReplaceAll(series, "_", " ")
	series = strings.Join(strings.Fields(series), " ")
	for i := 0; i < 3; i++ {
		series = strings.TrimSpace(reNoiseTail.ReplaceAllString(series, ""))
	}
	series = reTrailVol.ReplaceAllString(series, "")
	series = strings.Join(strings.Fields(series), " ")
	series = strings.Trim(series, " -~_.,:;、·•*+=#'\"")

	rs := []rune(series)
	i := 0
	for i < len(rs) && rs[i] != '_' && !unicode.IsLetter(rs[i]) && !unicode.IsDigit(rs[i]) {
		i++
	}
	return strings.TrimSpace(string(rs[i:]))
}

func pickLatinSegment(parts []string, fallbackFirst bool) string {
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" && !reCJK.MatchString(p) && hasLatinLetter(p) {
			return p
		}
	}
	if fallbackFirst && len(parts) > 0 {
		return strings.TrimSpace(parts[0])
	}
	return ""
}

func hasLatinLetter(s string) bool {
	return strings.ContainsAny(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
}
