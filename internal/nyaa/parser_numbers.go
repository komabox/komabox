// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package nyaa

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const boundaryPrefix = `(?:^|[^0-9A-Za-z])`

var (
	bracketTagRe = regexp.MustCompile(`[\[\(]([^\]\)]+)[\]\)]`)

	reCJK    = regexp.MustCompile(`[\x{3040}-\x{30FF}\x{3400}-\x{9FFF}]`)
	reHangul = regexp.MustCompile(`[\x{AC00}-\x{D7AF}]`)

	reFlagYear  = regexp.MustCompile(`^\d{4}$`)
	reFlagYears = regexp.MustCompile(`^\d{4}\s*[-~]\s*\d{4}$`)
	reFlagComic = regexp.MustCompile(`^[cC]\d{2,3}$`)
	reFlagDate8 = regexp.MustCompile(`^\d{8}$`)
	reISBNBrace = regexp.MustCompile(`^(?:978|979)[-\d]{9,}$`)

	reExt         = regexp.MustCompile(`(?i)\.(cbz|cbr|zip|rar|epub|pdf|7z|azw3|mobi)\s*$`)
	reFmtBracket  = regexp.MustCompile(`(?i)\b(cbz|cbr|zip|rar|epub|pdf|7z|azw3|mobi)\b`)
	reFmtBracket2 = regexp.MustCompile(`(?i)^[a-z0-9\s\-_.']{0,14}$`)

	reNovelCue = regexp.MustCompile(`(?i)(web\s*novel|light\s*novel|\bln\b|\bnovel\b|audiobook|j-novel\s*club|webnovel|1080p|720p|webrip|bluray|x264)|웹소설|轻小说|輕小說|电影`)
	reComicCue = regexp.MustCompile(`(コミック|漫画|漫畫|\bmanga\b|\bmanhwa\b|\bmanhua\b)`)
	reDumpCue  = regexp.MustCompile(`(?i)(chapter\s+updates|chapter\s+dump|archives\s+annual|weekly\s+(?:viz|shonen|manga))`)
	reDumpPlus = regexp.MustCompile(`\d\s*\+\s*(?:[^\d\s+]{1,30}\s*){1,4}\d`)

	reLangTail   = regexp.MustCompile(`(?i)(?:\s+(?:fr|de|es|it|pt|ru|pl|id|br|eng|esp|rus|jap|kor|chn|thai|korean|chinese|japanese|english|spanish|french|german|russian|indonesian|polish|portuguese|brazilian|manhwa|scantrad))+\s*$`)
	reDate1      = regexp.MustCompile(`\d{4}\s*年\s*\d{1,2}\s*月(?:\s*\d{1,2}\s*日)?`)
	reDate2      = regexp.MustCompile(`\d{4}\s*年\s*\d{1,2}\s*[号號]`)
	reDate3      = regexp.MustCompile(`\d{4}\s*[-/]\s*\d{1,2}(?:\s*[-/]\s*\d{1,2})?(?:$|[^0-9])`)
	reByGroup    = regexp.MustCompile(`(?i)(?:^|[^A-Za-z])by\s+([A-Za-z0-9][A-Za-z0-9&.+_\- ]{1,40})\s*$`)
	reDashGroup  = regexp.MustCompile(`\s+-\s+([A-Za-z0-9][A-Za-z0-9._-]{1,24})\s*$`)
	reRomaji     = regexp.MustCompile(`^(.*?)\s+[vV]ol\.?\s*(\d{1,3})(?:\s*[-~]\s*(\d{1,3}))?\s*$`)
	reDJ         = regexp.MustCompile(`(?i)\s*\bdj\b\s*[-~:]?\s*.*$`)
	reBonusTag   = regexp.MustCompile(`(?i)(?:^|\s)(?:B\d{1,3}|番外篇(?:\s*[-~]?\s*\d{1,4})?)(?:\s|$)`)
	reNoiseTail  = regexp.MustCompile(`(?i)(?:\s+(?:raws?|scan|complete|completed|completa|completo|scanlation|manga|novel|light novel|updated|update|ongoing|extras?|ekstra|新作|完結篇|全|v\d{1,3}))+$`)
	reTrailNoise = regexp.MustCompile(`(?i)\b(complete|completed|completo|completa|updated|update|ongoing)\b|完結篇|新作`)
	reDPI        = regexp.MustCompile(`(?i)(dpi|resolution|\dpx\b)`)
	reNumeric    = regexp.MustCompile(`(?i)^\s*(?:v(?:ol\.?)?\s*|ch(?:ap\.?)?\s*)?[\d\s.,~\-+&]+$|^\s*[vc]\d|^\s*\d{1,4}\s*[-~]\s*\d{1,4}\s*\+?\s*extras?\s*$`)
	reLangBlock  = regexp.MustCompile(`(?i)\b(español|spanish|français|french|german|deutsch|italiano|português|brazilian|русский|russian|hq|lq)\b`)
	reNumericCJK = regexp.MustCompile(`^(?:全\d|第\d|第[一二三四五六七八九十百]|其[一二三四五六七八九十百])|^[A-Z]+\.[0-9]+$`)
	reAuthorCap  = regexp.MustCompile(`^[A-Z][a-zA-Z'.]+(?: [A-Z][a-zA-Z'.]+){1,2}$`)
	reGluedYear  = regexp.MustCompile(`([A-Za-z\x{3040}-\x{30FF}\x{3400}-\x{9FFF}])(?:19|20)\d{2}\s*$`)
	reTrailYear  = regexp.MustCompile(`\s+(?:19|20)\d{2}\s*$`)
	reDashSplit  = regexp.MustCompile(`[—–]`)
	reSlashSplit = regexp.MustCompile(`\s+/\s+`)
	rePipeSplit  = regexp.MustCompile(`\s\|\s`)
	reTrailVol   = regexp.MustCompile(`(?i)\s*\b(?:volume|vol)\s*$`)
	reNewWork    = regexp.MustCompile(`(?i)\bnew\s+work\b`)

	reAS        = regexp.MustCompile(`(?i)(\d{1,4})\s*[-~]\s*(\d{1,4})\s+as\s+[vV](?:ol)?\.?\s*(\d{1,3})(?:\s*[-~]\s*(?:[vV](?:ol)?\.?\s*)?(\d{1,3}))?`)
	reJPAll     = regexp.MustCompile(`全\s*(\d{1,3})\s*[巻集卷話话時时]`)
	reJPVol     = regexp.MustCompile(`第\s*(\d{1,3})\s*(?:[-~]\s*(\d{1,3}))?\s*[巻集卷]`)
	reJPChap    = regexp.MustCompile(`第\s*(\d{1,4})\s*(?:[-~]\s*(\d{1,4}))?\s*[話话時时]`)
	reJPCJKNum  = regexp.MustCompile(`第\s*([一二三四五六七八九十百]+)\s*(?:[-~]\s*([一二三四五六七八九十百]+))?\s*([巻集卷話话時时])`)
	reJPSoNum   = regexp.MustCompile(`其\s*([一二三四五六七八九十百]+)`)
	reJPVol2    = regexp.MustCompile(`(\d{1,3})\s*(?:[-~]\s*(\d{1,3}))?\s*巻`)
	reVol       = regexp.MustCompile(`(?i)` + boundaryPrefix + `(?:vol(?:ume)?s?|v|tom[oe]?|volumen|band|jilid|том)[._\s]*\.?\s*(\d{1,3}(?:\.\d{1,2})?)(?:\s*[-~]\s*(?:(?:vol(?:ume)?s?|v|tom[oe]?|volumen|band|jilid|том)\.?\s*)?(\d{1,3}(?:\.\d{1,2})?))?`)
	reChap      = regexp.MustCompile(`(?i)` + boundaryPrefix + `(?:ch(?:apters?|ap)?|chapitre|cap(?:[ií]tulo)?|rozdzia[łl]|glava|глава)[._\s]*\.?\s*(\d{1,4}(?:\.\d{1,2})?)(?:\s*[-~]\s*(?:(?:ch(?:apters?|ap)?|c)\.?\s*)?(\d{1,4}(?:\.\d{1,2})?)|(?:\s*(?:&|,|and)\s*(\d{1,4}(?:\.\d{1,2})?)))?`)
	reChapC     = regexp.MustCompile(boundaryPrefix + `[cC](\d{1,4}(?:\.\d{1,2})?)(?:\s*[-~]\s*(?:[cC]\s*)?(\d{1,4}(?:\.\d{1,2})?))?`)
	reChapSym   = regexp.MustCompile(`[#＃]\s*(\d{1,4}(?:\.\d{1,2})?)(?:\s*[-~]\s*(\d{1,4}(?:\.\d{1,2})?))?`)
	reZeroRange = regexp.MustCompile(boundaryPrefix + `(0\d{1,3}(?:\.\d{1,2})?)\s*[-~]\s*(\d{1,4}(?:\.\d{1,2})?)`)
	reZero      = regexp.MustCompile(boundaryPrefix + `(0\d{1,3}(?:\.\d{1,2})?)(?:[vV]\d)?`)
	reNumGrp    = regexp.MustCompile(boundaryPrefix + `(\d{1,4})([A-Z][A-Za-z]{1,11})$`)
	reBareRange = regexp.MustCompile(boundaryPrefix + `(\d{1,4}(?:\.\d{1,2})?)\s*[-~]\s*(\d{1,4}(?:\.\d{1,2})?)`)
	reBareOne   = regexp.MustCompile(boundaryPrefix + `(\d{1,4}(?:\.\d{1,2})?)(?:[a-z]|[vV]\d)?`)
	reParenNum  = regexp.MustCompile(`^\s*(\d{1,2})\s*$`)

	editionPatterns = []struct {
		re    *regexp.Regexp
		label string
	}{
		{regexp.MustCompile(`(?i)\bgrimoire\s+edition\b`), "Grimoire Edition"},
		{regexp.MustCompile(`(?i)\bdeluxe(?:\s+edition)?\b`), "Deluxe Edition"},
		{regexp.MustCompile(`(?i)\bcollector'?s?\s+edition\b`), "Collector's Edition"},
		{regexp.MustCompile(`(?i)\bspecial\s+edition\b`), "Special Edition"},
		{regexp.MustCompile(`(?i)\blimited\s+edition\b`), "Limited Edition"},
		{regexp.MustCompile(`(?i)\bcomplete\s+edition\b`), "Complete Edition"},
		{regexp.MustCompile(`(?i)\b(?:perfect|master|colossal|library|hardcover|(?:full[\s-]+)?color)\s+edition\b`), ""},
		{regexp.MustCompile(`(?i)\bomnibus\b`), "Omnibus"},
		{regexp.MustCompile(`(?i)\bkanzenban\b`), "Kanzenban"},
		{regexp.MustCompile(`(?i)\bart\s*book\b`), "Art Book"},
		{regexp.MustCompile(`(?i)\baudiobook\b`), "Audiobook"},
		{regexp.MustCompile(`(?i)\b(?:digital-)?compilation\b`), "Compilation"},
		{regexp.MustCompile(`(?i)^comp$`), "Compilation"},
	}
)

var flagWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`digital web raw raws scanlation scans scan jpg jpeg png jap japanese
		eng english esp espanol español es fr french de german ger it italian pt pt-br br rus ed
		russian chinese cn kr korean thai id indonesian pl polish complete completed ongoing hq lq
		dl版 dl big5 zh_cn avif jpeg-xl jxl 一般コミック 雑誌 コミック 漫画 comic manhwa manhua
		1080p 720p webrip bluray x264 h264 hevc mkv mp4 f f2 sc a b c 1 2 3 4 5 6 extras ekstra
		raw版 カラー版 分冊版`) {
		flagWords[w] = true
	}
}

var (
	groupKeywords = []string{
		"translat", "scan", "fansub", "subs", "team", "group", "raws", "empire",
		"jxl", "project", "studio", "汉化", "漢化", "图源", "圖源", "翻译", "翻譯",
		"字幕", "工作室", "掃圖", "扫图",
	}
	cjkPublishers = []string{
		"東立", "东立", "角川", "集英社", "講談社", "讲谈社", "小学館", "小學館",
		"白泉社", "双葉社", "雙葉社", "秋田書店", "一迅社", "竹書房", "新潮社",
		"幻冬舎", "実業之日本社", "日本文芸社", "リイド社", "少年画報社", "ヒーローズ",
	}
)

type parsedNumbers struct {
	vol, volEnd, chap, chapEnd string
	maxCutEnd                  int
}

func matchEdition(text string) (int, int, string) {
	for _, pat := range editionPatterns {
		if loc := pat.re.FindStringIndex(text); loc != nil {
			label := pat.label
			if label == "" {
				label = normalizeEdition(text[loc[0]:loc[1]])
			}
			return loc[0], loc[1], label
		}
	}
	return 0, 0, ""
}

func extractNumbers(d []rune, cat string, inBracket bool, grpExtra *[]string) (parsedNumbers, []rune) {
	var n parsedNumbers
	str := string(d)
	if !strings.ContainsAny(str, "0123456789一二三四五六七八九十百") {
		return n, d
	}

	cut := func(a, b int) {
		if b > n.maxCutEnd {
			n.maxCutEnd = b
		}
		d = blankRunes(d, a, b)
	}
	sub := func(s string, m []int, i int) string {
		if 2*i+1 >= len(m) || m[2*i] < 0 {
			return ""
		}
		return s[m[2*i]:m[2*i+1]]
	}

	// R1: "<chap-range> as v<vol>" compilation mapping.
	if m := reAS.FindStringSubmatchIndex(str); m != nil {
		n.chap, n.chapEnd = str[m[2]:m[3]], str[m[4]:m[5]]
		n.vol, n.volEnd = str[m[6]:m[7]], sub(str, m, 4)
		cut(runeOffset(str, m[2]), runeOffset(str, m[1]))
	}

	// R2-R5: CJK counters (digits and CJK numerals).
	if strings.ContainsAny(str, "第全巻集話话時时其") {
		if n.vol == "" && n.chap == "" {
			str = string(d)
			if m := reJPAll.FindStringSubmatchIndex(str); m != nil {
				if strings.ContainsAny(str[m[0]:m[1]], "話话時时") {
					n.chap, n.chapEnd = "1", str[m[2]:m[3]]
				} else {
					n.vol, n.volEnd = "1", str[m[2]:m[3]]
				}
				cut(runeOffset(str, m[0]), runeOffset(str, m[1]))
			}
		}
		if n.vol == "" {
			str = string(d)
			if m := reJPVol.FindStringSubmatchIndex(str); m != nil {
				n.vol, n.volEnd = str[m[2]:m[3]], sub(str, m, 2)
				cut(runeOffset(str, m[0]), runeOffset(str, m[1]))
			}
		}
		if n.chap == "" {
			str = string(d)
			if m := reJPChap.FindStringSubmatchIndex(str); m != nil {
				n.chap, n.chapEnd = str[m[2]:m[3]], sub(str, m, 2)
				cut(runeOffset(str, m[0]), runeOffset(str, m[1]))
			}
		}
		str = string(d)
		if m := reJPCJKNum.FindStringSubmatchIndex(str); m != nil {
			a, b, unit := parseCJKNumeral(str[m[2]:m[3]]), parseCJKNumeral(sub(str, m, 2)), str[m[6]:m[7]]
			if a != "" {
				if strings.ContainsAny(unit, "話话時时") && n.chap == "" {
					n.chap, n.chapEnd = a, b
					cut(runeOffset(str, m[0]), runeOffset(str, m[1]))
				} else if !strings.ContainsAny(unit, "話话時时") && n.vol == "" {
					n.vol, n.volEnd = a, b
					cut(runeOffset(str, m[0]), runeOffset(str, m[1]))
				}
			}
		}
		if n.chap == "" {
			str = string(d)
			if m := reJPSoNum.FindStringSubmatchIndex(str); m != nil {
				if a := parseCJKNumeral(str[m[2]:m[3]]); a != "" {
					n.chap = a
					cut(runeOffset(str, m[0]), runeOffset(str, m[1]))
				}
			}
		}
		if n.vol == "" && n.chap == "" {
			str = string(d)
			if m := reJPVol2.FindStringSubmatchIndex(str); m != nil {
				n.vol, n.volEnd = str[m[2]:m[3]], sub(str, m, 2)
				cut(runeOffset(str, m[2]), runeOffset(str, m[1]))
			}
		}
	}

	if !strings.ContainsAny(string(d), "0123456789") {
		return normalizeNumbers(n), d
	}

	// R6-R8: Explicit Western volume & chapter markers.
	if n.vol == "" {
		str = string(d)
		if m := reVol.FindStringSubmatchIndex(str); m != nil {
			n.vol, n.volEnd = str[m[2]:m[3]], sub(str, m, 2)
			start := runeOffset(str, m[0])
			if start < len(d) && !unicode.IsLetter(d[start]) {
				start++
			}
			cut(start, runeOffset(str, m[1]))
		}
	}
	if n.chap == "" {
		for _, rx := range []*regexp.Regexp{reChap, reChapC, reChapSym} {
			str = string(d)
			m := rx.FindStringSubmatchIndex(str)
			if m == nil {
				continue
			}
			n.chap = str[m[2]:m[3]]
			n.chapEnd = sub(str, m, 2)
			if n.chapEnd == "" && rx == reChap {
				n.chapEnd = sub(str, m, 3)
			}
			start := runeOffset(str, m[0])
			if start < len(d) && rx != reChapSym && !unicode.IsLetter(d[start]) {
				start++
			}
			cut(start, runeOffset(str, m[1]))
			break
		}
	}

	// R9: Zero-padded range (handles "+ 074-075" tail even when R1 already set chap).
	if strings.Contains(string(d), "0") {
		str = string(d)
		if m := reZeroRange.FindStringSubmatchIndex(str); m != nil {
			a, b := str[m[2]:m[3]], str[m[4]:m[5]]
			isPlusTail := strings.Contains(str[:m[2]], "+")
			if (cat == "3_3" && len(a) <= 2 && len(b) <= 2) || (inBracket && (cat == "3_2" || cat == "3_3")) {
				if n.vol == "" {
					n.vol, n.volEnd = a, b
					cut(runeOffset(str, m[2]), runeOffset(str, m[1]))
				}
			} else if n.chap == "" || isPlusTail {
				n.chap, n.chapEnd = a, b
				cut(runeOffset(str, m[2]), runeOffset(str, m[1]))
			}
		}
	}

	// R10: Zero-padded single number.
	if strings.Contains(string(d), "0") && n.chap == "" && n.vol == "" {
		str = string(d)
		for _, m := range reZero.FindAllStringSubmatchIndex(str, -1) {
			if hasTrailingWordChar(str, m[1]) {
				continue
			}
			val := str[m[2]:m[3]]
			if cat == "3_3" && len(val) <= 2 && !strings.Contains(val, ".") {
				n.vol = val
			} else {
				n.chap = val
			}
			cut(runeOffset(str, m[2]), runeOffset(str, m[1]))
			break
		}
	}

	// R11-R13: Bare ranges, number+group, bare single numbers.
	if n.chap == "" {
		str = string(d)
		if m := reBareRange.FindStringSubmatchIndex(str); m != nil {
			a, b := str[m[2]:m[3]], str[m[4]:m[5]]
			prefix := strings.TrimSpace(str[:m[2]])
			if !(isFourDigitYear(a) && isFourDigitYear(b)) && !isLikelyTitleNumberPrefix(prefix) {
				if n.vol == "" {
					if b == "1" && len(a) >= 2 {
						n.chap = a
					} else if (cat == "3_3" && len(a) <= 2 && len(b) <= 2) || (cat == "3_1" && len(a) <= 2 && len(b) <= 2 && a[0] != '0') {
						n.vol, n.volEnd = a, b
					} else {
						n.chap, n.chapEnd = a, b
					}
					cut(runeOffset(str, m[2]), runeOffset(str, m[1]))
				} else if len(a) >= 3 || strings.Contains(prefix, "+") {
					n.chap, n.chapEnd = a, b
					cut(runeOffset(str, m[2]), runeOffset(str, m[1]))
				}
			}
		}
	}
	if n.vol == "" && n.chap == "" {
		str = string(d)
		if m := reNumGrp.FindStringSubmatchIndex(str); m != nil {
			val := str[m[2]:m[3]]
			if grpExtra != nil && len(*grpExtra) == 0 {
				*grpExtra = append(*grpExtra, str[m[4]:m[5]])
			}
			if cat == "3_3" && len(val) <= 2 {
				n.vol = val
			} else {
				n.chap = val
			}
			cut(runeOffset(str, m[2]), runeOffset(str, m[1]))
		} else {
			for _, m := range reBareOne.FindAllStringSubmatchIndex(str, -1) {
				if hasTrailingWordChar(str, m[1]) {
					continue
				}
				val := str[m[2]:m[3]]
				prefix := strings.TrimSpace(str[:m[2]])
				if isFourDigitYear(val) || isLikelyTitleNumberPrefix(prefix) {
					continue
				}
				if cat == "3_3" && len(val) <= 2 && !strings.Contains(val, ".") {
					n.vol = val
				} else {
					n.chap = val
				}
				cut(runeOffset(str, m[2]), runeOffset(str, m[1]))
				break
			}
		}
	}

	// R14: Extend an open single volume ("vol 01, 04-12" -> 1..12).
	if n.vol != "" && n.volEnd == "" {
		str = string(d)
		if m := reBareRange.FindStringSubmatchIndex(str); m != nil {
			a, b := str[m[2]:m[3]], str[m[4]:m[5]]
			if !(isFourDigitYear(a) && isFourDigitYear(b)) {
				if v, err := strconv.Atoi(b); err == nil {
					if base, err2 := strconv.Atoi(n.vol); err2 == nil && v >= base {
						n.volEnd = b
						cut(runeOffset(str, m[2]), runeOffset(str, m[1]))
					}
				}
			}
		}
	}

	// R15: Standalone parenthesized volume marker in raw/brackets (e.g. "（５）", "(1)").
	if inBracket && n.vol == "" && n.chap == "" {
		str = string(d)
		if m := reParenNum.FindStringSubmatchIndex(str); m != nil {
			n.vol = str[m[2]:m[3]]
			cut(runeOffset(str, m[2]), runeOffset(str, m[3]))
		}
	}

	return normalizeNumbers(n), d
}

func normalizeNumbers(n parsedNumbers) parsedNumbers {
	n.vol = normalizeNum(n.vol)
	n.volEnd = normalizeNum(n.volEnd)
	n.chap = normalizeNum(n.chap)
	n.chapEnd = normalizeNum(n.chapEnd)
	return n
}

func runeOffset(s string, byteOff int) int {
	return utf8.RuneCountInString(s[:byteOff])
}

func hasTrailingWordChar(s string, endByte int) bool {
	if endByte >= len(s) {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s[endByte:])
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func parseCJKNumeral(s string) string {
	digits := map[rune]int{
		'一': 1, '二': 2, '三': 3, '四': 4, '五': 5,
		'六': 6, '七': 7, '八': 8, '九': 9,
	}
	total, cur := 0, 0
	for _, r := range s {
		if d, ok := digits[r]; ok {
			cur = d
		} else if r == '十' {
			if cur == 0 {
				cur = 1
			}
			total += cur * 10
			cur = 0
		} else if r == '百' {
			if cur == 0 {
				cur = 1
			}
			total += cur * 100
			cur = 0
		} else {
			return ""
		}
	}
	total += cur
	if total <= 0 {
		return ""
	}
	return strconv.Itoa(total)
}

func isLikelyTitleNumberPrefix(prefix string) bool {
	fields := strings.Fields(strings.ToLower(strings.TrimRight(prefix, ".")))
	if len(fields) == 0 {
		return false
	}
	switch fields[len(fields)-1] {
	case "no", "part", "pt", "season", "vol", "volume":
		return true
	default:
		return false
	}
}

func isFourDigitYear(num string) bool {
	if len(num) != 4 || strings.Contains(num, ".") {
		return false
	}
	y, err := strconv.Atoi(num)
	return err == nil && y >= 1900 && y <= 2099
}

func normalizeNum(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, ".") {
		parts := strings.SplitN(raw, ".", 2)
		whole := strings.TrimLeft(parts[0], "0")
		if whole == "" {
			whole = "0"
		}
		frac := strings.TrimRight(parts[1], "0")
		if frac == "" {
			return whole
		}
		return whole + "." + frac
	}
	trimmed := strings.TrimLeft(raw, "0")
	if trimmed == "" {
		return "0"
	}
	return trimmed
}

func normalizeEdition(raw string) string {
	words := strings.Fields(strings.TrimSpace(raw))
	for i, w := range words {
		runes := []rune(strings.ToLower(w))
		if len(runes) > 0 {
			runes[0] = unicode.ToUpper(runes[0])
		}
		words[i] = string(runes)
	}
	return strings.Join(words, " ")
}
