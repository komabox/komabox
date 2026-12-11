// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package nyaa

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
)

const maxBencodeDepth = 64

// DecodeMetainfo parses raw .torrent bencode bytes into a Metainfo summary and file list.
func DecodeMetainfo(data []byte) (*Metainfo, error) {
	if len(data) == 0 {
		return nil, errors.New("empty torrent data")
	}
	d := &bencodeDecoder{data: data}
	root, err := d.decodeDict()
	if err != nil {
		return nil, fmt.Errorf("decode metainfo root: %w", err)
	}
	if d.pos != len(data) {
		// Allow trailing whitespace, reject arbitrary corrupt trailers.
		if len(bytes.TrimSpace(data[d.pos:])) > 0 {
			return nil, fmt.Errorf("unexpected trailing bencode bytes at %d", d.pos)
		}
	}

	infoVal, ok := root["info"]
	if !ok || infoVal.dict == nil || infoVal.rawEnd <= infoVal.rawStart {
		return nil, errors.New("missing or invalid info dictionary")
	}

	sum := sha1.Sum(data[infoVal.rawStart:infoVal.rawEnd])
	infoHash := hex.EncodeToString(sum[:])

	info := infoVal.dict
	name := sanitizeMetainfoName(getBencodeString(info, "name.utf-8", "name"))
	pieceLength := getBencodeInt(info, "piece length")
	piecesBytes := getBencodeBytes(info, "pieces")
	pieceCount := len(piecesBytes) / 20

	meta := &Metainfo{
		InfoHash:    infoHash,
		Name:        name,
		PieceLength: pieceLength,
		PieceCount:  pieceCount,
	}

	if filesVal, hasFiles := info["files"]; hasFiles && filesVal.list != nil {
		idx := 0
		for _, entry := range filesVal.list {
			if entry.dict == nil {
				continue
			}
			// Skip BitTorrent BEP-47 padding files.
			if attr := getBencodeString(entry.dict, "attr"); strings.Contains(attr, "p") {
				continue
			}
			parts := getBencodeStringList(entry.dict, "path.utf-8", "path")
			relPath, ok := sanitizeMetainfoRelPath(parts)
			if !ok {
				continue
			}
			if strings.HasPrefix(relPath, ".pad/") {
				continue
			}
			size := getBencodeInt(entry.dict, "length")
			meta.TotalSize += size
			meta.Files = append(meta.Files, BuildTorrentFile(idx, relPath, name, size))
			idx++
		}
	} else {
		size := getBencodeInt(info, "length")
		meta.TotalSize = size
		if name != "" {
			meta.Files = []TorrentFile{BuildTorrentFile(0, name, name, size)}
		}
	}

	return meta, nil
}

// ResolvePathSeriesMeta resolves series title, normalized key, and release group from a file path,
// walking ancestor directories and falling back to the torrent root name when needed.
func ResolvePathSeriesMeta(relPath, torrentName string, fileMeta ReleaseMeta) (seriesTitle, normalizedTitle, group string) {
	seriesTitle = fileMeta.SeriesTitle
	normalizedTitle = fileMeta.NormalizedTitle
	group = fileMeta.Group

	base := path.Base(relPath)
	for d := path.Dir(relPath); d != "." && d != "/" && d != ""; d = path.Dir(d) {
		dir := path.Base(d)
		if dir == "." || dir == "/" || dir == "" {
			continue
		}
		parentMeta := ParseTitle(dir)
		if group == "" && parentMeta.Group != "" {
			group = parentMeta.Group
		}
		if seriesTitle == "" && parentMeta.SeriesTitle != "" {
			seriesTitle = parentMeta.SeriesTitle
			normalizedTitle = parentMeta.NormalizedTitle
		}
		if seriesTitle != "" && group != "" {
			break
		}
	}

	if seriesTitle == "" && torrentName != "" && torrentName != base {
		rootMeta := ParseTitle(torrentName)
		seriesTitle = rootMeta.SeriesTitle
		normalizedTitle = rootMeta.NormalizedTitle
		if group == "" {
			group = rootMeta.Group
		}
	}
	return seriesTitle, normalizedTitle, group
}

// BuildTorrentFile parses a torrent entry path into a TorrentFile enriched with parent directory context.
func BuildTorrentFile(idx int, relPath, torrentName string, size int64) TorrentFile {
	base := path.Base(relPath)
	parsed := ParseTitle(base)
	series, norm, grp := ResolvePathSeriesMeta(relPath, torrentName, parsed)
	if parsed.SeriesTitle == "" {
		parsed.SeriesTitle = series
		parsed.NormalizedTitle = norm
	}
	if parsed.Group == "" {
		parsed.Group = grp
	}
	return TorrentFile{
		Index:     idx,
		Path:      relPath,
		Size:      size,
		Meta:      parsed,
		IsArchive: parsed.IsArchive,
		IsImage:   IsImagePath(relPath),
	}
}

type bencodeValue struct {
	bytesVal []byte
	intVal   int64
	list     []bencodeValue
	dict     map[string]bencodeValue
	rawStart int
	rawEnd   int
}

type bencodeDecoder struct {
	data  []byte
	pos   int
	depth int
}

func (d *bencodeDecoder) decodeValue() (bencodeValue, error) {
	if d.pos >= len(d.data) {
		return bencodeValue{}, errors.New("unexpected EOF")
	}
	start := d.pos
	switch d.data[d.pos] {
	case 'i':
		n, err := d.decodeInt()
		return bencodeValue{intVal: n, rawStart: start, rawEnd: d.pos}, err
	case 'l':
		list, err := d.decodeList()
		return bencodeValue{list: list, rawStart: start, rawEnd: d.pos}, err
	case 'd':
		dict, err := d.decodeDict()
		return bencodeValue{dict: dict, rawStart: start, rawEnd: d.pos}, err
	default:
		if d.data[d.pos] >= '0' && d.data[d.pos] <= '9' {
			b, err := d.decodeBytes()
			return bencodeValue{bytesVal: b, rawStart: start, rawEnd: d.pos}, err
		}
		return bencodeValue{}, fmt.Errorf("invalid bencode prefix %q at %d", d.data[d.pos], d.pos)
	}
}

func (d *bencodeDecoder) decodeInt() (int64, error) {
	if d.data[d.pos] != 'i' {
		return 0, fmt.Errorf("expected 'i' at %d", d.pos)
	}
	d.pos++
	end := bytes.IndexByte(d.data[d.pos:], 'e')
	if end < 0 {
		return 0, errors.New("unterminated bencode integer")
	}
	raw := string(d.data[d.pos : d.pos+end])
	if raw == "" || raw == "-0" || (len(raw) > 1 && raw[0] == '0') || (len(raw) > 2 && raw[0] == '-' && raw[1] == '0') {
		return 0, fmt.Errorf("invalid bencode integer %q", raw)
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse bencode integer %q: %w", raw, err)
	}
	d.pos += end + 1
	return n, nil
}

func (d *bencodeDecoder) decodeBytes() ([]byte, error) {
	colon := bytes.IndexByte(d.data[d.pos:], ':')
	if colon < 0 {
		return nil, errors.New("unterminated bencode string length")
	}
	lenStr := string(d.data[d.pos : d.pos+colon])
	n, err := strconv.Atoi(lenStr)
	if err != nil || n < 0 {
		return nil, fmt.Errorf("invalid bencode string length %q", lenStr)
	}
	d.pos += colon + 1
	if d.pos+n > len(d.data) {
		return nil, errors.New("bencode string exceeds buffer")
	}
	out := d.data[d.pos : d.pos+n]
	d.pos += n
	return out, nil
}

func (d *bencodeDecoder) decodeList() ([]bencodeValue, error) {
	if d.data[d.pos] != 'l' {
		return nil, fmt.Errorf("expected 'l' at %d", d.pos)
	}
	if d.depth >= maxBencodeDepth {
		return nil, errors.New("bencode nesting exceeds maximum depth")
	}
	d.depth++
	defer func() { d.depth-- }()
	d.pos++
	var out []bencodeValue
	for d.pos < len(d.data) {
		if d.data[d.pos] == 'e' {
			d.pos++
			return out, nil
		}
		v, err := d.decodeValue()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return nil, errors.New("unterminated bencode list")
}

func (d *bencodeDecoder) decodeDict() (map[string]bencodeValue, error) {
	if d.data[d.pos] != 'd' {
		return nil, fmt.Errorf("expected 'd' at %d", d.pos)
	}
	if d.depth >= maxBencodeDepth {
		return nil, errors.New("bencode nesting exceeds maximum depth")
	}
	d.depth++
	defer func() { d.depth-- }()
	d.pos++
	out := make(map[string]bencodeValue)
	for d.pos < len(d.data) {
		if d.data[d.pos] == 'e' {
			d.pos++
			return out, nil
		}
		keyBytes, err := d.decodeBytes()
		if err != nil {
			return nil, fmt.Errorf("decode dict key: %w", err)
		}
		val, err := d.decodeValue()
		if err != nil {
			return nil, fmt.Errorf("decode dict value for %q: %w", string(keyBytes), err)
		}
		out[string(keyBytes)] = val
	}
	return nil, errors.New("unterminated bencode dict")
}

func sanitizeMetainfoName(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsRune(s, '\x00') {
		return ""
	}
	s = strings.ReplaceAll(s, "\\", "/")
	if idx := strings.LastIndex(s, "/"); idx >= 0 {
		s = s[idx+1:]
	}
	s = strings.TrimSpace(s)
	if s == "" || s == "." || s == ".." {
		return ""
	}
	return s
}

func sanitizeMetainfoRelPath(parts []string) (string, bool) {
	if len(parts) == 0 {
		return "", false
	}
	clean := make([]string, 0, len(parts))
	for _, raw := range parts {
		if raw == "" || strings.ContainsRune(raw, '\x00') {
			return "", false
		}
		norm := strings.ReplaceAll(raw, "\\", "/")
		for _, seg := range strings.Split(norm, "/") {
			if seg == "" || seg == "." || seg == ".." {
				return "", false
			}
			clean = append(clean, seg)
		}
	}
	if len(clean) == 0 {
		return "", false
	}
	return path.Join(clean...), true
}

func getBencodeString(dict map[string]bencodeValue, keys ...string) string {
	for _, k := range keys {
		if v, ok := dict[k]; ok && v.bytesVal != nil {
			return string(v.bytesVal)
		}
	}
	return ""
}

func getBencodeBytes(dict map[string]bencodeValue, keys ...string) []byte {
	for _, k := range keys {
		if v, ok := dict[k]; ok && v.bytesVal != nil {
			return v.bytesVal
		}
	}
	return nil
}

func getBencodeInt(dict map[string]bencodeValue, key string) int64 {
	if v, ok := dict[key]; ok {
		return v.intVal
	}
	return 0
}

func getBencodeStringList(dict map[string]bencodeValue, keys ...string) []string {
	for _, k := range keys {
		if v, ok := dict[k]; ok && len(v.list) > 0 {
			out := make([]string, 0, len(v.list))
			for _, item := range v.list {
				if len(item.bytesVal) > 0 {
					out = append(out, string(item.bytesVal))
				}
			}
			return out
		}
	}
	return nil
}
