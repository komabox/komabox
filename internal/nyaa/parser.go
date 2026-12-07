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
	bareChapRangeRe = regexp.MustCompile(`(?:^|\s)(?:-\s*|#\s*)?(\d{1,4}(?:\.\d+)?)\s*[-–~]\s*(\d{1,4}(?:\.\d+)?)\s*$`)
	bareChapterRe   = regexp.MustCompile(`(?:^|\s)(?:-\s*|#\s*)?(\d{1,4}(?:\.\d+)?)\s*$`)
	yearTagRe       = regexp.MustCompile(`^(?:19|20)\d{2}(?:\s*[-–]\s*(?:19|20)\d{2})?$`)
	versionFlagRe   = regexp.MustCompile(`(?i)^(?:f|v)\d+$`)
	resolutionRe    = regexp.MustCompile(`(?i)^(?:\d{3,4}p|\d{3,4}x\d{3,4}|x\d{3,4}|h\.?26[45]|web-?dl)$`)
	editionRe       = regexp.MustCompile(`(?i)\b((?:grimoire|deluxe|collector'?s?|special|limited|complete|omnibus|perfect|master|colossal|library|hardcover|full[\s-]+color|color)\s+edition|omnibus|kanzenban)\b`)
	trailingSepRe   = regexp.MustCompile(`[\s\-–_~|:]+$`)
	multiSpaceRe   = regexp.MustCompile(`\s+`)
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

	// Extract edition tag (e.g. "Grimoire Edition", "Deluxe Edition") before group/volume parsing.
	if loc := editionRe.FindStringSubmatchIndex(work); loc != nil {
		meta.Edition = normalizeEdition(work[loc[2]:loc[3]])
		work = strings.TrimSpace(work[:loc[0]] + " " + work[loc[1]:])
	}

	meta.Group = extractGroup(work)

	// Volume range / single volume.
	if m := volumeRangeRe.FindStringSubmatchIndex(work); m != nil {
		meta.Volume = normalizeNum(work[m[2]:m[3]])
		meta.VolumeEnd = normalizeNum(work[m[4]:m[5]])
		meta.IsBatch = true
		work = strings.TrimSpace(work[:m[0]] + " " + work[m[1]:])
	} else if m := volumeSingleRe.FindStringSubmatchIndex(work); m != nil {
		meta.Volume = normalizeNum(work[m[2]:m[3]])
		work = strings.TrimSpace(work[:m[0]] + " " + work[m[1]:])
	}

	// Chapter range / single chapter.
	if m := chapRangeRe.FindStringSubmatchIndex(work); m != nil {
		meta.Chapter = normalizeNum(work[m[2]:m[3]])
		meta.ChapterEnd = normalizeNum(work[m[4]:m[5]])
		meta.IsBatch = true
		work = strings.TrimSpace(work[:m[0]] + " " + work[m[1]:])
	} else if m := chapSingleRe.FindStringSubmatchIndex(work); m != nil {
		meta.Chapter = normalizeNum(work[m[2]:m[3]])
		work = strings.TrimSpace(work[:m[0]] + " " + work[m[1]:])
	} else if meta.Volume == "" {
		if ch, chEnd, trimmed := parseBareChapterRange(work); ch != "" {
			meta.Chapter = ch
			meta.ChapterEnd = chEnd
			meta.IsBatch = true
			work = trimmed
		} else if ch, trimmed := parseBareChapter(work); ch != "" {
			meta.Chapter = ch
			work = trimmed
		}
	}

	series := extractSeriesTitle(work)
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

// IsImagePath reports whether a file path has a supported manga page image extension.
func IsImagePath(p string) bool {
	switch strings.ToLower(path.Ext(strings.TrimSpace(p))) {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".avif", ".bmp":
		return true
	default:
		return false
	}
}

func extractGroup(work string) string {
	matches := bracketTagRe.FindAllStringSubmatchIndex(work, -1)
	if len(matches) == 0 {
		return ""
	}

	// Prefer a leading bracketed group before any title text (skipping leading ignored tags).
	pos := 0
	for _, m := range matches {
		if strings.TrimSpace(work[pos:m[0]]) != "" {
			break
		}
		tag := strings.TrimSpace(work[m[2]:m[3]])
		if tag != "" && !isIgnoredTag(tag) {
			return tag
		}
		pos = m[1]
	}

	// Otherwise use the last meaningful square or round bracketed tag.
	for i := len(matches) - 1; i >= 0; i-- {
		m := matches[i]
		tag := strings.TrimSpace(work[m[2]:m[3]])
		if tag == "" || isIgnoredTag(tag) {
			continue
		}
		return tag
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
	hasExplicitMarker := strings.HasSuffix(prefix, "-") || strings.HasSuffix(prefix, "#")

	if !hasExplicitMarker {
		if isLikelyTitleNumberPrefix(prefix) {
			return "", "", work
		}
		if isFourDigitYear(numStart) && isFourDigitYear(numEnd) {
			return "", "", work
		}
	}

	prefix = trailingSepRe.ReplaceAllString(prefix, "")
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
	hasExplicitMarker := strings.HasSuffix(prefix, "-") || strings.HasSuffix(prefix, "#")

	// Avoid mistaking title numbers ("Part 2", "No. 8") or standalone years for chapter numbers.
	if !hasExplicitMarker {
		if isLikelyTitleNumberPrefix(prefix) || isFourDigitYear(num) {
			return "", work
		}
	}

	prefix = trailingSepRe.ReplaceAllString(prefix, "")
	return normalizeNum(num), strings.TrimSpace(prefix)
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
	case strings.Contains(lower, ".7z"):
		return "7z"
	case strings.Contains(lower, ".pdf"):
		return "pdf"
	case strings.Contains(lower, ".epub"):
		return "epub"
	default:
		return ""
	}
}

func isKnownMediaExt(ext string) bool {
	switch ext {
	case "cbz", "cbr", "zip", "rar", "7z", "pdf", "epub":
		return true
	default:
		return false
	}
}

func isIgnoredTag(tag string) bool {
	if yearTagRe.MatchString(tag) || versionFlagRe.MatchString(tag) || resolutionRe.MatchString(tag) || editionRe.MatchString(tag) {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(tag))
	switch lower {
	case "digital", "cbz", "cbr", "zip", "rar", "7z", "pdf", "epub",
		"eng", "english", "raw", "jpn", "japanese", "complete", "ongoing",
		"hq", "lq", "rip", "web", "fixed", "f", "c2c", "batch":
		return true
	default:
		return strings.Contains(lower, "digital") || strings.Contains(lower, "cbz") || strings.Contains(lower, "cbr")
	}
}
