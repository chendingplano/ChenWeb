import pytest
import asyncio
import time
from unittest.mock import MagicMock, patch
from pathlib import Path
import os

from nats.js.errors import NotFoundError

import pdf_parser as pdf_parser_module
from pdf_parser import (
    get_backend,
    make_throttled_progress,
    PARSER_REGISTRY,
    should_skip_existing_parse,
    should_drop_stage_event,
    _repo_dirs,
    _process_record,
    _resolve_input_file,
    should_publish_parsed_event,
)


class TestParserRegistry:
    def test_opendata_registered(self):
        assert "opendata" in PARSER_REGISTRY

    def test_paddleocr_registered(self):
        assert "paddleocr" in PARSER_REGISTRY

    def test_docling_registered(self):
        assert "docling" in PARSER_REGISTRY

    def test_unknown_parser_raises(self):
        try:
            get_backend("nonexistent", {})
            assert False, "Should have raised"
        except ValueError as e:
            assert "nonexistent" in str(e)

    def test_get_backend_caches_instance(self):
        cache = {}
        with patch.dict(PARSER_REGISTRY, {"opendata": MagicMock}):
            b1 = get_backend("opendata", cache)
            b2 = get_backend("opendata", cache)
            assert b1 is b2


class TestConfig:
    def test_repo_dirs_use_data_home_dir_directly(self, monkeypatch):
        monkeypatch.setenv("DATA_HOME_DIR", "/Users/cding/Apps/SemOS")
        assert _repo_dirs() == ["/Users/cding/Apps/SemOS"]

    def test_processing_mode_controls_parsed_event(self):
        assert should_publish_parsed_event({}) is True
        assert should_publish_parsed_event({"processing_mode": "auto"}) is True
        assert should_publish_parsed_event({"processing_mode": "pdf_parsing"}) is False
        assert should_publish_parsed_event({"processing_mode": "upload_only"}) is True


class TestJetStreamStreamRecovery:
    def test_reuses_stream_already_owning_subject(self):
        class FakeJS:
            async def stream_info(self, name):
                raise NotFoundError()

            async def find_stream_name_by_subject(self, subject):
                assert subject == "kb.pdf.staged"
                return "pdf-stage-events"

            async def add_stream(self, **kwargs):
                raise AssertionError("must not create a duplicate stream")

        bus = pdf_parser_module.JetStreamBus()
        bus._js = FakeJS()

        asyncio.run(bus._ensure_stream("kb-pdf-staged-events", "kb.pdf.staged"))

    def test_creates_stream_when_subject_is_not_owned(self):
        calls = []

        class FakeJS:
            async def stream_info(self, name):
                raise NotFoundError()

            async def find_stream_name_by_subject(self, subject):
                raise NotFoundError()

            async def add_stream(self, **kwargs):
                calls.append(kwargs)

        bus = pdf_parser_module.JetStreamBus()
        bus._js = FakeJS()

        asyncio.run(bus._ensure_stream("new-stream", "kb.pdf.new"))

        assert calls == [{"name": "new-stream", "subjects": ["kb.pdf.new"]}]

    def test_propagates_non_not_found_stream_error(self):
        class FakeJS:
            async def stream_info(self, name):
                raise RuntimeError("authorization failed")

            async def find_stream_name_by_subject(self, subject):
                raise AssertionError("must not search after an unrelated error")

            async def add_stream(self, **kwargs):
                raise AssertionError("must not create after an unrelated error")

        bus = pdf_parser_module.JetStreamBus()
        bus._js = FakeJS()

        try:
            asyncio.run(bus._ensure_stream("stream", "subject"))
            assert False, "expected the NATS error to propagate"
        except RuntimeError as exc:
            assert str(exc) == "authorization failed"


class TestThrottledProgress:
    def test_first_call_always_fires(self):
        db_calls = []

        def db_update(ms_used, pct, total_pages):
            db_calls.append((ms_used, pct))

        throttled = make_throttled_progress(db_update, min_interval=3.0)
        throttled(1, 10)
        assert len(db_calls) == 1

    def test_suppresses_rapid_calls(self):
        db_calls = []

        def db_update(ms_used, pct, total_pages):
            db_calls.append(pct)

        throttled = make_throttled_progress(db_update, min_interval=3.0)
        throttled(1, 10)  # fires (first call)
        throttled(2, 10)  # suppressed (< 3s)
        throttled(3, 10)  # suppressed (< 3s)
        assert len(db_calls) == 1

    def test_fires_after_interval(self):
        db_calls = []

        def db_update(ms_used, pct, total_pages):
            db_calls.append(pct)

        throttled = make_throttled_progress(db_update, min_interval=0.0)
        throttled(1, 10)
        throttled(2, 10)
        assert len(db_calls) == 2


class TestJetStreamErrorHandling:
    def test_drop_invalid_record_id_event(self):
        assert should_drop_stage_event(ValueError("missing/invalid record_id"))

    def test_drop_missing_db_record_event(self):
        err = ValueError("kb.inputs record not found id=25")
        assert not should_drop_stage_event(err, attempts=0)
        assert should_drop_stage_event(err, attempts=3)

    def test_retry_other_errors(self):
        assert not should_drop_stage_event(RuntimeError("postgres temporarily unavailable"))


class TestRestartForceHandling:
    def test_force_does_not_skip_successfully_parsed_record(self):
        raw = '[{"operation":"parsed","proc_status":"success"}]'

        assert should_skip_existing_parse(raw, force=True) is False

    def test_non_force_skips_successfully_parsed_record(self):
        raw = '[{"operation":"parsed","proc_status":"success"}]'

        assert should_skip_existing_parse(raw, force=False) is True

    def test_force_retries_interrupted_active_parse_after_lease_acquired(self):
        raw = '[{"operation":"parsed","proc_status":"active"}]'

        assert should_skip_existing_parse(raw, force=True) is False

    def test_redelivery_retries_interrupted_active_parse_after_lease_acquired(self):
        raw = '[{"operation":"parsed","proc_status":"active"}]'

        assert should_skip_existing_parse(raw, force=False) is False


class TestRepoFileProcessing:
    def test_resolve_input_file_supports_relative_repo_file_name(self, tmp_path):
        repo_root = tmp_path / "SemOS"
        repo_pdf = repo_root / "Artifacts" / "0" / "76" / "stdGk_517071.pdf"
        repo_pdf.parent.mkdir(parents=True)
        repo_pdf.write_bytes(b"%PDF-1.4\n")

        source_path, from_staging = _resolve_input_file(
            {
                "id": 76,
                "name": "stdGk_517071.pdf",
                "file_name": "Artifacts/0/76/stdGk_517071.pdf",
                "result_filename": "",
            },
            staging_dir=str(tmp_path / "staging"),
            repo_dirs=[str(repo_root)],
        )

        assert source_path == str(repo_pdf)
        assert from_staging is False

    def test_resolve_input_file_treats_existing_file_name_as_repo_file(self, tmp_path):
        repo_pdf = tmp_path / "SemOS" / "Artifacts" / "0" / "76" / "stdGk_517071.pdf"
        repo_pdf.parent.mkdir(parents=True)
        repo_pdf.write_bytes(b"%PDF-1.4\n")

        source_path, from_staging = _resolve_input_file(
            {
                "id": 76,
                "name": "stdGk_517071.pdf",
                "file_name": str(repo_pdf),
                "result_filename": "",
            },
            staging_dir=str(tmp_path / "staging"),
            repo_dirs=[str(tmp_path / "SemOS")],
        )

        assert source_path == str(repo_pdf)
        assert from_staging is False

    def test_resolve_input_file_restores_from_backup_and_creates_working_dir(self, tmp_path):
        repo_root = tmp_path / "SemOS"
        backup_dir = tmp_path / "Backup"
        backup_dir.mkdir()
        (backup_dir / "GB_43150_2023.pdf").write_bytes(b"%PDF-1.4\n")

        source_path, from_staging = _resolve_input_file(
            {
                "id": 637,
                "name": "",
                "file_name": "Artifacts/0/637/GB_43150_2023.pdf",
                "result_filename": "Artifacts/0/637/GB_43150_2023_mineru.json",
                "backup_filename": "Backup/GB_43150_2023.pdf",
            },
            staging_dir=str(tmp_path / "staging"),
            repo_dirs=[str(repo_root)],
            backup_dir=str(backup_dir),
        )

        expected = repo_root / "Artifacts" / "0" / "637" / "GB_43150_2023.pdf"
        assert source_path == str(expected)
        assert expected.read_bytes() == b"%PDF-1.4\n"
        assert from_staging is False

    def test_resolve_input_file_falls_back_to_backup_dir_by_name(self, tmp_path):
        repo_root = tmp_path / "SemOS"
        (repo_root / "Artifacts" / "0" / "637").mkdir(parents=True)
        backup_dir = tmp_path / "Backup"
        backup_dir.mkdir()
        (backup_dir / "GB_43150_2023.pdf").write_bytes(b"%PDF-1.4\n")

        source_path, _ = _resolve_input_file(
            {
                "id": 637,
                "name": "",
                "file_name": "Artifacts/0/637/GB_43150_2023.pdf",
                "result_filename": "",
                "backup_filename": "",
            },
            staging_dir=str(tmp_path / "staging"),
            repo_dirs=[str(repo_root)],
            backup_dir=str(backup_dir),
        )

        assert source_path == str(repo_root / "Artifacts" / "0" / "637" / "GB_43150_2023.pdf")

    def test_resolve_input_file_reports_missing_backup(self, tmp_path):
        backup_dir = tmp_path / "Backup"
        backup_dir.mkdir()

        with pytest.raises(ValueError, match="no backup found"):
            _resolve_input_file(
                {
                    "id": 637,
                    "name": "",
                    "file_name": "Artifacts/0/637/GB_43150_2023.pdf",
                    "result_filename": "",
                    "backup_filename": "Backup/GB_43150_2023.pdf",
                },
                staging_dir=str(tmp_path / "staging"),
                repo_dirs=[str(tmp_path / "SemOS")],
                backup_dir=str(backup_dir),
            )

    def test_process_record_outputs_next_to_repo_pdf_without_moving_it(self, tmp_path, monkeypatch):
        repo_pdf = tmp_path / "SemOS" / "Artifacts" / "0" / "76" / "stdGk_517071.pdf"
        repo_pdf.parent.mkdir(parents=True)
        repo_pdf.write_bytes(b"%PDF-1.4\n")

        calls = {}

        class FakeBackend:
            def init(self):
                pass

            def parse(self, pdf_path, output_dir, on_progress):
                calls["pdf_path"] = pdf_path
                calls["output_dir"] = output_dir
                on_progress(1, 1)
                return {"total_pages": 1, "pages": [{"text": "ok"}], "engine": "opendata"}

        monkeypatch.setitem(pdf_parser_module.PARSER_REGISTRY, "opendata", FakeBackend)
        monkeypatch.setattr(pdf_parser_module, "find_duplicate_processed_record", lambda *args: None)
        monkeypatch.setattr(pdf_parser_module, "record_parse_active", lambda *args: args[2])
        monkeypatch.setattr(pdf_parser_module, "record_parsed_success", lambda *args: args[2])
        monkeypatch.setattr(
            pdf_parser_module,
            "copy_file",
            lambda *args: (_ for _ in ()).throw(AssertionError("repo file should not be copied")),
        )
        monkeypatch.setattr(os, "remove", lambda *args: (_ for _ in ()).throw(AssertionError("repo file should not be removed")))
        monkeypatch.setenv("DATA_HOME_DIR", str(tmp_path / "SemOS"))

        result = _process_record(
            conn=object(),
            rec={
                "id": 76,
                "name": "stdGk_517071.pdf",
                "file_name": str(repo_pdf),
                "backup_filename": "",
                "result_filename": "",
                "parser_name": "opendata",
                "status": "[]",
                "md5": "known-md5",
            },
            backend_cache={},
            repo_dirs=[str(tmp_path / "SemOS")],
            backup_dir=str(tmp_path / "backup"),
            staging_dir=str(tmp_path / "staging"),
            default_parser="opendata",
        )

        assert calls["pdf_path"] == str(repo_pdf)
        assert calls["output_dir"] == str(repo_pdf.parent)
        assert repo_pdf.exists()
        assert result["status"] == "success"
        assert result["result_filename"] == str(Path("Artifacts") / "0" / "76" / "stdGk_517071_opendata.json")

    def test_force_process_record_bypasses_duplicate_shortcut(self, tmp_path, monkeypatch):
        repo_pdf = tmp_path / "SemOS" / "Artifacts" / "0" / "76" / "stdGk_517071.pdf"
        repo_pdf.parent.mkdir(parents=True)
        repo_pdf.write_bytes(b"%PDF-1.4\n")

        calls = {"parse": 0}

        class FakeBackend:
            def init(self):
                pass

            def parse(self, pdf_path, output_dir, on_progress):
                calls["parse"] += 1
                on_progress(1, 1)
                return {"total_pages": 1, "pages": [{"text": "ok"}], "engine": "opendata"}

        monkeypatch.setitem(pdf_parser_module.PARSER_REGISTRY, "opendata", FakeBackend)
        monkeypatch.setattr(
            pdf_parser_module,
            "find_duplicate_processed_record",
            lambda *args: (_ for _ in ()).throw(AssertionError("force should bypass duplicate lookup")),
        )
        monkeypatch.setattr(pdf_parser_module, "record_parse_active", lambda *args: args[2])
        monkeypatch.setattr(pdf_parser_module, "record_parsed_success", lambda *args: args[2])
        monkeypatch.setenv("DATA_HOME_DIR", str(tmp_path / "SemOS"))

        result = _process_record(
            conn=object(),
            rec={
                "id": 76,
                "name": "stdGk_517071.pdf",
                "file_name": str(repo_pdf),
                "backup_filename": "",
                "result_filename": "",
                "parser_name": "opendata",
                "status": '[{"operation":"parsed","proc_status":"success"}]',
                "md5": "known-md5",
            },
            backend_cache={},
            repo_dirs=[str(tmp_path / "SemOS")],
            backup_dir=str(tmp_path / "backup"),
            staging_dir=str(tmp_path / "staging"),
            default_parser="opendata",
            force=True,
        )

        assert calls["parse"] == 1
        assert result["status"] == "success"

    @pytest.mark.parametrize("geometry_failure", [False, True])
    def test_process_record_persists_relative_paths(self, tmp_path, monkeypatch, geometry_failure):
        repo_root = tmp_path / "SemOS"
        repo_pdf = repo_root / "Artifacts" / "0" / "76" / "stdGk_517071.pdf"
        repo_pdf.parent.mkdir(parents=True)
        repo_pdf.write_bytes(b"%PDF-1.4\n")

        persisted = {}

        class FakeBackend:
            def init(self):
                pass

            def parse(self, pdf_path, output_dir, on_progress):
                on_progress(1, 1)
                return {"total_pages": 1, "pages": [{"text": "ok"}], "engine": "opendata"}

        def fake_record_parsed_success(conn, rec_id, raw_status, start_time, ms_used, result_filename, file_name, backup_filename, parser_name, num_pages):
            persisted["result_filename"] = result_filename
            persisted["file_name"] = file_name
            persisted["backup_filename"] = backup_filename
            return raw_status

        monkeypatch.setitem(pdf_parser_module.PARSER_REGISTRY, "opendata", FakeBackend)
        monkeypatch.setattr(pdf_parser_module, "find_duplicate_processed_record", lambda *args: None)
        monkeypatch.setattr(pdf_parser_module, "record_parse_active", lambda *args: args[2])
        monkeypatch.setattr(pdf_parser_module, "record_parsed_success", fake_record_parsed_success)

        geometry_calls = []
        def fake_geometry(path):
            geometry_calls.append(path)
            if geometry_failure:
                raise RuntimeError('geometry unavailable')
        monkeypatch.setattr(pdf_parser_module, "write_table_geometry", fake_geometry)

        old_home = os.environ.get("DATA_HOME_DIR")
        os.environ["DATA_HOME_DIR"] = str(repo_root)
        try:
            result = _process_record(
                conn=object(),
                rec={
                    "id": 76,
                    "name": "stdGk_517071.pdf",
                    "file_name": "Artifacts/0/76/stdGk_517071.pdf",
                    "backup_filename": "",
                    "result_filename": "",
                    "parser_name": "opendata",
                    "status": "[]",
                    "md5": "known-md5",
                },
                backend_cache={},
                repo_dirs=[str(repo_root)],
                backup_dir=str(tmp_path / "backup"),
                staging_dir=str(tmp_path / "staging"),
                default_parser="opendata",
            )
        finally:
            if old_home is None:
                os.environ.pop("DATA_HOME_DIR", None)
            else:
                os.environ["DATA_HOME_DIR"] = old_home

        assert result["status"] == "success"
        assert geometry_calls == [str(repo_pdf)]
        assert persisted["file_name"] == "Artifacts/0/76/stdGk_517071.pdf"
        assert persisted["result_filename"] == "Artifacts/0/76/stdGk_517071_opendata.json"
        assert persisted["backup_filename"] == ""
        assert result["result_filename"] == "Artifacts/0/76/stdGk_517071_opendata.json"

    def test_process_record_persists_relative_backup_path(self, tmp_path, monkeypatch):
        repo_root = tmp_path / "SemOS"
        backup_root = tmp_path / "Backup"
        staging_root = tmp_path / "staging"
        source_pdf = staging_root / "std_20039.pdf"
        source_pdf.parent.mkdir(parents=True)
        source_pdf.write_bytes(b"%PDF-1.4\n")

        persisted = {}

        class FakeBackend:
            def init(self):
                pass

            def parse(self, pdf_path, output_dir, on_progress):
                on_progress(1, 1)
                return {"total_pages": 1, "pages": [{"text": "ok"}], "engine": "opendata"}

        def fake_record_parsed_success(conn, rec_id, raw_status, start_time, ms_used, result_filename, file_name, backup_filename, parser_name, num_pages):
            persisted["result_filename"] = result_filename
            persisted["file_name"] = file_name
            persisted["backup_filename"] = backup_filename
            return raw_status

        monkeypatch.setitem(pdf_parser_module.PARSER_REGISTRY, "opendata", FakeBackend)
        monkeypatch.setattr(pdf_parser_module, "find_duplicate_processed_record", lambda *args: None)
        monkeypatch.setattr(pdf_parser_module, "record_parse_active", lambda *args: args[2])
        monkeypatch.setattr(pdf_parser_module, "record_parsed_success", fake_record_parsed_success)
        monkeypatch.setenv("DATA_HOME_DIR", str(repo_root))
        monkeypatch.setenv("DATA_BACKUP_DIR", str(backup_root))

        _process_record(
            conn=object(),
            rec={
                "id": 87,
                "name": "std_20039.pdf",
                "file_name": str(source_pdf),
                "backup_filename": "",
                "result_filename": "",
                "parser_name": "opendata",
                "status": "[]",
                "md5": "known-md5",
            },
            backend_cache={},
            repo_dirs=[str(repo_root)],
            backup_dir=str(backup_root),
            staging_dir=str(staging_root),
            default_parser="opendata",
        )

        assert persisted["file_name"] == "Artifacts/0/87/std_20039.pdf"
        assert persisted["result_filename"] == "Artifacts/0/87/std_20039_opendata.json"
        assert persisted["backup_filename"] == "Backup/std_20039.pdf"


# Latin 'a'..'z' as the observed font maps them into the CJK passthrough block,
# i.e. ASCII offset into U+72AA.. — enough to build garbled words for tests.
def _cjk_passthrough(ascii_text: str) -> str:
    return "".join(chr(0x72AA + (ord(c) - ord("a"))) for c in ascii_text)


class TestFontGarbleGuard:
    def test_detects_run_of_passthrough_chars(self):
        from pdf_parser import _looks_font_garbled

        garble = _cjk_passthrough("intendedapplication")
        result = {"pages": [{"items": [{"text": f"预期应用 {garble}"}]}]}
        assert _looks_font_garbled(result, 4) is True

    def test_clean_chinese_english_not_flagged(self):
        from pdf_parser import _looks_font_garbled

        result = {"pages": [{"items": [{"text": "预期应用 intended application"}]}]}
        assert _looks_font_garbled(result, 4) is False

    def test_isolated_legit_cjk_in_block_not_flagged(self):
        from pdf_parser import _looks_font_garbled

        # 状 (U+72B6) is a real character inside the block; isolated, it must not trip.
        result = {"pages": [{"items": [{"text": "根据传热介质状态是否可变"}]}]}
        assert _looks_font_garbled(result, 4) is False

    def test_min_run_threshold_respected(self):
        from pdf_parser import _looks_font_garbled

        # A 3-char run should not trip when min_run=4.
        three = _cjk_passthrough("abc")
        result = {"pages": [{"items": [{"text": f"测试{three}尾巴"}]}]}
        assert _looks_font_garbled(result, 4) is False

    def test_mineru_is_ocr_predicate(self):
        from pdf_parser import _mineru_is_ocr

        class _B:
            _backend = "pipeline"
            _extra_args = ["-m", "ocr", "-l", "ch"]

        class _Hybrid:
            _backend = ""
            _extra_args = []

        assert _mineru_is_ocr(_B()) is True
        assert _mineru_is_ocr(_Hybrid()) is False

    def test_publish_ocr_artifacts_replaces_markdown(self, tmp_path):
        from pdf_parser import _publish_ocr_artifacts

        record_dir = tmp_path / "record"
        retry_dir = record_dir / ".mineru-ocr-x"
        (retry_dir / "images").mkdir(parents=True)
        (record_dir / "doc.md").write_text("first parse", encoding="utf-8")
        (retry_dir / "doc_content_list.json").write_text("{}", encoding="utf-8")
        (retry_dir / "doc.md").write_text("ocr parse", encoding="utf-8")
        ocr_result = {
            "content_list_path": str(retry_dir / "doc_content_list.json"),
            "images_dir": str(retry_dir / "images"),
            "markdown_path": str(retry_dir / "doc.md"),
        }

        _publish_ocr_artifacts(ocr_result, str(retry_dir), str(record_dir))

        assert (record_dir / "doc.md").read_text(encoding="utf-8") == "ocr parse"
        assert ocr_result["markdown_path"] == str(record_dir / "doc.md")

@pytest.mark.parametrize("stage_request,subject,operations", [
    ({"operation": [], "convert": True}, "kb.pdf.parsed", []),
    ({"operation": ["extract_provisions"], "convert": True}, "kb.pdf.parsed", ["extract_provisions"]),
    ({"operation": [], "convert": False}, None, None),
    ({"operation": ["extract_provisions"], "convert": False}, "kb.pdf.start-doc-processing", ["extract_provisions"]),
    ({}, "kb.pdf.parsed", None),
])
def test_manual_parse_forwards_selected_stages(stage_request, subject, operations):
    import json
    published = []

    class FakeJS:
        async def publish(self, topic, data):
            published.append((topic, json.loads(data)))

    bus = pdf_parser_module.JetStreamBus()
    bus._js = FakeJS()
    asyncio.run(bus.publish_parsed({"record_id": 42, "status": "success"}, stage_request))
    if subject is None:
        assert published == []
    else:
        assert published[0][0] == subject
        assert published[0][1].get("operation") == operations


class _FakePgCursor:
    def __init__(self, conn):
        self.conn = conn

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        return False

    def execute(self, sql, params=None):
        import psycopg2
        self.sql = sql

        if self.conn.closed:
            raise psycopg2.InterfaceError("connection already closed")
        if self.conn.dead and "paused_work" not in sql:
            # psycopg2 marks the connection closed after this error.
            self.conn.closed = 2
            raise psycopg2.OperationalError("server closed the connection unexpectedly")

    def fetchone(self):
        if "SELECT paused" in self.sql:
            return (False,)
        if "SELECT id, subject, payload" in self.sql:
            return None
        return (True,)


class _FakePgConn:
    def __init__(self, dead=False):
        self.dead = dead
        self.closed = 0

    def cursor(self):
        return _FakePgCursor(self)

    def commit(self):
        self._check_open()

    def rollback(self):
        self._check_open()

    def close(self):
        self.closed = 1

    def _check_open(self):
        import psycopg2

        if self.closed:
            raise psycopg2.InterfaceError("connection already closed")


class _FakeStageMsg:
    def __init__(self, record_id, stream_seq):
        import json
        from types import SimpleNamespace

        self.data = json.dumps({"record_id": record_id, "type": "pdf", "status": "success"}).encode("utf-8")
        self.metadata = SimpleNamespace(stream="test-stream", sequence=SimpleNamespace(stream=stream_seq))
        self.subject = "kb.pdf.staged"
        self.outcome = None

    async def ack(self):
        self.outcome = ("ack", None)

    async def nak(self, delay=None):
        self.outcome = ("nak", delay)


def _run_stage_event(monkeypatch, tmp_path, *, conns, process_record, max_deliveries=10,
                     stage_request=None, publish_parsed=None, record=None):
    """Run the JetStream worker on one stage event that JetStream redelivers
    after every nak, until it is acked or max_deliveries is reached.

    Returns (deliveries, connections handed out by pg_connect)."""
    handed_out = []

    def fake_pg_connect(dsn):
        conn = conns.pop(0)
        handed_out.append(conn)
        return conn

    deliveries = []

    class FakeSub:
        async def fetch(self, n, timeout):
            acked = deliveries and deliveries[-1].outcome[0] == "ack"
            if acked or len(deliveries) >= max_deliveries:
                raise asyncio.CancelledError()
            msg = _FakeStageMsg(826, stream_seq=578)
            if stage_request is not None:
                import json
                msg.data = json.dumps(stage_request).encode("utf-8")
            deliveries.append(msg)
            return [msg]

    class FakeJS:
        async def pull_subscribe(self, subject, durable):
            return FakeSub()

    class FakeBus:
        def __init__(self):
            self._js = FakeJS()
            self._nc = None

        async def connect(self):
            pass

        async def close(self):
            pass

        async def publish_parsed(self, result, request):
            if publish_parsed is not None:
                await publish_parsed(result, request)

    monkeypatch.setenv("DATA_HOME_DIR", str(tmp_path / "repo"))
    monkeypatch.setenv("PDF_BACKUP_DIR", str(tmp_path / "backup"))
    monkeypatch.setattr(pdf_parser_module, "get_backend", lambda name, cache: None)
    monkeypatch.setattr(pdf_parser_module, "pg_connect", fake_pg_connect)
    monkeypatch.setattr(pdf_parser_module, "JetStreamBus", FakeBus)
    monkeypatch.setattr(
        pdf_parser_module,
        "fetch_record_by_id",
        lambda conn, rec_id: record or {"id": rec_id, "doc_origin": "local", "sync_marked": False, "status": "[]"},
    )
    monkeypatch.setattr(pdf_parser_module, "_process_record", process_record)
    monkeypatch.setattr(pdf_parser_module, "should_publish_parsed_event", lambda rec: False)

    asyncio.run(pdf_parser_module.run_jetstream())
    return deliveries, handed_out


class TestJetStreamStageEventFailures:
    def test_redelivered_event_reconnects_after_server_closed_connection(self, monkeypatch, tmp_path):
        processed_with = []

        def process_record(conn, rec, *args, **kwargs):
            processed_with.append(conn)
            return {"record_id": rec["id"], "status": "success"}

        # The startup connection was killed by a Postgres restart; the next one works.
        deliveries, handed_out = _run_stage_event(
            monkeypatch, tmp_path,
            conns=[_FakePgConn(dead=True), _FakePgConn()],
            process_record=process_record,
        )

        assert [d.outcome for d in deliveries] == [("nak", 10), ("ack", None)]
        # The redelivery opens a new connection and parses with it.
        assert len(handed_out) == 2
        assert processed_with == [handed_out[1]]

    def test_event_is_resent_three_times_then_record_marked_failed(self, monkeypatch, tmp_path):
        failures = []

        def process_record(conn, rec, *args, **kwargs):
            raise RuntimeError("parser crashed")

        monkeypatch.setattr(
            pdf_parser_module, "record_parsed_failure",
            lambda conn, rec_id, raw_status, start_time, ms_used, error, parser_name:
                failures.append((rec_id, error)),
        )

        deliveries, _ = _run_stage_event(
            monkeypatch, tmp_path, conns=[_FakePgConn()], process_record=process_record,
        )

        assert [d.outcome for d in deliveries] == [
            ("nak", 10), ("nak", 10), ("nak", 10), ("ack", None),
        ]
        assert len(failures) == 1
        rec_id, error = failures[0]
        assert rec_id == 826
        assert "parser crashed" in error

    def test_event_is_resent_when_failure_cannot_be_recorded(self, monkeypatch, tmp_path):
        import psycopg2

        def process_record(conn, rec, *args, **kwargs):
            raise RuntimeError("parser crashed")

        def record_parsed_failure(*args, **kwargs):
            raise psycopg2.OperationalError("database is starting up")

        monkeypatch.setattr(pdf_parser_module, "record_parsed_failure", record_parsed_failure)

        deliveries, _ = _run_stage_event(
            monkeypatch, tmp_path, conns=[_FakePgConn()], process_record=process_record,
            max_deliveries=5,
        )

        # The fourth failure cannot be recorded, so the event stays queued.
        assert [d.outcome for d in deliveries] == [("nak", 10)] * 5

def test_manual_parse_preserves_unfinished_scope():
    import json
    published = []
    class FakeJS:
        async def publish(self, topic, data):
            published.append(json.loads(data))
    bus = pdf_parser_module.JetStreamBus()
    bus._js = FakeJS()
    asyncio.run(bus.publish_parsed({'record_id': 856, 'status': 'success'}, {'operation': ['extract_metrics'], 'convert': True, 'run_scope': 'unfinished', 'start_reason': 'manual_run'}))
    assert published[0]['run_scope'] == 'unfinished'
    assert published[0]['start_reason'] == 'manual_run'
