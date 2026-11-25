import json

import content_list_markdown as clm


def _content(*items, more_pages=()):
    pages = [{"page_number": 1, "items": list(items)}]
    for index, page_items in enumerate(more_pages, start=2):
        pages.append({"page_number": index, "items": list(page_items)})
    return {"pages": pages}


class TestRender:
    def test_titles_paragraphs_and_page_furniture(self):
        content = _content(
            {"type": "header", "text": "ICS 17.040.30"},
            {"type": "text", "text": "Design of gauges", "text_level": 1},
            {"type": "text", "text": "Scope", "text_level": "2"},
            {"type": "text", "text": "This standard applies."},
            {"type": "page_number", "text": "1"},
            more_pages=[[{"type": "footer", "text": "foot"}, {"type": "text", "text": "Next page."}]],
        )
        assert clm.render_markdown(content) == (
            "# Design of gauges\n\n## Scope\n\nThis standard applies.\n\nNext page."
        )

    def test_text_escapes_markdown_block_markers_like_mineru(self):
        content = _content(
            {"type": "text", "text": "- not a list"},
            {"type": "text", "text": "# not a heading"},
            {"type": "text", "text": "-----"},
        )
        assert clm.render_markdown(content) == "\\- not a list\n\n\\# not a heading\n\n\\-----"

    def test_list_items_one_per_line(self):
        content = _content({"type": "list", "list_items": ["a) first;", "b) second.", ""]})
        assert clm.render_markdown(content) == "a) first;\nb) second."

    def test_equation_uses_display_delimiters_or_falls_back_to_image(self):
        content = _content(
            {"type": "equation", "text": "E = mc^2", "img_path": "images/e1.jpg"},
            {"type": "equation", "img_path": "images/e2.jpg"},
        )
        assert clm.render_markdown(content) == "$$\nE = mc^2\n$$\n\n![](images/e2.jpg)"

    def test_table_caption_body_footnote_and_image_fallback(self):
        content = _content(
            {"type": "table", "table_caption": ["Table 1 Limits"], "table_body": "<table><tr><td>1</td></tr></table>",
             "table_footnote": ["Note: mm"], "img_path": "images/t1.jpg"},
            {"type": "table", "table_caption": [], "table_footnote": [], "img_path": "images/t2.jpg"},
        )
        assert clm.render_markdown(content) == (
            "Table 1 Limits\n\n<table><tr><td>1</td></tr></table>\n\nNote: mm\n\n![](images/t2.jpg)"
        )

    def test_image_with_caption_and_quoted_path(self):
        content = _content(
            {"type": "image", "img_path": "images/fig 1.jpg", "image_caption": ["Figure 1"], "image_footnote": []},
        )
        assert clm.render_markdown(content) == "![](images/fig%201.jpg)\n\nFigure 1"


class TestBackfill:
    def _record(self, root, record_id, stem="doc", markdown=None):
        record = root / "0" / str(record_id)
        record.mkdir(parents=True)
        (record / f"{stem}_content_list.json").write_text(
            json.dumps(_content({"type": "text", "text": f"record {record_id}"})), encoding="utf-8")
        if markdown is not None:
            (record / f"{stem}.md").write_text(markdown, encoding="utf-8")
        return record

    def test_writes_missing_markdown_and_keeps_existing(self, tmp_path):
        missing = self._record(tmp_path, 1)
        present = self._record(tmp_path, 2, markdown="from MinerU")
        empty = tmp_path / "0" / "3"
        empty.mkdir()

        counts = clm.backfill(clm.record_dirs(str(tmp_path)))

        assert (missing / "doc.md").read_text(encoding="utf-8") == "record 1"
        assert (present / "doc.md").read_text(encoding="utf-8") == "from MinerU"
        assert counts == {"written": 1, "skipped_existing": 1, "no_content_list": 1, "failed": 0}

    def test_dry_run_writes_nothing(self, tmp_path):
        record = self._record(tmp_path, 1)
        counts = clm.backfill([str(record)], dry_run=True)
        assert not (record / "doc.md").exists()
        assert counts["written"] == 1

    def test_output_writes_elsewhere_even_when_markdown_exists(self, tmp_path):
        record = self._record(tmp_path, 1, markdown="from MinerU")
        output = tmp_path / "compare.md"
        counts = clm.backfill([str(record)], output=str(output))
        assert output.read_text(encoding="utf-8") == "record 1"
        assert (record / "doc.md").read_text(encoding="utf-8") == "from MinerU"
        assert counts["written"] == 1

    def test_unreadable_content_list_is_counted_as_failed(self, tmp_path):
        record = tmp_path / "0" / "1"
        record.mkdir(parents=True)
        (record / "doc_content_list.json").write_text("{not json", encoding="utf-8")
        counts = clm.backfill([str(record)])
        assert counts["failed"] == 1 and not (record / "doc.md").exists()

    def test_main_exit_codes(self, tmp_path):
        self._record(tmp_path, 1)
        assert clm.main(["--artifact-root", str(tmp_path)]) == 0
        bad = tmp_path / "0" / "2"
        bad.mkdir()
        (bad / "doc_content_list.json").write_text("[]", encoding="utf-8")
        assert clm.main(["--artifact-root", str(tmp_path)]) == 1
