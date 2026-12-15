// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useEffect, useState, type ReactNode } from "react";

export interface SeriesCoverProps {
  src?: string;
  alt: string;
  className?: string;
  children?: ReactNode;
}

export function SeriesCover({ src, alt, className = "", children }: SeriesCoverProps) {
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    setFailed(false);
  }, [src]);

  const showImage = Boolean(src) && !failed;

  return (
    <div
      className={`relative aspect-[2/3] w-full overflow-hidden bg-neutral-950 ${className}`}
    >
      {showImage ? (
        <img
          src={src}
          alt={alt}
          loading="lazy"
          className="h-full w-full object-cover"
          onError={() => setFailed(true)}
        />
      ) : (
        <div className="flex h-full items-center justify-center p-3 text-center text-[11px] text-neutral-500">
          No Cover
        </div>
      )}
      {children}
    </div>
  );
}
