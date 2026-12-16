// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useRef, useState } from "react";

const CARD_GAP_PX = 12;
const SCROLL_ITEMS_PER_CLICK = 2;

export function useScrollRow(itemCount: number) {
  const rowRef = useRef<HTMLDivElement | null>(null);
  const [scrollState, setScrollState] = useState({ left: false, right: false });

  const syncScrollState = useCallback(() => {
    const el = rowRef.current;
    if (!el) {
      setScrollState((prev) => (prev.left || prev.right ? { left: false, right: false } : prev));
      return;
    }
    const max = el.scrollWidth - el.clientWidth;
    const left = el.scrollLeft > 1;
    const right = el.scrollLeft < max - 1;
    setScrollState((prev) =>
      prev.left === left && prev.right === right ? prev : { left, right },
    );
  }, []);

  useEffect(() => {
    const el = rowRef.current;
    if (!el) {
      syncScrollState();
      return;
    }
    syncScrollState();
    el.addEventListener("scroll", syncScrollState, { passive: true });
    const observer = new ResizeObserver(syncScrollState);
    observer.observe(el);
    return () => {
      el.removeEventListener("scroll", syncScrollState);
      observer.disconnect();
    };
  }, [itemCount, syncScrollState]);

  const scrollByItems = useCallback((direction: -1 | 1) => {
    const el = rowRef.current;
    if (!el) return;
    const first = el.children[0];
    const second = el.children[1];
    let step =
      first && second
        ? second.getBoundingClientRect().left - first.getBoundingClientRect().left
        : 0;
    if (step <= 0) {
      step = (first?.getBoundingClientRect().width ?? 144) + CARD_GAP_PX;
    }
    const max = el.scrollWidth - el.clientWidth;
    const target = Math.max(
      0,
      Math.min(max, el.scrollLeft + direction * step * SCROLL_ITEMS_PER_CLICK),
    );
    const reduceMotion = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    el.scrollTo({ left: target, behavior: reduceMotion ? "auto" : "smooth" });
  }, []);

  return {
    rowRef,
    canScrollLeft: scrollState.left,
    canScrollRight: scrollState.right,
    scrollByItems,
  };
}
