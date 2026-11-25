type Page = { page_number: number; items: Array<{ type?: string; text?: string }> };
function safeBoundary(source: string, offset: number): boolean {
 let fence = '';
 let table = false;
 for (const line of source.slice(0, offset).split('\n')) {
  const marker = line.match(/^ {0,3}(`{3,}|~{3,})/);
  if (marker) {
   if (!fence) fence = marker[1];
   else if (marker[1][0] === fence[0] && marker[1].length >= fence.length) fence = '';
  }
  if (!fence) {
   if (/<table(?:\s|>)/i.test(line)) table = true;
   if (/<\/table\s*>/i.test(line)) table = false;
  }
 }
 return !fence && !table;
}
export function splitMarkdownPages(source: string, pages: Page[]): Array<{ page: number; text: string }> {
 const boundaries = [{ page: 1, offset: 0 }];
 for (const page of pages) {
  if (!Number.isInteger(page.page_number) || page.page_number <= boundaries[boundaries.length - 1].page || !Array.isArray(page.items)) continue;
  for (const item of page.items) {
   if (item.type !== 'text' || typeof item.text !== 'string') continue;
   const text = item.text.trim();
   if (text.length < 3 || text.includes('\n')) continue;
   const start = source.indexOf(text, boundaries[boundaries.length - 1].offset + 1);
   if (start < 0 || source.indexOf(text, start + text.length) >= 0) continue;
   const line = source.lastIndexOf('\n', start - 1) + 1;
   const prefix = source.slice(line, start);
   if (!/^(?:#{1,6}\s+)?$/.test(prefix) || (line > 0 && !source.slice(0, line).endsWith('\n\n')) || !safeBoundary(source, line)) continue;
   boundaries.push({page: page.page_number, offset: line});
   break;
  }
 }
 return boundaries.map((b, i) => ({page: b.page, text: source.slice(b.offset, boundaries[i + 1]?.offset)}));
}
