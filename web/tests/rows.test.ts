import { expect, test } from 'vitest';
import type { Article } from '#lib/api.ts';
import { DAY_HEIGHT, dayLabel, layOut, streamPath, visible } from '#lib/rows.ts';

const now = new Date(2026, 11, 24, 15);
const at = (id: number, hoursAgo: number) =>
	({ id, published_at: new Date(now.getTime() - hoursAgo * 3_600_000).toISOString() }) as Article;

test('day labels follow the calendar, not 24-hour periods', () => {
	expect(dayLabel(new Date(2026, 11, 24, 0, 1), now)).toBe('Today');
	expect(dayLabel(new Date(2026, 11, 23, 23, 59), now)).toBe('Yesterday');
	expect(dayLabel(new Date(2026, 11, 25), now)).toBe('Today'); // clocks differ a little
	expect(dayLabel(new Date(2025, 0, 2), now)).toContain('2025');
});

test('rows are contiguous and hold every article once, in order', () => {
	const articles = Array.from({ length: 50 }, (_, i) => at(i + 1, i * 5));
	for (const columns of [1, 3]) {
		const { rows, height } = layOut(articles, columns, 100, true, now);
		let top = 0;
		for (const r of rows) {
			expect(r.top).toBe(top);
			top += r.height;
		}
		expect(height).toBe(top);
		expect(rows.flatMap((r) => (r.kind === 'articles' ? r.items : []))).toEqual(articles);
		expect(new Set(rows.map((r) => r.key)).size).toBe(rows.length);
	}
	expect(layOut(articles, 1, 100, true, now).rows[0]).toMatchObject({ kind: 'day', height: DAY_HEIGHT });
	expect(layOut(articles, 1, 100, false, now).rows).toHaveLength(50);
});

test('visible returns exactly the rows that overlap the window', () => {
	const { rows } = layOut(Array.from({ length: 100 }, (_, i) => at(i + 1, 0)), 1, 100, false, now);
	const naive = (from: number, to: number) => rows.filter((r) => r.top + r.height > from && r.top < to);
	for (const [from, to] of [[-600, 0], [0, 1], [150, 950], [9900, 20000], [20000, 30000]])
		expect(visible(rows, from, to)).toEqual(naive(from, to));
	expect(visible([], 0, 100)).toEqual([]);
});

test('neighbouring pieces of the stream join up', () => {
	const ends = (d: string) => {
		const n = d.match(/-?[\d.]+/g)!.map(Number);
		return { top: 16 - n[0], bottom: 16 - n[n.indexOf(100) - 1] };
	};
	const wet = [true, true, false, true, false, false, true];
	const pieces = wet.map((w, i) => ends(streamPath(wet[i - 1] ?? w, w, wet[i + 1] ?? w, (i * 3) % 7)));
	for (let i = 1; i < pieces.length; i++) expect(pieces[i].top).toBe(pieces[i - 1].bottom);
});
