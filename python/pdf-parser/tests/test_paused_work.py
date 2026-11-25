import asyncio
import os
from types import SimpleNamespace

import psycopg2
import pytest

from pdf_parser import replay_paused_pdf_request, save_paused_pdf_request


@pytest.mark.skipif(os.getenv("PAUSED_WORK_TEST_DB") != "1", reason="requires disposable PostgreSQL test database")
def test_pause_save_resume_and_failed_replay():
    conn = psycopg2.connect("")
    try:
        with conn.cursor() as cur:
            cur.execute("DELETE FROM kb.paused_work_requests WHERE service = 'pdf-parser'")
            cur.execute("UPDATE kb.paused_work_services SET paused=true WHERE service='pdf-parser'")
        conn.commit()
        msg = SimpleNamespace(metadata=SimpleNamespace(stream="pdf-stream", sequence=SimpleNamespace(stream=99)), subject="pdf.staged", data=b"request")
        assert save_paused_pdf_request(conn, msg)
        assert save_paused_pdf_request(conn, msg)
        with conn.cursor() as cur:
            cur.execute("SELECT count(*) FROM kb.paused_work_requests WHERE service='pdf-parser'")
            assert cur.fetchone()[0] == 1
        conn.commit()
        class Broker:
            fail = True
            sent = []
            async def publish(self, subject, data):
                if self.fail:
                    raise RuntimeError("unavailable")
                self.sent.append((subject, data))
        broker = Broker()
        assert not asyncio.run(replay_paused_pdf_request(conn, broker))
        with conn.cursor() as cur:
            cur.execute("UPDATE kb.paused_work_services SET paused=false WHERE service='pdf-parser'")
        conn.commit()
        with pytest.raises(RuntimeError):
            asyncio.run(replay_paused_pdf_request(conn, broker))
        broker.fail = False
        assert asyncio.run(replay_paused_pdf_request(conn, broker))
        assert broker.sent == [("pdf.staged", b"request")]
        assert not asyncio.run(replay_paused_pdf_request(conn, broker))
    finally:
        conn.close()


@pytest.mark.skipif(os.getenv("PAUSED_WORK_TEST_DB") != "1" or not os.getenv("NATS_TEST_URL"), reason="requires disposable PostgreSQL and JetStream")
def test_jetstream_delivery_is_saved_then_replayed():
    import uuid
    import nats
    async def scenario():
        conn = psycopg2.connect("")
        nc = await nats.connect(os.environ["NATS_TEST_URL"])
        js = nc.jetstream()
        stream = "pdf_pause_" + uuid.uuid4().hex
        subject = "pdf.pause." + uuid.uuid4().hex
        try:
            with conn.cursor() as cur:
                cur.execute("DELETE FROM kb.paused_work_requests WHERE service='pdf-parser'")
                cur.execute("UPDATE kb.paused_work_services SET paused=true WHERE service='pdf-parser'")
            conn.commit()
            await js.add_stream(name=stream, subjects=[subject])
            sub = await js.pull_subscribe(subject, durable="worker", stream=stream)
            await js.publish(subject, b'{"record_id":42}')
            msg = (await sub.fetch(1, timeout=2))[0]
            assert save_paused_pdf_request(conn, msg)
            await msg.ack_sync()
            with conn.cursor() as cur:
                cur.execute("UPDATE kb.paused_work_services SET paused=false WHERE service='pdf-parser'")
            conn.commit()
            assert await replay_paused_pdf_request(conn, js)
            replay = (await sub.fetch(1, timeout=2))[0]
            assert replay.data == b'{"record_id":42}'
            await replay.ack_sync()
        finally:
            await js.delete_stream(stream)
            await nc.close()
            conn.close()
    asyncio.run(scenario())
