import asyncio
import json
from copy import deepcopy
from unittest.mock import patch

import pdf_parser as parser
from shared import record_parsed_success


class CrawlConnection:
    def __init__(self):
        self.current_fetch_id = 100
        self.fetches = {100: {"key": "execution-a", "result": None}, 101: {"key": "execution-b", "result": None}}
        self.pending = []
        self.inputs = {}
        self.closed = 0
        self.dead = False

    def cursor(self):
        return CrawlCursor(self)

    def commit(self):
        for callback in self.pending:
            callback()
        self.pending = []

    def rollback(self):
        self.pending = []

    def close(self):
        self.closed = 1


class CrawlCursor:
    def __init__(self, conn):
        self.conn = conn
        self.row = None
        self.rowcount = 1

    def __enter__(self):
        return self

    def __exit__(self, *args):
        return False

    def execute(self, sql, params=None):
        if "SELECT f.provenance" in sql:
            fetch = self.conn.fetches.get(params[0])
            self.row = (deepcopy(fetch["result"]), fetch["key"], self.conn.current_fetch_id) if fetch else None
        elif "UPDATE kb.crawl_fetches" in sql:
            snapshot = json.loads(params[0])
            fetch_id = params[1]
            self.conn.pending.append(lambda: self.conn.fetches[fetch_id].update(result=snapshot))
        elif "UPDATE kb.inputs" in sql and "result_filename" in sql:
            self.conn.pending.append(lambda: self.conn.inputs.update(status=params[0], result_filename=params[1]))
        elif "SELECT paused" in sql:
            self.row = (False,)
        elif "SELECT id, subject, payload" in sql:
            self.row = None
        else:
            self.row = (True,)

    def fetchone(self):
        return self.row


def request(fetch_id=100):
    return {"record_id": 42, "crawl_fetch_id": fetch_id, "llm_execution_key": "execution-a" if fetch_id == 100 else "execution-b", "force": True, "run_scope": "force", "user_id": "alice"}


def test_same_fetch_replays_completed_parse_and_new_fetch_still_parses(monkeypatch):
    conn = CrawlConnection()
    calls = []

    def process(conn, rec, *args, **kwargs):
        event = kwargs["crawl_request"]
        calls.append(event["crawl_fetch_id"])
        record_parsed_success(conn, 42, "[]", "20261207 12:00:00", 5, "page_opendata.json", "page.pdf", "backup.pdf", "opendata", 1, crawl_request=event)
        return {"record_id": 42, "type": "pdf", "status": "success", "file_format": "json", "result_filename": "page_opendata.json", "error": ""}

    monkeypatch.setattr(parser, "_process_record", process)
    rec = {"id": 42, "doc_origin": "web", "status": "[]"}
    first = parser.process_crawl_stage_request(conn, rec, request(), {}, [], "", "", "opendata")
    replay = parser.process_crawl_stage_request(conn, rec, request(), {}, [], "", "", "opendata")
    assert replay == first
    assert calls == [100]
    conn.current_fetch_id = 101
    parser.process_crawl_stage_request(conn, rec, request(101), {}, [], "", "", "opendata")
    assert calls == [100, 101]


def test_parse_success_and_crawl_snapshot_commit_together():
    conn = CrawlConnection()
    with patch.object(conn, "commit", side_effect=RuntimeError("commit interrupted")):
        try:
            record_parsed_success(conn, 42, "[]", "20261207 12:00:00", 5, "page.json", "page.pdf", "backup.pdf", "opendata", 1, crawl_request=request())
        except RuntimeError:
            conn.rollback()
        else:
            raise AssertionError("commit failure was swallowed")
    assert conn.inputs == {}
    assert conn.fetches[100]["result"] is None


def test_crawl_parsed_publication_preserves_execution_and_fetch_identity():
    published = []

    class JS:
        async def publish(self, subject, payload, **kwargs):
            published.append((subject, json.loads(payload), kwargs))

    bus = parser.JetStreamBus()
    bus._js = JS()
    asyncio.run(bus.publish_parsed({"record_id": 42, "type": "pdf", "status": "success", "result_filename": "page.json"}, request()))
    assert published[0][1]["llm_execution_key"] == "execution-a"
    assert published[0][1]["crawl_fetch_id"] == 100
    assert published[0][1]["run_scope"] == "force"
    assert published[0][1]["force"] is False
    assert published[0][2]["headers"]["Nats-Msg-Id"] == "crawl-parsed/100/execution-a"


def test_crawl_publication_retries_without_reparsing_or_premature_ack(monkeypatch, tmp_path):
    from tests.test_pdf_parser import _run_stage_event

    conn = CrawlConnection()
    parsed = []
    publication_attempts = []
    event = request()
    event["record_id"] = 826
    event["type"] = "pdf"
    event["status"] = "success"

    def process(conn, rec, *args, **kwargs):
        parsed.append(rec["id"])
        record_parsed_success(conn, rec["id"], "[]", "20261207 12:00:00", 5,
                              "page.json", "page.pdf", "backup.pdf", "opendata", 1,
                              crawl_request=kwargs["crawl_request"])
        return {"record_id": rec["id"], "type": "pdf", "status": "success",
                "file_format": "json", "result_filename": "page.json", "error": ""}

    async def publish(result, request):
        publication_attempts.append((result, request))
        if len(publication_attempts) <= 4:
            raise ConnectionError("durable queue temporarily unavailable")

    deliveries, _ = _run_stage_event(
        monkeypatch, tmp_path, conns=[conn], process_record=process,
        stage_request=event, publish_parsed=publish,
        record={"id": 826, "doc_origin": "web", "sync_marked": False, "status": "[]"},
    )
    assert parsed == [826]
    assert len(publication_attempts) == 5
    assert [message.outcome for message in deliveries] == [("nak", 10)] * 4 + [("ack", None)]
    assert all(attempt[1]["llm_execution_key"] == "execution-a" for attempt in publication_attempts)


def test_crawl_execution_mismatch_never_calls_parser(monkeypatch):
    conn = CrawlConnection()
    monkeypatch.setattr(parser, "_process_record", lambda *args, **kwargs: (_ for _ in ()).throw(AssertionError("parser called")))
    event = request()
    event["llm_execution_key"] = "different-execution"
    import pytest
    with pytest.raises(ValueError, match="does not match"):
        parser.process_crawl_stage_request(conn, {"id": 42, "doc_origin": "web"}, event,
                                           {}, [], "", "", "opendata")


def test_stale_crawl_fetch_is_acknowledgeable_without_parsing_newer_source(monkeypatch):
    conn = CrawlConnection()
    conn.current_fetch_id = 101
    monkeypatch.setattr(parser, "_process_record", lambda *args, **kwargs: (_ for _ in ()).throw(AssertionError("stale event parsed the newer source")))
    result = parser.process_crawl_stage_request(conn, {"id": 42, "doc_origin": "web"},
                                               request(100), {}, [], "", "", "opendata")
    assert result["status"] == "stopped"
