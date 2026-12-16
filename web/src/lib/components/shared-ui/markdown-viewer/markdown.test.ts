import { describe, expect, test } from 'bun:test';
import { renderMarkdown, renderTextWithMath } from './markdown';

describe('renderMarkdown', () => {
	test('renders math in prose and HTML table cells without interpreting code', () => {
		const html = renderMarkdown('Value $55^c$ and `x^2`\n\n<table><tr><td>$-25^d$</td></tr></table>', { allowHtmlTables: true, math: true });
		expect(html.match(/class="katex"/g)).toHaveLength(2);
		expect(html).toContain('<code>x^2</code>');
		expect(html).not.toContain('$55^c$');
	});

	test('renders document HTML tables with merged cells only when enabled', () => {
		const source =
			'<table><tr><td rowspan="2" colspan="2">工况</td><td>19</td></tr><tr><td>55</td></tr></table>';
		expect(renderMarkdown(source)).toContain('&lt;table&gt;');
		const html = renderMarkdown(source, { allowHtmlTables: true });
		expect(html).toContain('<table><tr><td rowspan="2" colspan="2">工况</td>');
		expect(html).toContain('<td>55</td></tr></table>');
	});

	test('renders data-colwidth on HTML table cells when allowHtmlTables is enabled', () => {
		const html = renderMarkdown(
			'<table><tbody><tr><th data-colwidth="180">Col A</th><th data-colwidth="90">Col B</th></tr></tbody></table>',
			{ allowHtmlTables: true }
		);
		expect(html).toContain('<table style="table-layout:fixed;width:100%">');
		expect(html).toContain('<th style="width:180px;min-width:180px">Col A</th>');
		expect(html).toContain('<th style="width:90px;min-width:90px">Col B</th>');
	});
	test('table mode escapes other HTML and discards unsafe table attributes', () => {
		const html = renderMarkdown(
			'<table onclick="alert(1)"><tr><td style="color:red" onmouseover="alert(1)"><img src=x onerror=alert(1)><script>alert(1)</script></td></tr></table>',
			{ allowHtmlTables: true }
		);
		expect(html).toContain('<table><tr><td>');
		expect(html).not.toContain('<img');
		expect(html).not.toContain('<script');
		expect(html).not.toContain('<td style');
		expect(html).toContain('&lt;script&gt;');
	});
	test('table mode keeps code examples escaped', () => {
		expect(
			renderMarkdown('```html\n<table><tr><td>Example</td></tr></table>\n```', {
				allowHtmlTables: true
			})
		).toContain('&lt;table&gt;');
	});
	test('renders headings, emphasis and GFM tables', () => {
		const html = renderMarkdown('# T\n\n**b** *i*\n\n| a | b |\n|---|---|\n| 1 | 2 |');
		expect(html).toContain('<h1>T</h1>');
		expect(html).toContain('<strong>b</strong>');
		expect(html).toContain('<table>');
	});
	test('raw HTML is shown as text', () => {
		const html = renderMarkdown('<script>alert(1)</script>\n\n<img src=x onerror=alert(1)>');
		expect(html).not.toContain('<script');
		expect(html).not.toContain('<img');
		expect(html).toContain('&lt;script&gt;');
	});
	test('only http(s), mailto and # links survive', () => {
		expect(renderMarkdown('[x](javascript:alert(1))')).not.toContain('href');
		expect(renderMarkdown('[x](https://a.b)')).toContain('rel="noopener noreferrer"');
		expect(renderMarkdown('[x](mailto:a@b.c)')).toContain('href="mailto:a@b.c"');
		expect(renderMarkdown('[x](#s)')).not.toContain('target=');
	});
	test('images are off by default and http(s)-only when allowed', () => {
		expect(renderMarkdown('![alt](https://a.b/i.png)')).not.toContain('<img');
		expect(renderMarkdown('![alt](https://a.b/i.png)', { allowImages: true })).toContain(
			'<img src="https://a.b/i.png"'
		);
		expect(renderMarkdown('![alt](data:text/html;base64,AA)', { allowImages: true })).not.toContain(
			'<img'
		);
	});
	test('options and blank input', () => {
		expect(renderMarkdown('a\nb', { breaks: true })).toContain('<br>');
		expect(renderMarkdown('a\nb')).not.toContain('<br>');
		expect(renderMarkdown('')).toBe('');
	});
});

describe('document image bases', () => {
	test('resolves parser image paths without allowing unsafe image schemes', () => {
		const opts = {
			allowImages: true,
			imageBaseUrl: 'https://example.test/api/inputs/42/markdown/assets/'
		};
		expect(renderMarkdown('![figure](images/figure.png)', opts)).toContain(
			'src="https://example.test/api/inputs/42/markdown/assets/images/figure.png"'
		);
		expect(renderMarkdown('![figure](javascript:alert(1))', opts)).not.toContain('<img');
		expect(renderMarkdown('![figure](data:image/png;base64,AA)', opts)).not.toContain('<img');
		expect(renderMarkdown('![figure](images/figure.png)')).not.toContain('<img');
	});
});

describe('renderTextWithMath', () => {
	test('typesets dollar math and escapes the rest without Markdown', () => {
		const html = renderTextWithMath('电压 $220\\mathrm{V}$ 单相 <b>*x*</b>，频率 $50\\mathrm{Hz}$。');
		expect(html.match(/class="katex"/g)).toHaveLength(2);
		expect(html).not.toContain('$220');
		expect(html).toContain('&lt;b&gt;*x*&lt;/b&gt;');
	});

	test('leaves text without math, and math KaTeX rejects, as written', () => {
		expect(renderTextWithMath('plain & simple')).toBe('plain &amp; simple');
		expect(renderTextWithMath('bad $\\frac{$ ok')).toBe('bad $\\frac{$ ok');
		expect(renderTextWithMath(null)).toBe('');
	});
});
