// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { SeriesCover } from "./SeriesCover";

export interface SeriesCardProps {
  to: string;
  state?: unknown;
  coverUrl?: string;
  title: string;
  className?: string;
  coverClassName?: string;
  bodyClassName?: string;
  titleClassName?: string;
  coverOverlay?: ReactNode;
  action?: ReactNode;
  subtitle?: ReactNode;
  children?: ReactNode;
  footer?: ReactNode;
}

export function SeriesCard({
  to,
  state,
  coverUrl,
  title,
  className = "",
  coverClassName = "rounded-lg border border-neutral-800",
  bodyClassName = "mt-2 space-y-1",
  titleClassName = "line-clamp-2 min-h-[2.75em] text-xs font-semibold leading-snug text-neutral-100 group-hover:text-white",
  coverOverlay,
  action,
  subtitle,
  children,
  footer,
}: SeriesCardProps) {
  const content = (
    <>
      <SeriesCover src={coverUrl} alt={title} className={coverClassName}>
        {coverOverlay}
      </SeriesCover>
      <div className={bodyClassName}>
        <div className={titleClassName}>{title}</div>
        {subtitle}
        {children}
        {footer}
      </div>
    </>
  );

  if (!action) {
    return (
      <Link to={to} state={state} className={`group block ${className}`}>
        {content}
      </Link>
    );
  }

  return (
    <div className={`group relative ${className}`}>
      <Link to={to} state={state} className="block">
        {content}
      </Link>
      {action}
    </div>
  );
}
