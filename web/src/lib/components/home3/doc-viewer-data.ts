export type Artifact = Record<string, unknown>;

export function lineHighlightRect(line: { page_number: number; coords: number[] } | null, page: number, viewport: { width: number; height: number }) {
 if (!line || line.page_number !== page || !Array.isArray(line.coords) || line.coords.length < 4 || !line.coords.slice(0, 4).every(Number.isFinite)) return null;
 const [x1, y1, x2, y2] = line.coords;
 return { left: Math.max(0, Math.min(x1, x2) * viewport.width / 1000 - 5), top: Math.max(0, Math.min(y1, y2) * viewport.height / 1000 - 4), width: Math.abs(x2 - x1) * viewport.width / 1000 + 10, height: Math.abs(y2 - y1) * viewport.height / 1000 + 8 };
}

export function normalizeArtifacts(data: Record<string, unknown>): Artifact[] {
 for (const key of ['results', 'summaries', 'topics', 'lines']) {
  if (Array.isArray(data[key])) return data[key].filter((item): item is Artifact => item != null && typeof item === 'object');
 }
 return [];
}

export function artifactLabel(item: Artifact, index: number): string {
 for (const key of ['title', 'name', 'descriptive_name', 'topic', 'text', 'content', 'ref_id', 'id', 'seqno']) {
  const value = item[key];
  if ((typeof value === 'string' && value.trim()) || typeof value === 'number') return String(value);
 }
 return String(index + 1);
}

export function documentFileKind(record: { type?: string | null; file_name?: string | null; name?: string | null }): 'pdf' | 'image' | 'office' | 'markdown' | 'other' {
 const type = (record.type || '').toLowerCase();
 const name = (record.file_name || record.name || '').toLowerCase();
 if (type === 'pdf' || /\.pdf$/.test(name)) return 'pdf';
 if (type === 'image' || /\.(png|jpe?g|gif|webp|bmp|tiff?)$/.test(name)) return 'image';
 if (/\.(docx?|xlsx?|pptx?|odt|ods|odp)$/.test(name)) return 'office';
 if (type === 'markdown' || /\.md$/.test(name)) return 'markdown';
 return 'other';
}
