// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { readFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { defineConfig, loadEnv, searchForWorkspaceRoot, type Plugin } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

const configDir = fileURLToPath(new URL(".", import.meta.url));

export default defineConfig(({ command, mode }) => {
  const env = loadEnv(mode, configDir, "");
  // Optional local override: serve @erid3/komabox-reader from a source checkout
  // so edits hot-reload without rebuilding dist or reinstalling. Set
  // KOMABOX_READER_SRC in an untracked .env.local; unset it to use the installed
  // package. Production builds always use the installed package.
  const readerRoot =
    env.KOMABOX_READER_SRC !== undefined && env.KOMABOX_READER_SRC.trim() !== ""
      ? resolve(configDir, env.KOMABOX_READER_SRC.trim())
      : "";
  const useLocalReader = command === "serve" && readerRoot !== "";
  const readerSrc = (path: string) => join(readerRoot, "src", path);

  let readerVersion = "0.0.0-dev";
  if (useLocalReader) {
    try {
      const pkg = JSON.parse(readFileSync(join(readerRoot, "package.json"), "utf8")) as {
        version?: string;
      };
      readerVersion = `${pkg.version ?? "0.0.0"}-dev`;
    } catch {
      // Keep the fallback version when the checkout has no readable manifest.
    }
  }

  // Vite's top-level `define` only reaches modules inside the project root, so
  // replace the package's build-time version token in the aliased checkout here.
  const localReaderVersion: Plugin = {
    name: "komabox-reader-local-version",
    enforce: "pre",
    transform(code, id) {
      if (!id.startsWith(readerRoot) || !code.includes("__KOMABOX_VERSION__")) return null;
      // Drop the TypeScript ambient declaration before replacing usages, or the
      // identifier in `declare const ...` becomes an invalid string literal.
      const withoutDeclaration = code.replace(/declare const __KOMABOX_VERSION__[^;]*;\s*/g, "");
      return {
        code: withoutDeclaration.replaceAll("__KOMABOX_VERSION__", JSON.stringify(readerVersion)),
        map: null,
      };
    },
  };

  return {
    plugins: [react(), tailwindcss(), ...(useLocalReader ? [localReaderVersion] : [])],
    resolve: useLocalReader
      ? {
          alias: [
            { find: "@erid3/komabox-reader/komabox", replacement: readerSrc("komabox/index.ts") },
            { find: "@erid3/komabox-reader/styles.css", replacement: readerSrc("styles.css") },
            { find: "@erid3/komabox-reader", replacement: readerSrc("index.ts") },
          ],
        }
      : {},
    build: {
      outDir: "../dist",
      emptyOutDir: true,
    },
    server: {
      ...(useLocalReader
        ? { fs: { allow: [searchForWorkspaceRoot(configDir), readerRoot] } }
        : {}),
      proxy: {
        "/api": "http://localhost:4511",
        "/admin/api": "http://localhost:4511",
        "/healthz": "http://localhost:4511",
        "/repo": "http://localhost:4511",
      },
    },
  };
});
