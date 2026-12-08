// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package metadata

import "testing"

func TestNormalizeDescription(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "empty and whitespace",
			in:   "   \n\r\n  ",
			want: "",
		},
		{
			name: "br mixed with newlines collapses without excessive gaps",
			in:   "First paragraph.\n<br>\n<br>\nSecond paragraph.<br><br>Third paragraph.<br>\nFourth line.",
			want: "First paragraph.\n\nSecond paragraph.\n\nThird paragraph.\nFourth line.",
		},
		{
			name: "newline wrapping double br",
			in:   "Intro line.\n<br><br>\nOutro line.",
			want: "Intro line.\n\nOutro line.",
		},
		{
			name: "italic bold strike and nested styles",
			in:   "<i>Italic note </i>and <em>emphasis</em>, <b>bold</b>, <strong>strong</strong>, <del>old</del>, <b><i>both</i></b>.",
			want: "*Italic note* and *emphasis*, **bold**, **strong**, ~~old~~, ***both***.",
		},
		{
			name: "multiline italic wraps each line",
			in:   "<i>Line one<br>\nLine two</i>",
			want: "*Line one*\n*Line two*",
		},
		{
			name: "anchor links external and relative",
			in:   `Read at <a href="https://mirror.example.test/series/1">Official Site</a> or <a href="/manga/12345">Related Entry</a>.`,
			want: `Read at [Official Site](https://mirror.example.test/series/1) or [Related Entry](https://anilist.co/manga/12345).`,
		},
		{
			name: "anchor link with italic label and parens in url",
			in:   `<a href="https://mirror.example.test/wiki/Title_(Manga)"><i>Title</i> [1]</a>`,
			want: `[*Title* \[1\]](https://mirror.example.test/wiki/Title_%28Manga%29)`,
		},
		{
			name: "unsafe link scheme stripped to label",
			in:   `<a href="javascript:alert(1)">Click</a>`,
			want: `Click`,
		},
		{
			name: "html entities and literal comparison operators",
			in:   `Tom &amp; Jerry: 2 &lt; 3 &amp; 5 &gt; 4 &#039;quoted&#039; &quot;ok&quot;`,
			want: `Tom & Jerry: 2 < 3 & 5 > 4 'quoted' "ok"`,
		},
		{
			name: "paragraphs lists and blockquotes",
			in:   `<p>Summary.</p><ul><li>One</li><li>Two</li></ul><blockquote>Quote line</blockquote>`,
			want: "Summary.\n\n- One\n- Two\n\n> Quote line",
		},
		{
			name: "already markdown stays unchanged",
			in:   "Already *italic* and **bold** with [link](https://mirror.example.test).\n\nSecond paragraph.",
			want: "Already *italic* and **bold** with [link](https://mirror.example.test).\n\nSecond paragraph.",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := NormalizeDescription(tc.in)
			if got != tc.want {
				t.Fatalf("NormalizeDescription() mismatch:\n in:  %q\n got: %q\n want:%q", tc.in, got, tc.want)
			}
			// Must be idempotent when re-applied on cached descriptions.
			if again := NormalizeDescription(got); again != got {
				t.Fatalf("NormalizeDescription() not idempotent:\n first: %q\n again: %q", got, again)
			}
		})
	}
}
