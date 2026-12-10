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

	it('falls back to unescaping plain text lines and separates entries with an empty line', () => {
		const raw = 'plain line 1\\nwith quote \\"x\\"\nplain line 2\\\\"keep"\n';
		expect(formatLogText(raw)).toBe('plain line 1\nwith quote "x"\n\nplain line 2\\\\"keep"');
	});
});
