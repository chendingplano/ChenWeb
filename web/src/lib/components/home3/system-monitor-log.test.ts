import { describe, expect, it } from 'bun:test';
import { formatLogText } from './system-monitor-log';

describe('formatLogText', () => {
	it('returns empty string for empty or blank-only input', () => {
		expect(formatLogText('')).toBe('');
		expect(formatLogText('\n\n\r\n')).toBe('');
	});

	it('formats structured JSON log entries with timestamp, level, Workspace-relative file, and msg', () => {
		const raw = [
			'{"time":"2026-12-10T10:23:04.020009-06:00","level":"ERROR","source":{"function":"fn","file":"/Users/cding/Workspace/shared/go/api/loggerutil/jimologger.go","line":319},"msg":"[req=e-1] failed\\ncall_flow=[\\n    main.go:1\\n]","request_id":84,"error":"Post \\"https://example.com\\""}',
			'{"time":"2026-12-10T10:23:05.100000-06:00","level":"INFO","source":{"file":"/Users/cding/Workspace/ChenWeb/server/main.go","line":42},"msg":"started"}'
		].join('\n');

		expect(formatLogText(raw)).toBe(
			[
				'[2026-12-10 10:23:04] ERROR File: shared/go/api/loggerutil/jimologger.go:319\nmsg: [req=e-1] failed\ncall_flow=[\n    main.go:1\n], request_id: 84, error: "Post "https://example.com""',
				'[2026-12-10 10:23:05] INFO File: ChenWeb/server/main.go:42\nmsg: started'
			].join('\n\n')
		);
	});

	it('strips journald host/unit prefix and formats inner timestamp, level, and msg on the next line', () => {
		const raw = [
			'2026-12-11T03:54:31+0800 rssvr10 doc-processor-linux[34165]: 2026-12-11 03:54:31 INFO [req=e-394638b6] jetstream subscription active subject="kb.html"',
			'2026-12-11T03:58:36+0800 rssvr10 server-linux[38941]: 2026/12/11 03:58:36 Served site config (CMD_SITE_201)',
			'2026-12-11T04:00:49+0800 rssvr10 kratos-linux[70782]: http_request=map[method:GET]'
		].join('\n');

		expect(formatLogText(raw)).toBe(
			[
				'[2026-12-11 03:54:31] INFO\nmsg: [req=e-394638b6] jetstream subscription active subject="kb.html"',
				'[2026-12-11 03:58:36]\nmsg: Served site config (CMD_SITE_201)',
				'[2026-12-11 04:00:49]\nmsg: http_request=map[method:GET]'
			].join('\n\n')
		);
	});

	it('falls back to unescaping plain text lines and separates entries with an empty line', () => {
		const raw = 'plain line 1\\nwith quote \\"x\\"\nplain line 2\\\\"keep"\n';
		expect(formatLogText(raw)).toBe('plain line 1\nwith quote "x"\n\nplain line 2\\\\"keep"');
	});
});
