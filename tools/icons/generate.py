#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
"""Generates DisplayLab's app icons (web/public) without third-party packages.

The icon is a five-step grey ramp on the UI's page grey. Run from the
repository root: python3 tools/icons/generate.py
"""
import pathlib
import struct
import zlib

BACKGROUND = 0x16
STEPS = [0x00, 0x40, 0x80, 0xBF, 0xFF]
OUT = pathlib.Path(__file__).resolve().parents[2] / "web" / "public"


def pixels(size: int) -> list[bytes]:
    margin = round(size * 0.18)
    inner = size - 2 * margin
    rows = []
    for y in range(size):
        row = bytearray()
        for x in range(size):
            v = BACKGROUND
            if margin <= x < size - margin and margin <= y < size - margin:
                v = STEPS[min(len(STEPS) - 1, (x - margin) * len(STEPS) // inner)]
            row += bytes((v, v, v))
        rows.append(bytes(row))
    return rows


def png(size: int) -> bytes:
    raw = b"".join(b"\x00" + r for r in pixels(size))

    def chunk(kind: bytes, data: bytes) -> bytes:
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data) & 0xFFFFFFFF)

    header = struct.pack(">IIBBBBB", size, size, 8, 2, 0, 0, 0)
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", header) + chunk(b"IDAT", zlib.compress(raw, 9)) + chunk(b"IEND", b"")


def svg() -> str:
    bars = "".join(
        f'<rect x="{18 + i * 12.8:.1f}" y="18" width="12.9" height="64" fill="#{v:02x}{v:02x}{v:02x}"/>' for i, v in enumerate(STEPS)
    )
    return f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><rect width="100" height="100" fill="#161616"/>{bars}</svg>\n'


def main() -> None:
    OUT.mkdir(parents=True, exist_ok=True)
    for name, size in (("apple-touch-icon.png", 180), ("icon-192.png", 192), ("icon-512.png", 512)):
        (OUT / name).write_bytes(png(size))
    (OUT / "icon.svg").write_text(svg())


if __name__ == "__main__":
    main()
