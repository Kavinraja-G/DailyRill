import type { Article } from './api';

export type Row =
	| { kind: 'day'; key: string; label: string; top: number; height: number; next: number }
	| { kind: 'articles'; key: string; first: number; items: Article[]; top: number; height: number };

export const DAY_HEIGHT = 44;

const startOfDay = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();

export function dayLabel(date: Date, now: Date): string {
	const days = Math.round((startOfDay(now) - startOfDay(date)) / 86_400_000);
	if (days <= 0) return 'Today';
	if (days === 1) return 'Yesterday';
	return date.toLocaleDateString(undefined, {
		weekday: 'long',
		day: 'numeric',
		month: 'long',
		year: date.getFullYear() === now.getFullYear() ? undefined : 'numeric'
	});
}

/** Lays articles out in day groups with fixed heights, so scrolling needs no measuring. */
export function layOut(articles: Article[], columns: number, rowHeight: number, days: boolean, now = new Date()): { rows: Row[]; height: number } {
	const rows: Row[] = [];
	let top = 0;
	let day = '';
	for (let i = 0; i < articles.length; ) {
		const label = days ? dayLabel(new Date(articles[i].published_at), now) : '';
		if (label !== day) {
			day = label;
			rows.push({ kind: 'day', key: 'd' + articles[i].id, label, top, height: DAY_HEIGHT, next: i });
			top += DAY_HEIGHT;
		}
		const items = [articles[i]];
		while (
			items.length < columns &&
			i + items.length < articles.length &&
			(!days || dayLabel(new Date(articles[i + items.length].published_at), now) === label)
		)
			items.push(articles[i + items.length]);
		rows.push({ kind: 'articles', key: 'a' + articles[i].id, first: i, items, top, height: rowHeight });
		top += rowHeight;
		i += items.length;
	}
	return { rows, height: top };
}

/** The rows between two scroll positions, found by binary search. */
export function visible(rows: Row[], from: number, to: number): Row[] {
	let lo = 0;
	let hi = rows.length;
	while (lo < hi) {
		const mid = (lo + hi) >> 1;
		if (rows[mid].top + rows[mid].height <= from) lo = mid + 1;
		else hi = mid;
	}
	let end = lo;
	while (end < rows.length && rows[end].top < to) end++;
	return rows.slice(lo, end);
}

/**
 * One piece of the stream beside the list, in a 32 x 100 box. Water is wide where
 * articles are unread and a thin bed where they are read. Water tapers off next
 * to a dry piece, and every piece starts and ends in the middle, so they join up.
 */
export function streamPath(before: boolean, here: boolean, after: boolean, bend: number): string {
	const half = (wet: boolean) => (wet ? 4.5 : 0.75);
	const top = half(before && here);
	const mid = half(here);
	const bottom = half(here && after);
	const c = 16;
	const m = c + bend;
	return (
		`M${c - top} 0C${c - top} 25 ${m - mid} 25 ${m - mid} 50S${c - bottom} 75 ${c - bottom} 100` +
		`H${c + bottom}C${c + bottom} 75 ${m + mid} 75 ${m + mid} 50S${c + top} 25 ${c + top} 0Z`
	);
}
