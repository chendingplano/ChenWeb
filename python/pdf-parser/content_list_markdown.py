"""Write a record's Markdown file from its stored MinerU content list.

Records parsed with MinerU 4 before 2026-11-25 kept only <stem>_content_list.json
and images/; MinerU's own Markdown was discarded. This rebuilds <stem>.md in the
record directory from that content list, without re-parsing the PDF. It follows
MinerU's Markdown conventions (headings, escaped block markers, HTML tables,
$$ equations, images linked into images/, headers/footers/page numbers left out),
but it can only use what the content list kept: heading anchors, nested list
depth, code blocks and table-of-contents structure are not stored there.

Standard library only and Python 3.8 compatible, so it runs on a server without
the parser's virtualenv.

Usage:
  python content_list_markdown.py RECORD_DIR [RECORD_DIR ...]
  python content_list_markdown.py --artifact-root ARTIFACT_DIR
  python content_list_markdown.py RECORD_DIR --output FILE   (compare without touching <stem>.md)
Add --dry-run to report what would be written. An existing <stem>.md is never replaced.
Exit code 0 on success, 1 when any record failed, 2 on a usage error.
"""

from __future__ import annotations

import argparse
import glob
import json
import logging
import os
import re
import sys
from typing import Any
from urllib.parse import quote

log = logging.getLogger("content_list_markdown")

CONTENT_LIST_SUFFIX = "_content_list.json"
# MinerU's DEFAULT Markdown mode leaves out these page-furniture blocks.
_PAGE_AUXILIARY_TYPES = {"header", "footer", "page_number", "aside_text"}
_BLOCK_PREFIX_RE = re.compile(r"^(?P<indent>[ \t]{0,3})(?P<marker>#{1,6}|[+-])(?=[ \t])")


def _escape_block_prefix(text: str) -> str:
    """Escape a leading heading or list marker so plain text stays plain (as MinerU does)."""
    match = _BLOCK_PREFIX_RE.match(text)
    if not match:
        return text
    start = match.start("marker")
    return text[:start] + "\\" + text[start:]


def _escape_marker_rule(text: str) -> str:
    """Escape a run of only '-' or '_' so it is not read as a horizontal rule."""
    if text and (set(text) == {"_"} or set(text) == {"-"}):
        return "\\" + text
    return text


def _image(path: Any) -> str:
    if not path:
        return ""
    return "![](" + quote(str(path), safe="/:#?&=%@+~,;!$'*-._") + ")"


def _join(parts: list[str]) -> str:
    return "\n\n".join(part.strip("\n") for part in parts if part and part.strip())


def _texts(values: Any) -> list[str]:
    return [_escape_marker_rule(str(value)) for value in (values or []) if str(value).strip()]


def _render_item(item: dict[str, Any]) -> str:
    kind = str(item.get("type", "text")).lower()
    if kind in _PAGE_AUXILIARY_TYPES:
        return ""
    if kind == "list":
        return "\n".join(_texts(item.get("list_items")))
    if kind == "equation":
        latex = str(item.get("text") or "").strip()
        return "$$\n" + latex + "\n$$" if latex else _image(item.get("img_path"))
    if kind == "table":
        body = str(item.get("table_body") or "").strip() or _image(item.get("img_path"))
        return _join(_texts(item.get("table_caption")) + [body] + _texts(item.get("table_footnote")))
    if kind == "image":
        return _join([_image(item.get("img_path"))] + _texts(item.get("image_caption"))
                     + _texts(item.get("image_footnote")))
    text = str(item.get("text") or "")
    level = item.get("text_level")
    if kind == "text" and level:
        return "#" * int(level) + " " + text
    return _escape_marker_rule(_escape_block_prefix(text))


def render_markdown(content_list: dict[str, Any]) -> str:
    """Render a page-wrapped content list ({"pages": [{"items": [...]}]}) as Markdown."""
    pages = content_list.get("pages") if isinstance(content_list, dict) else None
    if not isinstance(pages, list):
        raise ValueError("content list has no pages array")
    blocks = []
    for page in pages:
        for item in page.get("items", []):
            rendered = _render_item(item)
            if rendered.strip():
                blocks.append(rendered.strip("\n"))
    return "\n\n".join(blocks)


def record_dirs(artifact_root: str) -> list[str]:
    """Record directories under ARTIFACT_DIR (<root>/<id // 1000>/<id>)."""
    return sorted(path for path in glob.glob(os.path.join(artifact_root, "*", "*")) if os.path.isdir(path))


def _write_atomically(path: str, text: str) -> None:
    temp_path = path + ".tmp"
    with open(temp_path, "w", encoding="utf-8") as f:
        f.write(text)
    os.replace(temp_path, path)


def backfill(dirs: list[str], dry_run: bool = False, output: str = "") -> dict[str, int]:
    """Write <stem>.md for every content list in dirs that has none; returns counts."""
    counts = {"written": 0, "skipped_existing": 0, "no_content_list": 0, "failed": 0}
    for record_dir in dirs:
        content_lists = sorted(glob.glob(os.path.join(glob.escape(record_dir), "*" + CONTENT_LIST_SUFFIX)))
        if not content_lists:
            counts["no_content_list"] += 1
            continue
        for content_path in content_lists:
            stem = os.path.basename(content_path)[: -len(CONTENT_LIST_SUFFIX)]
            target = output or os.path.join(record_dir, stem + ".md")
            if not output and os.path.exists(target):
                counts["skipped_existing"] += 1
                continue
            try:
                with open(content_path, "r", encoding="utf-8") as f:
                    markdown = render_markdown(json.load(f))
                if not dry_run:
                    _write_atomically(target, markdown)
            except (OSError, ValueError, TypeError, AttributeError) as exc:
                counts["failed"] += 1
                log.error("(20261125-741) cannot build Markdown: content_list=%s error=%s", content_path, exc)
                continue
            counts["written"] += 1
            log.info("(20261125-742) %s %s (%d chars)", "would write" if dry_run else "wrote", target, len(markdown))
    return counts


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Write <stem>.md from a record's stored MinerU content list.")
    parser.add_argument("record_dirs", nargs="*", help="record directories (<artifact root>/<id // 1000>/<id>)")
    parser.add_argument("--artifact-root", help="process every record directory under this artifact root")
    parser.add_argument("--output", help="write the Markdown to this file instead (exactly one record directory)")
    parser.add_argument("--dry-run", action="store_true", help="report what would be written; write nothing")
    args = parser.parse_args(argv)
    if bool(args.artifact_root) == bool(args.record_dirs):
        parser.error("give record directories or --artifact-root, not both")
    if args.output and (args.artifact_root or len(args.record_dirs) != 1):
        parser.error("--output needs exactly one record directory")

    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
    dirs = record_dirs(args.artifact_root) if args.artifact_root else args.record_dirs
    counts = backfill(dirs, dry_run=args.dry_run, output=args.output or "")
    log.info("(20261125-743) done%s: records=%d %s", " (dry run)" if args.dry_run else "", len(dirs),
             " ".join(f"{key}={value}" for key, value in counts.items()))
    return 1 if counts["failed"] else 0


if __name__ == "__main__":
    sys.exit(main())
