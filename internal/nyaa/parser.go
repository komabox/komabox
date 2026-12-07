package nyaa

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var (
	bracketTagRe   = regexp.MustCompile(`[\[\(]([^\]\)]+)[\]\)]`)
	volumeRangeRe  = regexp.MustCompile(`(?i)\b(?:vol(?:ume)?s?\.?\s*|v)(\d+(?:\.\d+)?)\s*[-–~]\s*(?:vol(?:ume)?\.?\s*|v)?(\d+(?:\.\d+)?)\b`)
	volumeSingleRe = regexp.MustCompile(`(?i)\b(?:vol(?:ume)?\.?\s*|v)(\d+(?:\.\d+)?)\b`)
	chapRangeRe    = regexp.MustCompile(`(?i)\b(?:ch(?:apter)?s?\.?\s*|c)(\d+(?:\.\d+)?)\s*[-–~]\s*(?:ch(?:apter)?\.?\s*|c)?(\d+(?:\.\d+)?)\b`)
	chapSingleRe   = regexp.MustCompile(`(?i)\b(?:ch(?:apter)?\.?\s*|c)(\d+(?:\.\d+)?)\b`)
	chapAsVolRe    = regexp.MustCompile(`(?i)(?:^|[\s,])(?:[-–~+#,]\s*)?(?:ch(?:apter)?s?\.?\s*|c)?(\d{1,4}(?:\.\d+)?)\s*[-–~]\s*(\d{1,4}(?:\.\d+)?)\s+as\s+((?:vol(?:ume)?s?\.?\s*|v)\d)`)
	bareChapRangeRe = regexp.MustCompile(`(?:^|[\s,])(?:[-–~+#,]\s*)?(\d{1,4}(?:\.\d+)?)\s*[-–~]\s*(\d{1,4}(?:\.\d+)?)\s*$`)
	bareChapterRe   = regexp.MustCompile(`(?:^|[\s,])(?:[-–~+#,]\s*)?(\d{1,4}(?:\.\d+)?)\s*$`)
	yearTagRe       = regexp.MustCompile(`^(?:19|20)\d{2}(?:\s*[-–]\s*(?:19|20)\d{2})?$`)
	versionFlagRe   = regexp.MustCompile(`(?i)^(?:f|v)\d+$`)
	volChapTagRe    = regexp.MustCompile(`(?i)^(?:(?:vol(?:ume)?s?|ch(?:apter)?s?)\.?\s*|[vc])\d+(?:\.\d+)?(?:\s*[-–~]\s*(?:(?:vol(?:ume)?s?|ch(?:apter)?s?)\.?\s*|[vc])?\d+(?:\.\d+)?)?$`)
	resolutionRe    = regexp.MustCompile(`(?i)^(?:\d{3,4}p|\d{3,4}x\d{3,4}|x\d{3,4}|h\.?26[45]|web-?dl)$`)
	editionRe       = regexp.MustCompile(`(?i)\b((?:grimoire|deluxe|collector'?s?|special|limited|complete|omnibus|perfect|master|colossal|library|hardcover|full[\s-]+color|color)\s+edition|omnibus|kanzenban|art\s*book)\b`)
	trailingSepRe   = regexp.MustCompile(`[\s\-–_~|:]+$`)
	bareChapSepRe   = regexp.MustCompile(`[\s\-–_~|:,+]+$`)
	multiSpaceRe    = regexp.MustCompile(`\s+`)
	epubFormatRe    = regexp.MustCompile(`(?i)\bepub\b`)
	pdfFormatRe     = regexp.MustCompile(`(?i)\bpdf\b`)
	sevenZFormatRe  = regexp.MustCompile(`(?i)\b7z\b`)
	azw3FormatRe    = regexp.MustCompile(`(?i)\bazw3\b`)
	mobiFormatRe    = regexp.MustCompile(`(?i)\bmobi\b`)
)

// ParseTitle extracts series title, volume/chapter numbers or ranges, release group, and format hints.
func ParseTitle(raw string) ReleaseMeta {
	name := strings.TrimSpace(raw)
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	lower := strings.ToLower(name)

	meta := ReleaseMeta{
		IsDigital: strings.Contains(lower, "digital"),
		Format:    detectFormat(ext, lower),
	}
	meta.IsArchive = IsArchiveFormat(meta.Format)

	// Remove extension before parsing volume/chapter numbers.
	work := name
	if ext != "" && isKnownMediaExt(ext) {
		work = strings.TrimSuffix(work, path.Ext(work))
	}

	// Extract edition tag (e.g. "Grimoire Edition", "Deluxe Edition", "Art Book") before group/volume parsing.
	if loc := editionRe.FindStringSubmatchIndex(work); loc != nil && strings.TrimSpace(work[:loc[0]]) != "" {
		meta.Edition = normalizeEdition(work[loc[2]:loc[3]])
		work = strings.TrimSpace(work[:loc[0]] + " " + work[loc[1]:])
	}

	meta.Group = extractGroup(work)
	work = stripIgnoredBracketTags(work)

	// Parse volume/chapter outside brackets first so bracketed tags (e.g. "(Vol. 20)", "(c187-230)")
	// do not prevent stripping trailing chapter ranges from the series title.
	plain := strings.TrimSpace(bracketTagRe.ReplaceAllString(work, " "))

	// Strip "<chap-range> as " before volume numbers (e.g. "001-007 as v01", "054-074 as v11-14").
	if m := chapAsVolRe.FindStringSubmatchIndex(plain); m != nil {
		numStart, numEnd := plain[m[2]:m[3]], plain[m[4]:m[5]]
		if !(isFourDigitYear(numStart) && isFourDigitYear(numEnd)) {
			meta.Chapter = normalizeNum(numStart)
			meta.ChapterEnd = normalizeNum(numEnd)
			meta.IsBatch = true
			plain = strings.TrimSpace(plain[:m[0]] + " " + plain[m[6]:])
		}
	}

	if m := volumeRangeRe.FindStringSubmatchIndex(plain); m != nil {
		meta.Volume = normalizeNum(plain[m[2]:m[3]])
		meta.VolumeEnd = normalizeNum(plain[m[4]:m[5]])
		meta.IsBatch = true
		plain = strings.TrimSpace(plain[:m[0]] + " " + plain[m[1]:])
	} else if m := volumeSingleRe.FindStringSubmatchIndex(plain); m != nil {
		meta.Volume = normalizeNum(plain[m[2]:m[3]])
		plain = strings.TrimSpace(plain[:m[0]] + " " + plain[m[1]:])
	} else {
		for _, match := range bracketTagRe.FindAllStringSubmatch(work, -1) {
			if m := volumeRangeRe.FindStringSubmatch(match[1]); m != nil {
				meta.Volume = normalizeNum(m[1])
				meta.VolumeEnd = normalizeNum(m[2])
				meta.IsBatch = true
				break
			}
			if m := volumeSingleRe.FindStringSubmatch(match[1]); m != nil {
				meta.Volume = normalizeNum(m[1])
				break
			}
		}
	}

	// Chapter range / single chapter.
	if m := chapRangeRe.FindStringSubmatchIndex(plain); m != nil {
		meta.Chapter = normalizeNum(plain[m[2]:m[3]])
		meta.ChapterEnd = normalizeNum(plain[m[4]:m[5]])
		meta.IsBatch = true
		plain = strings.TrimSpace(plain[:m[0]] + " " + plain[m[1]:])
	} else if m := chapSingleRe.FindStringSubmatchIndex(plain); m != nil {
		meta.Chapter = normalizeNum(plain[m[2]:m[3]])
		plain = strings.TrimSpace(plain[:m[0]] + " " + plain[m[1]:])
	} else if ch, chEnd, trimmed := parseBareChapterRange(plain); ch != "" {
		meta.Chapter = ch
		meta.ChapterEnd = chEnd
		meta.IsBatch = true
		plain = trimmed
	} else if meta.Volume == "" {
		if ch, trimmed := parseBareChapter(plain); ch != "" {
			meta.Chapter = ch
			plain = trimmed
		}
	}
	if meta.Chapter == "" {
		for _, match := range bracketTagRe.FindAllStringSubmatch(work, -1) {
			if m := chapRangeRe.FindStringSubmatch(match[1]); m != nil {
				meta.Chapter = normalizeNum(m[1])
				meta.ChapterEnd = normalizeNum(m[2])
				meta.IsBatch = true
				break
			}
			if m := chapSingleRe.FindStringSubmatch(match[1]); m != nil {
				meta.Chapter = normalizeNum(m[1])
				break
			}
		}
	}

	series := extractSeriesTitle(plain)
	meta.SeriesTitle = series
	meta.NormalizedTitle = NormalizeTitle(series)
	return meta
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

// IsUnsupportedFormat reports whether format is a known non-manga release format (e.g. light novel ebooks).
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

func stripIgnoredBracketTags(work string) string {
	return bracketTagRe.ReplaceAllStringFunc(work, func(m string) string {
		inner := strings.TrimSpace(m[1 : len(m)-1])
		if inner == "" || isIgnoredTag(inner) {
			return " "
		}
		return m
	})
}

func extractGroup(work string) string {
	matches := bracketTagRe.FindAllStringSubmatch(work, -1)
	for i := len(matches) - 1; i >= 0; i-- {
		tag := strings.TrimSpace(matches[i][1])
		if tag != "" && !isIgnoredTag(tag) {
			return tag
		}
	}
	return ""
}

func extractSeriesTitle(work string) string {
	cleaned := bracketTagRe.ReplaceAllString(work, " ")
	cleaned = strings.ReplaceAll(cleaned, "_", " ")
	cleaned = multiSpaceRe.ReplaceAllString(cleaned, " ")
	cleaned = strings.TrimSpace(cleaned)
	cleaned = trailingSepRe.ReplaceAllString(cleaned, "")
	return strings.TrimSpace(cleaned)
}

func parseBareChapterRange(work string) (string, string, string) {
	cleaned := strings.TrimSpace(bracketTagRe.ReplaceAllString(work, " "))
	if cleaned == "" {
		return "", "", work
	}
	loc := bareChapRangeRe.FindStringSubmatchIndex(cleaned)
	if loc == nil {
		return "", "", work
	}
	numStart := cleaned[loc[2]:loc[3]]
	numEnd := cleaned[loc[4]:loc[5]]
	prefix := strings.TrimSpace(cleaned[:loc[2]])
	hasExplicitMarker := hasBareChapterSeparator(prefix)

	if !hasExplicitMarker {
		if isLikelyTitleNumberPrefix(prefix) {
			return "", "", work
		}
		if isFourDigitYear(numStart) && isFourDigitYear(numEnd) {
			return "", "", work
		}
	}

	prefix = bareChapSepRe.ReplaceAllString(prefix, "")
	return normalizeNum(numStart), normalizeNum(numEnd), strings.TrimSpace(prefix)
}

func parseBareChapter(work string) (string, string) {
	cleaned := strings.TrimSpace(bracketTagRe.ReplaceAllString(work, " "))
	if cleaned == "" {
		return "", work
	}
	loc := bareChapterRe.FindStringSubmatchIndex(cleaned)
	if loc == nil {
		return "", work
	}
	num := cleaned[loc[2]:loc[3]]
	prefix := strings.TrimSpace(cleaned[:loc[2]])
	hasExplicitMarker := hasBareChapterSeparator(prefix)

	// Avoid mistaking title numbers ("Part 2", "No. 8") or standalone years for chapter numbers.
	if !hasExplicitMarker {
		if isLikelyTitleNumberPrefix(prefix) || isFourDigitYear(num) {
			return "", work
		}
	}

	prefix = bareChapSepRe.ReplaceAllString(prefix, "")
	return normalizeNum(num), strings.TrimSpace(prefix)
}

func hasBareChapterSeparator(prefix string) bool {
	return strings.HasSuffix(prefix, "-") ||
		strings.HasSuffix(prefix, "#") ||
		strings.HasSuffix(prefix, "+") ||
		strings.HasSuffix(prefix, ",")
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

func detectFormat(ext, lower string) string {
	if isKnownMediaExt(ext) {
		return ext
	}
	switch {
	case strings.Contains(lower, "cbz"):
		return "cbz"
	case strings.Contains(lower, "cbr"):
		return "cbr"
	case strings.Contains(lower, ".zip"):
		return "zip"
	case strings.Contains(lower, ".rar"):
		return "rar"
	case sevenZFormatRe.MatchString(lower):
		return "7z"
	case pdfFormatRe.MatchString(lower):
		return "pdf"
	case epubFormatRe.MatchString(lower):
		return "epub"
	case azw3FormatRe.MatchString(lower):
		return "azw3"
	case mobiFormatRe.MatchString(lower):
		return "mobi"
	default:
		return ""
	}
}

func isKnownMediaExt(ext string) bool {
	switch ext {
	case "cbz", "cbr", "zip", "rar", "7z", "pdf", "epub", "azw3", "mobi":
		return true
	default:
		return false
	}
}

func isIgnoredTag(tag string) bool {
	if yearTagRe.MatchString(tag) || versionFlagRe.MatchString(tag) || volChapTagRe.MatchString(tag) || resolutionRe.MatchString(tag) || editionRe.MatchString(tag) {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(tag))
	switch lower {
	case "digital", "cbz", "cbr", "zip", "rar", "7z", "pdf", "epub", "azw3", "mobi",
		"eng", "english", "raw", "jpn", "japanese", "complete", "ongoing",
		"hq", "lq", "rip", "web", "fixed", "f", "c2c", "batch",
		"uncensored", "decensored":
		return true
	default:
		return strings.Contains(lower, "digital") || strings.Contains(lower, "cbz") || strings.Contains(lower, "cbr")
	}
}
