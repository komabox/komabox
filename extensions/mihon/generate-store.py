#!/usr/bin/env python3
"""Generate Komabox Mihon extension store metadata and PNG icon into /out."""

import argparse
import hashlib
import json
from pathlib import Path
import struct
import zlib


def compute_source_id(name: str = "komabox", lang: str = "all", version_id: int = 1) -> int:
    digest = hashlib.md5(f"{name.lower()}/{lang}/{version_id}".encode("utf-8")).digest()
    return int.from_bytes(digest[:8], "big") & 0x7FFFFFFFFFFFFFFF


def _png_chunk(tag: bytes, payload: bytes) -> bytes:
    crc = zlib.crc32(tag + payload) & 0xFFFFFFFF
    return struct.pack(">I", len(payload)) + tag + payload + struct.pack(">I", crc)


def render_icon_png() -> bytes:
    w = h = 108
    bg = (0x63, 0x66, 0xF1, 0xFF)
    fg = (0xFF, 0xFF, 0xFF, 0xFF)
    rows = bytearray()
    for y in range(h):
        rows.append(0)
        for x in range(w):
            in_stem = 34 <= x < 46 and 26 <= y < 82
            diag_up = 46 <= x < 84 and abs((y - 51) + (x - 46)) <= 6 and y >= 26 and y <= 54
            diag_dn = 46 <= x < 85 and abs((y - 54) - (x - 46)) <= 6 and y >= 54 and y <= 82
            rows.extend(fg if (in_stem or diag_up or diag_dn) else bg)
    return (
        b"\x89PNG\r\n\x1a\n"
        + _png_chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 6, 0, 0, 0))
        + _png_chunk(b"IDAT", zlib.compress(bytes(rows), 9))
        + _png_chunk(b"IEND", b"")
    )


def _varint(n: int) -> bytes:
    out = bytearray()
    while True:
        b = n & 0x7F
        n >>= 7
        if n:
            out.append(b | 0x80)
        else:
            out.append(b)
            return bytes(out)


def _pb_varint(field: int, val: int) -> bytes:
    return _varint((field << 3) | 0) + _varint(val)


def _pb_bytes(field: int, data: bytes) -> bytes:
    return _varint((field << 3) | 2) + _varint(len(data)) + data


def _pb_str(field: int, s: str) -> bytes:
    return _pb_bytes(field, s.encode("utf-8"))


def build_store_json(pkg: str, apk_name: str, version_code: int, version_name: str, ext_lib: str, fingerprint: str, source_id: int, url_prefix: str) -> dict:
    icon_url = f"{url_prefix}/repo/mihon/icon/{pkg}.png"
    apk_url = f"{url_prefix}/repo/mihon/apk/{apk_name}"
    return {
        "name": "Komabox",
        "badgeLabel": "KMB",
        "signingKey": fingerprint,
        "contact": {"website": url_prefix, "discord": None},
        "iconUrl": icon_url,
        "extensionList": {
            "extensions": [{
                "name": "Komabox",
                "packageName": pkg,
                "resources": {"apkUrl": apk_url, "iconUrl": icon_url},
                "extensionLib": ext_lib,
                "versionCode": version_code,
                "versionName": version_name,
                "contentWarning": "SAFE",
                "sources": [{
                    "id": source_id,
                    "name": "Komabox",
                    "language": "all",
                    "homeUrl": url_prefix,
                    "mirrorUrls": [],
                    "message": None,
                }],
            }]
        },
        "extensionListUrl": None,
    }


def build_store_pb(pkg: str, apk_name: str, version_code: int, version_name: str, ext_lib: str, fingerprint: str, source_id: int, base_url: str) -> bytes:
    icon_url = f"{base_url}/repo/mihon/icon/{pkg}.png"
    apk_url = f"{base_url}/repo/mihon/apk/{apk_name}"
    pb_source = _pb_varint(1, source_id) + _pb_str(2, "Komabox") + _pb_str(3, "all") + _pb_str(4, base_url)
    pb_resources = _pb_str(1, apk_url) + _pb_str(2, icon_url)
    pb_extension = (
        _pb_str(1, "Komabox")
        + _pb_str(2, pkg)
        + _pb_bytes(3, pb_resources)
        + _pb_str(4, ext_lib)
        + _pb_varint(5, version_code)
        + _pb_str(6, version_name)
        + _pb_varint(7, 1)
        + _pb_bytes(8, pb_source)
    )
    pb_ext_list = _pb_bytes(1, pb_extension)
    pb_contact = _pb_str(1, base_url)
    return _pb_str(1, "Komabox") + _pb_str(2, "KMB") + _pb_str(3, fingerprint) + _pb_bytes(4, pb_contact) + _pb_str(5, icon_url) + _pb_bytes(101, pb_ext_list)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("pkg")
    parser.add_argument("apk_name")
    parser.add_argument("version_code", type=int)
    parser.add_argument("version_name")
    parser.add_argument("ext_lib")
    parser.add_argument("fingerprint")
    parser.add_argument("base_url")
    parser.add_argument("--out-dir", type=Path, default=Path("/out"))
    args = parser.parse_args()

    out_dir: Path = args.out_dir
    icon_dir = out_dir / "icon"
    icon_dir.mkdir(parents=True, exist_ok=True)
    source_id = compute_source_id("komabox", "all", 1)
    (icon_dir / f"{args.pkg}.png").write_bytes(render_icon_png())

    index_min = [{
        "name": "Komabox",
        "pkg": args.pkg,
        "apk": args.apk_name,
        "lang": "all",
        "code": args.version_code,
        "version": args.version_name,
        "nsfw": 0,
        "hasReadme": 0,
        "hasChangelog": 0,
        "sources": [{
            "name": "Komabox",
            "lang": "all",
            "id": str(source_id),
            "baseUrl": "__BASE_URL__",
            "versionId": 1,
        }],
    }]
    (out_dir / "index.min.json").write_text(json.dumps(index_min, separators=(",", ":")), encoding="utf-8")

    repo_json = {
        "meta": {
            "name": "Komabox",
            "shortName": "KMB",
            "website": "__BASE_URL__",
            "signingKeyFingerprint": args.fingerprint,
        }
    }
    (out_dir / "repo.json").write_text(json.dumps(repo_json, separators=(",", ":")), encoding="utf-8")
    (out_dir / "index.json").write_text(
        json.dumps(build_store_json(args.pkg, args.apk_name, args.version_code, args.version_name, args.ext_lib, args.fingerprint, source_id, "__BASE_URL__"), separators=(",", ":")),
        encoding="utf-8",
    )
    (out_dir / "index.pb").write_bytes(build_store_pb(args.pkg, args.apk_name, args.version_code, args.version_name, args.ext_lib, args.fingerprint, source_id, args.base_url))


if __name__ == "__main__":
    main()
