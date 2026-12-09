// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { Fragment, type ReactNode } from "react";

interface FormattedDescriptionProps {
  text: string;
}

const SPECIAL_START_CHARS = new Set(["\\", "[", "`", "*", "_", "~", "h"]);

function isWordChar(ch: string | undefined): boolean {
  return ch !== undefined && /[A-Za-z0-9]/.test(ch);
}

function safeHttpHref(rawUrl: string): string | null {
  const trimmed = rawUrl.trim();
  if (!trimmed) return null;
  if (trimmed.startsWith("/") && !trimmed.startsWith("//")) {
    return `https://anilist.co${trimmed}`;
  }
  if (/^https?:\/\//i.test(trimmed)) {
    return trimmed;
  }
  return null;
}

function findMatchingBracket(s: string, openIdx: number): number {
  let depth = 0;
  for (let i = openIdx; i < s.length; i++) {
    if (s[i] === "\\" && i + 1 < s.length) {
      i++;
      continue;
    }
    if (s[i] === "[") {
      depth++;
    } else if (s[i] === "]") {
      depth--;
      if (depth === 0) return i;
    }
  }
  return -1;
}

function findClosingParen(s: string, openIdx: number): number {
  let depth = 0;
  for (let i = openIdx; i < s.length; i++) {
    if (s[i] === "\\" && i + 1 < s.length) {
      i++;
      continue;
    }
    if (s[i] === "(") {
      depth++;
    } else if (s[i] === ")") {
      depth--;
      if (depth === 0) return i;
    } else if (s[i] === " " || s[i] === "\t" || s[i] === "\n") {
      return -1;
    }
  }
  return -1;
}

function findClosingDelimiter(
  s: string,
  startIdx: number,
  delim: string,
  checkWordBoundary: boolean,
): number {
  const len = delim.length;
  for (let i = startIdx; i <= s.length - len; i++) {
    if (s[i] === "\\" && i + 1 < s.length) {
      i++;
      continue;
    }
    if (s.slice(i, i + len) !== delim) continue;
    // Do not match a longer delimiter run when looking for a shorter one unless exact.
    if (
      len === 1 &&
      ((i > 0 && s[i - 1] === delim[0]) || (i + 1 < s.length && s[i + 1] === delim[0]))
    ) {
      continue;
    }
    const prev = i > 0 ? s[i - 1] : undefined;
    const next = i + len < s.length ? s[i + len] : undefined;
    if (prev === " " || prev === "\t") continue;
    if (checkWordBoundary && isWordChar(next)) continue;
    return i;
  }
  return -1;
}

function parseMarkdownLink(s: string, i: number): { label: string; href: string; nextIdx: number } | null {
  if (s[i] !== "[") return null;
  const closeBracket = findMatchingBracket(s, i);
  if (closeBracket === -1 || s[closeBracket + 1] !== "(") return null;
  const closeParen = findClosingParen(s, closeBracket + 1);
  if (closeParen === -1) return null;

  const rawUrl = s.slice(closeBracket + 2, closeParen);
  const href = safeHttpHref(rawUrl);
  if (!href) return null;

  const label = s.slice(i + 1, closeBracket);
  return { label, href, nextIdx: closeParen + 1 };
}

function parseBareUrl(s: string, i: number): { url: string; nextIdx: number } | null {
  const slice = s.slice(i);
  const match = slice.match(/^https?:\/\/[^\s<>()]+(?:\([^\s<>()]*\)[^\s<>()]*)*/i);
  if (!match) return null;
  let url = match[0];
  while (url.length > 0 && /[.,;:!?\]"']$/.test(url)) {
    url = url.slice(0, -1);
  }
  if (!safeHttpHref(url)) return null;
  return { url, nextIdx: i + url.length };
}

function renderInline(text: string, keyPrefix: string): ReactNode[] {
  const out: ReactNode[] = [];
  let plain = "";
  let i = 0;
  let keyCounter = 0;

  const flushPlain = () => {
    if (plain) {
      out.push(plain);
      plain = "";
    }
  };

  while (i < text.length) {
    const ch = text[i];

    if (ch === "\\" && i + 1 < text.length && /[\\`*_{}[\]()~]/.test(text[i + 1])) {
      plain += text[i + 1];
      i += 2;
      continue;
    }

    if (ch === "[") {
      const link = parseMarkdownLink(text, i);
      if (link) {
        flushPlain();
        const k = `${keyPrefix}-a-${keyCounter++}`;
        out.push(
          <a
            key={k}
            href={link.href}
            target="_blank"
            rel="noopener noreferrer"
            className="text-brand-400 underline decoration-brand-400/50 underline-offset-2 hover:text-brand-300"
          >
            {link.label ? renderInline(link.label, k) : link.href}
          </a>,
        );
        i = link.nextIdx;
        continue;
      }
    }

    if ((ch === "h" || ch === "H") && (i === 0 || !isWordChar(text[i - 1]))) {
      const bare = parseBareUrl(text, i);
      if (bare) {
        flushPlain();
        out.push(
          <a
            key={`${keyPrefix}-u-${keyCounter++}`}
            href={bare.url}
            target="_blank"
            rel="noopener noreferrer"
            className="break-all text-brand-400 underline decoration-brand-400/50 underline-offset-2 hover:text-brand-300"
          >
            {bare.url}
          </a>,
        );
        i = bare.nextIdx;
        continue;
      }
    }

    if (ch === "`") {
      const close = text.indexOf("`", i + 1);
      if (close > i + 1) {
        flushPlain();
        out.push(
          <code
            key={`${keyPrefix}-c-${keyCounter++}`}
            className="rounded bg-neutral-800 px-1 py-0.5 font-mono text-xs text-neutral-200"
          >
            {text.slice(i + 1, close)}
          </code>,
        );
        i = close + 1;
        continue;
      }
    }

    if (text.startsWith("~~", i) && text[i + 2] && text[i + 2] !== " ") {
      const close = findClosingDelimiter(text, i + 2, "~~", false);
      if (close > i + 2) {
        flushPlain();
        const k = `${keyPrefix}-s-${keyCounter++}`;
        out.push(<del key={k}>{renderInline(text.slice(i + 2, close), k)}</del>);
        i = close + 2;
        continue;
      }
    }

    if (ch === "*" || ch === "_") {
      const isUnderscore = ch === "_";
      const prev = i > 0 ? text[i - 1] : undefined;
      if (!isUnderscore || !isWordChar(prev)) {
        const tri = ch.repeat(3);
        const dbl = ch.repeat(2);

        if (text.startsWith(tri, i) && text[i + 3] && text[i + 3] !== " ") {
          const close = findClosingDelimiter(text, i + 3, tri, isUnderscore);
          if (close > i + 3) {
            flushPlain();
            const k = `${keyPrefix}-bi-${keyCounter++}`;
            out.push(
              <strong key={k}>
                <em>{renderInline(text.slice(i + 3, close), k)}</em>
              </strong>,
            );
            i = close + 3;
            continue;
          }
        }

        if (text.startsWith(dbl, i) && text[i + 2] && text[i + 2] !== " ") {
          const close = findClosingDelimiter(text, i + 2, dbl, isUnderscore);
          if (close > i + 2) {
            flushPlain();
            const k = `${keyPrefix}-b-${keyCounter++}`;
            out.push(<strong key={k}>{renderInline(text.slice(i + 2, close), k)}</strong>);
            i = close + 2;
            continue;
          }
        }

        if (text[i + 1] && text[i + 1] !== " " && text[i + 1] !== ch) {
          const close = findClosingDelimiter(text, i + 1, ch, isUnderscore);
          if (close > i + 1) {
            flushPlain();
            const k = `${keyPrefix}-i-${keyCounter++}`;
            out.push(<em key={k}>{renderInline(text.slice(i + 1, close), k)}</em>);
            i = close + 1;
            continue;
          }
        }
      }
    }

    plain += ch;
    i++;
    while (i < text.length && !SPECIAL_START_CHARS.has(text[i]) && text[i] !== "H") {
      plain += text[i];
      i++;
    }
  }

  flushPlain();
  return out;
}

function renderLines(lines: string[], keyPrefix: string): ReactNode {
  return lines.map((line, idx) => (
    <Fragment key={`${keyPrefix}-l-${idx}`}>
      {idx > 0 && <br />}
      {renderInline(line, `${keyPrefix}-l-${idx}`)}
    </Fragment>
  ));
}

export function FormattedDescription({ text }: FormattedDescriptionProps) {
  const blocks = text.split(/\n{2,}/).filter((b) => b.trim().length > 0);

  return (
    <div className="space-y-2.5 text-sm leading-relaxed text-neutral-300">
      {blocks.map((block, bIdx) => {
        const trimmed = block.trim();
        if (/^(?:---+|\*\*\*+|___+)$/.test(trimmed)) {
          return <hr key={`b-${bIdx}`} className="border-neutral-800" />;
        }

        const lines = block.split("\n");
        if (lines.every((l) => /^>\s?/.test(l))) {
          const quoteLines = lines.map((l) => l.replace(/^>\s?/, ""));
          return (
            <blockquote
              key={`b-${bIdx}`}
              className="border-l-2 border-neutral-700 pl-3 text-neutral-400"
            >
              {renderLines(quoteLines, `q-${bIdx}`)}
            </blockquote>
          );
        }

        if (lines.every((l) => /^[-*]\s+/.test(l))) {
          return (
            <ul key={`b-${bIdx}`} className="list-disc space-y-1 pl-5">
              {lines.map((l, lIdx) => (
                <li key={`li-${bIdx}-${lIdx}`}>
                  {renderInline(l.replace(/^[-*]\s+/, ""), `li-${bIdx}-${lIdx}`)}
                </li>
              ))}
            </ul>
          );
        }

        return <p key={`b-${bIdx}`}>{renderLines(lines, `p-${bIdx}`)}</p>;
      })}
    </div>
  );
}
